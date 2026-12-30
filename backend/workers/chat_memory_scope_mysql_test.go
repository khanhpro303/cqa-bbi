package workers

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func chatMemoryScopeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	testDB, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	if err := testDB.AutoMigrate(&models.Tenant{}, &models.Channel{}, &models.AppSetting{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.Conversation{}, &models.Message{}, &models.ChatSession{}, &models.ChatSessionDeletion{}, &models.ChatCustomerProfile{}); err != nil {
		t.Fatal(err)
	}
	previous, wasEnabled := db.DB, chatmemory.Enabled()
	db.DB = testDB
	chatmemory.SetEnabled(true)
	t.Cleanup(func() {
		db.DB = previous
		chatmemory.SetEnabled(wasEnabled)
		if sqlDB, err := testDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return testDB
}

// The authorized CRM scope follows the group. A guest gets no profile.
func TestZaloOAChatMemoryScopeMySQL(t *testing.T) {
	testDB := chatMemoryScopeTestDB(t)
	ctx := context.Background()
	tenant, channelID := pkg.NewUUID(), pkg.NewUUID()
	codeA, codeB := "KHA-"+tenant[:6], "KHB-"+tenant[:6]
	now := time.Now()
	legacy := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Shop A", ZaloGroupID: "zg-a-" + tenant[:6], ChannelID: channelID, CustomerCode: codeA}
	linked := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "Shop A+B", ZaloGroupID: "zg-ab-" + tenant[:6], ChannelID: channelID, CustomerCode: codeA}
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&models.Channel{ID: channelID, TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "oa-" + tenant[:8], Name: "OA",
			CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now},
		&legacy, &linked,
		&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: linked.ID, CustomerCode: codeB, CreatedAt: now, UpdatedAt: now},
		&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: linked.ID, CustomerCode: codeA, IsPrimary: true, CreatedAt: now, UpdatedAt: now},
		&models.ChatCustomerProfile{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channelID, SubjectType: "group", SubjectID: "zg-old-" + tenant[:6],
			CustomerCode: codeA, Profile: "{}", Card: "Xưng chị Lan, hay hỏi FF399", SessionsCount: 1, LastSessionAt: &now, CreatedAt: now, UpdatedAt: now},
	} {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}

	if code, codes := zaloOAMemoryScope("KH-SENDER", "", nil); code != "KH-SENDER" || codes != nil {
		t.Fatalf("1:1 scope = %q, %q", code, codes)
	}
	if code, codes := zaloOAMemoryScope("KH-SENDER", "zg-unknown", nil); code != "" || codes != nil {
		t.Fatalf("a group outside CRM took the sender's code: %q, %q", code, codes)
	}
	if code, codes := zaloOAMemoryScope("KH-SENDER", legacy.ZaloGroupID, []string{codeA}); code != codeA || codes != nil {
		t.Fatalf("single-code group scope = %q, %q", code, codes)
	}
	if code, codes := zaloOAMemoryScope("KH-SENDER", linked.ZaloGroupID, []string{codeB, codeA}); code != "" || !slices.Equal(codes, []string{codeA, codeB}) {
		t.Fatalf("shared group scope = %q, %q", code, codes)
	}

	cfg := &config.Config{}
	cfg.ChatMemory.Enabled = true
	on := `{"chat_memory_profile_in_prompt":true}`
	turn := chatMemoryTurn(tenant, channelID, pkg.NewUUID(), "zu-1", legacy.ZaloGroupID, legacy.Name, "", codeA, nil, false)
	if got := appendChatMemoryContext(ctx, cfg, on, "base", turn); !strings.Contains(got, "chị Lan") {
		t.Fatalf("the group did not read the earlier group's memory: %q", got)
	}
	// Staff in their own chat are nobody's customer, whatever an old profile says.
	if err := testDB.Create(&models.ChatCustomerProfile{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channelID, SubjectType: "user", SubjectID: "zu-1",
		Profile: "{}", Card: "Khách hay hỏi FF399", SessionsCount: 1, LastSessionAt: &now, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	for staff, want := range map[bool]bool{false: true, true: false} {
		own := chatMemoryTurn(tenant, channelID, pkg.NewUUID(), "zu-1", "", "", "", "", nil, staff)
		if got := appendChatMemoryContext(ctx, cfg, on, "base", own); strings.Contains(got, "hay hỏi FF399") != want {
			t.Fatalf("staff=%v reads %q", staff, got)
		}
	}
}

// An unverified 1:1 chat on the Zalo OA keeps a memory session, as a personal
// Zalo guest does, and reads back only this chat's own memory, with the
// channel's "Bot dùng hồ sơ khách" on.
func TestZaloOAGuestChatMemoryMySQL(t *testing.T) {
	testDB := chatMemoryScopeTestDB(t)
	ctx := context.Background()
	tenant := pkg.NewUUID()
	now := time.Now()
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "oa-" + tenant[:8], Name: "OA",
		CredentialsEncrypted: []byte("x"), Metadata: `{"chat_memory_profile_in_prompt":true}`, CreatedAt: now, UpdatedAt: now}
	guest := "zu-guest-" + tenant[:6]
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now},
		&channel,
		&models.ChatCustomerProfile{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, SubjectType: "user", SubjectID: guest,
			Profile: "{}", Card: "Khách xưng em, hỏi chính sách đổi size", SessionsCount: 1, LastSessionAt: &now, CreatedAt: now, UpdatedAt: now},
		&models.ChatCustomerProfile{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, SubjectType: "user", SubjectID: "zu-other-" + tenant[:6],
			Profile: "{}", Card: "Khách khác", SessionsCount: 1, LastSessionAt: &now, CreatedAt: now, UpdatedAt: now},
	} {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	cfg := &config.Config{ChatbotSessionTimeout: 30}
	cfg.ChatMemory.Enabled = true
	payload := zaloTurnTestPayload("user_send_text", guest, "m-"+tenant[:6], "Shop đổi size được không?", true)
	sessionID := pkg.NewUUID()

	if _, _, ok := startZaloOAGuestMemory(ctx, cfg, channel, zaloTurnTestPayload("user_send_text", guest, "m-x", "x", false), sessionID, "x"); ok {
		t.Fatal("an unsigned webhook opened a memory session")
	}
	if _, _, ok := startZaloOAGuestMemory(ctx, cfg, channel, payload, "", payload.Message.Text); ok {
		t.Fatal("a guest message without an active session opened chat memory")
	}
	turnCtx, turn, ok := startZaloOAGuestMemory(ctx, cfg, channel, payload, sessionID, payload.Message.Text)
	if !ok {
		t.Fatal("no memory session for a signed guest message")
	}
	if got, _ := chatmemory.TurnFrom(turnCtx); got.SessionID != turn.SessionID {
		t.Fatal("the reply context does not carry the guest's memory turn")
	}
	second := zaloTurnTestPayload("user_send_text", guest, "m2-"+tenant[:6], "Size 42 nhé", true)
	if _, again, _ := startZaloOAGuestMemory(ctx, cfg, channel, second, sessionID, second.Message.Text); again.SessionID != turn.SessionID {
		t.Fatalf("a follow-up opened a second session: %s vs %s", again.SessionID, turn.SessionID)
	}
	var sess models.ChatSession
	if err := testDB.Where("id = ?", turn.SessionID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.SubjectType != "user" || sess.SubjectID != guest || sess.CustomerCode != "" || sess.AgentType != "public" || sess.InboundCount != 2 {
		t.Fatalf("guest session = %+v", sess)
	}
	memory := zaloOAGuestMemoryContext(ctx, channel.Metadata, turn)
	if !strings.Contains(memory, "đổi size") || strings.Contains(memory, "Khách khác") {
		t.Fatalf("guest memory = %q", memory)
	}
	if got := zaloOAGuestMemoryContext(ctx, `{}`, turn); got != "" {
		t.Fatalf("guest memory with the switch off = %q", got)
	}
	// The same sender was a verified customer before: that memory is not a guest's.
	t.Cleanup(func() { testDB.Where("tenant_id = ?", tenant).Delete(&models.ChatSession{}) })
	if err := testDB.Create(&models.ChatSession{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, SubjectType: "user", SubjectID: guest,
		CustomerCode: "KH01", AgentType: "public", Status: "summarized", Summary: "Nợ 45 triệu.", SummarizedAt: &now,
		Intents: "[]", Products: "[]", Issues: "[]", StartedAt: now, LastActivityAt: now, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if got := zaloOAGuestMemoryContext(ctx, channel.Metadata, turn); got != "" {
		t.Fatalf("a former customer reads as a guest %q", got)
	}
}
