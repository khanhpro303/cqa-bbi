package handlers

import (
	"bytes"
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestInternbotConversationShowsTheRealThread(t *testing.T) {
	withoutTenantPrompts(t)
	saved := isInternbotGroupStaff
	isInternbotGroupStaff = func(_ context.Context, _ models.Channel, senderID string) (bool, error) {
		return senderID == "30003", nil
	}
	t.Cleanup(func() { isInternbotGroupStaff = saved })

	now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }
	direct := personalZaloChatbotRequest{TenantID: "t", AccountExternalID: "10001", ThreadType: personalZaloThreadUser,
		ThreadID: "20002", SenderID: "20002", MessageID: "m9", SentAt: now, Text: "lấy 2 cái nhé",
		RecentMessages: []personalZaloRecentMessage{
			{MessageID: "m0", SenderID: "20002", SenderName: "An", Text: "tin hôm qua", SentAt: at(7 * 60)},
			{MessageID: "m1", SenderID: "20002", SenderName: "An", Text: "Mũ FF399 size L còn không?", SentAt: at(10)},
			{MessageID: "m2", SenderID: "10001", SenderName: "Shop", FromAccount: true, Text: "Dạ còn ạ, giá 1.200.000đ", SentAt: at(8)},
			{MessageID: "m3", SenderID: "20002", SenderName: "An", Text: "   ", SentAt: at(5)},
			{MessageID: "m9", SenderID: "20002", SenderName: "An", Text: "lấy 2 cái nhé", SentAt: now},
		}}
	got := internbotConversationLines(context.Background(), models.Channel{}, direct)
	want := []string{
		"14:50 Khách An: Mũ FF399 size L còn không?",
		"14:52 Nhân viên Shop: Dạ còn ạ, giá 1.200.000đ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	prompt := internbotConversation(direct.TenantID, engine.PromptPZInternbotRecent, got)
	if !strings.Contains(prompt, "<doan_chat_gan_day>\n"+strings.Join(want, "\n")+"\n</doan_chat_gan_day>") ||
		!strings.Contains(prompt, "về đúng đối tượng và thời điểm trong tin đó") ||
		!strings.Contains(prompt, "dùng công cụ được phép để kiểm tra yêu cầu mới") {
		t.Fatalf("prompt:\n%s", prompt)
	}
	// The same chat with staff: their lines are not a customer's, on this
	// turn's line as in the history.
	staffTurn := direct
	staffTurn.staffSender = true
	if lines := internbotConversationLines(context.Background(), models.Channel{}, staffTurn); len(lines) != 2 || !strings.HasPrefix(lines[0], "14:50 Người nhắn (nhân viên) An: ") {
		t.Fatalf("staff lines = %q", lines)
	}
	if got, customer := personalZaloCurrentSpeaker(staffTurn, false), personalZaloCurrentSpeaker(direct, false); !strings.Contains(got, "(nhân viên)") || !strings.Contains(customer, "(khách)") {
		t.Fatalf("speakers = %q, %q", got, customer)
	}
	if rule := personalZaloSenderRule(context.Background(), staffTurn, personalZaloERPIdentity{}); !strings.Contains(rule, "nhân viên") {
		t.Fatalf("staff classifier rule = %q", rule)
	}
	if rule := personalZaloSenderRule(context.Background(), direct, personalZaloERPIdentity{}); rule != "" {
		t.Fatalf("customer classifier rule = %q", rule)
	}
	direct.RecentMessages[1].SenderName = "An & Bình"
	direct.RecentMessages[1].Text = "Giá của mẫu <L>?"
	prompt = internbotConversation(direct.TenantID, engine.PromptPZInternbotRecent, internbotConversationLines(context.Background(), models.Channel{}, direct))
	if !strings.Contains(prompt, "Khách An &amp; Bình: Giá của mẫu &lt;L&gt;?") {
		t.Fatalf("prompt must escape chat text and names:\n%s", prompt)
	}

	// In a group, linked staff are marked as staff, other members as customers.
	group := direct
	group.ThreadType, group.ThreadID = personalZaloThreadGroup, "90009"
	group.RecentMessages = []personalZaloRecentMessage{
		{MessageID: "g1", SenderID: "20002", SenderName: "An", Text: "đơn hôm qua giao chưa?", SentAt: at(3)},
		{MessageID: "g2", SenderID: "30003", SenderName: "Bình", Text: "Dạ chiều nay giao ạ", SentAt: at(2)},
	}
	got = internbotConversationLines(context.Background(), models.Channel{}, group)
	if len(got) != 2 || !strings.HasSuffix(got[0], "Khách An: đơn hôm qua giao chưa?") || !strings.HasSuffix(got[1], "Nhân viên Bình: Dạ chiều nay giao ạ") {
		t.Fatalf("group lines = %q", got)
	}

	// No thread, no prompt.
	direct.RecentMessages = nil
	if internbotConversation(direct.TenantID, engine.PromptPZInternbotRecent, internbotConversationLines(context.Background(), models.Channel{}, direct)) != "" {
		t.Fatal("prompt without a thread")
	}
}

func TestPersonalZaloRequestAcceptsRecentMessages(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"schema_version":"personal-zalo-internbot-v1","request_id":"r","tenant_id":"t","channel_id":"c","account_external_id":"1",
		"thread_id":"2","message_id":"3","sent_at":"2026-11-30T08:00:00Z","text":"hi",
		"recent_messages":[{"message_id":"1","sender_id":"2","sender_name":"An","from_account":false,"text":"giá?","sent_at":"2026-11-30T07:59:00Z"}]}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	var req personalZaloChatbotRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.RecentMessages) != 1 || req.RecentMessages[0].Text != "giá?" {
		t.Fatalf("bind: %v %+v", err, req.RecentMessages)
	}
	tooLong := strings.Replace(body, `"giá?"`, `"`+strings.Repeat("a", 2001)+`"`, 1)
	c.Request = httptest.NewRequest("POST", "/", bytes.NewBufferString(tooLong))
	c.Request.Header.Set("Content-Type", "application/json")
	if err := c.ShouldBindJSON(&personalZaloChatbotRequest{}); err == nil {
		t.Fatal("an over-long recent message was accepted")
	}
}
