package chatmemory

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A customer-care group serving several customer codes keeps one shared
// Internbot session and profile. That memory remains scoped to the group, even
// when another group serves one of the same customer codes.
func TestInternbotMultiCodeGroupMemoryMySQL(t *testing.T) {
	connectTestMySQL(t)
	SetEnabled(true)
	defer SetEnabled(false)

	ctx := context.Background()
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	groupID, otherGroupID := "group-"+pkg.NewUUID()[:8], "group-"+pkg.NewUUID()[:8]
	crmGroupID, otherCRMGroupID := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Tenant{
		ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Channel{
		ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Zalo Lan",
		CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, group := range []models.CRMGroup{
		{ID: crmGroupID, TenantID: tenantID, ChannelID: channelID, ZaloGroupID: groupID, Name: "Nhóm chuỗi Minh Phát", CreatedAt: now, UpdatedAt: now},
		{ID: otherCRMGroupID, TenantID: tenantID, ChannelID: channelID, ZaloGroupID: otherGroupID, Name: "Nhóm khác", CreatedAt: now, UpdatedAt: now},
	} {
		if err := db.DB.Create(&group).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SetGroupCustomerCodes(db.DB, tenantID, crmGroupID, []string{"KH02", "KH01"}, "KH01"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetGroupCustomerCodes(db.DB, tenantID, otherCRMGroupID, []string{"KH01", "KH99"}, "KH01"); err != nil {
		t.Fatal(err)
	}

	start := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	codes := []string{"KH01", "KH02"}
	turn := func(at time.Time, currentCodes []string) {
		TouchPersonalSession(ctx, PersonalTurn{
			TenantID: tenantID, ChannelID: channelID, Source: models.ChatSessionSourceInternbot,
			ThreadType: "group", ThreadID: groupID, SenderID: "customer-1", Name: "Nhóm chuỗi Minh Phát",
			CustomerCodes: currentCodes, AgentType: "public", At: at,
		})
	}
	turn(start, codes)
	turn(start.Add(10*time.Minute), codes)

	var sessions []models.ChatSession
	if err := db.DB.Where("tenant_id = ?", tenantID).Find(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want one shared group session", len(sessions))
	}
	sess := sessions[0]
	if sess.SubjectType != "group" || sess.SubjectID != groupID || sess.CustomerCode != "" ||
		!slices.Equal(sess.CustomerCodes, codes) || sess.InboundCount != 2 {
		t.Fatalf("shared session = %+v", sess)
	}

	ingest := engine.NewIngestService()
	if _, err := ingest.IngestConversationBatch(tenantID, channelID, channels.SyncedConversation{
		ExternalID: PersonalConversationExternalID("group", groupID), CustomerName: "Nhóm chuỗi Minh Phát",
		LastMessageAt: start.Add(12 * time.Minute), Metadata: map[string]interface{}{"thread_type": "group"},
	}, []channels.SyncedMessage{
		{ExternalID: "multi-1-" + sess.ID, SenderType: "customer", SenderName: "Khách A", Content: "Kiểm tra giúp đơn KH01", SentAt: start},
		{ExternalID: "multi-2-" + sess.ID, SenderType: "agent", SenderName: "Lan", Content: "Dạ để em kiểm tra", SentAt: start.Add(2 * time.Minute)},
		{ExternalID: "multi-3-" + sess.ID, SenderType: "customer", SenderName: "Khách B", Content: "KH02 cũng kiểm tra giúp chị", SentAt: start.Add(10 * time.Minute)},
	}); err != nil {
		t.Fatal(err)
	}

	calls := 0
	cfg := &config.Config{ChatbotSessionTimeout: 30}
	cfg.ChatMemory = config.ChatMemoryConfig{Enabled: true}
	svc := &Service{
		cfg: cfg,
		summarize: func(_ context.Context, gotTenant, _, input string) (ai.AIResponse, string, string, error) {
			if gotTenant == tenantID {
				calls++
				if !strings.Contains(input, "KH01") || !strings.Contains(input, "KH02") {
					t.Fatalf("summary input does not contain both stores: %s", input)
				}
			}
			return ai.AIResponse{Content: `{"summary":"Nhóm hỏi kiểm tra đơn cho KH01 và KH02.","outcome":"answered","sentiment":"neutral","issues":[],"profile":{"service_notes":"Quản lý nhiều cửa hàng"},"card":"Nhóm quản lý KH01 và KH02."}`}, "openai", "m", nil
		},
	}
	if err := svc.SummarizeSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("summary calls = %d, want 1", calls)
	}
	if err := db.DB.First(&sess, "id = ?", sess.ID).Error; err != nil {
		t.Fatal(err)
	}
	if sess.Status != "summarized" || !strings.Contains(sess.Summary, "KH01 và KH02") {
		t.Fatalf("summarized session = %+v", sess)
	}

	var profile models.ChatCustomerProfile
	if err := db.DB.Where("tenant_id = ? AND channel_id = ? AND subject_type = 'group' AND subject_id = ?",
		tenantID, channelID, groupID).First(&profile).Error; err != nil {
		t.Fatal(err)
	}
	if profile.CustomerCode != "" || !slices.Equal(profile.CustomerCodes, codes) || profile.SessionsCount != 1 {
		t.Fatalf("shared group profile = %+v", profile)
	}
	direct := PersonalPromptContext(ctx, tenantID, channelID, "group", groupID, "", codes...)
	if !strings.Contains(direct, "Nhóm quản lý KH01 và KH02") || !strings.Contains(direct, "Nhóm hỏi kiểm tra đơn") {
		t.Fatalf("same group memory = %q", direct)
	}
	if leaked := PersonalPromptContext(ctx, tenantID, channelID, "group", otherGroupID, "", "KH01", "KH99"); leaked != "" {
		t.Fatalf("multi-code memory leaked to another group sharing one code: %q", leaked)
	}

	newCodes := []string{"KH03", "KH04"}
	if _, err := db.SetGroupCustomerCodes(db.DB, tenantID, crmGroupID, newCodes, "KH03"); err != nil {
		t.Fatal(err)
	}
	if leaked := PersonalPromptContext(ctx, tenantID, channelID, "group", groupID, "", newCodes...); leaked != "" {
		t.Fatalf("new code set received the same group's old memory: %q", leaked)
	}
	turn(start.Add(2*time.Hour), newCodes)
	sessions = nil
	if err := db.DB.Where("tenant_id = ? AND subject_id = ?", tenantID, groupID).
		Order("started_at ASC").Find(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[1].ID == sess.ID || sessions[1].Status != "open" ||
		!slices.Equal(sessions[1].CustomerCodes, newCodes) || sessions[1].CustomerCode != "" {
		t.Fatalf("sessions after reassignment = %+v", sessions)
	}
	// A second reassignment during that open session must start another scope,
	// rather than attaching the new stores to the previous scope's transcript.
	newerCodes := []string{"KH05", "KH06"}
	if _, err := db.SetGroupCustomerCodes(db.DB, tenantID, crmGroupID, newerCodes, "KH05"); err != nil {
		t.Fatal(err)
	}
	turn(start.Add(2*time.Hour+time.Minute), newerCodes)
	sessions = nil
	if err := db.DB.Where("tenant_id = ? AND subject_id = ?", tenantID, groupID).
		Order("started_at ASC").Find(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 3 || sessions[1].InboundCount != 1 || sessions[2].InboundCount != 1 ||
		!slices.Equal(sessions[2].CustomerCodes, newerCodes) {
		t.Fatalf("open session reused after another reassignment: %+v", sessions)
	}
}
