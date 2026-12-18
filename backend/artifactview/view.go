// Package artifactview turns a file an agent made (an artifact) into what
// the app's artifact panel shows: one normalized preview per kind, so every
// store that keeps agent files (task files today) answers the panel the
// same way and the panel needs one renderer per kind, not per store.
package artifactview

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"mime"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// Kinds of preview.
const (
	KindMarkdown = "markdown"
	KindText     = "text"
	KindCode     = "code"
	KindTable    = "table"
	KindHTML     = "html"
	KindImage    = "image"
	// KindBinary: the panel offers the download only.
	KindBinary = "binary"
)

// Bounds of a preview: the panel shows a preview; the download is whole.
const (
	MaxTextBytes = 512 << 10
	MaxRows      = 1000
	MaxColumns   = 60
	MaxSheets    = 10
	maxCellRunes = 2000
)

// Table is a sheet (xlsx) or the table of a csv.
type Table struct {
	Name    string     `json:"name,omitempty"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	// TotalRows counts the data rows, those the preview cut included.
	TotalRows int `json:"total_rows"`
}

// View is a preview of an artifact.
type View struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	// Language names a code view's syntax (json).
	Language string `json:"language,omitempty"`
	// Text is the content of markdown, text, code and html views.
	Text   string  `json:"text,omitempty"`
	Tables []Table `json:"tables,omitempty"`
	// Truncated: the preview leaves part of the file out.
	Truncated bool `json:"truncated,omitempty"`
}

const xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// KindOf names the preview kind of a file from its content type, or its
// extension when the type is generic.
func KindOf(name, contentType string) string {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		media = ""
	}
	ext := strings.ToLower(path.Ext(name))
	switch {
	case media == "text/markdown" || ext == ".md" || ext == ".markdown":
		return KindMarkdown
	case media == "text/csv" || ext == ".csv":
		return KindTable
	case media == xlsxType || ext == ".xlsx":
		return KindTable
	case media == "text/html" || ext == ".html" || ext == ".htm":
		return KindHTML
	case media == "application/json" || ext == ".json":
		return KindCode
	case strings.HasPrefix(media, "image/") || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp":
		return KindImage
	case strings.HasPrefix(media, "text/") || ext == ".txt" || ext == ".log":
		return KindText
	default:
		return KindBinary
	}
}

// Preview reads data as the panel shows it. A file that does not parse as
// its kind falls back to text when it is text, else to a download.
func Preview(name, contentType string, data []byte) View {
	v := View{Kind: KindOf(name, contentType), Name: name, ContentType: contentType, Size: len(data)}
	switch v.Kind {
	case KindTable:
		var err error
		if strings.EqualFold(path.Ext(name), ".xlsx") || strings.HasPrefix(contentType, xlsxType) {
			v.Tables, v.Truncated, err = sheets(data)
		} else {
			v.Tables, v.Truncated, err = csvTable(data)
		}
		if err != nil {
			v.Tables = nil
			v.Kind = KindText
			if !utf8.Valid(data) && !strings.HasPrefix(contentType, "text/") {
				v.Kind = KindBinary
				return v
			}
			v.Text, v.Truncated = text(data)
		}
	case KindCode:
		v.Language = "json"
		v.Text, v.Truncated = text(data)
		if !v.Truncated {
			var pretty bytes.Buffer
			if json.Indent(&pretty, bytes.TrimPrefix(data, []byte("\uFEFF")), "", "  ") == nil {
				v.Text, v.Truncated = text(pretty.Bytes())
			}
		}
	case KindMarkdown, KindText, KindHTML:
		v.Text, v.Truncated = text(data)
	}
	return v
}

// text is data as valid UTF-8, without a BOM, cut to MaxTextBytes.
func text(data []byte) (string, bool) {
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	cut := len(data) > MaxTextBytes
	if cut {
		data = data[:MaxTextBytes]
	}
	return strings.ToValidUTF8(string(data), "\uFFFD"), cut
}

func cell(s string) string {
	if utf8.RuneCountInString(s) > maxCellRunes {
		return string([]rune(s)[:maxCellRunes-1]) + "…"
	}
	return s
}

// table makes a Table of records: the first is the header.
func table(name string, records [][]string) (Table, bool) {
	t := Table{Name: name, Columns: []string{}, Rows: [][]string{}}
	if len(records) == 0 {
		return t, false
	}
	width := 0
	for _, r := range records {
		width = max(width, len(r))
	}
	cut := width > MaxColumns
	width = min(width, MaxColumns)
	row := func(r []string) []string {
		out := make([]string, width)
		for i := 0; i < width && i < len(r); i++ {
			out[i] = cell(r[i])
		}
		return out
	}
	t.Columns = row(records[0])
	data := records[1:]
	t.TotalRows = len(data)
	if len(data) > MaxRows {
		data, cut = data[:MaxRows], true
	}
	for _, r := range data {
		t.Rows = append(t.Rows, row(r))
	}
	return t, cut
}

func csvTable(data []byte) ([]Table, bool, error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\uFEFF"))))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var records [][]string
	total := 0
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false, err
		}
		total++
		if len(records) <= MaxRows { // the header and MaxRows rows
			records = append(records, rec)
		}
	}
	t, cut := table("", records)
	if total > len(records) {
		t.TotalRows, cut = total-1, true
	}
	return []Table{t}, cut, nil
}

func sheets(data []byte) ([]Table, bool, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	names := f.GetSheetList()
	cut := len(names) > MaxSheets
	if cut {
		names = names[:MaxSheets]
	}
	out := make([]Table, 0, len(names))
	for _, name := range names {
		rows, err := f.Rows(name)
		if err != nil {
			return nil, false, err
		}
		var records [][]string
		total := 0
		for rows.Next() {
			total++
			if len(records) > MaxRows { // the header and MaxRows rows
				continue
			}
			cols, err := rows.Columns()
			if err != nil {
				rows.Close()
				return nil, false, err
			}
			records = append(records, cols)
		}
		rows.Close()
		t, more := table(name, records)
		if total > len(records) {
			t.TotalRows = total - 1
			more = true
		}
		cut = cut || more
		out = append(out, t)
	}
	return out, cut, nil
}
