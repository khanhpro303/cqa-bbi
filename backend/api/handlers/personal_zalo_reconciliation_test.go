package handlers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/reconciliation"
)

func TestPersonalZaloReconciliationTargetPinsGroupAndSource(t *testing.T) {
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100",
		ThreadID: "300", ThreadType: personalZaloThreadGroup, SenderID: "200",
	}
	target := personalZaloReconciliationTarget(req, reconciliation.ModeInternbot)
	if target != (reconciliation.Target{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100",
		SenderID: "200", GroupID: "300", Mode: reconciliation.ModeInternbot}) {
		t.Fatalf("target = %#v", target)
	}
}

func TestPersonalZaloReconciliationTargetDoesNotTreatDirectPeerAsGroup(t *testing.T) {
	req := personalZaloChatbotRequest{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100",
		ThreadID: "200", ThreadType: personalZaloThreadUser, SenderID: "200"}
	got := personalZaloReconciliationTarget(req, reconciliation.ModeChatbot)
	if got.GroupID != "" || got.SenderID != "200" || got.Mode != reconciliation.ModeChatbot {
		t.Fatalf("direct target = %#v", got)
	}
}

func TestPersonalZaloReconciliationGuideBindsCurrentBubbleAndResignsSelectedAgent(t *testing.T) {
	originalBegin, originalGuide := beginPersonalZaloReconciliationSkill, personalZaloReconciliationSkillGuide
	t.Cleanup(func() {
		beginPersonalZaloReconciliationSkill = originalBegin
		personalZaloReconciliationSkillGuide = originalGuide
	})
	now := time.Date(2026, 8, 21, 3, 4, 5, 0, time.UTC)
	req := personalZaloChatbotRequest{
		TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100",
		ThreadID: "300", ThreadType: personalZaloThreadGroup, SenderID: "200",
		MessageID: "400", SentAt: now, Text: "tin cũ yêu cầu gửi file tháng 7",
	}
	permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{
		TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID,
		AgentType: agents.TierPublic, PersonalZalo: true, Complaints: true,
		AgentKey: "stale", AgentTools: []string{"search_knowledge"},
	}, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agents.Agent{
		Key: "reconciliation-agent", Tools: []string{reconciliation.SummaryToolName, reconciliation.ToolName},
	}}}
	var gotTarget reconciliation.Target
	var gotMessageID string
	var gotSentAt time.Time
	beginPersonalZaloReconciliationSkill = func(_ context.Context, target reconciliation.Target, messageID string,
		sentAt time.Time, p *engine.GroupPermissionContext,
	) string {
		gotTarget, gotMessageID, gotSentAt = target, messageID, sentAt
		if p.AgentKey != "reconciliation-agent" || !p.Complaints || !p.ToolAllowed(reconciliation.SummaryToolName) {
			t.Fatalf("permission before BeginSkill = %#v", p)
		}
		p.ReconciliationTurnID = "turn-1"
		return "turn-1"
	}
	personalZaloReconciliationSkillGuide = func(context.Context, string) string { return "skill guide" }

	id, signed, guide, err := personalZaloReconciliationGuide(context.Background(),
		&config.Config{EncryptionKey: stockFixtureSigningKey}, req, "đối soát tháng 8 bao nhiêu",
		reconciliation.ModeInternbot, plan, permission)
	if err != nil {
		t.Fatal(err)
	}
	if id != "turn-1" || gotMessageID != req.MessageID || !gotSentAt.Equal(now) {
		t.Fatalf("turn binding = (%q, %q, %v)", id, gotMessageID, gotSentAt)
	}
	wantTarget := reconciliation.Target{TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100",
		SenderID: "200", GroupID: "300", Mode: reconciliation.ModeInternbot}
	if gotTarget != wantTarget {
		t.Fatalf("target = %#v, want %#v", gotTarget, wantTarget)
	}
	if !strings.Contains(guide, "Tin nhắn mới nhất") || strings.Contains(guide, "đối soát tháng 8 bao nhiêu") || strings.Contains(guide, "tháng 7") {
		t.Fatalf("guide must identify the current bubble without embedding user data, got %q", guide)
	}
	resigned, err := engine.VerifyPermissionToken(signed, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	if resigned.AgentKey != "reconciliation-agent" || resigned.ReconciliationTurnID != "turn-1" || !resigned.Complaints {
		t.Fatalf("resigned permission = %#v", resigned)
	}
}

func TestPersonalZaloReconciliationGuideRejectsRetry(t *testing.T) {
	originalBegin := beginPersonalZaloReconciliationSkill
	t.Cleanup(func() { beginPersonalZaloReconciliationSkill = originalBegin })
	permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{
		TenantID: "tenant", ChannelID: "channel", ZaloUserID: "200",
		AgentType: agents.TierPublic, PersonalZalo: true, Retry: true,
	}, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	beginPersonalZaloReconciliationSkill = func(context.Context, reconciliation.Target, string, time.Time,
		*engine.GroupPermissionContext,
	) string {
		called = true
		return "unexpected"
	}
	plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agents.Agent{
		Key: "reconciliation-agent", Tools: []string{reconciliation.SummaryToolName},
	}}}
	id, signed, guide, err := personalZaloReconciliationGuide(context.Background(),
		&config.Config{EncryptionKey: stockFixtureSigningKey}, personalZaloChatbotRequest{
			TenantID: "tenant", ChannelID: "channel", AccountExternalID: "100", SenderID: "200",
			ThreadID: "200", ThreadType: personalZaloThreadUser, MessageID: "400", SentAt: time.Now(),
		}, "đối soát tháng 8 bao nhiêu", reconciliation.ModeChatbot, plan, permission)
	if err != nil {
		t.Fatal(err)
	}
	if called || id != "" || signed != permission || guide != "" {
		t.Fatalf("retry grant = called:%v id:%q changed:%v guide:%q", called, id, signed != permission, guide)
	}
}
