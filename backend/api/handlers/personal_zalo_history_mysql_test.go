package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// storedChat keeps messages as the gateway's import does.
type storedChat struct {
	t            *testing.T
	tenant       string
	conversation string
}

func newStoredChat(t *testing.T, tenant, channel, threadType, thread string) storedChat {
	t.Helper()
	now := time.Now()
	c := models.Conversation{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, ExternalConversationID: composeImportConversationID(threadType, thread), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.Message{}, &models.Conversation{}, &models.ChatSession{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	return storedChat{t, tenant, c.ID}
}

// add stores a message that sender, or the account itself when it is "", wrote.
func (c storedChat) add(id, sender, kind, content string, at time.Time) {
	c.t.Helper()
	senderType := "customer"
	if sender == "" {
		senderType = "agent"
	}
	raw, _ := json.Marshal(map[string]string{"sender_uid": sender})
	if err := db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: c.tenant, ConversationID: c.conversation, ExternalMessageID: id, SenderType: senderType,
		SenderName: "An", Content: content, ContentType: kind, Attachments: "[]", RawData: string(raw), SentAt: at, CreatedAt: at}).Error; err != nil {
		c.t.Fatal(err)
	}
}

// What the agent reads of a 1:1 chat: the gateway's newest messages, whole from
// what is stored, and the earlier ones of a day; the bot's words as its own;
// nothing that was taken back or said when the chat was with someone else.
func TestPersonalZaloHistoryMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	testRedis(t)
	chatmemory.SetEnabled(true)
	t.Cleanup(func() { chatmemory.SetEnabled(false) })
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "99222", Metadata: "{}", CredentialsEncrypted: []byte("x")}
	if err := db.DB.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Delete(&channel) })
	chat := newStoredChat(t, tenant, channel.ID, "user", "456")
	now := time.Now().Truncate(time.Second)
	ago := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }
	req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel.ID, AccountExternalID: "99222", ThreadType: personalZaloThreadUser,
		ThreadID: "456", SenderID: "456", MessageID: "900", SentAt: now, Text: "màu đen nha"}
	customer := personalZaloERPIdentity{AgentType: agents.TierPublic}
	customer.Customer.ID, customer.Customer.CustomerCode = "c1", "S1"

	prices := "Bảng giá:\n- FF800 1tr9\n- " + strings.Repeat("x", 1500)
	chat.add("100", "456", "text", "hỏi từ hôm kia", ago(25*60))
	chat.add("101", "456", "text", "FF800 còn size L không", ago(20*60))
	chat.add("102", "", "rich", fmt.Sprintf(`{"title":%q}`, prices), ago(20*60-1))
	personalzaloalerts.RememberSaid(t.Context(), req.zaloChat(), prices)
	chat.add("102b", "", "image", "", ago(20*60-1).Add(5*time.Second)) // a picture of the bot's answer
	chat.add("103", "", "text", "Chị giữ hàng cho em nha", ago(400))
	chat.add("103b", "", "image", "", ago(400).Add(5*time.Second)) // staff sent this one
	chat.add("104", "456", "text", "số điện thoại cũ", ago(300))
	chat.add("recall:456:104", "456", "recall", "", ago(299))
	chat.add("105", "456", "image", "photo.jpg", ago(200))
	chat.add("106", "456", "text", "dài "+strings.Repeat("y", 900), ago(50))
	chat.add("900", "456", "text", "màu đen nha", now)
	chat.add("901", "456", "text", "à lấy màu trắng", now.Add(20*time.Second)) // a turn of its own
	req.RecentMessages = []personalZaloRecentMessage{
		{MessageID: "104", SenderID: "456", SenderName: "An", Text: "số điện thoại cũ", SentAt: ago(300)},
		{MessageID: "106", SenderID: "456", SenderName: "An", Text: "dài " + strings.Repeat("y", 400) + "…", SentAt: ago(50)},
		{MessageID: "107", SenderID: "456", SenderName: "An", Text: "chưa kịp lưu", SentAt: ago(1)},
	}
	if got := readPersonalZaloHistory(t.Context(), channel, req, customer); got.Lines != nil || got.Turns != nil {
		t.Fatalf("off = %+v", got)
	}
	req.sharedHistory = true
	speakers := func(turns []chatmemory.RecentTurn) (out []string) {
		for _, turn := range turns {
			out = append(out, fmt.Sprintf("%s %.14q %d", turn.Speaker, turn.Text, len([]rune(turn.Text))))
		}
		return out
	}
	got := readPersonalZaloHistory(t.Context(), channel, req, customer)
	want := []string{
		`Khách "FF800 còn size" 22`, fmt.Sprintf(`Bot %.14q %d`, prices, len([]rune(prices))), `Bot "[ảnh]" 5`, `Nhân viên "Chị giữ hàng c" 23`, `Nhân viên "[ảnh]" 5`,
		`Khách "photo.jpg" 9`, `Khách "dài yyyyyyyyyy" 904`, `Khách "chưa kịp lưu" 12`,
	}
	if !slices.Equal(speakers(got.Turns), want) || !got.Since.Equal(ago(20*60)) {
		t.Fatalf("since %v:\n%s", got.Since, strings.Join(speakers(got.Turns), "\n"))
	}
	// A line that one message brings along does not stand as a line of the chat.
	if len(got.Lines) != len(want)+1 || !strings.Contains(got.Lines[1], " Bot: Bảng giá:\n      - FF800") || !strings.Contains(got.Lines[3], " Nhân viên An: Chị") {
		t.Fatalf("lines = %q", got.Lines)
	}

	// Until an hour ago the chat was with a customer of another code.
	for _, s := range []models.ChatSession{{CustomerCode: "S9", StartedAt: ago(1300), LastActivityAt: ago(100)}, {CustomerCode: "S1", StartedAt: ago(60), LastActivityAt: ago(50)}} {
		s.ID, s.TenantID, s.ChannelID, s.SubjectType, s.SubjectID, s.AgentType, s.Source = pkg.NewUUID(), tenant, channel.ID, "user", "456", "public", models.ChatSessionSourcePersonalZalo
		s.Status, s.Intents, s.Products, s.Issues, s.CreatedAt, s.UpdatedAt = "open", "[]", "[]", "[]", now, now
		if err := db.DB.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
	}
	if got := speakers(readPersonalZaloHistory(t.Context(), channel, req, customer).Turns); !slices.Equal(got, want[6:]) {
		t.Fatalf("after the chat changed hands = %q", got)
	}
	// What CQA stored cannot be read: the agent keeps its own record of the
	// session, and reads what the gateway sent beside it.
	broken, cancel := context.WithCancel(t.Context())
	cancel()
	for name, got := range map[string]personalZaloHistory{"with no answer from the database": readPersonalZaloHistory(broken, channel, req, customer),
		"without chat memory": func() personalZaloHistory {
			chatmemory.SetEnabled(false)
			return readPersonalZaloHistory(t.Context(), channel, req, customer)
		}()} {
		if got.Turns != nil || !got.Since.IsZero() || len(got.Lines) < 2 || !strings.HasSuffix(got.Lines[len(got.Lines)-1], "chưa kịp lưu") {
			t.Fatalf("%s: %d turns, since %v, %d lines", name, len(got.Turns), got.Since, len(got.Lines))
		}
	}

	// A group: the same messages as before, each whole, for the prompt alone.
	group := newStoredChat(t, tenant, channel.ID, "group", "777")
	group.add("201", "456", "text", "đơn "+strings.Repeat("z", 900), ago(5))
	group.add("202", "457", "text", "tin gateway không gửi", ago(4))
	req.ThreadType, req.ThreadID = personalZaloThreadGroup, "777"
	req.RecentMessages = []personalZaloRecentMessage{{MessageID: "201", SenderID: "456", SenderName: "An", Text: "đơn " + strings.Repeat("z", 400) + "…", SentAt: ago(5)}}
	previous := isInternbotGroupStaff
	isInternbotGroupStaff = func(context.Context, models.Channel, string) (bool, error) { return false, nil }
	t.Cleanup(func() { isInternbotGroupStaff = previous })
	inGroup := readPersonalZaloHistory(t.Context(), channel, req, customer)
	if len(inGroup.Lines) != 1 || !strings.HasSuffix(inGroup.Lines[0], "zzz") || inGroup.Turns != nil || !inGroup.Since.IsZero() {
		t.Fatalf("group = %+v", inGroup)
	}
}

// A whole turn: with the switch off the agent reads what it did; with it on,
// what was said in the session before, staff's own words included, once.
func TestPersonalZaloTurnReadsTheSharedHistoryMySQL(t *testing.T) {
	chat := newIdleChat(t, `{"casual_full_agent_turns":5,"session_timeout_minutes":5}`)
	chatmemory.SetEnabled(true)
	t.Cleanup(func() { chatmemory.SetEnabled(false) })
	req := chat.message()
	stored := newStoredChat(t, req.TenantID, req.ChannelID, "user", req.SenderID)
	said := func(text string) agents.RunInput {
		t.Helper()
		if code, reply := chat.send(text, true); code != http.StatusOK || reply == "" {
			t.Fatalf("%q = %d %q", text, code, reply)
		}
		return chat.read
	}
	if in := said("kiểm tra giúp anh mã FF901"); len(in.History) != 0 {
		t.Fatalf("first turn = %+v", in.History)
	}
	stored.add("501", req.SenderID, "text", "kiểm tra giúp anh mã FF901", time.Now().Add(-3*time.Minute))
	stored.add("502", "", "text", "Em kiểm tra rồi ạ.", time.Now().Add(-2*time.Minute))
	stored.add("503", "", "text", "Chị Lan: còn 3 cái nha", time.Now().Add(-time.Minute))
	_ = db.RedisClient.Del(context.Background(), chat.key).Err() // the session closes

	if in := said("lấy 2 cái"); len(in.History) != 0 || strings.Contains(in.SystemPrompt+in.Input, "Chị Lan") {
		t.Fatalf("off, in a new session = %+v", in.History)
	}
	if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: req.TenantID, SettingKey: intake.HistorySetting, ValuePlain: "staff"}).Error; err != nil {
		t.Fatal(err)
	}
	_ = db.RedisClient.Del(context.Background(), chat.key).Err()
	in := said("giao chiều nha")
	want := []chatmemory.RecentTurn{
		{Speaker: chatmemory.SenderLabel(true), Text: "kiểm tra giúp anh mã FF901"}, {Speaker: "Bot", Text: "Em kiểm tra rồi ạ."}, {Speaker: "Nhân viên", Text: "Chị Lan: còn 3 cái nha"},
	}
	if !slices.Equal(in.History, want) || strings.Contains(in.SystemPrompt+in.Input, "Chị Lan") || strings.Contains(in.SystemPrompt+in.Input, "tin_gan_day") {
		t.Fatalf("on = %+v\n%s", in.History, in.SystemPrompt)
	}
}

// Internbot answers a staff member from the same history: long messages whole,
// the bot's own words apart from what a person typed.
func TestInternbotReadsTheSharedHistoryMySQL(t *testing.T) {
	chat := newIdleChat(t, `{}`)
	chatmemory.SetEnabled(true)
	t.Cleanup(func() { chatmemory.SetEnabled(false) })
	req := chat.message()
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", req.ChannelID).Updates(map[string]any{"personal_zalo_auto_reply_enabled": false,
		"metadata": `{"chatbot_mode":"internbot","internbot_enabled":true,"internbot_config_version":"1","internbot_activated_at":"2026-01-01T00:00:00Z","supervisor_group_id":"777","internbot_supervisor_account_id":"` + req.AccountExternalID + `"}`}).Error; err != nil {
		t.Fatal(err)
	}
	roster := models.PersonalZaloInternbotRoster{ChannelID: req.ChannelID, AccountExternalID: req.AccountExternalID, CapturedAt: time.Now(), Groups: `[{"id":"777","name":"Giám sát"}]`}
	if err := db.DB.Create(&roster).Error; err != nil {
		t.Fatal(err)
	}
	stored := newStoredChat(t, req.TenantID, req.ChannelID, "user", req.SenderID)
	prompt := func(text string) string {
		t.Helper()
		if code, reply := chat.send(text, true); code != http.StatusOK || reply == "" {
			t.Fatalf("%q = %d %q", text, code, reply)
		}
		return chat.read.SystemPrompt + chat.read.Input
	}
	prompt("kiểm tra giúp anh mã FF901")
	stored.add("501", req.SenderID, "text", "kiểm tra giúp anh mã FF901 "+strings.Repeat("x", 900)+" giao quận 7", time.Now().Add(-20*time.Hour))
	stored.add("502", "", "text", "Em kiểm tra rồi ạ.", time.Now().Add(-19*time.Hour))
	stored.add("503", "", "text", "Chị Lan: còn 3 cái nha", time.Now().Add(-18*time.Hour))
	if got := prompt("lấy 2 cái"); strings.Contains(got, "Chị Lan") {
		t.Fatalf("off: %s", got)
	}
	if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: req.TenantID, SettingKey: intake.HistorySetting, ValuePlain: "staff"}).Error; err != nil {
		t.Fatal(err)
	}
	got := prompt("giao chiều nha")
	for _, want := range []string{"giao quận 7", "Bot: Em kiểm tra rồi ạ.", "Nhân viên An: Chị Lan: còn 3 cái nha"} {
		if strings.Count(got, want) != 1 {
			t.Errorf("%q is in the prompt %d times:\n%s", want, strings.Count(got, want), got)
		}
	}
}
