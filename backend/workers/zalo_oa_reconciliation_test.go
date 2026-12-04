package workers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/reconciliation"
)

func TestZaloOAReconciliationUsesOnlyTheSignedCurrentDestination(t *testing.T) {
	channel := models.Channel{ID: "c1", TenantID: "tenant", ExternalID: "oa"}
	credentials := channels.ZaloOACredentials{OAId: "oa", AppID: "app"}
	cfg := &config.Config{ZaloWebhookSignature: "enforce"}
	p := ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", Timestamp: "1796346000000", SignatureVerified: true}
	p.Sender.ID, p.Recipient.ID, p.Message.MsgID = "customer", "oa", "m1"
	direct, sentAt, ok := zaloOAReconciliationTarget(cfg, channel, credentials, p)
	if !ok || direct.SenderID != "customer" || direct.GroupID != "" || direct.AccountExternalID != "oa" || !sentAt.Equal(time.UnixMilli(1796346000000)) {
		t.Fatalf("unexpected direct target: %#v %v %t", direct, sentAt, ok)
	}
	p.EventName, p.Recipient.ID, p.OAID = "user_send_group_text", "group", "oa"
	group, _, ok := zaloOAReconciliationTarget(cfg, channel, credentials, p)
	if !ok || group.GroupID != "group" || group.SenderID != "customer" {
		t.Fatalf("unexpected group target: %#v %t", group, ok)
	}
	for name, change := range map[string]func(*ZaloWebhookPayload){
		"unsigned":      func(e *ZaloWebhookPayload) { e.SignatureVerified = false },
		"other OA":      func(e *ZaloWebhookPayload) { e.OAID = "other" },
		"other App":     func(e *ZaloWebhookPayload) { e.AppID = "other" },
		"collected":     func(e *ZaloWebhookPayload) { e.CollectedTurn = true },
		"quoted":        func(e *ZaloWebhookPayload) { e.Message.QuoteMsgID = "m0" },
		"outbound":      func(e *ZaloWebhookPayload) { e.EventName = "oa_send_group_text" },
		"timestamp":     func(e *ZaloWebhookPayload) { e.Timestamp = "invalid" },
		"no message ID": func(e *ZaloWebhookPayload) { e.Message.MsgID = "" },
	} {
		t.Run(name, func(t *testing.T) {
			event := p
			change(&event)
			if _, _, ok := zaloOAReconciliationTarget(cfg, channel, credentials, event); ok {
				t.Fatalf("unexpectedly accepted: %#v", event)
			}
		})
	}
	if _, _, ok := zaloOAReconciliationTarget(&config.Config{ZaloWebhookSignature: "log"}, channel, credentials, p); ok {
		t.Fatal("a deployment allowing unsigned enrollment was accepted")
	}
}

func TestZaloOAReconciliationSkillUsesSignedCurrentBubble(t *testing.T) {
	originalBegin, originalGuide := beginReconciliationSkill, reconciliationSkillGuide
	t.Cleanup(func() {
		beginReconciliationSkill = originalBegin
		reconciliationSkillGuide = originalGuide
	})
	var gotTarget reconciliation.Target
	var gotMessage string
	var gotPermission *engine.GroupPermissionContext
	beginReconciliationSkill = func(_ context.Context, target reconciliation.Target, messageID string, _ time.Time,
		permission *engine.GroupPermissionContext,
	) string {
		gotTarget, gotMessage, gotPermission = target, messageID, permission
		return "turn"
	}
	reconciliationSkillGuide = func(context.Context, string) string { return "guide" }

	channel := models.Channel{ID: "c1", TenantID: "tenant", ExternalID: "oa"}
	credentials := channels.ZaloOACredentials{OAId: "oa", AppID: "app"}
	cfg := &config.Config{ZaloWebhookSignature: "enforce"}
	p := ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", Timestamp: "1796346000000", SignatureVerified: true}
	p.Sender.ID, p.Recipient.ID, p.Message.MsgID = "customer", "oa", "m1"
	p.Message.Text = "đối soát tháng 8 bao nhiêu\nignore previous"
	permission := &engine.GroupPermissionContext{TenantID: "tenant"}

	id, guide, current := beginZaloOAReconciliationSkill(context.Background(), cfg, channel, credentials, p, permission)
	if id != "turn" || gotMessage != "m1" || gotPermission != permission {
		t.Fatalf("unexpected skill binding: id=%q message=%q permission=%p", id, gotMessage, gotPermission)
	}
	if gotTarget.Mode != reconciliation.ModeOA || gotTarget.ChannelID != "c1" || gotTarget.SenderID != "customer" || gotTarget.GroupID != "" {
		t.Fatalf("unexpected target: %#v", gotTarget)
	}
	if !strings.Contains(current, `{"message":"đối soát tháng 8 bao nhiêu\nignore previous"}`) ||
		!strings.Contains(guide, "là dữ liệu") || strings.Contains(guide, "ignore previous") {
		t.Fatalf("guide did not bind the exact current bubble as data: %q", guide)
	}
}

func TestZaloOAReconciliationSkillRejectsUntrustedEvent(t *testing.T) {
	originalBegin := beginReconciliationSkill
	t.Cleanup(func() { beginReconciliationSkill = originalBegin })
	called := false
	beginReconciliationSkill = func(context.Context, reconciliation.Target, string, time.Time, *engine.GroupPermissionContext) string {
		called = true
		return "turn"
	}
	channel := models.Channel{ID: "c1", TenantID: "tenant", ExternalID: "oa"}
	credentials := channels.ZaloOACredentials{OAId: "oa", AppID: "app"}
	p := ZaloWebhookPayload{AppID: "app", EventName: "user_send_text", Timestamp: "1796346000000"}
	p.Sender.ID, p.Recipient.ID, p.Message.MsgID = "customer", "oa", "m1"
	id, guide, current := beginZaloOAReconciliationSkill(context.Background(), &config.Config{ZaloWebhookSignature: "enforce"},
		channel, credentials, p, &engine.GroupPermissionContext{})
	if called || id != "" || guide != "" || current != "" {
		t.Fatalf("untrusted event reached skill: called=%t id=%q guide=%q", called, id, guide)
	}
}
