package casework_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestSaveWorkAttachmentsOnCreateRetryAndUpdateMySQL(t *testing.T) {
	connectMySQL(t)
	if err := db.DB.AutoMigrate(&models.InternalWorkAttachment{}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CQA_PUBLIC_URL", "https://crm.example.test")
	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkAttachment{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	})
	ctx := context.Background()
	photo := models.WorkAttachmentSource{MessageID: "photo", Type: "image", URL: "https://photo.zdn.vn/product.jpg"}
	file := models.WorkAttachmentSource{MessageID: "file", Type: "file", URL: "https://do55.dlfl.me/prices.xlsx", Name: "Bảng giá.xlsx"}
	input := casework.Input{
		TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "dealers",
		SenderID: "customer", TurnID: "text-and-photo", Source: "internbot", Ref: "product-work",
		Title: "Chốt mẫu khách gửi", Detail: "Size 3X", At: time.Now(), Attachments: []models.WorkAttachmentSource{photo},
	}
	work, err := casework.Save(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := casework.Save(ctx, input); err != nil || retry.ID != work.ID {
		t.Fatalf("retry work = %s, %v", retry.ID, err)
	}
	input.ExistingID, input.TurnID = work.ID, "new-file"
	input.Attachments = []models.WorkAttachmentSource{file, photo}
	input.At = input.At.Add(time.Second)
	if _, err := casework.Save(ctx, input); err != nil {
		t.Fatal(err)
	}
	var stored []models.InternalWorkAttachment
	if err := db.DB.Where("tenant_id = ? AND case_id = ?", tenant, work.ID).Order("created_at").Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if len(stored) != 2 || stored[0].MessageID != photo.MessageID || stored[1].Name != file.Name || stored[1].ArchiveAfter == nil {
		t.Fatalf("expected one original per source message with a queued archive, got %+v", stored)
	}
	link, err := url.Parse(strings.TrimPrefix(casework.AttachmentNotice(work, input.Attachments), "Xem ảnh/tệp gốc: "))
	if err != nil || link.Query().Get("attachment") != stored[1].ID {
		t.Fatalf("staff link must target the update's new file: %v, %v", link, err)
	}
}
