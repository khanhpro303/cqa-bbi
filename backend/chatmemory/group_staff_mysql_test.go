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

// groupStaffChannel seeds a workspace with one channel for a group chat.
func groupStaffChannel(t *testing.T, channelType string) models.Channel {
	t.Helper()
	connectTestMySQL(t)
	SetEnabled(true)
	t.Cleanup(func() { SetEnabled(false) })
	now, tenantID := time.Now(), pkg.NewUUID()
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenantID, ChannelType: channelType, ExternalID: pkg.NewUUID(), Name: "Kênh",
		CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	for _, row := range []any{
		&models.Tenant{ID: tenantID, Name: "t", Slug: "t-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}, &channel,
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	return channel
}

// profileModel answers the summary call with a fixed profile and counts it.
func profileModel(tenantID string, inputs *[]string) func(context.Context, string, string, string) (ai.AIResponse, string, string, error) {
	return func(_ context.Context, tenant, _, input string) (ai.AIResponse, string, string, error) {
		if tenant == tenantID {
			*inputs = append(*inputs, input)
		}
		return ai.AIResponse{Content: `{"summary":"Hỏi FF399.","intents":[],"products":["FF399"],"outcome":"answered","sentiment":"neutral","issues":[],"profile":{},"card":"Hay lấy FF399"}`}, "openai", "test-model", nil
	}
}

// Staff who call the bot in a customer's group write as staff: their words are
// kept as staff's, the bot still follows its own conversation with them, and
// the group's customer profile learns nothing from them.
func TestStaffInCustomerGroupAreNotTheCustomerMySQL(t *testing.T) {
	channel := groupStaffChannel(t, "zalo_oa")
	ctx, start := context.Background(), time.Now().Add(-2*time.Hour).Truncate(time.Second)
	group, customer, staff := "g-"+pkg.NewUUID()[:8], "zu-khach", "zu-nhanvien"
	turnOf := func(session, sender string, isStaff bool) Turn {
		return Turn{TenantID: channel.TenantID, ChannelID: channel.ID, SessionID: session, ZaloUserID: sender, ZaloGroupID: group,
			GroupName: "Shop A", CustomerCode: "KHA", AgentType: "public", StaffInGroup: isStaff}
	}
	pause := func() { time.Sleep(5 * time.Millisecond) } // distinct created_at

	session := pkg.NewUUID()
	asked := turnOf(session, staff, true)
	RecordInbound(ctx, turnOf(session, customer, false), Inbound{MessageID: "c-1", Text: "Shop cần 10 cái FF399", SenderName: "Khách A", SentAt: start})
	pause()
	RecordInbound(ctx, asked, Inbound{MessageID: "s-1", Text: "bot ơi FF399 còn bao nhiêu", SenderName: "Lan", SentAt: start.Add(time.Minute)})
	pause()
	reply := channels.SentMessage{GroupID: group, MessageID: "b-1", Text: "Dạ còn 12 cái", SentAt: start.Add(2 * time.Minute)}
	RecordOutbound(WithTurn(ctx, asked), channel.ID, reply)
	waitFor(t, "the bot's reply", func() bool {
		var n int64
		db.DB.Model(&models.Message{}).Where("tenant_id = ? AND external_message_id = ?", channel.TenantID, "b-1").Count(&n)
		return n == 1
	})
	pause()
	RecordInbound(ctx, asked, Inbound{MessageID: "s-2", Text: "giữ 10 cái", SenderName: "Lan", SentAt: start.Add(3 * time.Minute)})

	var stored []models.Message
	if err := db.DB.Where("tenant_id = ? AND external_message_id IN ?", channel.TenantID, []string{"c-1", "s-1"}).
		Order("external_message_id").Find(&stored).Error; err != nil || len(stored) != 2 {
		t.Fatalf("%d messages, %v", len(stored), err)
	}
	if m := stored[0]; m.SenderType != "customer" || !strings.Contains(m.RawData, `"cqa_source": "customer"`) {
		t.Errorf("the customer's message = %s, %s", m.SenderType, m.RawData)
	}
	if m := stored[1]; m.SenderType != "agent" || m.SenderExternalID != staff || !strings.Contains(m.RawData, `"cqa_source": "staff"`) {
		t.Errorf("the staff message = %s by %s, %s", m.SenderType, m.SenderExternalID, m.RawData)
	}

	want := []RecentTurn{{SenderLabel(true), "bot ơi FF399 còn bao nhiêu"}, {"Bot", "Dạ còn 12 cái"}}
	for name, got := range map[string][]RecentTurn{
		"with the message ID": RecentTurnsForSender(ctx, session, "s-2", "giữ 10 cái", staff, 0),
		"by its text":         RecentTurnsForSender(ctx, session, "", "giữ 10 cái", staff, 0),
		"for the agent":       ConversationTurns(ctx, session, "s-2", "giữ 10 cái", staff, false),
	} {
		if !slices.Equal(got, want) {
			t.Errorf("%s: staff's own conversation = %+v", name, got)
		}
	}
	if got := RecentTurnsForSender(ctx, session, "", "?", customer, 0); !slices.Equal(got, []RecentTurn{{"Khách", "Shop cần 10 cái FF399"}}) {
		t.Errorf("the customer's conversation = %+v", got)
	}

	// A session only staff wrote in teaches the group's profile nothing.
	alone := pkg.NewUUID()
	RecordInbound(ctx, turnOf(alone, staff, true), Inbound{MessageID: "s-9", Text: "bot tra giúp em SP458496", SenderName: "Lan", SentAt: start.Add(time.Hour)})
	var inputs []string
	s := &Service{cfg: &config.Config{ChatbotSessionTimeout: 30}, summarize: profileModel(channel.TenantID, &inputs)}
	profiles := func() (n int64) {
		db.DB.Model(&models.ChatCustomerProfile{}).Where("tenant_id = ? AND subject_id = ?", channel.TenantID, group).Count(&n)
		return n
	}
	if err := s.SummarizeSession(ctx, alone); err != nil || len(inputs) != 0 || profiles() != 0 {
		t.Fatalf("a staff session: %d model calls, %d profiles, %v", len(inputs), profiles(), err)
	}
	if err := s.SummarizeSession(ctx, session); err != nil || len(inputs) != 1 {
		t.Fatalf("the customer's session: %d model calls, %v", len(inputs), err)
	}
	for _, line := range []string{"Khách (Khách A): Shop cần 10 cái FF399", "Nhân viên: bot ơi FF399 còn bao nhiêu", "Bot: Dạ còn 12 cái"} {
		if !strings.Contains(inputs[0], line) {
			t.Errorf("the summary does not read %q:\n%s", line, inputs[0])
		}
	}
}

// Staff in their own chat with the bot keep the history they have today.
func TestStaffOwnChatHistoryUnchangedMySQL(t *testing.T) {
	channel := groupStaffChannel(t, "zalo_oa")
	ctx, session := context.Background(), pkg.NewUUID()
	turn := Turn{TenantID: channel.TenantID, ChannelID: channel.ID, SessionID: session, ZaloUserID: "zu-nhanvien", AgentType: "private"}
	RecordInbound(ctx, turn, Inbound{MessageID: "d-1", Text: "giao việc cho Mia", SentAt: time.Now()})
	got := RecentTurns(ctx, session, "", "?", true, 0)
	if !slices.Equal(got, []RecentTurn{{SenderLabel(true), "giao việc cho Mia"}}) {
		t.Fatalf("history = %+v", got)
	}
}

// The gateway imports a personal Zalo group with everybody but the account
// itself as customers. The group's memory tells staff from them.
func TestPersonalGroupMemoryTellsStaffApartMySQL(t *testing.T) {
	channel := groupStaffChannel(t, "personal_zalo_import")
	ctx, start := context.Background(), time.Now().Add(-3*time.Hour).Truncate(time.Second)
	group, staff := "9"+pkg.NewUUID()[:8], pkg.NewUUID()[:18]
	for _, row := range []any{
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: channel.TenantID, ChannelID: channel.ID, ZaloUserID: staff, Name: "Lan", Status: "active"},
		&models.CRMGroup{ID: pkg.NewUUID(), TenantID: channel.TenantID, ChannelID: channel.ID, ZaloGroupID: group, Name: "Shop A", CustomerCode: "KHA"},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	turn := func(at time.Time) models.ChatSession {
		t.Helper()
		TouchPersonalSession(ctx, PersonalTurn{TenantID: channel.TenantID, ChannelID: channel.ID, Source: models.ChatSessionSourcePersonalZalo,
			ThreadType: "group", ThreadID: group, Name: "Shop A", CustomerCode: "KHA", AgentType: "public", At: at})
		var session models.ChatSession
		if err := db.DB.Where("tenant_id = ?", channel.TenantID).Order("started_at DESC").First(&session).Error; err != nil {
			t.Fatal(err)
		}
		return session
	}
	message := func(id, sender, name, text string, at time.Time) channels.SyncedMessage {
		return channels.SyncedMessage{ExternalID: id, SenderType: "customer", SenderName: name, Content: text, SentAt: at,
			RawData: map[string]any{"sender_uid": sender, "thread_id": group}}
	}
	asked, alone := start, start.Add(time.Hour)
	mixed, staffOnly := turn(asked), turn(alone)
	if mixed.ID == staffOnly.ID {
		t.Fatal("the two turns share a session")
	}
	if _, err := engine.NewIngestService().IngestConversationBatch(channel.TenantID, channel.ID, channels.SyncedConversation{
		ExternalID: PersonalConversationExternalID("group", group), ExternalUserID: group, CustomerName: "Shop A", LastMessageAt: alone,
		Metadata: map[string]any{"thread_type": "group"},
	}, []channels.SyncedMessage{
		message("p-1", "khach-1", "Khách A", "Shop cần 10 cái FF399", asked),
		message("p-2", staff, "Lan", "bot giữ 10 cái cho shop nha", asked.Add(time.Minute)),
		message("p-3", staff, "Lan", "bot tra giúp em SP458496", alone),
	}); err != nil {
		t.Fatal(err)
	}

	var inputs []string
	s := &Service{cfg: &config.Config{ChatbotSessionTimeout: 30}, summarize: profileModel(channel.TenantID, &inputs)}
	if err := s.SummarizeSession(ctx, staffOnly.ID); err != nil || len(inputs) != 0 {
		t.Fatalf("a staff session: %d model calls, %v", len(inputs), err)
	}
	if err := db.DB.Take(&staffOnly, "id = ?", staffOnly.ID).Error; err != nil || staffOnly.Status == "open" {
		t.Fatalf("the staff session still waits: %s, %v", staffOnly.Status, err)
	}
	if err := s.SummarizeSession(ctx, mixed.ID); err != nil || len(inputs) != 1 {
		t.Fatalf("the customer's session: %d model calls, %v", len(inputs), err)
	}
	for _, line := range []string{"Khách (Khách A): Shop cần 10 cái FF399", "Nhân viên (Lan): bot giữ 10 cái cho shop nha"} {
		if !strings.Contains(inputs[0], line) {
			t.Errorf("the summary does not read %q:\n%s", line, inputs[0])
		}
	}

	// The session's page shows the same, and the imported rows stay as they are.
	if err := db.DB.Take(&mixed, "id = ?", mixed.ID).Error; err != nil {
		t.Fatal(err)
	}
	shown, err := SessionMessages(ctx, mixed)
	if err != nil || len(shown) != 2 || shown[0].SenderType != "customer" || shown[1].SenderType == "customer" {
		t.Fatalf("shown = %+v, %v", shown, err)
	}
	var stored int64
	if err := db.DB.Model(&models.Message{}).Where("tenant_id = ? AND sender_type = 'customer'", channel.TenantID).Count(&stored).Error; err != nil || stored != 3 {
		t.Fatalf("%d stored customer rows, %v", stored, err)
	}
}
