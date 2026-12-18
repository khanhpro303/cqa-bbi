package agenttask

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/xuri/excelize/v2"
)

// File limits.
const (
	MaxFileBytes     = 5 << 20
	maxFileRows      = 20000
	maxFileColumns   = 60
	maxFilesPerTree  = 30
	maxFileNameRunes = 120
)

// Formats an agent can write.
var fileTypes = map[string]string{
	"csv":  "text/csv; charset=utf-8",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"md":   "text/markdown; charset=utf-8",
	"txt":  "text/plain; charset=utf-8",
	// html: a laid-out report (inline CSS/SVG). The app shows it in a
	// sandboxed frame that runs no script.
	"html": "text/html; charset=utf-8",
}

var unsafeName = regexp.MustCompile(`[\\/:*?"<>|\r\n\t]+`)

// FileSpec is what create_file asks for: a table (columns and rows) for
// csv and xlsx, or text for md, txt and html.
type FileSpec struct {
	Name    string   `json:"name"`
	Format  string   `json:"format"`
	Sheet   string   `json:"sheet"`
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
	Content string   `json:"content"`
}

// ErrFile explains a file the agent cannot write.
var ErrFile = errors.New("file không hợp lệ")

func fileError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrFile, fmt.Sprintf(format, args...))
}

// fileName keeps a safe name with the format's extension.
func fileName(name, format string) string {
	name = strings.TrimSpace(unsafeName.ReplaceAllString(name, " "))
	name = strings.TrimSuffix(name, path.Ext(name))
	if name == "" {
		name = "ket-qua"
	}
	if utf8.RuneCountInString(name) > maxFileNameRunes {
		name = string([]rune(name)[:maxFileNameRunes])
	}
	return name + "." + format
}

func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	default:
		return fmt.Sprint(x)
	}
}

// Render writes the file's bytes.
func (f FileSpec) Render() (name, contentType string, data []byte, err error) {
	format := strings.ToLower(strings.TrimSpace(f.Format))
	contentType, ok := fileTypes[format]
	if !ok {
		return "", "", nil, fileError("format phải là csv, xlsx, md, html hoặc txt")
	}
	name = fileName(f.Name, format)
	switch format {
	case "md", "txt", "html":
		if strings.TrimSpace(f.Content) == "" {
			return "", "", nil, fileError("content trống")
		}
		data = []byte(f.Content)
		if format == "html" {
			data = []byte(selfContainedHTML(f.Content))
		}
	default:
		if len(f.Columns) == 0 || len(f.Columns) > maxFileColumns || len(f.Rows) > maxFileRows {
			return "", "", nil, fileError("cần 1-%d cột và tối đa %d dòng", maxFileColumns, maxFileRows)
		}
		if format == "csv" {
			data, err = renderCSV(f.Columns, f.Rows)
		} else {
			data, err = renderXLSX(f.Sheet, f.Columns, f.Rows)
		}
		if err != nil {
			return "", "", nil, err
		}
	}
	if len(data) > MaxFileBytes {
		return "", "", nil, fileError("file lớn hơn %d MB", MaxFileBytes>>20)
	}
	return name, contentType, data, nil
}

// htmlPolicy lets a report style itself and nothing more: no script, no
// form, nothing loaded from outside.
const htmlPolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; form-action 'none'; base-uri 'none'"

// selfContainedHTML puts the policy in a head of its own, ahead of the
// report (a browser reads the policy only there), so the file is safe
// wherever it is opened: the app's frame, an emailed attachment, a disk.
func selfContainedHTML(content string) string {
	return `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="` + htmlPolicy +
		`"><meta charset="utf-8"></head><body>` + content + `</body></html>`
}

func renderCSV(columns []string, rows [][]any) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("\uFEFF") // Excel reads UTF-8 with the BOM.
	w := csv.NewWriter(&b)
	if err := w.Write(columns); err != nil {
		return nil, err
	}
	for _, row := range rows {
		record := make([]string, len(columns))
		for i := range columns {
			if i < len(row) {
				record[i] = cellText(row[i])
			}
		}
		if err := w.Write(record); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

func renderXLSX(sheet string, columns []string, rows [][]any) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()
	name := strings.TrimSpace(unsafeName.ReplaceAllString(sheet, " "))
	name = strings.NewReplacer("[", "", "]", "").Replace(name)
	if name == "" || utf8.RuneCountInString(name) > 31 {
		name = "Sheet1"
	}
	if name != "Sheet1" {
		if err := f.SetSheetName("Sheet1", name); err != nil {
			return nil, err
		}
	}
	header := make([]any, len(columns))
	for i, c := range columns {
		header[i] = c
	}
	if err := f.SetSheetRow(name, "A1", &header); err != nil {
		return nil, err
	}
	for i, row := range rows {
		cells := make([]any, len(columns))
		for j := range columns {
			if j < len(row) {
				cells[j] = row[j]
			}
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		if err := f.SetSheetRow(name, cell, &cells); err != nil {
			return nil, err
		}
	}
	if style, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}}); err == nil {
		last, _ := excelize.CoordinatesToCellName(len(columns), 1)
		_ = f.SetCellStyle(name, "A1", last, style)
	}
	var b bytes.Buffer
	if err := f.Write(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// SaveFile keeps a file an agent made for task t.
func (s Store) SaveFile(ctx context.Context, t models.AgentTask, name, contentType string, data []byte) (models.AgentTaskFile, error) {
	var count int64
	tree := s.DB.Model(&models.AgentTask{}).Select("id").Where("tenant_id = ? AND root_id = ?", t.TenantID, t.RootID)
	if err := s.DB.WithContext(ctx).Model(&models.AgentTaskFile{}).Where("tenant_id = ? AND task_id IN (?)", t.TenantID, tree).Count(&count).Error; err != nil {
		return models.AgentTaskFile{}, err
	}
	if count >= maxFilesPerTree {
		return models.AgentTaskFile{}, fileError("cây việc đã có %d file", maxFilesPerTree)
	}
	f := models.AgentTaskFile{ID: uuid.NewString(), TenantID: t.TenantID, TaskID: t.ID, Name: name, ContentType: contentType,
		Size: len(data), Data: data, CreatedAt: time.Now()}
	if err := s.DB.WithContext(ctx).Create(&f).Error; err != nil {
		return f, err
	}
	err := s.Note(ctx, t, EventFile, AgentActor(t.AgentID), name, map[string]any{"file_id": f.ID, "size": f.Size})
	return f, err
}

// A task's files are agent artifacts the app opens (FileHref).
func init() { agentsession.RegisterArtifactRoute(`/agent-tasks/[^/]+/files/[^/]+`) }

// FileHref is where the app reads a task's file, under the tenant API.
func FileHref(taskID, fileID string) string {
	return "/agent-tasks/" + url.PathEscape(taskID) + "/files/" + url.PathEscape(fileID)
}

// Files lists the files of a tree (without their bytes).
func (s Store) Files(ctx context.Context, tenantID, rootID string) ([]models.AgentTaskFile, error) {
	var files []models.AgentTaskFile
	tree := s.DB.Model(&models.AgentTask{}).Select("id").Where("tenant_id = ? AND root_id = ?", tenantID, rootID)
	err := s.DB.WithContext(ctx).Omit("data").Where("tenant_id = ? AND task_id IN (?)", tenantID, tree).Order("created_at, id").Find(&files).Error
	return files, err
}

// File reads one file of a tree with its bytes.
func (s Store) File(ctx context.Context, tenantID, rootID, id string) (models.AgentTaskFile, error) {
	var f models.AgentTaskFile
	tree := s.DB.Model(&models.AgentTask{}).Select("id").Where("tenant_id = ? AND root_id = ?", tenantID, rootID)
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND task_id IN (?)", tenantID, id, tree).Take(&f).Error
	if err != nil {
		return f, ErrNotFound
	}
	return f, nil
}
