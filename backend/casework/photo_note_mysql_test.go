package casework_test

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The EG04 incident (2026-12-14): an uncaptioned photo turn opened a work
// named after an older request in the group, with the photos as evidence. A
// minute later another member's caption made them a complaint. The work
// that holds the photos loses them (its archived copy is queued for removal)
// and gets one note; files staff uploaded and other works are left alone.
func TestDetachPhotosBelongingElsewhereMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.InternalWorkAttachment{}, &models.InternalWorkAttachmentDeletion{}); err != nil {
		t.Fatal(err)
	}
	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkAttachment{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkAttachmentDeletion{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	})
	ctx := context.Background()
	at := time.Now()
	photo := models.WorkAttachmentSource{MessageID: "7916", Type: "image", URL: "https://f21-zpc.zdn.vn/jpg/1/e8.jpg"}
	base := casework.Input{
		TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "eg04",
		SenderID: "diep-mai", Source: "internbot", At: at,
	}
	wrong := base
	wrong.TurnID, wrong.Ref = "photo-turn", "photo-work"
	wrong.Title, wrong.Detail = "Giao thêm 1 phụ kiện Bulldog Pom vào đơn", "[Ảnh đính kèm]"
	wrong.Attachments = []models.WorkAttachmentSource{photo}
	wrongWork, err := casework.Save(ctx, wrong)
	if err != nil {
		t.Fatal(err)
	}
	archived := tenant + "/" + wrongWork.ID + "/e8.jpg"
	if err := db.DB.Model(&models.InternalWorkAttachment{}).Where("tenant_id = ? AND case_id = ?", tenant, wrongWork.ID).
		Update("local_path", archived).Error; err != nil {
		t.Fatal(err)
	}
	// A file staff uploaded to the assignment that happens to share the id.
	staffUpload := models.InternalWorkAttachment{ID: "staff-upload-" + tenant[:8], TenantID: tenant, CaseID: wrongWork.ID,
		MessageID: "7916", BatchPartID: "part", Type: "file", Name: "bao-gia.pdf", SourceURL: "https://f21-zpc.zdn.vn/x.pdf", CreatedAt: at}
	if err := db.DB.Create(&staffUpload).Error; err != nil {
		t.Fatal(err)
	}
	other := base
	other.TurnID, other.Ref = "other-turn", "other-work"
	other.Title, other.Detail = "Soạn đơn Ff805", "Soạn 3 mũ"
	otherWork, err := casework.Save(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	note := casework.PhotoNote{
		TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "eg04",
		MessageIDs: []string{"7916", "unrelated"}, TurnID: "complaint-turn", Source: "internbot",
		Text: "Bot xác định ảnh 19:16 của Diệp Mai là bằng chứng của khiếu nại #KH1.", At: at.Add(time.Minute),
	}
	for range 2 { // a retried turn adds no second note
		noted, err := casework.DetachPhotosBelongingElsewhere(ctx, note)
		if err != nil {
			t.Fatal(err)
		}
		if len(noted) != 1 || noted[0].ID != wrongWork.ID {
			t.Fatalf("noted works = %+v, want only %s", noted, wrongWork.ID)
		}
	}
	var events []models.CustomerCaseEvent
	db.DB.Where("tenant_id = ? AND kind = ?", tenant, "note").Find(&events)
	if len(events) != 1 || events[0].CaseID != wrongWork.ID || events[0].Text != note.Text || events[0].Actor != "bot" {
		t.Fatalf("note events = %+v", events)
	}
	var left []models.InternalWorkAttachment
	db.DB.Where("tenant_id = ? AND case_id = ?", tenant, wrongWork.ID).Find(&left)
	if len(left) != 1 || left[0].ID != staffUpload.ID {
		t.Fatalf("only the staff upload may stay on the work, got %+v", left)
	}
	var queued []models.InternalWorkAttachmentDeletion
	db.DB.Where("tenant_id = ?", tenant).Find(&queued)
	if len(queued) != 1 || queued[0].LocalPath != archived {
		t.Fatalf("archived copy not queued once for removal: %+v", queued)
	}
	if otherWork.ID == "" {
		t.Fatal("second work was not saved")
	}

	// Another chat, or a closed work, is never noted.
	elsewhere := note
	elsewhere.ThreadID, elsewhere.TurnID = "another-group", "complaint-turn-2"
	if noted, err := casework.DetachPhotosBelongingElsewhere(ctx, elsewhere); err != nil || len(noted) != 0 {
		t.Fatalf("other chat noted %+v, %v", noted, err)
	}
	db.DB.Model(&models.CustomerCase{}).Where("id = ?", wrongWork.ID).Update("status", "resolved")
	note.TurnID = "complaint-turn-3"
	if noted, err := casework.DetachPhotosBelongingElsewhere(ctx, note); err != nil || len(noted) != 0 {
		t.Fatalf("resolved work noted %+v, %v", noted, err)
	}
}
