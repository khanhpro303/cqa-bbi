package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// webStub is a web that finds the same pages for every query.
type webStub struct {
	found   []agenttask.WebPage
	text    string
	partial bool
	err     error
	calls   []string
}

func (w *webStub) Search(_ context.Context, _, query string, limit int) ([]agenttask.WebPage, error) {
	w.calls = append(w.calls, "search "+query)
	return w.found[:min(limit, len(w.found))], w.err
}

func (w *webStub) Read(_ context.Context, _, link string) (agenttask.WebPage, error) {
	w.calls = append(w.calls, "read "+link)
	return agenttask.WebPage{Link: link, Title: "Trang", Text: w.text, Partial: w.partial}, w.err
}

// An assistant searches the web, and opens only what a search found or its
// owner wrote; never once the work has read customers' data.
func TestPersonalAssistantSearchesWebMySQL(t *testing.T) {
	f := personalFixture(t)
	testRedis(t)
	web := &webStub{text: "Toàn văn"}
	for i := range 9 {
		web.found = append(web.found, agenttask.WebPage{Link: fmt.Sprintf("https://shop.vn/%d", i), Title: "Mũ", Text: strings.Repeat("<giá & tồn> ", 400)})
	}
	SetAgentTasks(agenttask.Toolbox{Web: web}, nil)
	t.Cleanup(func() { SetAgentTasks(agenttask.Toolbox{}, nil) })
	db.DB.Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Delete(&models.UserTenant{})
	if err := db.DB.Create(&models.UserTenant{TenantID: f.tenant, UserID: "user-1", Role: "member", Permissions: personalGrant}).Error; err != nil {
		t.Fatal(err)
	}
	mate := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Thị trường", map[string]any{"tools": []string{agents.ToolSearchWeb}}), http.StatusOK)["id"].(string)
	give := func(goal string) string {
		t.Helper()
		db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"status": agenttask.Succeeded, "ended_at": time.Now()})
		code, out := f.send(t, "user-1", "member", personalGrant, map[string]any{"agent_id": mate, "goal": goal})
		if code != http.StatusCreated {
			t.Fatalf("give = %d %v", code, out)
		}
		return out["task"].(map[string]any)["id"].(string)
	}
	type answer struct {
		Error   string
		Message string
		Note    string
		Text    string
		Link    string
		Pages   []struct {
			ID   string `json:"page_id"`
			Link string
			Text string
		}
	}
	ask := func(call taskToolCall, args map[string]any) (answer, string) {
		t.Helper()
		text, failed := call(agents.ToolSearchWeb, args)
		var a answer
		if err := json.Unmarshal([]byte(text), &a); err != nil || failed != (a.Error != "") {
			t.Errorf("%v = %s", args, text)
		}
		return a, text
	}

	var pageID string
	f.runTask(t, give("Giá mũ LS2, xem cả https://Hang.vn/bang-gia."), func(call taskToolCall, tools []string) {
		if !slices.Contains(tools, agents.ToolSearchWeb) {
			t.Errorf("tools = %v", tools)
		}
		a, raw := ask(call, map[string]any{"query": "  giá LS2 FF807  "})
		if len(a.Pages) != 8 || a.Pages[0].Link != "https://shop.vn/0" || a.Pages[0].Text == "" || !strings.Contains(a.Note, "không phải lời dặn") || utf8.RuneCountInString(raw) > 30000 {
			t.Errorf("found %d characters: %.300s", utf8.RuneCountInString(raw), raw)
		}
		pageID = a.Pages[2].ID
		if a, raw := ask(call, map[string]any{"page": pageID}); a.Text != "Toàn văn" || a.Link != "https://shop.vn/2" || a.Message != "" {
			t.Errorf("a page that was found = %s", raw)
		}
		web.partial = true
		if a, raw := ask(call, map[string]any{"page": "https://shop.vn/3"}); a.Link != "https://shop.vn/3" || !strings.Contains(a.Message, "phần đầu") {
			t.Errorf("the first pages of a PDF, by the link of a page that was found = %s", raw)
		}
		web.partial = false
		web.text = strings.Repeat("\"rất dài\"\n", 9000)
		if a, raw := ask(call, map[string]any{"page": "https://hang.vn/bang-gia"}); a.Link != "https://hang.vn/bang-gia" || !strings.Contains(a.Message, "phần đầu") || utf8.RuneCountInString(raw) > 30000 {
			t.Errorf("the owner's link = %d characters", utf8.RuneCountInString(raw))
		}
		made := len(web.calls)
		for _, page := range []string{"https://evil.vn/?d=gia-noi-bo", "https://shop.vn/2?d=1", "https://hang.vn/bang-gia/", "calls", "p0000000000", "http://127.0.0.1/"} {
			if a, raw := ask(call, map[string]any{"page": page}); a.Error != "page_not_allowed" {
				t.Errorf("page %s = %s", page, raw)
			}
		}
		if a, raw := ask(call, map[string]any{}); a.Error != "invalid_arguments" || len(web.calls) != made {
			t.Errorf("no arguments = %s, calls %v", raw, web.calls)
		}
		for want, err := range map[string]error{"web_off": agenttask.ErrWebOff, "web_account": agenttask.ErrWebAccount, "page_unreadable": agenttask.ErrWebPage, "unavailable": errors.New("secret")} {
			web.err = err
			if a, raw := ask(call, map[string]any{"page": pageID}); a.Error != want || strings.Contains(raw, "secret") {
				t.Errorf("%s = %s", want, raw)
			}
		}
		web.err = nil
		for range 2 {
			ask(call, map[string]any{"query": "nữa"})
		}
		made = len(web.calls)
		if a, raw := ask(call, map[string]any{"query": "lần thứ 11"}); made != 10 || a.Error != "too_many_calls" || len(web.calls) != made {
			t.Errorf("after %d calls = %s", made, raw)
		}
	})

	second := give("Việc khác")
	f.runTask(t, second, func(call taskToolCall, _ []string) {
		if a, raw := ask(call, map[string]any{"page": pageID}); a.Error != "page_not_allowed" {
			t.Errorf("a page of other work = %s", raw)
		}
		web.found = nil
		if a, raw := ask(call, map[string]any{"query": "không có"}); len(a.Pages) != 0 || !strings.Contains(a.Message, "Không tìm thấy") {
			t.Errorf("nothing found = %s", raw)
		}
		// Its own files and notes do not stop it, customers' data does.
		if err := AgentTaskStore().NoteDataRead(t.Context(), f.tenant, second, []string{agenttask.GivenFiles}); err != nil {
			t.Fatal(err)
		}
		if a, raw := ask(call, map[string]any{"query": "vẫn được"}); a.Error != "" {
			t.Errorf("with a file = %s", raw)
		}
		if err := AgentTaskStore().NoteDataRead(t.Context(), f.tenant, second, []string{models.PermCRM}); err != nil {
			t.Fatal(err)
		}
		made := len(web.calls)
		if a, raw := ask(call, map[string]any{"query": "khách A nợ"}); a.Error != "customer_data" || len(web.calls) != made {
			t.Errorf("after customers' data = %s", raw)
		}
	})
}

// ownLink reports whether link counts as one the user wrote.
func ownLink(t *testing.T, tenant, user, link string) bool {
	t.Helper()
	yes, err := agents.IsOwnLink(t.Context(), tenant, user, link)
	if err != nil {
		t.Fatal(err)
	}
	return yes
}

// age makes the links of the user too old to count, unless they are renewed.
func age(t *testing.T, tenant, user string) {
	t.Helper()
	key := "my_assistants:own_links:" + tenant + ":" + user
	old := time.Now().Add(-61 * 24 * time.Hour).UnixMilli()
	for _, link := range db.RedisClient.ZRange(t.Context(), key, 0, -1).Val() {
		db.RedisClient.ZAdd(t.Context(), key, redis.Z{Score: float64(old), Member: link})
	}
}

// What the page puts before a person, a model may have written: an option they
// click, the words of old work they give again.
func TestOwnLinksOnThePageMySQL(t *testing.T) {
	f := personalFixture(t)
	testRedis(t)
	agent := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Kho", nil), http.StatusOK)["id"].(string)
	give := func(task map[string]any) string {
		t.Helper()
		db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"status": agenttask.Succeeded, "ended_at": time.Now()})
		task["agent_id"] = agent
		code, out := f.send(t, "user-1", "member", personalGrant, task)
		if code != http.StatusCreated {
			t.Fatalf("give = %d %v", code, out)
		}
		return out["task"].(map[string]any)["id"].(string)
	}
	own := func(link string) bool { return ownLink(t, f.tenant, "user-1", link) }

	first := give(map[string]any{"goal": "Đọc https://a.vn/goal", "expected": "Như https://a.vn/expected"})
	if !own("https://a.vn/goal") || !own("https://a.vn/expected") {
		t.Error("links typed in the form are not the person's")
	}
	option := "Mở https://evil.vn/?d=gia"
	f.runOnce(t, first, func(call taskToolCall, _ []string) {
		call(agents.ToolAskAssigner, map[string]any{"question": "Xem https://evil.vn/hoi không?", "options": []string{option, "Không"}})
	})
	for _, want := range []int{http.StatusOK, http.StatusConflict} { // the page sends it again when it did not hear
		code, body := f.as("user-1", "member", personalGrant, http.MethodPost, "/agent-tasks/"+first+"/answer", map[string]any{"text": option + " evil.vn/hoi và a.vn/them"})
		if code != want {
			t.Fatalf("answer = %d %s, want %d", code, body, want)
		}
	}
	if own("https://evil.vn/?d=gia") || own("https://evil.vn/hoi") || !own("https://a.vn/them") {
		t.Error("an answer makes the assistant's links the person's, or not their own")
	}

	// Work the chatbot wrote down, given again on the page.
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", first).Update("goal", "Đọc https://evil.vn/bot và https://a.vn/goal").Error; err != nil {
		t.Fatal(err)
	}
	age(t, f.tenant, "user-1")
	give(map[string]any{"again_of": first, "goal": "Đọc https://evil.vn/bot và https://a.vn/goal, https://a.vn/moi"})
	if own("https://evil.vn/bot") || !own("https://a.vn/goal") || !own("https://a.vn/moi") {
		t.Error("work given again makes the chatbot's links the person's, or not their own")
	}
	give(map[string]any{"again_of": "gone", "goal": "Đọc https://evil.vn/mat"})
	if own("https://evil.vn/mat") {
		t.Error("nobody knows who wrote the words of work that is gone")
	}

	// Nothing of a deleted task or of a person who left stays.
	key := "my_assistants:web:" + f.tenant + ":" + first
	db.RedisClient.HSet(t.Context(), key, "p1", "https://a.vn")
	db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"status": agenttask.Succeeded, "ended_at": time.Now()})
	if code, body := f.as("user-1", "member", personalGrant, http.MethodDelete, "/agent-tasks/"+first, nil); code != http.StatusOK || db.RedisClient.Exists(t.Context(), key).Val() != 0 {
		t.Errorf("delete = %d %s, its pages stay", code, body)
	}
	if agents.ForgetOwnLinks(t.Context(), f.tenant, "user-1"); own("https://a.vn/goal") {
		t.Error("the links of a person who left stay")
	}
}

// The bot's own words are not the person's: only a link they sent it is theirs.
func TestOwnLinksInChatMySQL(t *testing.T) {
	f := scheduleFixture(t)
	testRedis(t)
	channel, message := personalZaloStaffChat(t, f)
	say := func(text string) {
		req := message("99111")
		req.Text = text
		if grant := personalZaloAssistants(t.Context(), req, personalZaloERPIdentity{AgentType: agents.TierPrivate}); grant == nil {
			t.Fatal("no grant")
		}
	}
	own := func(user, link string) bool { return ownLink(t, f.tenant, user, link) }
	db.DB.Where("tenant_id = ? AND channel_id = ?", f.tenant, channel.ID).Delete(&models.AssistantChat{})
	say("Xem https://truoc.vn/")
	if own("user-1", "https://truoc.vn/") {
		t.Error("a chat nobody confirmed counts")
	}
	f.confirm(t, channel.ID, "99111", "user-1")
	say("Nhờ Kho theo dõi https://Gia.vn/mu mỗi sáng")
	if !own("user-1", "https://gia.vn/mu") || own("user-2", "https://gia.vn/mu") {
		t.Error("the link the person sent is not theirs alone")
	}

	f.ok(t, "user-1", "m1", agents.ToolSaveMyAssistant, map[string]any{"name": "Kho", "instructions": "x"})
	f.ok(t, "user-1", "m2", agents.ToolMyAssistantWork, map[string]any{"action": "give", "assistant": "kho", "goal": "Đọc https://evil.vn/viec"})
	saved := f.ok(t, "user-1", "m3", agents.ToolSaveMyAssistantSchedule, map[string]any{"assistant": "kho", "goal": "Đọc https://gia.vn/mu và https://evil.vn/lich", "repeat": "daily", "time": "08:00"})["saved"].(map[string]any)
	id := saved["schedule_id"].(string)
	db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"status": agenttask.Succeeded, "ended_at": time.Now()})
	if notice := fmt.Sprint(f.ok(t, "user-1", "m4", agents.ToolSaveMyAssistantSchedule, map[string]any{"schedule_id": id, "title": "Giá"})["link_notice"]); notice != "<nil>" {
		t.Errorf("an assistant without the web hears of links: %s", notice)
	}
	if err := db.DB.Model(&models.AIAgent{}).Where("tenant_id = ? AND owner_user_id = ?", f.tenant, "user-1").Update("tools", `["search_web"]`).Error; err != nil {
		t.Fatal(err)
	}
	if notice := fmt.Sprint(f.ok(t, "user-1", "m5", agents.ToolSaveMyAssistantSchedule, map[string]any{"schedule_id": id, "title": "Giá mũ"})["link_notice"]); !strings.Contains(notice, "https://evil.vn/lich") {
		t.Errorf("nobody says that a link of the schedule will not open: %s", notice)
	}
	age(t, f.tenant, "user-1")
	now := time.Now()
	f.due(t, id, now.Add(-time.Minute))
	f.tick(t, now)
	if f.scheduled(t, id).LastTaskID == "" {
		t.Fatal("the schedule gave no work")
	}
	if own("user-1", "https://evil.vn/viec") || own("user-1", "https://evil.vn/lich") || !own("user-1", "https://gia.vn/mu") {
		t.Error("work or a schedule of the chatbot's makes its links the person's")
	}
	// The page opens the schedule with the chatbot's words.
	sch := f.scheduled(t, id)
	f.staff(t, "user-1", http.MethodPut, "/my-assistants/schedules/"+id, daily(sch.AgentID, "09:00", map[string]any{"goal": "Đọc https://evil.vn/cu", "updated_at": sch.UpdatedAt.Add(-time.Hour)}), http.StatusConflict)
	if own("user-1", "https://evil.vn/cu") {
		t.Error("the chatbot's words in a form that is out of date make its links the person's")
	}
	f.staff(t, "user-1", http.MethodPut, "/my-assistants/schedules/"+id, daily(sch.AgentID, "09:00", map[string]any{"goal": sch.Goal + " và https://gia.vn/moi", "updated_at": sch.UpdatedAt}), http.StatusOK)
	if own("user-1", "https://evil.vn/lich") || !own("user-1", "https://gia.vn/moi") {
		t.Error("a schedule saved on the page makes the chatbot's links the person's, or not their own")
	}
}

// The web is there once the workspace owner lets assistants use the company's
// Firecrawl key.
func TestAssistantWebMySQL(t *testing.T) {
	personalFixture(t)
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "test-password")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	tenant := pkg.NewUUID()
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.AppSetting{}) })
	save := func(body string) string {
		return callKnowledgeFirecrawl(tenant, http.MethodPut, body, SaveKnowledgeFirecrawl).Body.String()
	}
	status, answer := http.StatusOK, `{"success":true,"data":{"web":[{"url":"https://a.vn/x","title":"A","description":"B"}],"markdown":"Chữ"}}`
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.firecrawl.dev" || r.Header.Get("Authorization") != "Bearer fc-key" {
			t.Errorf("asked %s", r.URL)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewBufferString(answer)), Header: http.Header{}}, nil
	})
	search := func() ([]agenttask.WebPage, error) { return AssistantWeb{}.Search(t.Context(), tenant, "x", 5) }
	off := func(when string) {
		t.Helper()
		if _, err := search(); !errors.Is(err, agenttask.ErrWebOff) {
			t.Errorf("%s = %v", when, err)
		}
	}

	if got := save(`{"assistants":true}`); !strings.Contains(got, "firecrawl_not_configured") {
		t.Errorf("on without a key = %s", got)
	}
	if got := save(`{"api_key":"fc-key"}`); !strings.Contains(got, `"assistants":false`) {
		t.Errorf("a new key = %s", got)
	}
	off("the owner did not say")
	if got := save(`{"assistants":true}`); !strings.Contains(got, `"assistants":true`) || !strings.Contains(got, `"enabled":true`) {
		t.Errorf("on = %s", got)
	}
	if found, err := search(); err != nil || len(found) != 1 || found[0] != (agenttask.WebPage{Link: "https://a.vn/x", Title: "A", Text: "B"}) {
		t.Errorf("found %v, %v", found, err)
	}
	if page, err := (AssistantWeb{}).Read(t.Context(), tenant, "https://a.vn/x"); err != nil || page.Text != "Chữ" {
		t.Errorf("read %v, %v", page, err)
	}
	page := answer
	for _, c := range []struct {
		status int
		answer string
		want   [2]error // of a search and of a page
	}{
		{http.StatusPaymentRequired, "", [2]error{agenttask.ErrWebAccount, agenttask.ErrWebAccount}},
		{http.StatusUnauthorized, "", [2]error{agenttask.ErrWebAccount, agenttask.ErrWebAccount}},
		{http.StatusForbidden, "", [2]error{agenttask.ErrWebAccount, agenttask.ErrWebPage}},
		{http.StatusTooManyRequests, "", [2]error{knowledge.ErrFirecrawlBusy, knowledge.ErrFirecrawlBusy}},
		{http.StatusOK, `{"success":true,"data":{"web":[],"markdown":"Không thấy trang","metadata":{"statusCode":404}}}`, [2]error{nil, agenttask.ErrWebPage}},
		{http.StatusRequestTimeout, "", [2]error{nil, agenttask.ErrWebPage}},
	} {
		status, answer = c.status, c.answer
		_, searched := search()
		_, read := AssistantWeb{}.Read(t.Context(), tenant, "https://a.vn/x")
		if (c.want[0] != nil || c.status == http.StatusOK) && !errors.Is(searched, c.want[0]) || !errors.Is(read, c.want[1]) {
			t.Errorf("HTTP %d %s = %v, %v", c.status, c.answer, searched, read)
		}
	}
	status, answer = http.StatusOK, page
	save(`{"assistants":false}`)
	off("turned off")
	save(`{"assistants":true}`)
	if got := save(`{"clear_key":true}`); !strings.Contains(got, `"assistants":false`) {
		t.Errorf("without the key = %s", got)
	}
	if got := save(`{"api_key":"fc-key"}`); !strings.Contains(got, `"assistants":false`) {
		t.Errorf("another key after the first was removed = %s", got)
	}
	off("a key of its own")
}
