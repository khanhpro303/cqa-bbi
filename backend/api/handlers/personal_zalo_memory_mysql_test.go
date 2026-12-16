package handlers

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Both personal Zalo bots keep a memory session per chat; Internbot always
// reads the chat's card, the chatbot only when the channel turns on "Bot
// dùng hồ sơ khách", as on the Zalo OA. A group chat carries the linked CRM
// group's mã KH.
func TestPersonalZaloChatMemoryMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.ChatSession{},
		&models.ChatCustomerProfile{}, &models.ChatSessionDeletion{}, &models.Conversation{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	chatmemory.SetEnabled(true)
	defer chatmemory.SetEnabled(false)
	const tenant, account = "pz-memory-tenant", "111"
	createFacebookOAuthTenant(t, database, tenant)
	off := models.Channel{ID: "pz-memory-off", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: account, Name: "A", Metadata: "{}", CredentialsEncrypted: []byte("x")}
	on := models.Channel{ID: "pz-memory-on", TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "112", Name: "B", Metadata: `{"chat_memory_profile_in_prompt":true}`, CredentialsEncrypted: []byte("x")}
	for _, ch := range []models.Channel{off, on} {
		if err := database.Create(&ch).Error; err != nil {
			t.Fatal(err)
		}
	}
	// MySQL rounds this value up when it stores the first turn at millisecond precision.
	now := time.Now().Truncate(time.Millisecond).Add(900 * time.Microsecond)
	last := now.Add(-48 * time.Hour)
	for _, ch := range []models.Channel{off, on} {
		profile := models.ChatCustomerProfile{ID: "prof-" + ch.ID, TenantID: tenant, ChannelID: ch.ID, SubjectType: "group", SubjectID: "5001",
			Profile: "{}", Card: "Đại lý xưng anh, hay lấy FF399.", SessionsCount: 1, LastSessionAt: &last, CreatedAt: now, UpdatedAt: now}
		if ch.ID == off.ID {
			profile.CustomerCode = "KH01"
		}
		if err := database.Create(&profile).Error; err != nil {
			t.Fatal(err)
		}
	}
	group := models.CRMGroup{ID: "grp-mem", TenantID: tenant, Name: "Minh Phát", ZaloGroupID: "5001", ChannelID: off.ID, CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.CRMGroupCustomerCode{ID: "gcc-mem", TenantID: tenant, GroupID: group.ID, CustomerCode: "KH01", IsPrimary: true, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{}
	cfg.ChatMemory.Enabled = true
	req := func(ch models.Channel) personalZaloChatbotRequest {
		return personalZaloChatbotRequest{TenantID: tenant, ChannelID: ch.ID, AccountExternalID: ch.ExternalID,
			ThreadType: personalZaloThreadGroup, ThreadID: "5001", SenderID: "222", SourceName: "Nhóm Minh Phát", SentAt: now}
	}
	ctx := context.Background()
	if got := personalZaloChatMemory(ctx, cfg, off, req(off), personalZaloERPIdentity{}, models.ChatSessionSourcePersonalZalo); got != "" {
		t.Fatalf("chatbot with the switch off read memory: %q", got)
	}
	if got := personalZaloChatMemory(ctx, cfg, off, req(off), personalZaloERPIdentity{}, models.ChatSessionSourceInternbot); !strings.Contains(got, "hay lấy FF399") {
		t.Fatalf("Internbot memory = %q", got)
	}
	// Enabling the prompt cannot authorize a group with no CRM scope, even
	// when a profile exists for this same native group ID and channel.
	if got := personalZaloChatMemory(ctx, cfg, on, req(on), personalZaloERPIdentity{}, models.ChatSessionSourcePersonalZalo); got != "" {
		t.Fatalf("unlinked group read a profile with the switch on: %q", got)
	}
	var sessions []models.ChatSession
	database.Where("tenant_id = ?", tenant).Order("source, channel_id").Find(&sessions)
	if len(sessions) != 3 {
		t.Fatalf("sessions = %d, want one per channel and bot", len(sessions))
	}
	for _, s := range sessions {
		if s.SubjectType != "group" || s.SubjectID != "5001" || s.CustomerName != "Nhóm Minh Phát" {
			t.Fatalf("session = %+v", s)
		}
		if wantCode := map[string]string{off.ID: "KH01", on.ID: ""}[s.ChannelID]; s.CustomerCode != wantCode {
			t.Fatalf("session %s code = %q, want %q", s.ChannelID, s.CustomerCode, wantCode)
		}
	}
	linked := off
	linked.Metadata = on.Metadata
	linkedReq := req(linked)
	linkedReq.SentAt = now.Add(time.Second)
	if got := personalZaloChatMemory(ctx, cfg, linked, linkedReq, personalZaloERPIdentity{}, models.ChatSessionSourcePersonalZalo); !strings.Contains(got, "<ho_so_khach>") || !strings.Contains(got, "hay lấy FF399") {
		t.Fatalf("linked chatbot with the switch on = %q", got)
	}
	newGroup := models.CRMGroup{ID: "grp-mem-new", TenantID: tenant, Name: "Minh Phát mới", ZaloGroupID: "5002", ChannelID: off.ID, CustomerCode: "KH01"}
	if err := database.Create(&newGroup).Error; err != nil {
		t.Fatal(err)
	}
	newReq := req(off)
	newReq.ThreadID = newGroup.ZaloGroupID
	if got := personalZaloChatMemory(ctx, cfg, off, newReq, personalZaloERPIdentity{}, models.ChatSessionSourceInternbot); !strings.Contains(got, "hay lấy FF399") {
		t.Fatalf("replacement group did not inherit same-customer memory: %q", got)
	}
	if _, err := db.SetGroupCustomerCodes(database, tenant, newGroup.ID, []string{"KH03", "KH01"}, "KH01"); err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&newGroup).Update("customer_code", "STALE").Error; err != nil {
		t.Fatal(err)
	}
	newReq.SentAt = now.Add(time.Second)
	if got := personalZaloChatMemory(ctx, cfg, off, newReq, personalZaloERPIdentity{}, models.ChatSessionSourceInternbot); got != "" {
		t.Fatalf("shared group received memory from a single-code group: %q", got)
	}
	// The chatbot keeps and reads a shared group under the same exact code
	// set as Internbot (and the Zalo OA): its own memory only.
	if got := personalZaloChatMemory(ctx, cfg, off, newReq, personalZaloERPIdentity{}, models.ChatSessionSourcePersonalZalo); got != "" {
		t.Fatalf("chatbot with the switch off read memory: %q", got)
	}
	var sharedSessions []models.ChatSession
	if err := database.Where("tenant_id = ? AND channel_id = ? AND subject_id = ? AND customer_codes IS NOT NULL",
		tenant, off.ID, newGroup.ZaloGroupID).Order("source").Find(&sharedSessions).Error; err != nil {
		t.Fatal(err)
	}
	if len(sharedSessions) != 2 || sharedSessions[0].Source != models.ChatSessionSourceInternbot ||
		sharedSessions[1].Source != models.ChatSessionSourcePersonalZalo {
		t.Fatalf("shared group sessions = %+v, want one per bot", sharedSessions)
	}
	for _, s := range sharedSessions {
		if s.CustomerCode != "" || !slices.Equal(s.CustomerCodes, []string{"KH01", "KH03"}) {
			t.Fatalf("shared group session = %+v", s)
		}
	}
	sharedProfile := models.ChatCustomerProfile{ID: "prof-shared", TenantID: tenant, ChannelID: off.ID, SubjectType: "group", SubjectID: newGroup.ZaloGroupID,
		CustomerCodes: []string{"KH01", "KH03"}, Profile: "{}", Card: "Nhóm chung hay hỏi đổi size.", SessionsCount: 1, LastSessionAt: &last, CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&sharedProfile).Error; err != nil {
		t.Fatal(err)
	}
	newReq.SentAt = now.Add(1500 * time.Millisecond)
	for _, source := range []string{models.ChatSessionSourcePersonalZalo, models.ChatSessionSourceInternbot} {
		if got := personalZaloChatMemory(ctx, cfg, linked, newReq, personalZaloERPIdentity{}, source); !strings.Contains(got, "hay hỏi đổi size") {
			t.Fatalf("%s did not read the shared group's own memory: %q", source, got)
		}
	}
	const mappingID = "gcc-mem"
	if err := database.Model(&models.CRMGroupCustomerCode{}).Where("id = ?", mappingID).Update("customer_code", "KH02").Error; err != nil {
		t.Fatal(err)
	}
	relinked := req(off)
	relinked.SentAt = now.Add(time.Second)
	if got := personalZaloChatMemory(ctx, cfg, off, relinked, personalZaloERPIdentity{}, models.ChatSessionSourceInternbot); got != "" {
		t.Fatalf("relinked group received the old customer's memory: %q", got)
	}
	var changed models.ChatSession
	if err := database.Where("channel_id = ? AND source = ? AND customer_code = ?", off.ID, models.ChatSessionSourceInternbot, "KH02").First(&changed).Error; err != nil || changed.InboundCount != 1 {
		t.Fatalf("relink must open a separate session: %+v, %v", changed, err)
	}
	if err := database.Delete(&group).Error; err != nil {
		t.Fatal(err)
	}
	relinked.SentAt = now.Add(2 * time.Second)
	if got := personalZaloChatMemory(ctx, cfg, off, relinked, personalZaloERPIdentity{}, models.ChatSessionSourceInternbot); got != "" {
		t.Fatalf("unlinked group received linked memory: %q", got)
	}

	// Memory off in the server config: nothing is recorded or read.
	cfg.ChatMemory.Enabled = false
	if got := personalZaloChatMemory(ctx, cfg, on, req(on), personalZaloERPIdentity{}, models.ChatSessionSourcePersonalZalo); got != "" {
		t.Fatalf("memory disabled = %q", got)
	}
}
