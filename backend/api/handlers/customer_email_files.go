package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/fileread"
	"github.com/vietbui/chat-quality-agent/notifications"
)

// The files of an email to a customer. In a staff member's own chat they are
// the ones that person sent the bot there (agents.SentFile); in given work,
// the files of the task. The approver reads their names, and what goes out is
// the content that was there when they did.

// customerEmailFile is a file an email waits with.
type customerEmailFile struct {
	// ID is a task's file; URL is Zalo's link to one sent in a chat.
	ID  string `json:"id,omitempty"`
	URL string `json:"url,omitempty"`
	// Label is how the approver tells the file from others.
	Name   string `json:"name"`
	Label  string `json:"label"`
	SHA256 string `json:"sha256"`
}

// customerEmailFileTypes are the files sent in a chat that may be passed on.
var customerEmailFileTypes = map[string]string{
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".csv":  "text/csv; charset=utf-8",
	".txt":  "text/plain; charset=utf-8",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
}

// customerEmailSendReserve is what sending a big email and telling the person
// of it may take: their chat turn must still have it when the files are there.
const customerEmailSendReserve = 25 * time.Second

const maxCustomerEmailFilesMB = notifications.MaxEmailAttachmentBytes >> 20

func customerEmailFileSum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func customerEmailFileSize(size int) string {
	if size < 1<<20 {
		return fmt.Sprintf("%d KB", max(1, (size+1023)>>10))
	}
	return strings.Replace(fmt.Sprintf("%.1f MB", float64(size)/(1<<20)), ".", ",", 1)
}

// customerEmailFileName is a name an email can carry.
func customerEmailFileName(name string) string {
	name = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`\/:*?"<>|`, r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name, ""))), " ")
	ext := path.Ext(name)
	base := []rune(strings.TrimSpace(strings.TrimSuffix(name, ext)))
	if len(base) == 0 {
		base = []rune("file")
	}
	return string(base[:min(len(base), 120)]) + ext
}

// checkCustomerEmailFiles refuses more than one email takes.
func checkCustomerEmailFiles(files []models.AgentTaskFile) error {
	total := 0
	for _, f := range files {
		if len(f.Data) == 0 {
			return notDone("file \"%s\" không có nội dung.", f.Name)
		}
		total += len(f.Data)
	}
	if total > notifications.MaxEmailAttachmentBytes {
		return notDone("các file kèm nặng %s, quá %d MB cho một mail. Bớt file hoặc gửi file nhẹ hơn.", customerEmailFileSize(total), maxCustomerEmailFilesMB)
	}
	return nil
}

func customerEmailFileIDs(ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) > notifications.MaxEmailAttachments {
		return nil, notDone("mỗi mail kèm tối đa %d file.", notifications.MaxEmailAttachments)
	}
	return out, nil
}

func customerEmailLabels(files []customerEmailFile) []string {
	labels := make([]string, len(files))
	for i, f := range files {
		labels[i] = f.Label
	}
	return labels
}

// customerEmailTaskFiles are the files of t's tree with these IDs.
func customerEmailTaskFiles(ctx context.Context, t models.AgentTask, ids []string) ([]customerEmailFile, error) {
	ids, err := customerEmailFileIDs(ids)
	if err != nil {
		return nil, err
	}
	var files []customerEmailFile
	var found []models.AgentTaskFile
	for _, id := range ids {
		f, err := (agenttask.Store{DB: db.DB}).File(ctx, t.TenantID, t.RootID, id)
		if errors.Is(err, agenttask.ErrNotFound) {
			return nil, notDone("không có file %s trong việc này. Chỉ dùng file_id của file trong việc.", id)
		}
		if err != nil {
			return nil, err
		}
		// Several files of a task may share a name.
		from := "agent tạo"
		if f.UploadedBy != "" {
			from = "file gốc người giao gửi"
		}
		label := fmt.Sprintf("%s (%s, %s lúc %s)", f.Name, customerEmailFileSize(len(f.Data)), from, customerEmailFileTime(f.CreatedAt, t.TenantID))
		files = append(files, customerEmailFile{ID: f.ID, Name: f.Name, Label: label, SHA256: customerEmailFileSum(f.Data)})
		found = append(found, f)
	}
	return files, checkCustomerEmailFiles(found)
}

// openCustomerEmailTaskFiles reads the files an approved email waits with.
func openCustomerEmailTaskFiles(ctx context.Context, t models.AgentTask, files []customerEmailFile) ([]models.AgentTaskFile, error) {
	var out []models.AgentTaskFile
	for _, file := range files {
		f, err := (agenttask.Store{DB: db.DB}).File(ctx, t.TenantID, t.RootID, file.ID)
		if err != nil && !errors.Is(err, agenttask.ErrNotFound) {
			return nil, err
		}
		if err != nil || customerEmailFileSum(f.Data) != file.SHA256 {
			return nil, notDone("file \"%s\" không còn như lúc soạn mail. Soạn lại.", file.Name)
		}
		f.Name = customerEmailFileName(f.Name)
		out = append(out, f)
	}
	return out, nil
}

func customerEmailFileTime(at time.Time, tenantID string) string {
	return dongNghiepLocal(at, tenantID).Format("15:04:05 02/01")
}

// customerEmailSentNames names what a person sent, the last first. Photos have
// no name of their own: they are numbered in the order they were sent.
func customerEmailSentNames(sent []agents.SentFile) []string {
	names := make([]string, len(sent))
	photos := 0
	for i, f := range slices.Backward(sent) {
		names[i] = customerEmailFileName(f.Name)
		if f.Photo {
			photos++
			names[i] = fmt.Sprintf("Ảnh %d", photos)
		}
	}
	return names
}

func (c customerEmailCaller) chat() agents.PersonalChat {
	return agents.PersonalChat{TenantID: c.scope.channel.TenantID, ChannelID: c.scope.channel.ID, SenderID: c.sender, UserID: c.userID}
}

// listCustomerEmailFiles tells the agent what the person sent the bot in this
// chat lately, the last first.
func listCustomerEmailFiles(ctx context.Context, caller customerEmailCaller) (gin.H, error) {
	sent, err := caller.chat().SentFiles(ctx)
	if err != nil {
		return nil, err
	}
	files := []gin.H{}
	names := customerEmailSentNames(sent)
	for i, f := range sent {
		files = append(files, gin.H{"file_id": f.ID, "name": names[i], "sent_at": customerEmailFileTime(f.SentAt, caller.scope.channel.TenantID)})
	}
	next := "Chọn đúng file nhân viên nói tới, mới nhất ở trên (ảnh đánh số theo thứ tự gửi, Ảnh 1 gửi trước nhất), rồi gọi action=draft với file_ids. Nhiều file mà chưa rõ file nào thì hỏi lại."
	if len(files) == 0 {
		next = "Nhân viên chưa gửi file nào vào chat riêng này trong 24 giờ qua. Nhờ họ gửi file vào đây rồi làm tiếp."
	}
	return gin.H{"files": files, "next": next}, nil
}

// customerEmailChatFiles are the files with these IDs that the person sent
// the bot in this chat.
func customerEmailChatFiles(ctx context.Context, caller customerEmailCaller, ids []string) ([]customerEmailFile, error) {
	ids, err := customerEmailFileIDs(ids)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	sent, err := caller.chat().SentFiles(ctx)
	if err != nil {
		return nil, err
	}
	names := customerEmailSentNames(sent)
	files := make([]customerEmailFile, len(ids))
	picked := make([]agents.SentFile, len(ids))
	for i, id := range ids {
		at := slices.IndexFunc(sent, func(f agents.SentFile) bool { return f.ID == id })
		if at < 0 {
			return nil, notDone("không có file mã %s trong các file nhân viên gửi vào chat này 24 giờ qua. Xem lại bằng action=files, hoặc nhờ họ gửi lại file.", id)
		}
		picked[i] = sent[at]
		files[i] = customerEmailFile{URL: picked[i].URL, Name: names[at]}
		if !picked[i].Photo && customerEmailFileTypes[fileread.Extension(files[i].Name)] == "" {
			return nil, notDone("không kèm được file \"%s\": chỉ gửi được PDF, Word, Excel, PowerPoint, CSV, TXT và ảnh JPG, PNG, WebP.", files[i].Name)
		}
	}
	data, err := downloadCustomerEmailFiles(ctx, files, sentFilesReserve)
	if err != nil {
		return nil, err
	}
	for i := range files {
		if picked[i].Photo {
			ext := photoExtension(data[i].Data)
			if ext == "" {
				return nil, notDone("có ảnh không phải JPG, PNG hay WebP nên không kèm được.")
			}
			files[i].Name += ext
		}
		files[i].SHA256 = customerEmailFileSum(data[i].Data)
		files[i].Label = fmt.Sprintf("%s (%s, gửi lúc %s)", files[i].Name, customerEmailFileSize(len(data[i].Data)),
			customerEmailFileTime(picked[i].SentAt, caller.scope.channel.TenantID))
	}
	return files, checkCustomerEmailFiles(data)
}

// openCustomerEmailChatFiles fetches the files an agreed email waits with:
// the same content the draft had, or none.
func openCustomerEmailChatFiles(ctx context.Context, files []customerEmailFile) ([]models.AgentTaskFile, error) {
	data, err := downloadCustomerEmailFiles(ctx, files, customerEmailSendReserve)
	if err != nil {
		return nil, err
	}
	for i, f := range files {
		if customerEmailFileSum(data[i].Data) != f.SHA256 {
			return nil, notDone("file \"%s\" không còn như lúc soạn mail. Nhờ nhân viên gửi lại file rồi soạn lại.", f.Name)
		}
	}
	return data, nil
}

// downloadCustomerEmailFiles reads the files from Zalo's own hosts while the
// person waits for the answer, and leaves their turn reserve for the rest.
func downloadCustomerEmailFiles(ctx context.Context, files []customerEmailFile, reserve time.Duration) ([]models.AgentTaskFile, error) {
	out := make([]models.AgentTaskFile, len(files))
	if len(files) == 0 {
		return out, nil
	}
	by := sentFilesBy(ctx)
	if end, ok := ctx.Deadline(); ok && end.Add(-reserve).Before(by) {
		by = end.Add(-reserve)
	}
	ctx, cancel := context.WithDeadline(ctx, by)
	defer cancel()
	downloads, ctx := errgroup.WithContext(ctx)
	for i, f := range files {
		downloads.Go(func() error {
			data, err := readSentFile(ctx, f.URL, notifications.MaxEmailAttachmentBytes)
			if !time.Now().Before(by) {
				return notDone("tải file kèm từ Zalo chưa xong trong thời gian trả lời một tin. Thử lại, hoặc bớt file.")
			}
			if err != nil {
				log.Printf("[customer-email] download a sent file: %v", err)
				return notDone("chưa tải được file \"%s\" từ Zalo: file quá %d MB, Zalo không còn giữ, hoặc Zalo đang lỗi. Nhờ nhân viên gửi lại file.", f.Name, maxCustomerEmailFilesMB)
			}
			out[i] = models.AgentTaskFile{Name: f.Name, ContentType: customerEmailFileTypes[fileread.Extension(f.Name)], Size: len(data), Data: data}
			return nil
		})
	}
	return out, downloads.Wait()
}

func customerEmailFilesJSON(files []customerEmailFile) string {
	if len(files) == 0 {
		return ""
	}
	raw, _ := json.Marshal(files)
	return string(raw)
}

// customerEmailFilesOf reads what customerEmailFilesJSON wrote.
func customerEmailFilesOf(row models.CustomerEmail) (files []customerEmailFile, err error) {
	if row.Files != "" {
		err = json.Unmarshal([]byte(row.Files), &files)
	}
	return files, err
}
