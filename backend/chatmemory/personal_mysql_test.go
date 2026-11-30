package chatmemory

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A personal Zalo chat (here an Internbot channel) gets the OA bot's memory:
// bot turns open one session, the summary waits for the gateway import and
// reads the real thread (staff replies included), and the next session's
// prompt gets the card and the summary.
func TestPersonalZaloSessionMemoryMySQL(t *testing.T) {
	connectTestMySQL(t)
	SetEnabled(true)
	defer SetEnabled(false)

	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Tenant{ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Channel{ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Zalo Lan",
		CredentialsEncrypted: []byte("x"), Metadata: `{"complaint_cases":true}`, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	userID := "77" + pkg.NewUUID()[:8]
	start := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	turn := func(at time.Time) {
		TouchPersonalSession(context.Background(), PersonalTurn{TenantID: tenantID, ChannelID: channelID,
			Source: models.ChatSessionSourceInternbot, ThreadType: "user", ThreadID: userID, SenderID: userID,
			Name: "Chị Mai", CustomerCode: "KH09", AgentType: "public", At: at})
	}
	// Two customer messages Internbot drafted for, ten minutes apart.
	turn(start)
	turn(start.Add(10 * time.Minute))
	var sessions []models.ChatSession
	db.DB.Where("tenant_id = ?", tenantID).Find(&sessions)
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	sess := sessions[0]
	if sess.Source != models.ChatSessionSourceInternbot || sess.InboundCount != 2 || sess.ConversationID != "" ||
		sess.SubjectType != "user" || sess.SubjectID != userID || sess.CustomerCode != "KH09" ||
		!sess.LastActivityAt.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("session = %+v", sess)
	}

	var gotInput string
	calls := 0
	cfg := &config.Config{ChatbotSessionTimeout: 30}
	cfg.ChatMemory = config.ChatMemoryConfig{Enabled: true}
	s := &Service{cfg: cfg,
		summarize: func(_ context.Context, tenant, _, input string) (ai.AIResponse, string, string, error) {
			if tenant == tenantID { // other tests' sessions share the database
				calls++
				gotInput = input
			}
			return ai.AIResponse{Content: `{"summary":"Chị Mai hỏi giá FF399, nhân viên báo 120k và hẹn giao thứ 6.","outcome":"answered","sentiment":"positive","issues":[{"type":"delivery","severity":"high","detail":"giao trễ lần trước","evidence":"lần trước giao trễ","needs_case":true}],"profile":{"address_form":"chị"},"card":"Xưng chị, hay hỏi FF399, cần giao đúng hẹn."}`}, "openai", "m", nil
		},
		recordCase: func(context.Context, customercases.Report) (customercases.Outcome, error) {
			t.Fatal("an Internbot session must not record a real case")
			return customercases.Outcome{}, nil
		},
	}

	// Not imported yet: the session waits and is not counted as a failure.
	db.DB.Model(&models.ChatSession{}).Where("id = ?", sess.ID).Update("updated_at", time.Now().Add(-time.Hour))
	s.RunOnce(context.Background())
	db.DB.Where("id = ?", sess.ID).First(&sess)
	if calls != 0 || sess.Status != "open" || sess.Attempts != 0 || sess.SummaryError == "" {
		t.Fatalf("before import: calls=%d status=%s attempts=%d err=%q", calls, sess.Status, sess.Attempts, sess.SummaryError)
	}

	// The gateway imports the thread: customer, staff (the account) and a
	// message of the next day, outside the session.
	ingest := engine.NewIngestService()
	if _, err := ingest.IngestConversationBatch(tenantID, channelID, channels.SyncedConversation{
		ExternalID: PersonalConversationExternalID("user", userID), ExternalUserID: userID, CustomerName: "Chị Mai", LastMessageAt: start.Add(2 * time.Hour),
		Metadata: map[string]interface{}{"thread_type": "user"},
	}, []channels.SyncedMessage{
		{ExternalID: "m1", SenderType: "customer", SenderName: "Chị Mai", Content: "FF399 giá sao em", SentAt: start},
		{ExternalID: "m2", SenderType: "agent", SenderName: "Lan", Content: "Dạ 120k chị ạ", SentAt: start.Add(3 * time.Minute)},
		{ExternalID: "m3", SenderType: "customer", SenderName: "Chị Mai", Content: "lần trước giao trễ, lần này thứ 6 nha", SentAt: start.Add(10 * time.Minute)},
		{ExternalID: "m4", SenderType: "agent", SenderName: "Lan", Content: "Dạ em hẹn giao thứ 6 ạ. OTP: 123456", SentAt: start.Add(25 * time.Minute)},
		{ExternalID: "m5", SenderType: "customer", SenderName: "Chị Mai", Content: "tin hôm sau", SentAt: start.Add(2 * time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	db.DB.Model(&models.ChatSession{}).Where("id = ?", sess.ID).Update("updated_at", time.Now().Add(-time.Hour))
	s.RunOnce(context.Background())
	db.DB.Where("id = ?", sess.ID).First(&sess)
	if calls != 1 || sess.Status != "summarized" || sess.ConversationID == "" || sess.AlertedAt != nil {
		t.Fatalf("after import: calls=%d status=%s conv=%q alerted=%v err=%q", calls, sess.Status, sess.ConversationID, sess.AlertedAt, sess.SummaryError)
	}
	for _, want := range []string{"Khách: FF399 giá sao em", "Nhân viên: Dạ 120k chị ạ", "Nhân viên: Dạ em hẹn giao thứ 6 ạ", "nháp không có trong đoạn chat"} {
		if !strings.Contains(gotInput, want) {
			t.Fatalf("transcript lacks %q:\n%s", want, gotInput)
		}
	}
	if strings.Contains(gotInput, "tin hôm sau") {
		t.Fatalf("transcript has a later message:\n%s", gotInput)
	}
	if strings.Contains(gotInput, "123456") || !strings.Contains(gotInput, "[Đã ẩn thông tin xác thực]") {
		t.Fatalf("transcript must redact credentials:\n%s", gotInput)
	}

	pc := PersonalPromptContext(context.Background(), tenantID, channelID, "user", userID, "KH09")
	if !strings.Contains(pc, "Xưng chị") || !strings.Contains(pc, "hẹn giao thứ 6") {
		t.Fatalf("prompt context = %q", pc)
	}
	for _, code := range []string{"", "KH10"} {
		if got := PersonalPromptContext(context.Background(), tenantID, channelID, "user", userID, code); got != "" {
			t.Fatalf("different customer scope received existing memory: %q", got)
		}
	}

	// After the gap a new turn opens a new session on the same conversation.
	turn(start.Add(2 * time.Hour))
	var n int64
	db.DB.Model(&models.ChatSession{}).Where("tenant_id = ? AND status = 'open' AND conversation_id = ?", tenantID, sess.ConversationID).Count(&n)
	if n != 1 {
		t.Fatalf("open sessions after the gap = %d, want 1", n)
	}
	var customer models.ChatSession
	if err := db.DB.Where("tenant_id = ? AND status = 'open'", tenantID).First(&customer).Error; err != nil {
		t.Fatal(err)
	}
	staffAt := customer.LastActivityAt.Add(time.Minute)
	TouchPersonalSession(context.Background(), PersonalTurn{TenantID: tenantID, ChannelID: channelID,
		Source: models.ChatSessionSourceInternbot, ThreadType: "user", ThreadID: userID, AgentType: "private", At: staffAt})
	var staff models.ChatSession
	if err := db.DB.Where("tenant_id = ? AND agent_type = 'private'", tenantID).First(&staff).Error; err != nil {
		t.Fatal(err)
	}
	_, end, err := personalTranscriptWindow(context.Background(), &customer)
	if err != nil || !end.Before(staffAt) {
		t.Fatalf("customer transcript must end before staff turns: %s, %v", end, err)
	}
	if err := s.SummarizeSession(context.Background(), staff.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.First(&staff, "id = ?", staff.ID).Error; err != nil || staff.Status != "skipped" || calls != 1 {
		t.Fatalf("staff session should skip summary: status=%s calls=%d err=%v", staff.Status, calls, err)
	}
}
