package customercases

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Preview reaches the decision Record would, and writes and alerts nothing.
func TestPreviewWritesNothingMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, channelID := setupTenant(t)
	alerts := stubAlerts(t)
	model := &fakeModel{}
	stubModel(t, model)

	count := func() (cases, events int64) {
		db.DB.Model(&models.CustomerCase{}).Where("tenant_id = ?", tenantID).Count(&cases)
		db.DB.Model(&models.CustomerCaseEvent{}).Where("tenant_id = ?", tenantID).Count(&events)
		return
	}
	base := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-p", ZaloUserID: "zu-p",
		CustomerCode: "KH09", Source: SourceBot, Type: "product_defect", Severity: "high", Title: "  Kính nứt  ", Detail: "Kính nứt"}

	// No earlier case: a new, unsaved case with the report's fields.
	out, err := Preview(ctx, base)
	if err != nil || out.Action != ActionCreated || out.Case.ID != "" || out.Case.Title != "Kính nứt" || out.Case.Status != StatusOpen {
		t.Fatalf("first preview: %+v %v", out, err)
	}
	if c, e := count(); c != 0 || e != 0 || len(*alerts) != 0 {
		t.Fatalf("preview wrote %d cases, %d events, %d alerts", c, e, len(*alerts))
	}

	recorded, err := Record(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	cases, events := count()
	sentBefore := len(*alerts)

	// The same problem again: the model says same, so it would join.
	model.answers = []string{`{"decision":"same","case":1,"reason":"cùng vấn đề"}`}
	again := base
	again.Title = "Hỏi lại kính nứt"
	again = reportWithReceipt(again, recorded.Case)
	out, err = Preview(ctx, again)
	if err != nil || out.Action != ActionFollowup || out.Case.ID != recorded.Case.ID || out.Reason != "cùng vấn đề" {
		t.Fatalf("follow-up preview: %+v %v", out, err)
	}
	if len(model.inputs) != 1 {
		t.Fatalf("decision model calls = %d, want 1", len(model.inputs))
	}

	// A resolved case it matches would be reopened.
	if err := db.DB.Model(&models.CustomerCase{}).Where("id = ?", recorded.Case.ID).Updates(map[string]any{"status": StatusResolved, "resolved_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	model.answers = []string{`{"decision":"same","case":1,"reason":"lại hỏng"}`}
	out, err = Preview(ctx, again)
	if err != nil || out.Action != ActionReopened {
		t.Fatalf("reopen preview: %+v %v", out, err)
	}

	if c, e := count(); c != cases || e != events || len(*alerts) != sentBefore {
		t.Fatalf("preview changed data: cases %d→%d, events %d→%d, alerts %d→%d", cases, c, events, e, sentBefore, len(*alerts))
	}
	var stored models.CustomerCase
	if err := db.DB.Where("id = ?", recorded.Case.ID).First(&stored).Error; err != nil || stored.Status != StatusResolved || stored.FollowupCount != 0 {
		t.Fatalf("stored case changed: %+v %v", stored, err)
	}
}
