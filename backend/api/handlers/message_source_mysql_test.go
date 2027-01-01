package handlers

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

// messageSourceLong is as long as what the bot wrote when a staff member quoted
// it and asked to have it sent: more than a quote shows and than one answer
// can read back.
var messageSourceLong = "Dạ em gửi tiêu chuẩn mũ bảo hiểm ạ:\n\n" + strings.Repeat("- Mũ đạt chuẩn va đập ở nhiều tốc độ.\n", 45) + "\nAnh cần thêm gì cứ nhắn em nhé!"

// testCustomerMessageSources: a staff member quotes a message in their own chat
// and has it sent: the original goes, whole, whatever its length, and only from
// that chat. It runs in TestCustomerMessageChatMySQL.
func testCustomerMessageSources(t *testing.T, channel string) {
	setDongNghiepFixtureEnv(t)
	f := newDongNghiepFixture(t, channel)
	call := f.internalGroupCalls(t)
	later := showCustomerEmails(t, f.tenant)
	outgoing := useMessagesPage(t, &config.Config{EncryptionKey: dongNghiepFixtureKey}, f.tenant)
	anh, lan, huy := messagesPageChat(t, f.tenant, f.channel.ID, "Lê Tuấn Anh"), messagesPageChat(t, f.tenant, f.channel.ID, "Chị Lan"), messagesPageChat(t, f.tenant, f.channel.ID, "Anh Huy")
	prefix := ""
	if channel == "personal_zalo_import" {
		prefix = "user:"
	}
	chatOf := func(sender string) string {
		at, id := time.Now().UTC(), pkg.NewUUID()
		if err := db.DB.Create(&models.Conversation{ID: id, TenantID: f.tenant, ChannelID: f.channel.ID, ExternalConversationID: prefix + sender, CustomerName: sender, Metadata: "{}", LastMessageAt: &at}).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine, mias := chatOf(dongNghiepFixtureManager), chatOf(dongNghiepFixtureMia)
	says := func(chat, id, who, kind, text, raw string, ago time.Duration) {
		t.Helper()
		at := time.Now().UTC().Add(-ago)
		if err := db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: f.tenant, ConversationID: chat, ExternalMessageID: id, SenderType: who, Content: text, ContentType: kind,
			Attachments: "[]", RawData: raw, SentAt: at, CreatedAt: at}).Error; err != nil {
			t.Fatal(err)
		}
	}
	says(mine, "7001", "agent", "text", messageSourceLong, "{}", 30*time.Minute)
	says(mine, "7002", "agent", "image", `{"title":"Mũ đen"}`, "{}", 20*time.Minute)
	says(mine, "7003", "agent", "text", "Bảng giá tháng 1: FF901 1.650.000", "{}", 15*time.Minute)
	says(mine, "7004", "customer", "text", "em gửi tin này cho anh Tuấn Anh nha", `{"zalo_reply":{"message_id":"7001"}}`, 10*time.Minute)
	says(mine, "7005", "agent", "text", "Tin đã xóa", `{"deleted":true}`, 9*time.Minute)
	says(mias, "8001", "agent", "text", "Riêng của Mia: lương tháng 12", "{}", 5*time.Minute)

	must := func(args map[string]any) map[string]any {
		t.Helper()
		body, failed := call(f.chat(dongNghiepFixtureManager), agents.ToolMessageCustomer, args)
		if failed {
			t.Fatalf("%v = %v", args, body)
		}
		return body
	}
	refused := func(args map[string]any, reason string) {
		t.Helper()
		if body, failed := call(f.chat(dongNghiepFixtureManager), agents.ToolMessageCustomer, args); !failed || !strings.Contains(fmt.Sprint(body["message"]), reason) {
			t.Errorf("%v = %v, want %q", args, body, reason)
		}
	}
	draft := func(conversation, source string, more map[string]any) map[string]any {
		args := map[string]any{"action": "draft", "conversation_id": conversation, "source_id": source}
		for key, value := range more {
			args[key] = value
		}
		return args
	}
	readBack := func(id any) string {
		t.Helper()
		var row models.CustomerEmail
		if err := db.DB.Take(&row, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		if size := personalZaloUTF16Len(row.ReadBack); size > workers.CustomerEmailTextLimit {
			t.Errorf("the read back is %d long", size)
		}
		return row.ReadBack
	}

	// What they quoted before is still there to be named in a later message, and
	// first; what cannot be sent on, and the chats of others, are not.
	sources, _ := must(map[string]any{"action": "find", "query": "Tuấn Anh"})["sources"].([]any)
	var ids []string
	for _, source := range sources {
		ids = append(ids, fmt.Sprint(source.(map[string]any)["source_id"]))
	}
	if strings.Join(ids, " ") != "7001 7004 7003" {
		t.Fatalf("sources = %v", sources)
	}
	if first := sources[0].(map[string]any); first["quoted"] != true || first["by"] != "bot" || first["length"] != float64(len([]rune(messageSourceLong))) || !strings.HasPrefix(fmt.Sprint(first["opening"]), "Dạ em gửi tiêu chuẩn") || len([]rune(fmt.Sprint(first["opening"]))) > 120 {
		t.Errorf("the quoted one = %v", first)
	}

	for source, reason := range map[string]string{"7002": "chưa gửi được file hay ảnh", "7005": "đã bị thu hồi hoặc xóa", "8001": "không thấy tin nào", "9999": "không thấy tin nào"} {
		refused(draft(anh, source, nil), reason)
	}
	refused(draft(anh, "7001", map[string]any{"text": "Gửi anh: " + messageSourceLong[:200]}), "chứa lại lời của tin gốc")

	// The request itself is never what to send, a message it quotes is, however
	// lately they wrote it.
	says(mine, "7008", "customer", "text", "FF902 1.750.000", "{}", -2*time.Second)
	refused(draft(anh, "7008", nil), "chính tin đang nhờ gửi")
	says(mine, "7009", "customer", "text", "gửi tin này cho anh Tuấn Anh", `{"zalo_reply":{"message_id":"7008"}}`, -3*time.Second)
	must(map[string]any{"action": "discard", "draft_id": must(draft(anh, "7008", nil))["draft_id"]})

	// A short one shows whole, with what they want said before it.
	id := must(draft(anh, "7003", map[string]any{"text": "Em gửi anh ạ"}))["draft_id"]
	if text := readBack(id); !strings.Contains(text, "\n\nEm gửi anh ạ\n\nBảng giá tháng 1: FF901 1.650.000\n\n") {
		t.Errorf("read back:\n%s", text)
	}
	must(map[string]any{"action": "discard", "draft_id": id})

	// A long one is agreed to by its start, its end and its length, at the time
	// asked; the recipient gets every word of it.
	when := time.Now().Add(3 * time.Hour).In(tenantLocation(f.tenant))
	body := must(draft(anh, "7001", map[string]any{"send_at": when.Format("2006-01-02 15:04")}))
	id = body["draft_id"]
	if from, _ := body["source"].(map[string]any); from["by"] != "bot" || from["length"] != float64(len([]rune(messageSourceLong))) {
		t.Errorf("the bot may say which one it is: %v", body)
	}
	for _, want := range []string{"Tới: Lê Tuấn Anh", "Giờ gửi: " + when.Format("15:04 02/01/2006"), fmt.Sprintf("Tin dài %d ký tự", len([]rune(messageSourceLong))), "Dạ em gửi tiêu chuẩn mũ bảo hiểm ạ:", "[… lược ", "Anh cần thêm gì cứ nhắn em nhé!", "đồng ý gửi tin này không?"} {
		if text := readBack(id); !strings.Contains(text, want) {
			t.Errorf("the person does not read %q:\n%s", want, text)
		}
	}
	later(time.Minute)
	if body := must(map[string]any{"action": "send", "draft_id": id}); body["status"] != models.WorkNoticeSent {
		t.Fatalf("send = %v", body)
	}
	rows := outgoing()
	if len(rows) != 1 || rows[0].Text != messageSourceLong || rows[0].ConversationID != anh || rows[0].Status != inbox.Scheduled {
		t.Fatalf("scheduled = %+v", rows)
	}

	// Quoting what the app showed for a yes means what it would send; a card of
	// something else is not for others.
	says(mine, "7006", "agent", "text", "Em soạn rồi ạ.\n\n"+readBack(id), "{}", time.Minute)
	says(mine, "7007", "agent", "text", "🗑 HỦY TIN ĐÃ HẸN, CHƯA HỦY\nTới: Anh Huy", "{}", time.Minute)
	refused(draft(lan, "7007", nil), "bản chờ duyệt")
	id = must(draft(lan, "7006", nil))["draft_id"]
	var shown models.CustomerEmail
	if err := db.DB.Take(&shown, "id = ?", id).Error; err != nil || shown.Body != messageSourceLong {
		t.Errorf("what it would send = %q, %v", shown.Body, err)
	}
	must(map[string]any{"action": "discard", "draft_id": id})

	// The same one to several people: its words show once, and each may be agreed
	// to.
	to := func(people ...string) (turn *engine.GroupPermissionContext, ids []any) {
		t.Helper()
		turn = f.chat(dongNghiepFixtureManager)
		for _, conversation := range people {
			body, failed := call(turn, agents.ToolMessageCustomer, draft(conversation, "7001", nil))
			if failed {
				t.Fatalf("to several of them = %v", body)
			}
			ids = append(ids, body["draft_id"])
		}
		return turn, ids
	}
	// Without the one that shows the words nobody reads what the others say.
	turn, _ := to(anh, lan)
	if body, failed := call(turn, agents.ToolMessageCustomer, map[string]any{"action": "draft", "conversation_id": anh, "text": "Em gọi anh sau ạ"}); failed || !strings.Contains(fmt.Sprint(body["dropped_not_sent"]), "Chị Lan") {
		t.Errorf("other words for the first = %v", body)
	}
	_, several := to(anh, lan)
	if body := must(map[string]any{"action": "discard", "draft_id": several[0]}); !strings.Contains(fmt.Sprint(body["dropped_not_sent"]), "Chị Lan") {
		t.Errorf("discard = %v", body)
	}
	_, several = to(anh, lan, huy)
	total := 0
	for i, want := range []string{"Dạ em gửi tiêu chuẩn mũ bảo hiểm ạ:", "giống hệt tin tới Lê Tuấn Anh", "giống hệt tin tới Lê Tuấn Anh"} {
		text := readBack(several[i])
		total += personalZaloUTF16Len(workers.CustomerEmailGap + text)
		if !strings.Contains(text, want) {
			t.Errorf("number %d:\n%s", i, text)
		}
	}
	if total > workers.CustomerEmailTextLimit {
		t.Errorf("one answer cannot show all three: %d", total)
	}
	later(time.Minute)
	for _, id := range several {
		if body := must(map[string]any{"action": "send", "draft_id": id}); body["status"] != models.WorkNoticeSent {
			t.Errorf("send = %v", body)
		}
	}
	if rows = outgoing(); len(rows) != 4 || rows[1].Text != messageSourceLong || rows[3].Text != messageSourceLong {
		t.Fatalf("outgoing = %+v", rows)
	}

	// Long as it is, it can be put off and cancelled here too.
	when = when.Add(time.Hour)
	moved := must(map[string]any{"action": "draft", "replaces": rows[0].ID, "send_at": when.Format("2006-01-02 15:04")})["draft_id"]
	if text := readBack(moved); !strings.Contains(text, "[… lược ") || !strings.Contains(text, when.Format("15:04 02/01/2006")) {
		t.Errorf("put off:\n%s", text)
	}
	if text := readBack(must(map[string]any{"action": "cancel", "scheduled_id": rows[0].ID})["draft_id"]); !strings.Contains(text, "HỦY TIN ĐÃ HẸN") || !strings.Contains(text, "[… lược ") {
		t.Errorf("cancel:\n%s", text)
	}

	if channel != "personal_zalo_import" {
		return
	}
	// Taken back on personal Zalo after it was quoted.
	says(mine, "recall:"+dongNghiepFixtureManager+":7003", "system", "rich", `{"globalMsgId":7003}`, "{}", time.Minute) // as the gateway stores it
	refused(draft(anh, "7003", nil), "đã bị thu hồi hoặc xóa")
	if text := fmt.Sprint(must(map[string]any{"action": "find", "query": "Tuấn Anh"})["sources"]); strings.Contains(text, "7003") {
		t.Errorf("sources after the recall = %s", text)
	}
}

// In the app the member has an answer, or what they quoted on Telegram, sent on
// without the model writing it again.
func TestAppChatSendsAMessageOnMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	given, shown := f.at(9 * time.Hour)
	chat, answer, _ := lan.ask(gin.H{"text": "Tiêu chuẩn mũ là gì?"}, func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		return appChatSays("**Tiêu chuẩn mũ**\n\n- Va đập\n- Kính"), nil
	})
	id := answer["id"].(string)
	const words = "Tiêu chuẩn mũ\n\n- Va đập\n- Kính"

	var got string
	lan.ask(gin.H{"chat_id": chat, "text": "gửi câu trên cho anh Huy"}, toolOnce(&got, agents.ToolAppFind, gin.H{"module": "conversations", "query": "Huy"}))
	if !strings.Contains(got, `"source_id":"`+id+`"`) || !strings.Contains(got, "sources_note") || strings.Contains(got, "gửi câu trên cho anh Huy") {
		t.Errorf("found = %s", got)
	}
	_, _, cards := lan.ask(gin.H{"chat_id": chat, "text": "9h sáng mai gửi câu đó cho anh Huy"}, toolOnce(&got, agents.ToolAppDo,
		gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"source_id":%q,"send_at":%q}`, id, given)}))
	if len(cards) != 1 || cardField(cards[0], "text") != words || cardField(cards[0], "send_at") != shown || cardField(cards[0], "source_id") != "" {
		t.Fatalf("cards = %v, the tool said %s", cards, got)
	}
	if status, result := lan.confirm(cards[0]); status != "done" {
		t.Fatalf("confirmed: %s %s", status, result)
	}
	if rows := f.rows(inbox.Scheduled); len(rows) != 1 || rows[0].Text != words {
		t.Fatalf("scheduled = %+v", rows)
	}

	// Not from another chat, and not longer than the conversation takes.
	if card, said := lan.prepare("message_send", f.huy, gin.H{"source_id": id}); card != nil || !strings.Contains(said, "không thấy tin nào") {
		t.Errorf("from another chat = %v, %s", card, said)
	}
	if card, said := lan.prepare("message_send", f.huy, gin.H{"text": strings.Repeat("ấ", 2001)}); card != nil || !strings.Contains(said, "tối đa 2000 ký tự") {
		t.Errorf("too long = %v, %s", card, said)
	}

	// Opened on a customer's message: that one is "tin này".
	long := strings.Repeat("Mũ bị xước ở vành. ", 90) + "Hết."
	anchor := f.says(t, f.nhom, "customer", 3, long)
	_, _, cards = lan.ask(gin.H{"text": "gửi tin này cho anh Huy", "conversation_id": f.nhom, "anchor_message_id": anchor}, toolOnce(&got, agents.ToolAppDo,
		gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"source_id":%q}`, anchor)}))
	if len(cards) != 1 || cardField(cards[0], "text") != long {
		t.Errorf("cards = %v, the tool said %s", cards, got)
	}
	// The customer took it back since, which personal Zalo keeps beside it.
	if err := db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: f.tenant, ConversationID: f.nhom, ExternalMessageID: "recall:84:x-" + anchor, SenderType: "customer", Content: "{}",
		ContentType: "rich", Attachments: "[]", RawData: "{}", SentAt: time.Now(), CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	_, _, cards = lan.ask(gin.H{"text": "gửi tin này cho anh Huy", "conversation_id": f.nhom, "anchor_message_id": anchor}, toolOnce(&got, agents.ToolAppDo,
		gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"source_id":%q}`, anchor)}))
	if len(cards) != 0 || !strings.Contains(got, "đã bị thu hồi hoặc xóa") {
		t.Errorf("after the recall: cards = %v, the tool said %s", cards, got)
	}
}

func TestAppChatTelegramSendsAMessageOnMySQL(t *testing.T) {
	f := newSendLater(t)
	s := newTelegramStub(t, f.appChatFixture)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw","app_chat_telegram":"rw"}`)
	token := telegramToken(0)
	s.connect(lan, token, 11)
	var got, asked string
	f.model = func(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		switch last := req.Messages[len(req.Messages)-1]; {
		case last.Role != "tool":
			asked = last.Text
			return appChatCalls(agents.ToolAppFind, gin.H{"module": "conversations", "query": "Huy"}), nil
		case strings.Contains(last.Text, `"sources"`):
			_, rest, _ := strings.Cut(last.Text, `"source_id":"`)
			id, _, _ := strings.Cut(rest, `"`)
			return appChatCalls(agents.ToolAppDo, gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"source_id":%q}`, id)}), nil
		default:
			got = last.Text
			return appChatSays("Xong."), nil
		}
	}
	s.deliver(token, telegramWrites(11, gin.H{"text": "gửi tin này cho anh Huy", "reply_to_message": gin.H{"message_id": 5, "text": messageSourceLong, "chat": gin.H{"id": 11}}}))
	sent := s.sent()
	if !strings.Contains(asked, "Anh cần thêm gì cứ nhắn em nhé!") {
		t.Errorf("the assistant read only %q", asked)
	}
	if len(sent) < 2 || len(sent[len(sent)-1].buttons()) == 0 {
		t.Fatalf("sent %v, the tool said %s", sent, got)
	}
	s.deliver(token, telegramPresses(11, sent[len(sent)-1].buttons()[0][1]))
	s.sent()
	var rows []models.InboxOutgoing
	if err := db.DB.Where("tenant_id = ?", f.tenant).Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].Text != messageSourceLong {
		t.Errorf("outgoing = %+v, %v", rows, err)
	}
}
