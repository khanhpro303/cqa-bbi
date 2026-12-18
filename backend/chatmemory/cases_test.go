package chatmemory

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestSessionAlertIssuesSkipsCaseIssues(t *testing.T) {
	r := SummaryResult{Issues: []SummaryIssue{
		{Type: "product_defect", Severity: "high", Detail: "kính nứt", NeedsCase: true},
		{Type: "bot_failure", Severity: "high", Detail: "bot trả lời sai giá", NeedsCase: true},
		{Type: "price", Severity: "medium", Detail: "hỏi giá"},
	}}
	// A saved case is excluded even when its own notification failed.
	got := sessionAlertIssues(r, map[int]bool{0: true})
	if len(got) != 1 || got[0].Type != "bot_failure" {
		t.Fatalf("case notified: %+v", got)
	}
	// The case write failed: the
	// session alert still carries it.
	if got := sessionAlertIssues(r, map[int]bool{0: false}); len(got) != 2 {
		t.Fatalf("case not recorded, issue must stay in the session alert: %+v", got)
	}
	if got := sessionAlertIssues(r, nil); len(got) != 2 {
		t.Fatalf("with cases off every high issue is a session alert: %+v", got)
	}
}

func TestCustomerMessagesVerified(t *testing.T) {
	signed := models.Message{SenderType: "customer", RawData: `{"webhook":{"cqa_signature_verified":true}}`}
	unsigned := models.Message{SenderType: "customer", RawData: `{"webhook":{"cqa_signature_verified":false}}`}
	bot := models.Message{SenderType: "bot", RawData: `{}`}
	if !customerMessagesVerified([]models.Message{signed, bot}) {
		t.Fatal("signed session rejected")
	}
	if customerMessagesVerified([]models.Message{signed, unsigned}) || customerMessagesVerified([]models.Message{bot}) {
		t.Fatal("unsigned or customer-less session accepted")
	}
}

func TestSummaryComplaintEvidenceUsesOneSignedSource(t *testing.T) {
	signed := models.Message{SenderType: "customer", ExternalMessageID: "m1",
		Content: "Bản ghi đã bổ sung #KH9999",
		RawData: `{"webhook":{"cqa_signature_verified":true,"message":{"text":"gửi lại nón này #KH12345","quote_msg_id":"m0"}}}`}
	unsigned := models.Message{SenderType: "customer", ExternalMessageID: "m2",
		RawData: `{"webhook":{"cqa_signature_verified":false,"message":{"text":"gửi lại nón này","quote_msg_id":"m3"}}}`}
	evidence := summaryComplaintEvidence([]models.Message{signed, unsigned}, "gửi lại nón này", false)
	if len(evidence.Messages) != 1 || evidence.Messages[0].ID != "m1" ||
		evidence.Messages[0].QuoteID != "m0" || evidence.Messages[0].Text != "gửi lại nón này #KH12345" {
		t.Fatalf("source proof from summary: %+v", evidence)
	}
	if got := summaryComplaintEvidence([]models.Message{signed}, "Bản ghi đã bổ sung #KH9999", false); len(got.Messages) != 0 {
		t.Fatalf("accepted altered transcript text: %+v", got)
	}
	another := signed
	another.ExternalMessageID = "m3"
	if got := summaryComplaintEvidence([]models.Message{signed, another}, "gửi lại nón này", false); len(got.Messages) != 0 {
		t.Fatalf("accepted ambiguous transcript match: %+v", got)
	}
}

func TestParseSummaryNeedsCase(t *testing.T) {
	r, err := ParseSummaryResult(`{"summary":"x","issues":[{"type":"delivery","severity":"HIGH","detail":"giao thiếu","needs_case":true}]}`)
	if err != nil || len(r.Issues) != 1 || !r.Issues[0].NeedsCase || r.Issues[0].Severity != "high" {
		t.Fatalf("%+v %v", r, err)
	}
}

// A summarized session turns its needs_case issues into cases, with the
// images the customer sent during the session.
func TestSessionIssuesBecomeCasesMySQL(t *testing.T) {
	connectTestMySQL(t)
	SetEnabled(true)
	defer SetEnabled(false)
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Tenant{ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Channel{ID: channelID, TenantID: tenantID, ChannelType: "zalo_oa", Name: "OA", CredentialsEncrypted: []byte("x"), Metadata: `{"complaint_cases":true}`, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	userID, sessionID := "zu-"+pkg.NewUUID()[:8], pkg.NewUUID()
	turn := Turn{TenantID: tenantID, ChannelID: channelID, SessionID: sessionID, ZaloUserID: userID, CustomerName: "Anh Bình", CustomerCode: "KH01", AgentType: "public"}
	start := now.Add(-2 * time.Hour).Truncate(time.Second)
	signed := map[string]any{"cqa_signature_verified": true, "message": map[string]string{"text": "kính em nhận bị nứt"}}
	RecordInbound(context.Background(), turn, Inbound{MessageID: "c1", Text: "kính em nhận bị nứt", SentAt: start, Raw: signed})
	RecordInbound(context.Background(), turn, Inbound{MessageID: "c2", Text: "[Ảnh khách gửi: kính nứt]", ContentType: "image",
		Attachments: []customercases.ImageAttachment{{Type: "image", URL: "https://f1.zdn.vn/k.jpg", Description: "kính nứt"}}, SentAt: start.Add(time.Minute), Raw: map[string]any{"cqa_signature_verified": true}})

	var reports []customercases.Report
	cfg := &config.Config{ChatbotSessionTimeout: 30}
	cfg.ChatMemory = config.ChatMemoryConfig{Enabled: true}
	s := &Service{cfg: cfg,
		summarize: func(context.Context, string, string, string) (ai.AIResponse, string, string, error) {
			return ai.AIResponse{Content: `{"summary":"Khách báo kính nứt","outcome":"handover","sentiment":"negative","issues":[{"type":"product_defect","severity":"high","detail":"Kính FF800 nứt khi nhận","evidence":"kính em nhận bị nứt","needs_case":true},{"type":"price","severity":"low","detail":"hỏi giá","needs_case":false}],"profile":{},"card":""}`}, "openai", "m", nil
		},
		embed: func(context.Context, string, string) ([]float32, error) { return nil, nil },
		recordCase: func(_ context.Context, r customercases.Report) (customercases.Outcome, error) {
			if r.TenantID != tenantID {
				// Sessions other tests left in the shared database.
				return customercases.Outcome{}, nil
			}
			reports = append(reports, r)
			return customercases.Outcome{Action: customercases.ActionCreated, Case: models.CustomerCase{ID: "c"}}, nil
		},
	}
	s.RunOnce(context.Background())

	if len(reports) != 1 {
		t.Fatalf("reports = %+v", reports)
	}
	r := reports[0]
	if r.Source != customercases.SourceSummary || r.SessionID != sessionID || r.Title != "Kính FF800 nứt khi nhận" || r.CustomerCode != "KH01" || r.SubjectID != userID {
		t.Fatalf("report = %+v", r)
	}
	if len(r.Images) != 0 || len(r.LinkEvidence.Messages) != 1 || r.LinkEvidence.Messages[0].ID != "c1" {
		t.Fatalf("summary attached unrelated media or lost the signed source: %+v", r)
	}

	// A stored case whose alert failed must not leak to the session recipient.
	var sess models.ChatSession
	if err := db.DB.Where("id = ?", sessionID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	msgs, err := SessionMessages(t.Context(), sess)
	if err != nil {
		t.Fatal(err)
	}
	result := SummaryResult{Issues: []SummaryIssue{{Type: "product_defect", NeedsCase: true, Severity: "high", Detail: r.Title, Evidence: r.Evidence}}}
	if handled := s.recordCases(t.Context(), sess, msgs, result); !handled[0] || len(sessionAlertIssues(result, handled)) != 0 {
		t.Fatalf("saved case incorrectly included in session alert: %v", handled)
	}

	// Switching complaint cases off on the channel stops it.
	reports = nil
	db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Update("metadata", `{"complaint_cases":false}`)
	db.DB.Model(&models.ChatSession{}).Where("id = ?", sessionID).Updates(map[string]interface{}{"status": "open", "attempts": 0})
	s.RunOnce(context.Background())
	if len(reports) != 0 {
		t.Fatalf("cases off but reported: %+v", reports)
	}

	// A group session does not say whose problem an issue is: no case from
	// the summary (the issue stays in the session alert).
	db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Update("metadata", `{"complaint_cases":true}`)
	db.DB.Model(&models.ChatSession{}).Where("id = ?", sessionID).Updates(map[string]interface{}{"status": "open", "attempts": 0, "subject_type": "group", "subject_id": "g-1", "zalo_group_id": "g-1"})
	s.RunOnce(context.Background())
	if len(reports) != 0 {
		t.Fatalf("group session summary opened a case: %+v", reports)
	}
}

func TestPersonalCaseEvidenceMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant := pkg.NewUUID()
	ch := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Personal", ExternalID: "801", IsActive: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("x"), Metadata: `{"complaint_cases":true}`}
	approval := models.PersonalZaloThreadApproval{ChannelID: ch.ID, AccountExternalID: ch.ExternalID, ThreadID: "802", ThreadType: "user", Status: "approved", Present: true, FirstSeenAt: time.Now()}
	for _, row := range []any{&models.Tenant{ID: tenant, Slug: tenant, Name: "Personal", Settings: "{}"}, &ch, &approval} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Delete(row) })
	}
	sess := models.ChatSession{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: ch.ID, ConversationID: pkg.NewUUID(), SubjectType: "user", SubjectID: "802", ZaloUserID: "802", Source: models.ChatSessionSourcePersonalZalo, AgentType: "public"}
	msg := models.Message{TenantID: tenant, ConversationID: sess.ConversationID, SenderType: "customer", ContentType: "text", ExternalMessageID: "1234", Content: "kính em nhận bị nứt", RawData: `{"cqa_verified_personal_account":"801","sender_uid":"802","thread_id":"802"}`}
	calls := 0
	s := Service{recordCase: func(_ context.Context, r customercases.Report) (customercases.Outcome, error) {
		calls++
		return customercases.Outcome{Case: models.CustomerCase{ID: "created"}}, nil
	}}
	run := func() {
		s.recordCases(t.Context(), sess, []models.Message{msg}, SummaryResult{Issues: []SummaryIssue{{Type: "product_defect", Evidence: msg.Content, NeedsCase: true}}})
	}
	run()
	if calls != 1 {
		t.Fatal("verified personal DM missing")
	}
	sess.Source = models.ChatSessionSourceInternbot
	run()
	sess.Source = models.ChatSessionSourcePersonalZalo
	msg.RawData = `{"webhook":{"cqa_signature_verified":true}}`
	run()
	if calls != 1 {
		t.Fatal("unverified history or Internbot created a case")
	}
}
