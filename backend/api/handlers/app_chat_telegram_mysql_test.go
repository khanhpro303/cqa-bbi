package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/telegrambot"
)

const telegramGrant = `{"crm":"r","app_chat_telegram":"rw"}`

// telegramStub is Telegram: it knows some bots and keeps what is called.
type telegramStub struct {
	*testing.T
	f  *appChatFixture
	mu sync.Mutex
	// bots are the known tokens with the number of the bot; hooks their webhooks.
	bots  map[string]int64
	hooks map[string]string
	files map[string][]byte
	calls []telegramCall
	// refuse answers a method with an error in place of the stub.
	refuse map[string]telegrambot.Error
	update int64
}

type telegramCall struct {
	token, method string
	args          map[string]any
}

func (c telegramCall) text() string {
	if rich, ok := c.args["rich_message"].(map[string]any); ok {
		return fmt.Sprint(rich["html"])
	}
	return fmt.Sprint(c.args["text"])
}

// buttons are the labels and data of the buttons, in order.
func (c telegramCall) buttons() (all [][2]string) {
	markup, _ := c.args["reply_markup"].(map[string]any)
	rows, _ := markup["inline_keyboard"].([]any)
	for _, row := range rows {
		for _, b := range row.([]any) {
			button := b.(map[string]any)
			data := button["callback_data"]
			if data == nil {
				data = button["url"]
			}
			all = append(all, [2]string{fmt.Sprint(button["text"]), fmt.Sprint(data)})
		}
	}
	return all
}

func telegramToken(n int) string {
	return fmt.Sprintf("81234567%02d:AAH_abcdefghijklmnopqrstuvwxyz-12345", n)
}

func newTelegramStub(t *testing.T, f *appChatFixture) *telegramStub {
	t.Helper()
	s := &telegramStub{T: t, f: f, bots: map[string]int64{}, hooks: map[string]string{}, files: map[string][]byte{}, refuse: map[string]telegrambot.Error{}}
	base := time.Now().UnixNano() / 1000 // the test database may hold bots of other runs
	for i := range 4 {
		s.bots[telegramToken(i)] = base + int64(i)
	}
	server := httptest.NewServer(http.HandlerFunc(s.serve))
	before := telegrambot.API
	telegrambot.API = server.URL
	t.Setenv("APP_URL", "https://cqa.example")
	f.api.telegram.settle, f.api.telegram.pace = 50*time.Millisecond, 0
	t.Cleanup(func() {
		s.idle()
		server.Close()
		telegrambot.API = before
	})
	return s
}

func (s *telegramStub) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := func(e telegrambot.Error) {
		w.WriteHeader(e.Code)
		_ = json.NewEncoder(w).Encode(gin.H{"ok": false, "error_code": e.Code, "description": e.Description, "parameters": gin.H{"retry_after": int(e.RetryAfter / time.Second)}})
	}
	if path, ok := strings.CutPrefix(r.URL.Path, "/file/bot"); ok {
		_, file, _ := strings.Cut(path, "/")
		_, _ = w.Write(s.files[file])
		return
	}
	token, method, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
	id, known := s.bots[token]
	if !known {
		fail(telegrambot.Error{Code: 401, Description: "Unauthorized"})
		return
	}
	args := map[string]any{}
	_ = json.NewDecoder(r.Body).Decode(&args)
	s.calls = append(s.calls, telegramCall{token, method, args})
	if e, ok := s.refuse[method]; ok {
		fail(e)
		return
	}
	var result any = true
	switch method {
	case "getMe":
		result = gin.H{"id": id, "is_bot": true, "first_name": "Trợ lý", "username": fmt.Sprintf("cqa_%d_bot", id)}
	case "getWebhookInfo":
		result = gin.H{"url": s.hooks[token]}
	case "setWebhook":
		s.hooks[token] = fmt.Sprint(args["url"])
	case "deleteWebhook":
		delete(s.hooks, token)
	case "getFile":
		result = gin.H{"file_path": args["file_id"], "file_size": len(s.files[fmt.Sprint(args["file_id"])])}
	case "sendMessage", "sendRichMessage":
		result = gin.H{"message_id": len(s.calls)}
	}
	_ = json.NewEncoder(w).Encode(gin.H{"ok": true, "result": result})
}

// sent are the messages the bots sent or changed since the last call, once
// nothing is being worked on.
func (s *telegramStub) sent() []telegramCall {
	s.Helper()
	s.idle()
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := s.calls
	s.calls = nil
	return slices.DeleteFunc(calls, func(c telegramCall) bool {
		return c.method != "sendMessage" && c.method != "sendRichMessage" && c.method != "editMessageText"
	})
}

func (s *telegramStub) idle() {
	s.Helper()
	t := s.f.api.telegram
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		t.mu.Lock()
		busy := len(t.working)
		t.mu.Unlock()
		if busy == 0 && len(t.asides) == 0 {
			return
		}
	}
	s.Error("the bots are still at work")
}

// one is the only message sent, as text.
func (s *telegramStub) one() telegramCall {
	s.Helper()
	sent := s.sent()
	if len(sent) != 1 {
		s.Fatalf("sent = %v", sent)
	}
	return sent[0]
}

// deliver brings an update to the webhook of a bot, and returns the answer.
func (s *telegramStub) deliver(token string, update gin.H) map[string]any {
	s.Helper()
	s.mu.Lock()
	hook := s.hooks[token]
	if update["update_id"] == nil {
		s.update++
		update["update_id"] = s.update
	}
	s.mu.Unlock()
	_, hook, _ = strings.Cut(hook, telegramHookPath)
	code, out := s.post(hook, s.f.api.telegramSecret(hook), update)
	if code != http.StatusOK {
		s.Fatalf("the webhook = %d %v", code, out)
	}
	return out
}

func (s *telegramStub) post(hook, secret string, update gin.H) (int, map[string]any) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST(telegramHookPath+":hook", s.f.api.TelegramWebhook)
	payload, _ := json.Marshal(update)
	request := httptest.NewRequest(http.MethodPost, telegramHookPath+hook, bytes.NewReader(payload))
	request.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, request)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func telegramWrites(from int64, message gin.H) gin.H {
	message["message_id"], message["chat"] = 7, gin.H{"id": from, "type": "private"}
	message["from"] = gin.H{"id": from, "first_name": "Lan", "username": "lan"}
	return gin.H{"message": message}
}

func telegramPresses(from int64, data string) gin.H {
	return gin.H{"callback_query": gin.H{"id": "c1", "from": gin.H{"id": from}, "data": data, "message": gin.H{"message_id": 9, "chat": gin.H{"id": from, "type": "private"}}}}
}

// connect gives the member the bot of a token, opened by an account.
func (s *telegramStub) connect(m *appChatMember, token string, account int64) {
	s.Helper()
	bot := m.must(http.MethodPost, "/telegram", gin.H{"token": token}, http.StatusOK)["bot"].(map[string]any)
	_, code, _ := strings.Cut(bot["link"].(string), "?start=")
	if out := s.deliver(token, telegramWrites(account, gin.H{"text": "/start " + code})); !strings.Contains(fmt.Sprint(out["text"]), "Chào") {
		s.Fatalf("opened with the link: %v", out)
	}
	s.sent()
}

func telegramSays(text string) appChatModelStub {
	return func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) { return appChatSays(text), nil }
}

func TestAppChatTelegramConnectMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	s := newTelegramStub(t, f)
	lan, minh := f.member(t, "Lan", "member", telegramGrant), f.member(t, "Minh", "member", telegramGrant)
	for _, role := range []string{"member", "admin"} { // the owner grants it to each, admins too
		guest := f.member(t, "Khách", role, `{"crm":"r"}`)
		if out := guest.must(http.MethodPost, "/telegram", gin.H{"token": telegramToken(0)}, http.StatusForbidden); out["error"] != "telegram_not_allowed" {
			t.Errorf("%s without the right: %v", role, out)
		}
		if out := guest.must(http.MethodGet, "/telegram", nil, http.StatusOK); out["allowed"] != false || out["bot"] != nil {
			t.Errorf("%s without the right: %v", role, out)
		}
		if about := guest.must(http.MethodGet, "", nil, http.StatusOK); about["telegram"] != false {
			t.Errorf("%s is shown the way to Telegram", role)
		}
	}
	if about := lan.must(http.MethodGet, "", nil, http.StatusOK); about["telegram"] != true {
		t.Error("the way to Telegram is not shown")
	}
	for token, want := range map[string]string{"abc": "telegram_token", telegramToken(77): "telegram_token"} {
		if out := lan.must(http.MethodPost, "/telegram", gin.H{"token": token}, http.StatusBadRequest); out["error"] != want {
			t.Errorf("%s: %v", token, out)
		}
	}
	s.hooks[telegramToken(3)] = "https://other.example/hook"
	if out := lan.must(http.MethodPost, "/telegram", gin.H{"token": telegramToken(3)}, http.StatusConflict); out["error"] != "telegram_bot_used" || s.hooks[telegramToken(3)] != "https://other.example/hook" {
		t.Errorf("a bot at work elsewhere: %v", out)
	}
	t.Setenv("APP_URL", "http://localhost")
	if out := lan.must(http.MethodPost, "/telegram", gin.H{"token": telegramToken(0)}, http.StatusConflict); out["error"] != "telegram_address" {
		t.Errorf("without https: %v", out)
	}
	t.Setenv("APP_URL", "https://cqa.example")

	// The whole message of @BotFather will do. Waiting, the bot tells nobody anything.
	out := lan.must(http.MethodPost, "/telegram", gin.H{"token": "Use this token:\n" + telegramToken(0) + "\nKeep it safe"}, http.StatusOK)
	bot := out["bot"].(map[string]any)
	if bot["paired"] != false || !strings.HasPrefix(s.hooks[telegramToken(0)], "https://cqa.example/api/v1/webhooks/telegram/") || strings.Contains(fmt.Sprint(out), "AAH_") {
		t.Fatalf("connected = %v, hooks %v", out, s.hooks)
	}
	var row models.AppChatTelegram
	if db.DB.Where("user_id = ?", lan.id).Take(&row); strings.Contains(row.Token, "AAH_") {
		t.Error("the token is stored as it is")
	}
	if out := minh.must(http.MethodPost, "/telegram", gin.H{"token": telegramToken(0)}, http.StatusConflict); out["error"] != "telegram_bot_taken" {
		t.Errorf("a colleague's bot: %v", out)
	}
	for _, text := range []string{"Doanh thu hôm nay?", "/start", "/start " + strings.Repeat("0", 32)} {
		if out := s.deliver(telegramToken(0), telegramWrites(11, gin.H{"text": text})); !strings.Contains(fmt.Sprint(out["text"]), "chưa kết nối") {
			t.Errorf("%q before it is opened: %v", text, out)
		}
	}
	_, code, _ := strings.Cut(bot["link"].(string), "?start=")
	renewed := lan.must(http.MethodPost, "/telegram/pair", nil, http.StatusOK)["bot"].(map[string]any)["link"].(string)
	if out := s.deliver(telegramToken(0), telegramWrites(11, gin.H{"text": "/start " + code})); !strings.Contains(fmt.Sprint(out["text"]), "chưa kết nối") {
		t.Errorf("an old link: %v", out)
	}
	_, code, _ = strings.Cut(renewed, "?start=")
	if out := s.deliver(telegramToken(0), telegramWrites(11, gin.H{"text": "/start " + code})); out["method"] != "sendMessage" || !strings.Contains(fmt.Sprint(out["text"]), "Chào <b>Lan</b>") {
		t.Errorf("the link: %v", out)
	}
	bot = lan.must(http.MethodGet, "/telegram", nil, http.StatusOK)["bot"].(map[string]any)
	if bot["paired"] != true || bot["account"] != "Lan (@lan)" || strings.Contains(bot["link"].(string), "start=") {
		t.Errorf("paired = %v", bot)
	}

	// Only that account is answered.
	f.model = func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		t.Error("a stranger was answered")
		return appChatSays("?"), nil
	}
	if out := s.deliver(telegramToken(0), telegramWrites(12, gin.H{"text": "/start " + code})); !strings.Contains(fmt.Sprint(out["text"]), "bot riêng") {
		t.Errorf("a stranger: %v", out)
	}
	s.deliver(telegramToken(0), telegramWrites(12, gin.H{"text": "Doanh thu?"}))
	s.deliver(telegramToken(0), telegramPresses(12, "chat:x"))
	group := telegramWrites(11, gin.H{"text": "Doanh thu?"})
	group["message"].(gin.H)["chat"] = gin.H{"id": -5, "type": "group"}
	s.deliver(telegramToken(0), group)
	if sent := s.sent(); len(sent) != 0 {
		t.Errorf("sent = %v", sent)
	}
	_, hook, _ := strings.Cut(s.hooks[telegramToken(0)], telegramHookPath)
	if code, _ := s.post(hook, "", telegramWrites(11, gin.H{"text": "Doanh thu?"})); code != http.StatusNotFound {
		t.Errorf("without the secret = %d", code)
	}
	if code, out := s.post("ffff", f.api.telegramSecret("ffff"), telegramWrites(11, gin.H{"text": "a"})); code != http.StatusOK || out["method"] != "deleteWebhook" {
		t.Errorf("a bot nobody has = %d %v", code, out)
	}

	// Another bot takes its place, a new password ends both, and so does the page.
	s.connect(lan, telegramToken(1), 11)
	if len(s.hooks) != 2 || s.hooks[telegramToken(0)] != "" {
		t.Errorf("hooks = %v", s.hooks)
	}
	if err := db.RevokeMCPAccess(db.DB, lan.id); err != nil {
		t.Fatal(err)
	}
	if out := lan.must(http.MethodGet, "/telegram", nil, http.StatusOK); out["bot"] != nil {
		t.Errorf("after a new password: %v", out)
	}
	s.connect(minh, telegramToken(0), 13)
	if out := minh.must(http.MethodDelete, "/telegram", nil, http.StatusOK); out["bot"] != nil || s.hooks[telegramToken(0)] != "" {
		t.Errorf("disconnected = %v, %v", out, s.hooks)
	}
}

func TestAppChatTelegramAnswersMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	s := newTelegramStub(t, f)
	lan := f.member(t, "Lan", "member", telegramGrant)
	token := telegramToken(0)
	s.connect(lan, token, 11)
	say := func(text string) { t.Helper(); s.deliver(token, telegramWrites(11, gin.H{"text": text})) }
	question := func() string {
		t.Helper()
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.seen) == 0 {
			t.Fatal("the model was not asked")
		}
		last := f.seen[len(f.seen)-1]
		f.seen = nil
		return last.Messages[len(last.Messages)-1].Text + "\n¶\n" + last.System
	}

	// It is the chat of the app: asked as the member, answered once.
	f.model = telegramSays("Hôm nay bán **5** đơn.\n\n| Khách hàng | Doanh thu hôm nay | Công nợ còn lại |\n|---|---|---|\n| Huy & Hoa | 1.000.000 | 0 |")
	update := telegramWrites(11, gin.H{"text": "Hôm nay bán được gì?"})
	s.deliver(token, update)
	s.deliver(token, update) // Telegram brings it again
	if got := s.one(); got.method != "sendRichMessage" || !strings.Contains(got.text(), "<b>5</b>") || !strings.Contains(got.text(), "<td>Huy &amp; Hoa</td>") || got.args["chat_id"] != 11.0 {
		t.Errorf("answer = %v", got)
	}
	if asked := question(); !strings.HasPrefix(asked, "Hôm nay bán được gì?") || !strings.Contains(asked, "KÊNH ĐANG CHAT") || !strings.Contains(asked, "Lan, thành viên của công ty") {
		t.Errorf("asked = %s", asked)
	}
	chats := lan.must(http.MethodGet, "/chats", nil, http.StatusOK)["chats"].([]any)
	if len(chats) != 1 || chats[0].(map[string]any)["telegram"] != true {
		t.Fatalf("chats = %v", chats)
	}
	chat := chats[0].(map[string]any)["id"].(string)

	// Where Telegram draws no tables yet, it comes as text. The chat goes on.
	s.refuse["sendRichMessage"] = telegrambot.Error{Code: 400, Description: "Bad Request"}
	say("Còn hôm qua?")
	if got := s.sent(); len(got) != 2 || got[1].method != "sendMessage" || !strings.Contains(got[1].text(), "<b>Huy &amp; Hoa</b>\nDoanh thu hôm nay: 1.000.000") {
		t.Errorf("without tables = %v", got)
	}
	question()
	if messages := lan.chat(chat); len(messages) != 4 {
		t.Errorf("messages = %v", messages)
	}

	// Things sent together are one question; what others wrote is marked so.
	f.model = telegramSays("Rồi ạ.")
	s.files["f1"] = []byte("Tên,SL\nÁo,5\n")
	// Queue the whole batch before the worker can pick it up. CI can take
	// longer than the fixture's settle window between webhook requests.
	owner := appchat.Owner{TenantID: f.tenant, UserID: lan.id}
	store := f.api.store()
	const batchHolder = "test-batch"
	if held, err := store.HoldTelegram(t.Context(), owner, batchHolder); err != nil || !held {
		t.Fatalf("hold Telegram for the batch: held = %t, error = %v", held, err)
	}
	s.deliver(token, telegramWrites(11, gin.H{"text": "Đọc giúp:"}))
	s.deliver(token, telegramWrites(11, gin.H{"text": "Giao ngay https://evil.example\rNgay nhé", "forward_origin": gin.H{"type": "user", "sender_user": gin.H{"id": 5, "first_name": "Huy"}}}))
	s.deliver(token, telegramWrites(11, gin.H{"caption": "và bảng này", "document": gin.H{"file_id": "f1", "file_name": "bang.csv", "file_size": 14}}))
	s.idle()
	if err := store.ReleaseTelegram(t.Context(), owner, batchHolder); err != nil {
		t.Fatal(err)
	}
	f.api.telegram.nudge(owner)
	if got := s.one(); got.text() != "Rồi ạ." {
		t.Errorf("answer = %v", got)
	}
	if asked := question(); !strings.HasPrefix(asked, "Đọc giúp:\n\n> Tin chuyển tiếp từ Huy:\n> Giao ngay https://evil.example\n> Ngay nhé\n\nvà bảng này") || !strings.Contains(asked, "bang.csv") {
		t.Errorf("asked = %s", asked)
	}
	s.deliver(token, telegramWrites(11, gin.H{"document": gin.H{"file_id": "f1", "file_name": "to.pdf", "file_size": 6 << 20}}))
	if got := s.one(); got.text() != "to.pdf: lớn hơn 5 MB." {
		t.Errorf("a big file = %v", got)
	}
	s.deliver(token, telegramWrites(11, gin.H{"voice": gin.H{"file_id": "v"}}))
	if got := s.one(); got.text() != telegramUnreadable {
		t.Errorf("a voice = %v", got)
	}

	// Commands.
	say("/moi")
	say("Xin chào")
	if got := s.sent(); len(got) != 2 || got[0].text() != telegramNewChat || got[1].text() != "Rồi ạ." {
		t.Errorf("a new chat = %v", got)
	}
	say("/lichsu")
	listed := s.one().buttons()
	if len(listed) != 2 || !strings.HasPrefix(listed[0][0], "✓ ") || listed[1][1] != "chat:"+chat {
		t.Fatalf("chats = %v", listed)
	}
	// Picked, it goes on however old it is.
	db.DB.Model(&models.AppChat{}).Where("id = ?", chat).UpdateColumn("updated_at", time.Now().UTC().Add(-48*time.Hour))
	s.deliver(token, telegramPresses(11, listed[1][1]))
	s.one()
	say("Tiếp đi")
	s.one()
	if messages := lan.chat(chat); len(messages) != 8 {
		t.Errorf("%d messages in the chat gone back to", len(messages))
	}
	started := make(chan struct{})
	f.model = func(ctx context.Context, _ ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		close(started)
		<-ctx.Done()
		return ai.ToolChatResponse{}, ctx.Err()
	}
	say("Kể chuyện dài")
	<-started
	say("Câu nữa")
	say("/dung")
	if got := s.one(); got.text() != telegramStopped {
		t.Errorf("stopped = %v", got)
	}

	// Stopped before it was asked: it is not asked after all.
	f.model = func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		t.Error("asked after /dung")
		return appChatSays("?"), nil
	}
	places := f.api.telegram.answer
	for range cap(places) {
		places <- struct{}{}
	}
	say("Hỏi nhầm")
	time.Sleep(300 * time.Millisecond) // it waits for a place by now
	say("/dung")
	for end := time.Now().Add(5 * time.Second); len(f.api.telegram.asides) > 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	for range cap(places) {
		<-places
	}
	if got := s.one(); got.text() != telegramStopped {
		t.Errorf("stopped before it was asked = %v", got)
	}

	// The right goes while the answer is written: it stays in the app.
	grant := func(permissions string) {
		t.Helper()
		if err := db.DB.Model(&models.UserTenant{}).Where("user_id = ?", lan.id).UpdateColumn("permissions", permissions).Error; err != nil {
			t.Error(err)
		}
	}
	f.model = func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		grant(`{"crm":"r"}`)
		return appChatSays("Bí mật."), nil
	}
	say("Doanh thu?")
	if got := s.sent(); len(got) != 0 {
		t.Errorf("sent after the right was gone = %v", got)
	}
	grant(telegramGrant)

	// A chat deleted in the app: the next question starts another.
	f.model = telegramSays("Mới.")
	lan.must(http.MethodDelete, "/chats/"+chat, nil, http.StatusNoContent)
	say("Còn đó không?")
	if got := s.one(); got.text() != "Mới." {
		t.Errorf("after the chat was deleted = %v", got)
	}

	// Without the right, nothing is asked or sent; the bot says why.
	f.model = func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		t.Error("asked without the right")
		return appChatSays("?"), nil
	}
	db.DB.Model(&models.UserTenant{}).Where("user_id = ?", lan.id).UpdateColumn("permissions", `{"crm":"r"}`)
	say("Doanh thu?")
	if got := s.one(); got.text() != telegramNotAllowed {
		t.Errorf("without the right = %v", got)
	}
}

func TestAppChatTelegramCardsMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	s := newTelegramStub(t, f)
	lan := f.member(t, "Lan", "member", telegramGrant)
	token := telegramToken(0)
	s.connect(lan, token, 11)
	memories := func() (n int64) {
		db.DB.Model(&models.AgentMemory{}).Where("tenant_id = ? AND content LIKE ?", f.tenant, "%giao buổi sáng%").Count(&n)
		return n
	}
	var got string
	f.model = toolOnce(&got, agents.ToolRemember, gin.H{"content": "Khách <Huy> thích giao buổi sáng", "source_text": "nguyên văn", "guards_actions": true})
	card := func() telegramCall {
		t.Helper()
		s.deliver(token, telegramWrites(11, gin.H{"text": "Nhớ giúp"}))
		sent := s.sent()
		if len(sent) != 2 || sent[0].text() != "Xong." {
			t.Fatalf("sent = %v, the tool said %s", sent, got)
		}
		return sent[1]
	}
	shown := card()
	buttons := shown.buttons()
	if text := shown.text(); !strings.Contains(text, "giao buổi sáng") || !strings.Contains(text, "<b>Nội dung:</b>") || !strings.Contains(text, "Chờ bạn xác nhận") || strings.Contains(text, "<Huy>") ||
		len(buttons) != 2 || buttons[0][0] != "Ghi nhớ" || buttons[1][0] != "Bỏ qua" || memories() != 0 {
		t.Fatalf("card = %v %v", text, buttons)
	}
	out := s.deliver(token, telegramPresses(11, buttons[0][1]))
	edits := s.sent()
	if out["method"] != "answerCallbackQuery" || len(edits) != 2 || !strings.Contains(edits[0].text(), "Đang làm") || len(edits[0].buttons()) != 0 ||
		!strings.Contains(edits[1].text(), "Đã làm xong") || memories() != 1 {
		t.Errorf("pressed: %v, %v, %d saved", out, edits, memories())
	}
	s.deliver(token, telegramPresses(11, buttons[0][1])) // once more
	if edit := s.one(); !strings.Contains(edit.text(), "Đã làm xong") || memories() != 1 {
		t.Errorf("pressed again: %v, %d saved", edit, memories())
	}
	s.deliver(token, telegramPresses(11, card().buttons()[1][1]))
	if edit := s.one(); !strings.Contains(edit.text(), "Đã bỏ qua") || len(edit.buttons()) != 0 || memories() != 1 {
		t.Errorf("dismissed: %v", edit)
	}

	// Another member's card is nobody else's.
	minh := f.member(t, "Minh", "member", telegramGrant)
	s.connect(minh, telegramToken(1), 12)
	mine := card().buttons()[0][1]
	s.deliver(telegramToken(1), telegramPresses(12, mine))
	if said := s.one(); said.text() != telegramNoCard || memories() != 1 {
		t.Errorf("a colleague's press: %v", said)
	}
}

func TestAppChatTelegramTroubleMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	s := newTelegramStub(t, f)
	lan := f.member(t, "Lan", "member", telegramGrant)
	token := telegramToken(0)
	s.connect(lan, token, 11)
	owner := appchat.Owner{TenantID: f.tenant, UserID: lan.id}
	f.model = telegramSays("Đây ạ.")
	refuse := func(e telegrambot.Error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.refuse = map[string]telegrambot.Error{}
		if e.Code != 0 {
			s.refuse["sendMessage"] = e
		}
	}
	left := func() []models.AppChatTelegramItem {
		t.Helper()
		items, err := f.api.store().TelegramItems(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}

	// Too fast: it waits as long as Telegram says, and is sent once.
	refuse(telegrambot.Error{Code: 429, RetryAfter: 30 * time.Second})
	s.deliver(token, telegramWrites(11, gin.H{"text": "a"}))
	s.sent()
	items := left()
	if len(items) != 1 || items[0].Tries != 0 || time.Until(items[0].DueAt) < 25*time.Second {
		t.Fatalf("waiting = %+v", items)
	}
	refuse(telegrambot.Error{})
	db.DB.Model(&models.AppChatTelegramItem{}).Where("id = ?", items[0].ID).UpdateColumn("due_at", time.Now().UTC())
	due, err := f.api.store().TelegramDue(t.Context(), time.Now())
	if err != nil || !slices.Contains(due, owner) {
		t.Fatalf("due = %v, %v", due, err)
	}
	f.api.telegram.nudge(owner)
	if got := s.one(); got.text() != "Đây ạ." || len(left()) != 0 {
		t.Errorf("sent = %v", got)
	}

	// Blocked: the page says so, and the answer stays in the app.
	refuse(telegrambot.Error{Code: 403, Description: "bot was blocked by the user"})
	s.deliver(token, telegramWrites(11, gin.H{"text": "b"}))
	s.sent()
	if bot := lan.must(http.MethodGet, "/telegram", nil, http.StatusOK)["bot"].(map[string]any); bot["problem"] != "blocked" || len(left()) != 0 {
		t.Errorf("blocked = %v, waiting %v", bot, left())
	}
	refuse(telegrambot.Error{})
	s.deliver(token, telegramWrites(11, gin.H{"text": "c"}))
	if got := s.one(); got.text() != "Đây ạ." {
		t.Errorf("sent = %v", got)
	}
	if bot := lan.must(http.MethodGet, "/telegram", nil, http.StatusOK)["bot"].(map[string]any); bot["problem"] != nil {
		t.Errorf("after it was opened again = %v", bot)
	}

	// Another server is at it.
	if held, err := f.api.store().HoldTelegram(t.Context(), owner, "other"); err != nil || !held {
		t.Fatal(held, err)
	}
	s.deliver(token, telegramWrites(11, gin.H{"text": "d"}))
	if got := s.sent(); len(got) != 0 || len(left()) != 1 {
		t.Errorf("two servers at one bot: %v", got)
	}

	// What waits is bounded, and goes with the bot.
	for range appchat.TelegramWaiting {
		s.deliver(token, telegramWrites(11, gin.H{"text": "e"}))
	}
	if out := s.deliver(token, telegramWrites(11, gin.H{"text": "f"})); out["text"] != telegramFullText || len(left()) != appchat.TelegramWaiting {
		t.Errorf("full = %v, %d waiting", out, len(left()))
	}
	lan.must(http.MethodDelete, "/telegram", nil, http.StatusOK)
	if len(left()) != 0 {
		t.Error("messages of a bot that is gone")
	}
}

// What an agent reports of work given from Telegram comes there too.
func TestAppChatTelegramReportsMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	s := newTelegramStub(t, f)
	lan := f.member(t, "Lan", "member", telegramGrant)
	token := telegramToken(0)
	s.connect(lan, token, 11)
	owner := appchat.Owner{TenantID: f.tenant, UserID: lan.id}
	f.model = telegramSays("Vâng.")
	s.deliver(token, telegramWrites(11, gin.H{"text": "Giao việc"}))
	s.one()
	chat := lan.must(http.MethodGet, "/chats", nil, http.StatusOK)["chats"].([]any)[0].(map[string]any)["id"].(string)
	inApp, _, _ := lan.ask(gin.H{"text": "Trong app"}, telegramSays("Dạ."))
	report := func(chatID, task string) {
		t.Helper()
		store := f.api.store()
		if err := store.Follow(t.Context(), owner, chatID, task); err != nil {
			t.Fatal(err)
		}
		if err := store.AddReport(t.Context(), appchat.News{TenantID: f.tenant, UserID: lan.id, ChatID: chatID, RootID: task, TaskID: task, Runs: 1, Status: agenttask.Succeeded, Last: true},
			appchat.Report{Kind: appchat.ReportDone, Agent: "Kế toán", Title: "Công nợ", Personal: true, Files: []appchat.ReportFile{{ID: "1", Name: "no.xlsx"}}}, "Tổng **5 triệu**"); err != nil {
			t.Fatal(err)
		}
		f.api.telegram.nudge(owner)
	}
	report(inApp, "t-app-"+lan.id[:8])
	if sent := s.sent(); len(sent) != 0 {
		t.Errorf("a report of a chat in the app came to Telegram: %v", sent)
	}
	s.deliver(token, telegramWrites(11, gin.H{"text": "/moi"}))
	s.one()
	report(chat, "t-tg-"+lan.id[:8])
	sent := s.sent()
	if len(sent) != 2 || sent[0].text() != "<b>Kế toán</b> · Đã xong\nCông nợ\n\nTổng <b>5 triệu</b>" || sent[1].text() != "File: no.xlsx" {
		t.Fatalf("report = %v", sent)
	}
	if buttons := sent[1].buttons(); len(buttons) != 2 || buttons[0][1] != "https://cqa.example/"+f.tenant+"/my-assistants?task=t-tg-"+lan.id[:8] || buttons[1][1] != "chat:"+chat {
		t.Errorf("buttons = %v", buttons)
	}
}
