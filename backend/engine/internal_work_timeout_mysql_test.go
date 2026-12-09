package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestTrackInternalWorkSavesHandoverWhenModelsTimeOutMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}); err != nil {
		t.Fatal(err)
	}

	tenant := pkg.NewUUID()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.InternalWorkMessageLink{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCaseEvent{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.CustomerCase{})
	})
	oldClassifier, oldName, oldAnnounce := classifyInternalWork, nameInternalWorkTitle, announceNewInternalWork
	t.Cleanup(func() {
		classifyInternalWork, nameInternalWorkTitle, announceNewInternalWork = oldClassifier, oldName, oldAnnounce
	})
	classifyInternalWork = func(context.Context, InternalWorkTurn, []models.CustomerCase, []InternalWorkMention) (internalWorkDecision, error) {
		return internalWorkDecision{}, context.DeadlineExceeded
	}
	titleTimedOut := false
	nameInternalWorkTitle = func(ctx context.Context, _ InternalWorkTurn) string {
		<-ctx.Done()
		titleTimedOut = true
		return ""
	}
	announceNewInternalWork = func(context.Context, models.CustomerCase, bool) {}

	turn := InternalWorkTurn{
		TenantID: tenant, ChannelID: "channel", ThreadType: "group", ThreadID: "dealer",
		SenderID: "customer", TurnID: "prepare-yesterdays-order", Source: "internbot", Handover: true,
		Text:        "Em ơi đơn hôm qua em soạn gửi trước cho chị nhé.",
		StaffAction: "Kiểm tra đơn hôm qua và soạn hàng để gửi trước.",
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	saved, err := TrackInternalWork(ctx, turn)
	if err != nil || saved.WorkRef == "" || saved.Status != "open" ||
		saved.Detail != turn.StaffAction || saved.Evidence != turn.Text {
		t.Fatalf("handover was not saved after both model timeouts: %+v, %v", saved, err)
	}
	if !titleTimedOut {
		t.Fatal("test did not exercise the slow title fallback")
	}

	nameInternalWorkTitle = func(context.Context, InternalWorkTurn) string { return "" }
	retried, err := TrackInternalWork(t.Context(), turn)
	if err != nil || retried.ID != saved.ID {
		t.Fatalf("retry did not return the original work: %+v, %v", retried, err)
	}
	var link models.InternalWorkMessageLink
	if err := db.DB.Where("tenant_id = ? AND message_id = ?", tenant, turn.TurnID).Take(&link).Error; err != nil || link.CaseID != saved.ID {
		t.Fatalf("saved work is missing the source message link: %+v, %v", link, err)
	}
}
