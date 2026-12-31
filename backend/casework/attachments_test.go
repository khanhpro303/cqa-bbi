package casework

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestWorkAttachmentNoticeUsesExactOpaqueReference(t *testing.T) {
	t.Setenv("CQA_PUBLIC_URL", "https://crm.example.test/")
	work := models.CustomerCase{ID: "work", TenantID: "tenant", Status: "open"}
	photo := models.WorkAttachmentSource{MessageID: "photo-1", Type: "image", URL: "https://photo.zdn.vn/original.jpg?token=private"}
	file := models.WorkAttachmentSource{MessageID: "file-2", Type: "file", URL: "https://do55.dlfl.me/archive.xlsx?token=private", Name: "dir\\bảng giá.xlsx"}
	video := models.WorkAttachmentSource{MessageID: "video-3", Type: "video", URL: "https://video.zalo.me/customer.mp4?token=private"}
	invalid := models.WorkAttachmentSource{MessageID: "bad", Type: "file", URL: "https://do55.dlfl.me.example.test/archive.xlsx"}
	duplicate := file
	duplicate.Name = "other.xlsx"
	sources := []models.WorkAttachmentSource{invalid, file, duplicate, photo, video}
	valid := NormalizeAttachments(sources)
	if len(valid) != 3 || valid[0].Name != "bảng giá.xlsx" || valid[1].Type != "image" ||
		valid[2].Type != "video" || valid[2].Name != "Video khách gửi" {
		t.Fatalf("unexpected normalized attachments: %+v", valid)
	}
	// Staff sent the same files: only the ones without a name say who did, also
	// when they were normalized as a customer's before.
	for _, sent := range [][]models.WorkAttachmentSource{sources, valid} {
		ours := StaffAttachments(sent)
		if len(ours) != 3 || ours[0].Name != "bảng giá.xlsx" || ours[1].Name != "Ảnh nhân viên gửi" || ours[2].Name != "Video nhân viên gửi" ||
			valid[2].Name != "Video khách gửi" {
			t.Fatalf("staff files: %+v, the customer's: %+v", ours, valid)
		}
	}
	notice := AttachmentNotice(work, sources)
	if strings.Contains(notice, "private") || !strings.HasPrefix(notice, "Xem ảnh/video/tệp gốc: ") {
		t.Fatalf("unexpected notice: %s", notice)
	}
	link, err := url.Parse(strings.TrimPrefix(notice, "Xem ảnh/video/tệp gốc: "))
	if err != nil || link.Host != "crm.example.test" || link.Path != "/tenant/chat-memory" || link.Query().Get("case") != work.ID ||
		link.Query().Get("tab") != "internal-work" || link.Query().Get("attachment") != attachmentID(work.ID, file) {
		t.Fatalf("notice did not address the exact attachment: %s, %v", notice, err)
	}
	if attachmentID(work.ID, file) == attachmentID("other-work", file) || attachmentID(work.ID, file) == attachmentID(work.ID, photo) {
		t.Fatal("unrelated attachments must have separate IDs")
	}
	work.Status = "resolved"
	if AttachmentNotice(work, sources) != "" {
		t.Fatal("resolved work should not announce a new upload")
	}
}

func TestWorkAttachmentJSONKeepsSourcePrivate(t *testing.T) {
	data, err := json.Marshal(models.InternalWorkAttachment{
		ID: "id", Type: "file", Name: "tài liệu.pdf", MessageID: "secret-message", SourceURL: "secret-cdn", LocalPath: "secret-path",
	})
	if err != nil || string(data) != `{"id":"id","type":"file","name":"tài liệu.pdf"}` {
		t.Fatalf("unexpected media response: %s, %v", data, err)
	}
}
