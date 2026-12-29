package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
	"github.com/vietbui/chat-quality-agent/notifications"
)

// Files on Google Drive that go along with an email to a customer: found in
// the folder the company connected (Cài đặt › Tích hợp), as far as Google
// Drive lets the person who asks have them, or behind a link that is open to
// anyone. The approver reads the name and the link and gets the content that
// was there at the draft, whatever becomes of the file.

const (
	// customerEmailDriveID marks the file_id of a file in the connected folder.
	customerEmailDriveID   = "drive:"
	maxCustomerEmailFound  = 10
	maxCustomerEmailQuery  = 200
	customerEmailDriveTime = 15 * time.Second
)

// customerEmailDrive is the connected folder, nil when the app has none, and
// readPublicDriveFile reads an open link. Tests replace them.
type customerEmailFolder interface {
	FindFiles(ctx context.Context, tenantID string, asker drivekb.Asker, query string, keep func(drivekb.File) bool, limit int) (files []drivekb.File, more, closed int, err error)
	TakeFile(ctx context.Context, tenantID string, asker drivekb.Asker, id string, maxBytes int64) (drivekb.File, []byte, error)
}

var (
	customerEmailDrive = func() customerEmailFolder {
		if agentTaskToolbox.Drive == nil {
			return nil
		}
		return agentTaskToolbox.Drive
	}
	readPublicDriveFile = drivekb.PublicFile
)

func isCustomerEmailDriveFile(id string) bool {
	return strings.HasPrefix(id, customerEmailDriveID) || strings.Contains(id, "/")
}

func customerEmailTaker(ctx context.Context, tenantID, userID string) drivekb.Asker {
	return drivekb.MemberTaker(ctx, tenantID, userID, func(*gorm.DB) (bool, error) { return casework.ManagedAdmin(ctx, tenantID, userID) })
}

func customerEmailDriveDate(at time.Time, tenantID string) string {
	return dongNghiepLocal(at, tenantID).Format("02/01/2006")
}

// findCustomerEmailDriveFiles looks for files to attach in the connected
// folder. closed is called before a file is named that not everyone with its
// link may open.
func findCustomerEmailDriveFiles(ctx context.Context, tenantID, userID, query string, closed func() error) (gin.H, error) {
	if query = strings.TrimSpace(query); query == "" || len([]rune(query)) > maxCustomerEmailQuery {
		return nil, notDone("cần query: vài từ trong tên hoặc nội dung file cần tìm, tối đa %d ký tự.", maxCustomerEmailQuery)
	}
	folder := customerEmailDrive()
	if folder == nil {
		return nil, errors.New("google drive is not set up")
	}
	ctx, cancel := context.WithTimeout(ctx, customerEmailDriveTime)
	defer cancel()
	found, more, refused, err := folder.FindFiles(ctx, tenantID, customerEmailTaker(ctx, tenantID, userID), query,
		func(f drivekb.File) bool { return customerEmailFileTypes[fileread.Extension(f.Name)] != "" }, maxCustomerEmailFound)
	if errors.Is(err, drivekb.ErrNotConnected) {
		return nil, notDone("công ty chưa kết nối thư mục Google Drive nào. Nhờ nhân viên gửi file, hoặc gửi link Google Drive đã mở cho người có link xem.")
	}
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(found, func(f drivekb.File) bool { return !f.Open }) {
		if err := closed(); err != nil {
			return nil, err
		}
	}
	files := []gin.H{}
	for _, f := range found {
		file := gin.H{"file_id": customerEmailDriveID + f.ID, "name": engine.UntrustedText(f.Name), "path": engine.UntrustedText(f.Path),
			"link": drivekb.FileURL(f.ID), "modified": customerEmailDriveDate(f.ModifiedAt, tenantID)}
		if f.Size > 0 {
			file["size"] = customerEmailFileSize(int(f.Size))
		}
		files = append(files, file)
	}
	answer := gin.H{"files": files}
	next := "Đúng một file khớp ý người dùng thì dùng file_id của nó khi soạn mail. Có nhiều file gần giống hoặc chưa chắc thì đưa tên, thư mục, ngày sửa và link để họ chọn, không tự đoán."
	if len(files) == 0 {
		next = "Không thấy file nào khớp trong thư mục Google Drive công ty đã kết nối. Thử từ khác, hoặc nhờ người dùng gửi file hay link Google Drive đã mở cho người có link xem."
	}
	if more > 0 {
		answer["more"] = more
		next += " more là số file khớp chưa liệt kê: tìm cụ thể hơn nếu chưa thấy file cần."
	}
	if refused > 0 {
		answer["not_shared_with_person"] = refused
		next += " not_shared_with_person là số file khớp mà người này chưa được Google Drive cho xem: nhờ người giữ file chia sẻ cho họ hoặc mở cho người có link."
	}
	answer["next"] = next
	return answer, nil
}

// customerEmailDriveFile reads the file behind id, a file_id of the connected
// folder or a link, for the person. open is false when it told something, be it
// only a name, that not everyone with the link may read.
func customerEmailDriveFile(ctx context.Context, tenantID, userID, id string) (file customerEmailFile, data models.AgentTaskFile, open bool, err error) {
	const limit = notifications.MaxEmailAttachmentBytes
	fileID, inFolder := strings.CutPrefix(id, customerEmailDriveID)
	var link drivekb.FileLink
	if !inFolder {
		if link, inFolder = drivekb.ParseFileLink(id); !inFolder {
			return file, data, true, notDone("%s không phải link của một file Google Drive. Link thư mục hay trang khác không dùng được; mở đúng file rồi chép link.", dongNghiepShort(engine.UntrustedText(id), 200))
		}
		fileID, inFolder = link.ID, false
	}
	var name, label string
	var content []byte
	err = drivekb.ErrNotConnected
	if folder := customerEmailDrive(); folder != nil {
		var f drivekb.File
		f, content, err = folder.TakeFile(ctx, tenantID, customerEmailTaker(ctx, tenantID, userID), fileID, limit)
		name, open, label = f.Name, f.Open, "Google Drive, sửa "+customerEmailDriveDate(f.ModifiedAt, tenantID)
	}
	url := drivekb.FileURL(fileID)
	if err != nil && !inFolder && !errors.Is(err, drivekb.ErrFileTooLarge) {
		// Not one of the company's folder for this person: what anyone reads.
		if !errors.Is(err, drivekb.ErrNotConnected) && !errors.Is(err, drivekb.ErrNoFile) && !errors.Is(err, drivekb.ErrFileClosed) {
			log.Printf("[customer-email] tenant %s: read %s in the connected folder: %v", tenantID, fileID, err)
		}
		name, content, err = readPublicDriveFile(ctx, link, limit)
		open, label, url = true, "link Google Drive", link.URL()
	}
	switch {
	case errors.Is(err, drivekb.ErrFileTooLarge):
		return file, data, open, notDone("file \"%s\" trên Google Drive quá %d MB cho một mail.", engine.UntrustedText(name), maxCustomerEmailFilesMB)
	case errors.Is(err, drivekb.ErrLinkClosed):
		return file, data, true, notDone("chưa tải được file ở %s: link chưa mở cho người có link xem, hoặc chủ file không cho tải xuống. Nhờ nhân viên vào Chia sẻ trên Google Drive, chọn \"Bất kỳ ai có đường liên kết\" rồi thử lại, hoặc gửi thẳng file.", url)
	case errors.Is(err, drivekb.ErrFileClosed):
		return file, data, true, notDone("người yêu cầu chưa được Google Drive cho xem file này. Nhờ người giữ file chia sẻ cho họ hoặc mở cho người có link: %s", url)
	case errors.Is(err, drivekb.ErrNoFile), errors.Is(err, drivekb.ErrNotConnected):
		return file, data, true, notDone("không còn thấy file %s trong thư mục Google Drive công ty đã kết nối. Tìm lại bằng action=drive.", id)
	case err != nil && ctx.Err() != nil:
		return file, data, true, notDone("tải file từ Google Drive chưa xong trong thời gian cho phép. Thử lại, hoặc bớt file.")
	case err != nil:
		log.Printf("[customer-email] tenant %s: read drive file %s: %v", tenantID, fileID, err)
		return file, data, true, notDone("Google Drive đang lỗi nên chưa tải được file ở %s. Thử lại sau, hoặc gửi thẳng file.", url)
	}
	name = customerEmailFileName(name)
	kind := customerEmailFileTypes[fileread.Extension(name)]
	if kind == "" {
		return file, data, open, notDone("không kèm được file \"%s\": chỉ gửi được PDF, Word, Excel, PowerPoint, CSV, TXT và ảnh JPG, PNG, WebP.", name)
	}
	return customerEmailFile{Link: url, Name: name, Label: fmt.Sprintf("%s (%s, %s)", name, customerEmailFileSize(len(content)), label), SHA256: customerEmailFileSum(content)},
		models.AgentTaskFile{Name: name, ContentType: kind, Size: len(content), Data: content}, open, nil
}

// keepCustomerEmailFiles stores what the Google Drive files of a waiting email
// hold.
func keepCustomerEmailFiles(tx *gorm.DB, emailID string, files []customerEmailFile, data []models.AgentTaskFile, now time.Time) error {
	kept := map[string]bool{}
	for i, f := range files {
		if f.Link == "" || kept[f.SHA256] {
			continue
		}
		kept[f.SHA256] = true
		if err := tx.Omit("Email").Create(&models.CustomerEmailFile{EmailID: emailID, SHA256: f.SHA256, Data: data[i].Data, CreatedAt: now}).Error; err != nil {
			return err
		}
	}
	return nil
}

// keptCustomerEmailFile is what a Google Drive file held at the draft.
func keptCustomerEmailFile(ctx context.Context, emailID string, f customerEmailFile) (models.AgentTaskFile, error) {
	var row models.CustomerEmailFile
	err := db.DB.WithContext(ctx).Where("email_id = ? AND sha256 = ?", emailID, f.SHA256).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.AgentTaskFile{}, notDone("file \"%s\" không còn được giữ. Soạn lại mail.", f.Name)
	}
	return models.AgentTaskFile{Name: f.Name, ContentType: customerEmailFileTypes[fileread.Extension(f.Name)], Size: len(row.Data), Data: row.Data}, err
}

// dropCustomerEmailFiles deletes what was kept for an email that went out. What
// was kept for one nobody agreed to goes with engine.CleanupCustomerEmails.
func dropCustomerEmailFiles(ctx context.Context, emailID string) {
	if err := db.DB.WithContext(context.WithoutCancel(ctx)).Where("email_id = ?", emailID).Delete(&models.CustomerEmailFile{}).Error; err != nil {
		log.Printf("[customer-email] kept Google Drive files were not deleted: %v", err)
	}
}

// restrictCustomerEmailTask makes given work its giver's alone once it holds
// something from Google Drive that not everyone may open.
func restrictCustomerEmailTask(ctx context.Context, t models.AgentTask) error {
	return agenttask.Store{DB: db.DB}.NoteDataRead(ctx, t.TenantID, t.ID, []string{agenttask.GivenFiles})
}

// customerEmailTaskDriveFile puts a file from Google Drive among the files of
// the task, where its approver opens it.
func customerEmailTaskDriveFile(ctx context.Context, t models.AgentTask, id string) (customerEmailFile, models.AgentTaskFile, error) {
	file, data, open, err := customerEmailDriveFile(ctx, t.TenantID, t.CreatedBy, id)
	if !open {
		if err := restrictCustomerEmailTask(ctx, t); err != nil {
			return file, data, err
		}
	}
	if err != nil {
		return file, data, err
	}
	store := agenttask.Store{DB: db.DB}
	held, err := store.Files(ctx, t.TenantID, t.RootID)
	if err != nil {
		return file, data, err
	}
	for _, f := range held {
		if f.Name != data.Name || f.Size != data.Size {
			continue
		}
		if f, err = store.File(ctx, t.TenantID, t.RootID, f.ID); err == nil && customerEmailFileSum(f.Data) == file.SHA256 {
			file.ID = f.ID
			return file, f, nil
		}
	}
	saved, err := store.SaveFile(ctx, t, data.Name, data.ContentType, data.Data)
	if errors.Is(err, agenttask.ErrFile) {
		return file, data, notDone("việc này đã có quá nhiều file nên không kèm thêm được.")
	}
	file.ID = saved.ID
	return file, saved, err
}

// handleCustomerEmailTaskDrive answers email_customer's search on Google Drive
// for given work. It proposes nothing, so the task goes on.
func handleCustomerEmailTaskDrive(ctx context.Context, tenantID string, p *engine.GroupPermissionContext, args map[string]json.RawMessage) gin.H {
	result := func(body gin.H, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	t, err := agenttask.Store{DB: db.DB}.Get(ctx, tenantID, p.AgentTaskID)
	if err == nil && (t.Status != agenttask.Running || !p.ToolAllowed(agents.ToolEmailCustomer)) {
		return result(gin.H{"error": "task_unavailable", "message": "Việc này không còn đang chạy."}, true)
	}
	var answer gin.H
	if err == nil {
		err = mayPropose(ctx, t, agents.ToolEmailCustomer)
	}
	if err == nil {
		var query string
		_ = json.Unmarshal(args["query"], &query)
		answer, err = findCustomerEmailDriveFiles(ctx, tenantID, t.CreatedBy, query, func() error { return restrictCustomerEmailTask(ctx, t) })
	}
	var refused agenttask.ProposalRefused
	switch {
	case errors.As(err, &refused):
		return result(gin.H{"error": "refused", "message": refused.Reason}, true)
	case err != nil:
		log.Printf("[customer-email] task %s: look on Google Drive: %v", p.AgentTaskID, err)
		return result(gin.H{"error": "tool_unavailable", "message": "Chưa tìm được trên Google Drive lúc này. Thử lại sau."}, true)
	}
	return result(answer, false)
}
