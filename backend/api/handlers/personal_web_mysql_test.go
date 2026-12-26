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

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// webStub is a web that finds the same pages for every query.
type webStub struct {
	found []agenttask.WebPage
	text  string
	err   error
	calls []string
}

func (w *webStub) Search(_ context.Context, _, query string, limit int) ([]agenttask.WebPage, error) {
	w.calls = append(w.calls, "search "+query)
	return w.found[:min(limit, len(w.found))], w.err
}

func (w *webStub) Read(_ context.Context, _, link string) (agenttask.WebPage, error) {
	w.calls = append(w.calls, "read "+link)
	return agenttask.WebPage{Link: link, Title: "Trang", Text: w.text}, w.err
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
		if a, raw := ask(call, map[string]any{"page": "https://shop.vn/3"}); a.Link != "https://shop.vn/3" {
			t.Errorf("by the link of a page that was found = %s", raw)
		}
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

// The bot's own words are not the person's: only a link they sent it, on Zalo
// or on the page, is theirs.
func TestOwnLinksMySQL(t *testing.T) {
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
	own := func(user, link string) bool {
		t.Helper()
		yes, err := agents.IsOwnLink(t.Context(), f.tenant, user, link)
		if err != nil {
			t.Fatal(err)
		}
		return yes
	}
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
	const tool = agents.ToolSaveMyAssistantSchedule
	f.refused(t, "user-1", "m2", tool, map[string]any{"assistant": "kho", "goal": "Đọc https://evil.vn/?d=1", "repeat": "daily", "time": "08:00"}, "link_not_from_user")
	saved := f.ok(t, "user-1", "m2", tool, map[string]any{"assistant": "kho", "goal": "Đọc https://gia.vn/mu", "repeat": "daily", "time": "08:00"})["saved"].(map[string]any)
	id := saved["schedule_id"].(string)
	db.RedisClient.FlushDB(t.Context())
	f.ok(t, "user-1", "m3", tool, map[string]any{"schedule_id": id, "expected": "Bảng", "time": "09:00"}) // the link was in it before
	f.refused(t, "user-1", "m4", tool, map[string]any{"schedule_id": id, "expected": "Như https://evil.vn"}, "link_not_from_user")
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
	for code, want := range map[int][2]error{http.StatusPaymentRequired: {agenttask.ErrWebAccount, agenttask.ErrWebAccount}, http.StatusForbidden: {agenttask.ErrWebAccount, agenttask.ErrWebPage}} {
		status = code
		_, searched := search()
		_, read := AssistantWeb{}.Read(t.Context(), tenant, "https://a.vn/x")
		if !errors.Is(searched, want[0]) || !errors.Is(read, want[1]) {
			t.Errorf("HTTP %d = %v, %v", code, searched, read)
		}
	}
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
