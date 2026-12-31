package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// sentRoute delivers every message, to nobody.
type sentRoute struct {
	openRoute
	mu   *sync.Mutex
	sent *[]string
}

func (r sentRoute) Send(_ context.Context, _ models.Channel, _ models.Conversation, out inbox.Outgoing) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.sent = append(*r.sent, out.Text)
	return pkg.NewUUID(), nil
}

type sendLaterFixture struct {
	*inboxPageFixture
	t    *testing.T
	mu   sync.Mutex
	sent []string
	zone *time.Location
}

func newSendLater(t *testing.T) *sendLaterFixture {
	t.Helper()
	f := &sendLaterFixture{inboxPageFixture: newInboxPage(t), t: t}
	route := sentRoute{mu: &f.mu, sent: &f.sent}
	SetInbox(inbox.New(db.DB, map[string]inbox.Route{"zalo_oa": route, "personal_zalo_import": route}))
	inboxSender.FilesRoot, inboxSender.Tell = t.TempDir(), tellScheduledMessage
	f.zone = tenantLocation(f.tenant)
	return f
}

// at is a time as the model writes it for the company's clock.
func (f *sendLaterFixture) at(ahead time.Duration) (given, shown string) {
	at := time.Now().Add(ahead).In(f.zone)
	return at.Format("2006-01-02 15:04"), at.Format("15:04 02/01/2006")
}

// comes has the time of what is scheduled come so long ago, and lets n servers
// look at the queue until until says that it is done.
func (f *sendLaterFixture) comes(ago time.Duration, servers int, until func() bool) {
	f.t.Helper()
	at := time.Now().UTC().Add(-ago)
	db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ? AND status = ?", f.tenant, inbox.Scheduled).
		UpdateColumns(map[string]any{"send_at": at, "next_at": at, "queued_at": at})
	ctx, stop := context.WithCancel(f.t.Context())
	var wg sync.WaitGroup
	for range servers {
		server := inbox.New(db.DB, inboxSender.Routes)
		server.Tell = inboxSender.Tell
		wg.Go(func() { server.Run(ctx) })
		server.Kick()
	}
	for end := time.Now().Add(12 * time.Second); !until() && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	wg.Wait()
	if !until() {
		f.t.Error("what was waited for did not happen")
	}
}

func (f *sendLaterFixture) went() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

func (f *sendLaterFixture) rows(status string) (rows []models.InboxOutgoing) {
	db.DB.Where("tenant_id = ? AND status = ?", f.tenant, status).Order("send_at, id").Find(&rows)
	return rows
}

// One sentence with a time, one card, one confirmation: the customer gets the
// words then, once, and nothing before.
func TestAppChatSchedulesAMessageMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	given, shown := f.at(18 * time.Hour)
	text := "Dạ em chào anh Huy,\nmũ FF901 còn đủ size ạ!"

	card, got := lan.prepare("message_send", f.huy, gin.H{"text": text, "send_at": given})
	if card == nil || cardField(card, "send_at") != shown || cardField(card, "text") != text || cardField(card, "schedule_note") != "window" || cardField(card, "also_scheduled") != "" {
		t.Fatalf("card = %v, %s", card, got)
	}
	if len(f.rows(inbox.Scheduled)) != 0 {
		t.Error("scheduled before the card was confirmed")
	}
	if status, result := lan.confirm(card); status != "done" || !strings.HasPrefix(result, "Đã hẹn gửi lúc "+shown+".") {
		t.Fatalf("confirmed: %s %s", status, result)
	}
	rows := f.rows(inbox.Scheduled)
	if len(rows) != 1 || rows[0].Text != text || rows[0].SendAt.In(f.zone).Format("15:04 02/01/2006") != shown || rows[0].ThreadID == "" {
		t.Fatalf("saved %+v", rows)
	}
	// The conversation shows it with its time, on the company's clock.
	open := lan.page(http.MethodGet, "/conversations/"+f.huy+"/messages", nil, 200)
	outgoing := open["outgoing"].([]any)[0].(map[string]any)
	if at, err := time.Parse(time.RFC3339, outgoing["send_at"].(string)); err != nil || at.Format("15:04 02/01/2006") != shown || outgoing["status"] != inbox.Scheduled {
		t.Errorf("outgoing = %v", outgoing)
	}
	var log models.ActivityLog
	if err := db.DB.Where("tenant_id = ? AND action = 'conversation.reply'", f.tenant).Take(&log).Error; err != nil || !strings.Contains(log.Detail, shown) || strings.Contains(log.Detail, "FF901") {
		t.Errorf("log = %+v, %v", log, err)
	}

	// Another message goes at once, and its card says that one is scheduled.
	card, _ = lan.prepare("message_send", f.huy, gin.H{"text": "Anh chờ em xem kho nhé"})
	if cardField(card, "send_at") != "now" || !strings.Contains(cardField(card, "also_scheduled"), shown+" (Lan): Dạ em chào") || cardField(card, "schedule_note") != "" {
		t.Errorf("card = %v", card)
	}
	if status, result := lan.confirm(card); status != "done" || !strings.HasPrefix(result, "Đã đưa vào hàng gửi") {
		t.Errorf("at once: %s %s", status, result)
	}
	f.says(t, f.huy, "customer", 200, "Alo?") // the customer writing again changes nothing
	f.comes(-17*time.Hour, 1, func() bool { return len(f.went()) == 1 })
	if got := f.went(); !slices.Equal(got, []string{"Anh chờ em xem kho nhé"}) {
		t.Fatalf("sent before its time: %q", got)
	}
	f.comes(time.Second, 3, func() bool { return len(f.rows(inbox.Sent)) == 2 })
	var said int64
	db.DB.Model(&models.Message{}).Where("tenant_id = ? AND content = ?", f.tenant, text).Count(&said)
	if got := f.went(); len(got) != 2 || got[1] != text || said != 1 {
		t.Errorf("sent %q, %d in the conversation", got, said)
	}
	if news := lan.must(http.MethodGet, "/news", nil, 200); news["waiting"] != float64(0) || len(news["chats"].([]any)) != 0 {
		t.Errorf("news of a message that went out: %v", news)
	}
}

func TestAppChatScheduleRefusesTimesMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	past, _ := f.at(-time.Hour)
	far, _ := f.at(31 * 24 * time.Hour)
	for given, words := range map[string]string{past: "đã qua", far: "30 ngày", "chiều mai": "send_at"} {
		if card, got := lan.prepare("message_send", f.huy, gin.H{"text": "Dạ", "send_at": given}); card != nil || !strings.Contains(got, words) {
			t.Errorf("%s: %v %s", given, card, got)
		}
	}
	// A card can be confirmed until its time, not after.
	soon, _ := f.at(3 * time.Minute)
	card, got := lan.prepare("message_send", f.huy, gin.H{"text": "Dạ", "send_at": soon})
	if card == nil {
		t.Fatal(got)
	}
	if until, err := time.Parse(time.RFC3339Nano, card["expires_at"].(string)); err != nil || until.After(time.Now().Add(3*time.Minute)) || until.Before(time.Now().Add(time.Minute)) {
		t.Errorf("can be confirmed until %v, %v", card["expires_at"], err)
	}
	id := card["id"].(string)
	db.DB.Model(&models.AppChatAction{}).Where("id = ?", id).UpdateColumn("expires_at", time.Now().UTC().Add(-time.Second))
	if code, out := lan.do(http.MethodPost, "/actions/"+id+"/confirm", nil); code == http.StatusOK && fmt.Sprint(out["action"].(map[string]any)["status"]) == "done" {
		t.Errorf("confirmed after its time: %v", out)
	}
	// Nor when only the server knows that the time has passed.
	card, _ = lan.prepare("message_send", f.huy, gin.H{"text": "Dạ", "send_at": soon})
	db.DB.Exec("UPDATE app_chat_actions SET arguments = JSON_SET(arguments, '$.fields.send_at', ?) WHERE id = ?", time.Now().Add(-time.Minute).UTC().Format(time.RFC3339), card["id"])
	if status, result := lan.confirm(card); status != "failed" || !strings.Contains(result, "đã qua") {
		t.Errorf("confirmed late: %s %s", status, result)
	}
	lan.page(http.MethodPost, "/conversations/"+f.huy+"/messages", gin.H{"text": "Dạ", "send_at": time.Now().Add(-time.Minute)}, 400)
	lan.page(http.MethodPost, "/conversations/"+f.huy+"/messages", gin.H{"text": "Dạ", "send_at": time.Now().Add(40 * 24 * time.Hour)}, 400)
	lan.page(http.MethodPost, "/conversations/"+f.huy+"/messages", gin.H{"text": "Dạ", "send_at": "0001-01-01T00:00:00Z"}, 400)
	var rows int64
	if db.DB.Model(&models.InboxOutgoing{}).Where("tenant_id = ?", f.tenant).Count(&rows); rows != 0 {
		t.Errorf("%d messages were saved", rows)
	}
}

func TestAppChatCancelsAScheduledMessageMySQL(t *testing.T) {
	f := newSendLater(t)
	lan, minh := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`), f.member(t, "Minh", "admin", ``)
	schedule := func(text string) string {
		t.Helper()
		out := lan.page(http.MethodPost, "/conversations/"+f.huy+"/messages", gin.H{"text": text, "send_at": time.Now().Add(time.Hour)}, 202)
		return out["outgoing"].([]any)[0].(map[string]any)["id"].(string)
	}
	id := schedule("Chào anh")
	path := "/conversations/" + f.huy + "/outgoing/"
	// Only who scheduled it finds it, or can take it back.
	if found, raw := minh.find(gin.H{"module": "scheduled_messages"}); len(found["items"].([]any)) != 0 {
		t.Errorf("Minh sees %s", raw)
	}
	minh.page(http.MethodDelete, path+id, nil, 404)
	found, raw := lan.find(gin.H{"module": "scheduled_messages", "query": "huy"})
	items, _ := found["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != id || items[0].(map[string]any)["conversation_id"] != f.huy || !strings.Contains(raw, "message_cancel") {
		t.Fatalf("found %s", raw)
	}
	card, got := lan.prepare("message_cancel", id, nil)
	if card == nil || cardField(card, "text") != "Chào anh" || cardField(card, "send_at") == "" {
		t.Fatalf("card = %v %s", card, got)
	}
	if status, result := lan.confirm(card); status != "done" || !strings.Contains(result, "Đã hủy") || len(f.rows(inbox.Scheduled)) != 0 {
		t.Errorf("cancelled: %s %s", status, result)
	}
	var logged int64
	if db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = 'conversation.unschedule' AND user_id = ?", f.tenant, lan.id).Count(&logged); logged != 1 {
		t.Errorf("%d log lines", logged)
	}

	// Too late: it is being sent, or went out between the card and the press.
	id = schedule("Chào anh lần nữa")
	card, _ = lan.prepare("message_cancel", id, nil)
	db.DB.Model(&models.InboxOutgoing{}).Where("id = ?", id).UpdateColumn("status", inbox.Sending)
	if out := lan.page(http.MethodDelete, path+id, nil, 409); out["error"] != "too_late" {
		t.Errorf("answered %v", out)
	}
	if status, result := lan.confirm(card); status != "failed" || !strings.Contains(result, "không đổi hay hủy được nữa") {
		t.Errorf("cancelled while it was sent: %s %s", status, result)
	}
}

// "9h gửi A, 15h gửi B" is two cards of one answer; "đổi sang 10h" is one card
// that takes the place of what was scheduled.
func TestAppChatChangesAScheduleMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	nine, _ := f.at(9 * time.Hour)
	three, _ := f.at(15 * time.Hour)
	ten, tenShown := f.at(10 * time.Hour)
	step := 0
	chat, _, cards := lan.ask(gin.H{"text": "9h gửi A, 15h gửi B"}, func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		step++
		switch step {
		case 1:
			return appChatCalls(agents.ToolAppDo, gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"text":"A","send_at":%q}`, nine)}), nil
		case 2:
			return appChatCalls(agents.ToolAppDo, gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"text":"B","send_at":%q}`, three)}), nil
		}
		return appChatSays("Mời xác nhận."), nil
	})
	if len(cards) != 2 || cards[0]["status"] != "pending" || cards[1]["status"] != "pending" {
		t.Fatalf("cards = %v", cards)
	}
	for _, card := range cards {
		if status, result := lan.confirm(card); status != "done" {
			t.Fatalf("%s %s", status, result)
		}
	}
	rows := f.rows(inbox.Scheduled)
	if len(rows) != 2 || rows[0].Text != "A" || rows[0].ThreadID != chat {
		t.Fatalf("saved %+v", rows)
	}
	if card, got := lan.prepare("message_send", f.huy, gin.H{"text": "A", "send_at": nine}); card != nil || !strings.Contains(got, "đã được hẹn gửi") {
		t.Errorf("the same once more: %v %s", card, got)
	}
	if card, got := lan.prepare("message_send", f.nhom, gin.H{"text": "A", "send_at": ten, "replaces": rows[0].ID}); card != nil || !strings.Contains(got, "hội thoại khác") {
		t.Errorf("replaces one of another conversation: %v %s", card, got)
	}
	card, got := lan.prepare("message_send", f.huy, gin.H{"text": "A", "send_at": ten, "replaces": rows[0].ID})
	if card == nil || cardField(card, "send_at") != tenShown || !strings.Contains(cardField(card, "replaces"), "Anh Huy Nón: A") || !strings.Contains(cardField(card, "also_scheduled"), ": B") || strings.Contains(cardField(card, "also_scheduled"), ": A") {
		t.Fatalf("card = %v %s", card, got)
	}
	if status, result := lan.confirm(card); status != "done" || !strings.Contains(result, tenShown) {
		t.Errorf("%s %s", status, result)
	}
	if after := f.rows(inbox.Scheduled); len(after) != 2 || after[0].ID == rows[0].ID || after[0].SendAt.In(f.zone).Format("15:04 02/01/2006") != tenShown {
		t.Errorf("left %+v", after)
	}
	// It went out before the change was confirmed: nothing else goes.
	left := f.rows(inbox.Scheduled)
	card, _ = lan.prepare("message_send", f.huy, gin.H{"text": "A mới", "send_at": three, "replaces": left[0].ID})
	db.DB.Model(&models.InboxOutgoing{}).Where("id = ?", left[0].ID).UpdateColumn("status", inbox.Sent)
	if status, result := lan.confirm(card); status != "failed" || !strings.Contains(result, "không đổi hay hủy được nữa") || len(f.rows(inbox.Scheduled)) != 1 {
		t.Errorf("%s %s", status, result)
	}
}

// What did not go out is told in the chat it was asked for in, by the bell and
// on Telegram; a chat deleted meanwhile is made anew.
func TestAppChatTellsWhatWasNotSentMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	given, _ := f.at(time.Hour)
	hour := func(text string) (chatID string) {
		t.Helper()
		var got string
		chat, _, cards := lan.ask(gin.H{"text": "Hẹn giúp"}, toolOnce(&got, agents.ToolAppDo, gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"text":%q,"send_at":%q}`, text, given)}))
		if len(cards) != 1 {
			t.Fatal(got)
		}
		if status, result := lan.confirm(cards[0]); status != "done" {
			t.Fatal(status, result)
		}
		return chat
	}
	news := func() ([]any, float64) {
		out := lan.must(http.MethodGet, "/news", nil, 200)
		return out["chats"].([]any), out["waiting"].(float64)
	}
	told := func(n int) func() bool {
		return func() bool {
			var reports int64
			db.DB.Model(&models.AppChatMessage{}).Where("tenant_id = ? AND role = ?", f.tenant, appchat.RoleReport).Count(&reports)
			return reports == int64(n)
		}
	}
	chat := hour("Tin một")
	if _, waiting := news(); waiting != 1 {
		t.Errorf("waiting = %v", waiting)
	}
	db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, lan.id).Update("permissions", `{"messages":"rw"}`)
	f.comes(time.Second, 2, told(1))
	messages := lan.chat(chat)
	last := messages[len(messages)-1]
	report, _ := last["report"].(map[string]any)
	if last["role"] != appchat.RoleReport || report["kind"] != appchat.ReportUnsent || report["conversation_id"] != f.huy ||
		!strings.Contains(fmt.Sprint(report["title"]), "Anh Huy Nón") || !strings.Contains(last["text"].(string), "không còn quyền") || !strings.Contains(last["text"].(string), "> Tin một") {
		t.Errorf("told %v", last)
	}
	if chats, waiting := news(); len(chats) != 1 || chats[0].(map[string]any)["kind"] != appchat.ReportUnsent || waiting != 0 {
		t.Errorf("news %v, waiting %v", chats, waiting)
	}
	open := lan.page(http.MethodGet, "/conversations/"+f.huy+"/messages", nil, 200)
	if outgoing := open["outgoing"].([]any)[0].(map[string]any); outgoing["status"] != inbox.Failed || outgoing["error"] != inbox.CodeNoPermission {
		t.Errorf("in the conversation: %v", outgoing)
	}
	// The next question tells the model of it.
	lan.ask(gin.H{"text": "Sao vậy?", "chat_id": chat}, func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		return appChatSays("Dạ."), nil
	})
	if seen := fmt.Sprint(f.seen); !strings.Contains(seen, "ứng dụng báo: Tin hẹn gửi Anh Huy Nón") {
		t.Errorf("the model read %s", seen)
	}

	db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, lan.id).Update("permissions", `{"messages":"rw","company_zalo":"rw"}`)
	chat = hour("Tin hai")
	lan.must(http.MethodDelete, "/chats/"+chat, nil, 204)
	f.comes(11*time.Minute, 1, func() bool { chats, _ := news(); return len(chats) == 2 })
	chats, _ := news()
	made := chats[0].(map[string]any)["id"].(string)
	messages = lan.chat(made)
	if len(messages) != 1 || !strings.Contains(messages[0]["text"].(string), "quá giờ hẹn hơn 10 phút") || len(f.went()) != 0 {
		t.Errorf("late: %v, sent %q", messages, f.went())
	}
	var private bool
	if db.DB.Model(&models.AppChat{}).Where("id = ?", made).Pluck("private", &private); !private {
		t.Error("a chat with a customer's name in it is open to the web")
	}
}

// An assistant sees what is scheduled and does not draft it again; its other
// drafts are not in the way.
func TestAppChatScheduledIsKnownToAssistantsMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	at := time.Now().Add(20 * time.Hour)
	lan.page(http.MethodPost, "/conversations/"+f.huy+"/messages", gin.H{"text": "Chào buổi sáng anh", "send_at": at}, 202)
	when := at.In(f.zone).Format("15:04 02/01/2006")
	unsent, err := taskUnsent(t.Context(), workspacePerson{tenantID: f.tenant, userID: lan.id}, f.huy)
	if err != nil || len(unsent) != 1 || unsent[0].SendAt != when || unsent[0].Status != inbox.Scheduled || unsent[0].Note == "" {
		t.Errorf("unsent = %+v, %v", unsent, err)
	}
	task := models.AgentTask{ID: pkg.NewUUID(), TenantID: f.tenant, CreatedBy: lan.id}
	if err := replyAgain(t.Context(), task, f.huy, "Chào buổi sáng anh"); err == nil || !strings.Contains(err.Error(), when) {
		t.Errorf("the same words: %v", err)
	}
	if err := replyAgain(t.Context(), task, f.huy, "Dạ còn hàng ạ"); err != nil {
		t.Errorf("other words: %v", err)
	}
}

// The model has read the words shortened: what the member does not change stays
// as it was, to the letter.
func TestAppChatScheduleKeepsWhatDidNotChangeMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	nine, nineShown := f.at(9 * time.Hour)
	ten, tenShown := f.at(10 * time.Hour)
	long := "Dạ em chào anh Huy <3\n\n1. Mũ FF901: còn đủ size\n2. Mũ FF818: hết đen bóng\n" + strings.Repeat("Anh xem giúp em nhé. ", 20) + "\nEm cảm ơn anh!"
	card, got := lan.prepare("message_send", f.huy, gin.H{"text": long, "send_at": nine})
	if card == nil || card["card"].(map[string]any)["title"] != "message_schedule" {
		t.Fatalf("%v %s", card, got)
	}
	// Before it is confirmed the model has the words in the history, whole.
	raw, _ := json.Marshal(card["card"])
	if title := appChatActionTitle(models.AppChatAction{Tool: agents.ToolAppDo, Card: raw}); !strings.Contains(title, `<3\n\n1. Mũ`) || !strings.Contains(title, "Em cảm ơn anh!") || !strings.Contains(title, nineShown) {
		t.Errorf("in the history: %s", title)
	}
	lan.confirm(card)
	change := func(fields gin.H, shown, text string) {
		t.Helper()
		old := f.rows(inbox.Scheduled)
		if len(old) != 1 {
			t.Fatalf("scheduled: %+v", old)
		}
		fields["replaces"] = old[0].ID
		card, got := lan.prepare("message_send", f.huy, fields)
		if card == nil || cardField(card, "send_at") != shown || cardField(card, "text") != text || cardField(card, "send_now") != "" {
			t.Fatalf("%v: card = %v %s", fields, card, got)
		}
		if status, result := lan.confirm(card); status != "done" {
			t.Fatalf("%v: %s %s", fields, status, result)
		}
	}
	change(gin.H{"send_at": ten}, tenShown, long)
	if row := f.rows(inbox.Scheduled)[0]; row.Text != long || row.SendAt.In(f.zone).Format(inboxWhen) != tenShown {
		t.Errorf("another time: %q at %v", row.Text, row.SendAt)
	}
	change(gin.H{"text": "Lời mới"}, tenShown, "Lời mới") // new words are no reason to send at once
	if row := f.rows(inbox.Scheduled)[0]; row.Text != "Lời mới" || row.SendAt.In(f.zone).Format(inboxWhen) != tenShown {
		t.Errorf("other words: %q at %v", row.Text, row.SendAt)
	}
	change(gin.H{"send_now": true}, "now", "Lời mới")
	if queued := f.rows(inbox.Queued); len(f.rows(inbox.Scheduled)) != 0 || len(queued) != 1 || queued[0].Text != "Lời mới" || queued[0].SendAt != nil {
		t.Errorf("at once after all: %+v", queued)
	}
	if card, got := lan.prepare("message_send", f.huy, gin.H{"send_at": ten}); card != nil || !strings.Contains(got, "Thiếu trường text") {
		t.Errorf("no words at all: %v %s", card, got)
	}
}

// A message corrected in the same answer leaves one card, as ever.
func TestAppChatCorrectsAMessageMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	nine, _ := f.at(9 * time.Hour)
	three, _ := f.at(15 * time.Hour)
	for name, c := range map[string]struct {
		first, second string
		pending       int
	}{
		"both at once":       {`{"text":"bản 1"}`, `{"text":"bản 2"}`, 1},
		"the same time":      {fmt.Sprintf(`{"text":"bản 1","send_at":%q}`, nine), fmt.Sprintf(`{"text":"bản 2","send_at":%q}`, nine), 1},
		"a time after all":   {`{"text":"bản 1"}`, fmt.Sprintf(`{"text":"bản 1","send_at":%q}`, nine), 1},
		"at once after all":  {fmt.Sprintf(`{"text":"bản 1","send_at":%q}`, nine), `{"text":"bản 1"}`, 1},
		"two different ones": {fmt.Sprintf(`{"text":"A","send_at":%q}`, nine), fmt.Sprintf(`{"text":"B","send_at":%q}`, three), 2},
	} {
		step := 0
		lan.ask(gin.H{"text": "Gửi giúp"}, func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
			step++
			if step > 2 {
				return appChatSays("Mời xác nhận."), nil
			}
			return appChatCalls(agents.ToolAppDo, gin.H{"action": "message_send", "id": f.huy, "fields": []string{c.first, c.second}[step-1]}), nil
		})
		var pending int64
		db.DB.Model(&models.AppChatAction{}).Where("tenant_id = ? AND status = ?", f.tenant, appchat.Pending).Count(&pending)
		if int(pending) != c.pending {
			t.Errorf("%s: %d cards wait", name, pending)
		}
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.AppChatAction{})
	}
}

// Two messages whose chat is gone are told in one new chat, not in two.
func TestAppChatTellsTogetherMySQL(t *testing.T) {
	f := newSendLater(t)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw"}`)
	chat, _, _ := lan.ask(gin.H{"text": "Chào"}, func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		return appChatSays("Dạ."), nil
	})
	for _, text := range []string{"Tin ba", "Tin bốn"} {
		lan.page(http.MethodPost, "/conversations/"+f.huy+"/messages", gin.H{"text": text, "send_at": time.Now().Add(time.Hour), "thread_id": chat}, 202)
	}
	lan.must(http.MethodDelete, "/chats/"+chat, nil, 204)
	f.comes(11*time.Minute, 1, func() bool { return lan.must(http.MethodGet, "/news", nil, 200)["waiting"] == float64(0) })
	news := lan.must(http.MethodGet, "/news", nil, 200)["chats"].([]any)
	if len(news) != 1 || len(lan.chat(news[0].(map[string]any)["id"].(string))) != 2 {
		t.Errorf("told in %v", news)
	}
}

// The same on Telegram: the card says when, and so does the news that it did
// not go out.
func TestAppChatTelegramSchedulesMySQL(t *testing.T) {
	f := newSendLater(t)
	s := newTelegramStub(t, f.appChatFixture)
	lan := f.member(t, "Lan", "member", `{"messages":"rw","company_zalo":"rw","app_chat_telegram":"rw"}`)
	token := telegramToken(0)
	s.connect(lan, token, 11)
	given, shown := f.at(9 * time.Hour)
	var got string
	f.model = toolOnce(&got, agents.ToolAppDo, gin.H{"action": "message_send", "id": f.huy, "fields": fmt.Sprintf(`{"text":"Dạ em chào anh","send_at":%q}`, given)})
	s.deliver(token, telegramWrites(11, gin.H{"text": "9h sáng mai gửi tin chào anh Huy"}))
	sent := s.sent()
	if len(sent) != 2 {
		t.Fatalf("sent %v, the tool said %s", sent, got)
	}
	card := sent[1]
	for _, words := range []string{"Hẹn gửi tin cho khách", "<b>Gửi lúc:</b> " + shown, "<b>Nội dung tin:</b> Dạ em chào anh", "<b>Lưu ý:</b> Khách nhắn thêm thì tin vẫn gửi", "Anh Huy Nón"} {
		if !strings.Contains(card.text(), words) {
			t.Errorf("the card does not say %q: %s", words, card.text())
		}
	}
	s.deliver(token, telegramPresses(11, card.buttons()[0][1]))
	edits := s.sent()
	if len(edits) == 0 || !strings.Contains(edits[len(edits)-1].text(), "Đã hẹn gửi lúc "+shown) || len(f.rows(inbox.Scheduled)) != 1 {
		t.Fatalf("confirmed: %v", edits)
	}
	db.DB.Model(&models.Channel{}).Where("id = ?", f.channel).Update("is_active", false)
	f.comes(time.Second, 1, func() bool {
		var waits int64
		db.DB.Model(&models.AppChatTelegramItem{}).Where("tenant_id = ? AND message_id <> ''", f.tenant).Count(&waits)
		return waits == 1
	})
	f.api.telegram.nudge(appchat.Owner{TenantID: f.tenant, UserID: lan.id})
	told := s.one()
	if text := told.text(); !strings.Contains(text, "Tin hẹn giờ</b> · Chưa gửi được") || !strings.Contains(text, "Tin hẹn gửi Anh Huy Nón lúc") || !strings.Contains(text, "kênh đang tắt") || !strings.Contains(text, "Dạ em chào anh") {
		t.Errorf("told %s", text)
	}
	if buttons := told.buttons(); len(buttons) != 1 || buttons[0][0] != "Mở hội thoại" || !strings.HasSuffix(buttons[0][1], "/messages?conv="+f.huy) {
		t.Errorf("buttons %v", buttons)
	}
}
