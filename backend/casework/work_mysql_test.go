package casework_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func connectMySQL(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}); err != nil {
		t.Fatal(err)
	}
}

func TestSaveTracksInternalWorkWithoutEnteringComplaintQueueMySQL(t *testing.T) {
	connectMySQL(t)
	ctx := context.Background()
	tenant := "casework-integration"
	db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
	db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	})

	openedAt := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	input := casework.Input{
		TenantID: tenant, ChannelID: "personal", ThreadType: "group", ThreadID: "group",
		SenderID: "customer", TurnID: "message-one", Source: "internbot", Ref: "8231461891e0",
		Title: "Nhờ kho soạn hàng", Detail: "1 áo XL, 1 áo XXL, 1 quần XXL", At: openedAt,
	}
	created, err := casework.Save(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if created.CaseKind != casework.Kind || created.WorkRef != input.Ref || created.Status != customercases.StatusOpen {
		t.Fatalf("unexpected work: %+v", created)
	}
	retried, err := casework.Save(ctx, input)
	if err != nil || retried.ID != created.ID {
		t.Fatalf("retry = %+v, %v", retried, err)
	}

	input.TurnID, input.ExistingID, input.Title = "message-two", created.ID, "Kho đã nhận yêu cầu"
	input.At = openedAt.Add(time.Hour)
	updated, err := casework.Save(ctx, input)
	if err != nil || updated.ID != created.ID || updated.Title != input.Title {
		t.Fatalf("update = %+v, %v", updated, err)
	}
	var events int64
	db.DB.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", created.ID).Count(&events)
	if events != 2 {
		t.Fatalf("events = %d, want 2", events)
	}
	if complaints := customercases.OpenCases(ctx, tenant, "group", "group", ""); len(complaints) != 0 {
		t.Fatalf("internal work entered complaint context: %+v", complaints)
	}

	doneAt := openedAt.Add(3 * time.Hour)
	if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", created.ID).
		Updates(map[string]any{"status": customercases.StatusResolved, "resolved_at": doneAt}).Error; err != nil {
		t.Fatal(err)
	}
	input.TurnID, input.Title, input.At = "message-three", "Tin đến sau khi hoàn tất", doneAt.Add(time.Hour)
	done, err := casework.Save(ctx, input)
	if err != nil || done.Status != customercases.StatusResolved || done.Title == input.Title {
		t.Fatalf("completed work was changed or reopened: %+v, %v", done, err)
	}
	open, err := casework.FindOpen(ctx, tenant, "personal", "group", "group")
	if err != nil || len(open) != 0 {
		t.Fatalf("open work = %+v, %v", open, err)
	}
}
