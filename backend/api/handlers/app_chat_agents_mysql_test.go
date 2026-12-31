package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func appChatOK(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	return appChatSays("Vâng."), nil
}

// post sends a question with files, as the page does.
func (m *appChatMember) post(ask gin.H, files ...givenFile) (int, map[string]any) {
	m.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	raw, _ := json.Marshal(ask)
	_ = form.WriteField("message", string(raw))
	for _, f := range files {
		part, err := form.CreateFormFile("files", f.name)
		if err != nil {
			m.Fatal(err)
		}
		_, _ = part.Write([]byte(f.data))
	}
	_ = form.Close()
	req := httptest.NewRequest(http.MethodPost, "/app-chat/messages", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	m.router().ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// send is post, followed to the end of the answer; it returns the chat and the
// question.
func (m *appChatMember) send(ask gin.H, model appChatModelStub, files ...givenFile) (string, map[string]any) {
	m.Helper()
	m.f.mu.Lock()
	m.f.seen = nil
	m.f.mu.Unlock()
	m.f.model = model
	code, out := m.post(ask, files...)
	if code != http.StatusAccepted {
		m.Fatalf("send = %d %v", code, out)
	}
	m.follow(out["answer"].(map[string]any)["id"].(string))
	return out["chat"].(map[string]any)["id"].(string), out["question"].(map[string]any)
}

// told is all the model read in the last turn's first request.
func (f *appChatFixture) told() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen[0].System + "\n" + fmt.Sprint(f.seen[0].Messages)
}

func (f *appChatFixture) offered(tool string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.seen[0].Tools, func(spec ai.ToolSpec) bool { return spec.Name == tool })
}

func (m *appChatMember) chat(id string) (messages []map[string]any) {
	m.Helper()
	for _, message := range m.must(http.MethodGet, "/chats/"+id, nil, http.StatusOK)["messages"].([]any) {
		messages = append(messages, message.(map[string]any))
	}
	return messages
}

// assistant is one of the member's own, who may have them from now on.
func (m *appChatMember) assistant(name string, tools ...string) string {
	m.Helper()
	encrypted, err := pkg.Encrypt([]byte("sk-fixture"), stockFixtureSigningKey)
	if err != nil {
		m.Fatal(err)
	}
	key := models.AppSetting{TenantID: m.f.tenant, SettingKey: ai.ProviderAPIKeySettingKey("openai")}
	if err := db.DB.Where(key).Attrs(models.AppSetting{ID: pkg.NewUUID(), ValueEncrypted: encrypted}).FirstOrCreate(&key).Error; err != nil {
		m.Fatal(err)
	}
	return m.f.staff(m.T, m.id, http.MethodPost, "/my-assistants", assistantDraft(name, map[string]any{"tools": tools}), http.StatusOK)["id"].(string)
}

// Any member sends files, which the assistant reads with the tool personal
// assistants have, in that chat alone; they go with the chat.
func TestAppChatReadsFilesMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	lan, minh := f.member(t, "Lan", "member", `{}`), f.member(t, "Minh", "member", `{}`)
	debts := givenFile{"công nợ.csv", "Khách,Số dư\nHuy,1500\nLan,200\n"}
	var got string
	chat, question := lan.send(gin.H{"text": ""}, toolOnce(&got, agents.ToolReadFile, gin.H{}), debts, givenFile{"ghi chú.txt", "Gọi lại cho Huy"})
	files := question["files"].([]any)
	if len(files) != 2 || files[0].(map[string]any)["name"] != "công nợ.csv" || files[0].(map[string]any)["size"] != float64(len(debts.data)) {
		t.Fatalf("files = %v", files)
	}
	id := files[0].(map[string]any)["id"].(string)
	if told := f.told(); !strings.Contains(told, "file_id "+id+": công nợ.csv, 1 KB, kèm tin này") || !strings.Contains(got, "ghi chú.txt") {
		t.Errorf("the model is not told of the files, or the tool said %s", got)
	}
	if title := lan.must(http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any)["title"]; title != "công nợ.csv" {
		t.Errorf("a chat of files alone is named %q", title)
	}
	read := func(who *appChatMember, body gin.H, args gin.H) string {
		t.Helper()
		who.ask(body, toolOnce(&got, agents.ToolReadFile, args))
		return got
	}
	if text := read(lan, gin.H{"chat_id": chat, "text": "Huy nợ bao nhiêu?"}, gin.H{"file_id": id, "find": "huy"}); !strings.Contains(text, "1500") || !strings.Contains(text, `"matched":1`) {
		t.Errorf("read_file = %s", text)
	}
	if told := f.told(); !strings.Contains(told, "gửi trước đó") || !strings.Contains(told, "(Chỉ gửi file, không nói gì.)") {
		t.Errorf("a later turn is told = %s", told)
	}

	// Nobody else, and no other chat, reads it.
	if text := read(minh, gin.H{"text": "Đọc"}, gin.H{"file_id": id}); !strings.Contains(text, "file_not_found") {
		t.Errorf("a colleague's assistant read %s", text)
	}
	if text := read(lan, gin.H{"text": "Đọc"}, gin.H{"file_id": id}); !strings.Contains(text, "file_not_found") {
		t.Errorf("another chat read %s", text)
	}
	minh.must(http.MethodGet, "/files/"+id, nil, http.StatusNotFound)
	w := httptest.NewRecorder()
	lan.router().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/app-chat/files/"+id, nil))
	if w.Code != http.StatusOK || w.Body.String() != debts.data || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("download = %d %v %q", w.Code, w.Header(), w.Body)
	}

	// What cannot be read, or is too much, is refused with nothing kept.
	var before, after int64
	db.DB.Model(&models.AppChatMessage{}).Where("tenant_id = ?", f.tenant).Count(&before)
	first := lan.chat(chat)[0]["id"]
	for _, c := range []struct {
		ask  gin.H
		sent []givenFile
		want string
	}{
		{gin.H{"chat_id": chat, "text": "Đọc"}, []givenFile{{"hỏng.xlsx", "không phải excel"}}, "agent_task_file_refused"},
		{gin.H{"chat_id": chat, "text": "Đọc"}, slices.Repeat([]givenFile{debts}, appchat.MaxFiles+1), "agent_task_file_refused"},
		{gin.H{"chat_id": chat, "text": "Đọc", "replace": first}, slices.Repeat([]givenFile{debts}, appchat.MaxFiles-1), "too_many_files"}, // it has two
		{gin.H{"chat_id": chat, "text": " "}, nil, "invalid_message"},
		{gin.H{"chat_id": chat, "text": "", "replace": first, "keep_files": []string{}}, nil, "invalid_message"},
	} {
		if code, out := lan.post(c.ask, c.sent...); code != http.StatusBadRequest || out["error"] != c.want {
			t.Errorf("%v with %d files = %d %v, want %s", c.ask, len(c.sent), code, out, c.want)
		}
	}
	if db.DB.Model(&models.AppChatMessage{}).Where("tenant_id = ?", f.tenant).Count(&after); after != before {
		t.Errorf("a refused question left %d messages", after-before)
	}

	// Asked again, a question has its files; the member may take one away.
	_, question = lan.send(gin.H{"chat_id": chat, "text": "Tóm tắt", "replace": first}, appChatOK)
	if kept := question["files"].([]any); len(kept) != 2 {
		t.Errorf("asked again with %v", kept)
	}
	_, question = lan.send(gin.H{"chat_id": chat, "text": "Tóm tắt", "replace": question["id"], "keep_files": []string{id}}, appChatOK, givenFile{"mới.txt", "Mới"})
	if kept := fmt.Sprint(question["files"]); len(question["files"].([]any)) != 2 || !strings.Contains(kept, id) || !strings.Contains(kept, "mới.txt") {
		t.Errorf("asked again without one file: %s", kept)
	}

	lan.must(http.MethodDelete, "/chats/"+chat, nil, http.StatusNoContent)
	if db.DB.Model(&models.AppChatFile{}).Where("tenant_id = ?", f.tenant).Count(&after); after != 0 {
		t.Errorf("%d files of a deleted chat stay", after)
	}
}

// The chat uses the web once the owner lets it, and no longer than it holds no
// customer's data.
func TestAppChatSearchesWebMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	testRedis(t)
	f.scope(t, "orders", "all")
	web := &webStub{text: "Toàn văn", found: []agenttask.WebPage{{Link: "https://shop.vn/mu", Title: "Mũ", Text: "Giá 2 triệu"}}}
	f.api.web = web
	owner, lan := f.member(t, "Mai", "owner", `{}`), f.member(t, "Lan", "member", `{"orders":"r","crm":"r"}`)
	setting := func(body gin.H) string {
		raw, _ := json.Marshal(body)
		return callKnowledgeFirecrawl(f.tenant, http.MethodPut, string(raw), SaveKnowledgeFirecrawl).Body.String()
	}
	told := func() []string { return appChatToolList(lan.must(http.MethodGet, "", nil, http.StatusOK)) }
	var got string
	search := toolOnce(&got, agents.ToolSearchWeb, gin.H{"query": "giá mũ LS2"})

	if lan.ask(gin.H{"text": "Giá mũ?"}, search); f.offered(agents.ToolSearchWeb) || len(web.calls) != 0 || slices.Contains(told(), agents.ToolSearchWeb) {
		t.Errorf("the web is there before the owner said so: %s", got)
	}
	setting(gin.H{"api_key": "fc-key"})
	if out := setting(gin.H{"assistants": true}); !strings.Contains(out, `"app_chat":false`) || slices.Contains(told(), agents.ToolSearchWeb) {
		t.Errorf("the assistants' switch opens the web to the chat: %s", out)
	}
	if out := setting(gin.H{"app_chat": true}); !strings.Contains(out, `"app_chat":true`) || !strings.Contains(out, `"assistants":true`) || !slices.Contains(told(), agents.ToolSearchWeb) {
		t.Fatalf("on = %s, %v", out, told())
	}

	chat, answer, _ := lan.ask(gin.H{"text": "Giá mũ ở https://hang.vn/gia và ngoài kia?"}, search)
	if !strings.Contains(got, "https://shop.vn/mu") || !strings.Contains(fmt.Sprint(answer["steps"]), agents.ToolSearchWeb) {
		t.Errorf("found %s", got)
	}
	for page, want := range map[string]string{"https://shop.vn/mu": "Toàn văn", "https://hang.vn/gia": "Toàn văn", "https://evil.vn/?d=gia": "page_not_allowed"} {
		if lan.ask(gin.H{"chat_id": chat, "text": "Đọc trang đó"}, toolOnce(&got, agents.ToolSearchWeb, gin.H{"page": page})); !strings.Contains(got, want) {
			t.Errorf("page %s = %s", page, got)
		}
	}
	// What one chat found, another does not open.
	if lan.ask(gin.H{"text": "Đọc trang đó"}, toolOnce(&got, agents.ToolSearchWeb, gin.H{"page": "https://shop.vn/mu"})); !strings.Contains(got, "page_not_allowed") {
		t.Errorf("a page of another chat = %s", got)
	}
	// One answer asks so many times.
	made, turns := len(web.calls), 0
	lan.ask(gin.H{"chat_id": chat, "text": "Tìm kỹ"}, func(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		if turns++; turns > agenttask.ChatWebCalls+1 {
			got = req.Messages[len(req.Messages)-1].Text
			return appChatSays("Hết lượt."), nil
		}
		return appChatCalls(agents.ToolSearchWeb, gin.H{"query": fmt.Sprint("lần ", turns)}), nil
	})
	if len(web.calls)-made != agenttask.ChatWebCalls || !strings.Contains(got, "too_many_calls") {
		t.Errorf("%d calls in one answer, then %s", len(web.calls)-made, got)
	}

	// An order read: closed at once, within the same answer and after it.
	made, turns = len(web.calls), 0
	lan.ask(gin.H{"chat_id": chat, "text": "Đơn của Huy so với giá ngoài?"}, func(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		switch turns++; turns {
		case 1:
			return appChatCalls(agents.ToolLookupOrder, gin.H{"customer_name": "Huy"}), nil
		case 2:
			return appChatCalls(agents.ToolSearchWeb, gin.H{"query": "Huy"}), nil
		}
		got = req.Messages[len(req.Messages)-1].Text
		return appChatSays("Không ra web được."), nil
	})
	if !strings.Contains(got, "customer_data") || len(web.calls) != made {
		t.Errorf("after an order = %s", got)
	}
	if lan.ask(gin.H{"chat_id": chat, "text": "Tìm tiếp"}, search); !strings.Contains(got, "customer_data") || len(web.calls) != made {
		t.Errorf("a later turn = %s", got)
	}
	if lan.ask(gin.H{"text": "Giá mũ?"}, search); !strings.Contains(got, "shop.vn") {
		t.Errorf("a new chat = %s", got)
	}
	// A tool that nobody listed as harmless closes it too.
	if agents.AppChatKeepsWeb("some_new_tool") || !agents.AppChatKeepsWeb(agents.ToolReadFile) {
		t.Error("the list of harmless tools is not one")
	}

	if owner.ask(gin.H{"text": "Giá?"}, search); !strings.Contains(got, "shop.vn") {
		t.Errorf("the owner's chat = %s", got)
	}
	if out := setting(gin.H{"app_chat": false}); !strings.Contains(out, `"assistants":true`) || slices.Contains(told(), agents.ToolSearchWeb) {
		t.Errorf("off = %s", out)
	}
	setting(gin.H{"app_chat": true})
	setting(gin.H{"clear_key": true})
	if out := setting(gin.H{"api_key": "fc-other"}); !strings.Contains(out, `"app_chat":false`) {
		t.Errorf("a new key opens the web by itself: %s", out)
	}
}

// taughtERP adds what the company taught about a customer to a harmless result.
type taughtERP struct{ native.ToolServer }

func (e taughtERP) CallTool(ctx context.Context, tenantID string, auth native.Auth, name string, args json.RawMessage) (native.ToolResult, error) {
	result, err := e.ToolServer.CallTool(ctx, tenantID, auth, name, args)
	result.Text += agentmemory.ToolAddendum([]models.AgentMemory{{Content: "Huy hay trả chậm"}}, 0)
	return result, err
}

// Customers' data also comes by ways that no tool name tells: it closes the
// chat to the web for good.
func TestAppChatClosesTheWebForGoodMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	testRedis(t)
	web := &webStub{found: []agenttask.WebPage{{Link: "https://shop.vn/mu", Title: "Mũ", Text: "Giá 2 triệu"}}}
	f.api.web = web
	lan := f.member(t, "Lan", "member", `{"personal_assistants":"rw","crm":"r"}`)
	minh := f.member(t, "Minh", "member", personalGrant)
	for _, body := range []string{`{"api_key":"fc-key"}`, `{"app_chat":true}`} {
		callKnowledgeFirecrawl(f.tenant, http.MethodPut, body, SaveKnowledgeFirecrawl)
	}
	var got string
	search := toolOnce(&got, agents.ToolSearchWeb, gin.H{"query": "giá mũ"})
	closed := func(what string, want bool, who *appChatMember, ask gin.H) string {
		t.Helper()
		made := len(web.calls)
		chat, _, _ := who.ask(ask, search)
		if refused := strings.Contains(got, "customer_data"); refused != want || refused == (len(web.calls) > made) {
			t.Errorf("%s: %s", what, got)
		}
		return chat
	}

	// An assistant waits for an answer about a customer: its question is in the prompt.
	now := time.Now().UTC().Truncate(time.Millisecond)
	until, id := now.Add(time.Hour), pkg.NewUUID()
	asked, _ := json.Marshal(agenttask.Question{Kind: agenttask.AskQuestion, Text: "Huy nợ 1500, nhắc không?", At: now})
	task := models.AgentTask{ID: id, TenantID: f.tenant, RootID: id, AssignerKind: "user", AssignerID: lan.id, CreatedBy: lan.id, OwnerUserID: lan.id, DataPermissions: "crm",
		AgentID: lan.assistant("Kế toán"), Title: "Công nợ", Goal: "Soạn", GoalHash: id, Status: agenttask.WaitingHuman, Question: asked, BudgetUSD: 1, WaitUntil: &until, CreatedAt: now, UpdatedAt: now}
	if err := db.DB.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	chat, _, _ := lan.ask(gin.H{"text": "Có việc gì đang chờ?"}, appChatOK)
	if !strings.Contains(f.told(), "Huy nợ 1500") {
		t.Fatal("the question is not in the prompt")
	}
	closed("while it waits", true, lan, gin.H{"text": "Giá mũ?"})
	// One who may not read the question has none of it in the prompt.
	theirs := task
	theirs.ID, theirs.OwnerUserID, theirs.AgentID = pkg.NewUUID(), minh.id, minh.assistant("Của Minh")
	theirs.RootID, theirs.GoalHash = theirs.ID, theirs.ID
	if err := db.DB.Create(&theirs).Error; err != nil {
		t.Fatal(err)
	}
	if closed("without the right to read it", false, minh, gin.H{"text": "Giá mũ?"}); strings.Contains(f.told(), "Huy nợ 1500") {
		t.Error("the prompt tells what its member may not read")
	}
	if err := db.DB.Model(&task).Updates(map[string]any{"status": agenttask.Succeeded}).Error; err != nil {
		t.Fatal(err)
	}
	closed("the chat that held the question", true, lan, gin.H{"chat_id": chat, "text": "Giá mũ?"})
	chat = closed("a new chat", false, lan, gin.H{"text": "Giá mũ?"})

	// What was taught about a customer comes with a product.
	erp := f.api.erp
	f.api.erp = taughtERP{erp}
	lan.ask(gin.H{"chat_id": chat, "text": "Còn mũ LS2?"}, toolOnce(&got, "search_products", gin.H{"query": "LS2"}))
	if f.api.erp = erp; !strings.Contains(got, "Huy hay trả chậm") {
		t.Fatalf("the tool said %s", got)
	}
	closed("after a memory of a customer", true, lan, gin.H{"chat_id": chat, "text": "Giá mũ ngoài kia?"})
}

// Work given to a tagged agent is the work the pages give; the chat it was
// given in hears of it.
func TestAppChatGivesAndReportsWorkMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	lan, minh := f.member(t, "Lan", "member", bothGrants), f.member(t, "Minh", "member", personalGrant)
	mine := lan.assistant("Kế toán nội bộ")
	theirs := minh.assistant("Của Minh")
	tagged := func(who *appChatMember) string {
		return fmt.Sprint(who.must(http.MethodGet, "/agents", nil, http.StatusOK)["agents"])
	}
	if list := tagged(lan); !strings.Contains(list, mine) || !strings.Contains(list, f.agentID) || strings.Contains(list, theirs) {
		t.Errorf("Lan may tag %s", list)
	}
	if list := tagged(minh); strings.Contains(list, mine) || strings.Contains(list, f.agentID) || !strings.Contains(list, theirs) {
		t.Errorf("Minh may tag %s", list)
	}
	if list := tagged(f.member(t, "Tú", "member", `{}`)); list != "[]" {
		t.Errorf("a member without either grant may tag %s", list)
	}

	var got string
	give := toolOnce(&got, agents.ToolMyAssistantWork, gin.H{"action": "give", "assistant": "Kế toán nội bộ", "title": "Công nợ", "goal": "Tổng hợp công nợ"})
	chat, _, cards := lan.ask(gin.H{"text": "@Kế toán nội bộ tổng hợp công nợ", "mentions": []string{mine, theirs}}, give)
	if told := f.told(); !strings.Contains(told, `my_assistant_work (action=give, assistant="Kế toán nội bộ")`) || strings.Contains(told, "Của Minh") {
		t.Errorf("tagged = %s", told)
	}
	if message := lan.chat(chat)[0]; fmt.Sprint(message["mentions"]) != fmt.Sprintf("[map[id:%s name:Kế toán nội bộ personal:true]]", mine) {
		t.Errorf("the question's tags = %v", message["mentions"])
	}
	tasks := func() (all []models.AgentTask) {
		db.DB.Where("tenant_id = ?", f.tenant).Order("created_at").Find(&all)
		return all
	}
	if len(cards) != 1 || len(tasks()) != 0 {
		t.Fatalf("cards = %v, the tool said %s, %d tasks before a yes", cards, got, len(tasks()))
	}
	confirm := func(who *appChatMember, card map[string]any) map[string]any {
		t.Helper()
		return who.must(http.MethodPost, "/actions/"+card["id"].(string)+"/confirm", nil, http.StatusOK)["action"].(map[string]any)
	}
	if out := confirm(lan, cards[0]); out["status"] != "done" {
		t.Fatalf("confirmed = %v", out)
	}
	given := tasks()
	if len(given) != 1 || given[0].AgentID != mine || given[0].OwnerUserID != lan.id || given[0].AssignerID != lan.id {
		t.Fatalf("tasks = %+v", given)
	}
	news := func(who *appChatMember) ([]any, float64) {
		t.Helper()
		out := who.must(http.MethodGet, "/news", nil, http.StatusOK)
		return out["chats"].([]any), out["waiting"].(float64)
	}
	report := func() {
		t.Helper()
		if err := reportAppChatWork(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	report()
	if chats, waiting := news(lan); len(chats) != 0 || waiting != 1 {
		t.Errorf("news before any = %v, waiting %v", chats, waiting)
	}

	// It asks, is answered, and ends.
	f.runOnce(t, given[0].ID, func(call taskToolCall, _ []string) {
		call(agents.ToolAskAssigner, map[string]any{"question": "Tháng nào?", "options": []string{"Tháng 11", "Tháng 12"}})
	})
	report()
	report() // told once
	messages := lan.chat(chat)
	asked, _ := messages[len(messages)-1]["report"].(map[string]any)
	if len(messages) != 3 || messages[2]["text"] != "Tháng nào?" || asked["kind"] != "question" || asked["open"] != true || asked["personal"] != true ||
		asked["agent"] != "Kế toán nội bộ" || asked["title"] != "Công nợ" || len(asked["options"].([]any)) != 2 || asked["task_id"] != given[0].ID {
		t.Fatalf("the question's report = %v", messages)
	}
	chats, _ := news(lan)
	if len(chats) != 1 || chats[0].(map[string]any)["id"] != chat || chats[0].(map[string]any)["kind"] != "question" || chats[0].(map[string]any)["agent"] != "Kế toán nội bộ" {
		t.Errorf("news = %v", chats)
	}
	if others, waiting := news(minh); len(others) != 0 || waiting != 0 {
		t.Errorf("a colleague hears of it: %v, %v", others, waiting)
	}
	at := messages[2]["created_at"]
	minh.must(http.MethodPost, "/chats/"+chat+"/seen", gin.H{"until": at}, http.StatusNoContent)
	if chats, _ = news(lan); len(chats) != 1 {
		t.Error("a colleague marked it as seen")
	}
	lan.must(http.MethodPost, "/chats/"+chat+"/seen", gin.H{"until": at}, http.StatusNoContent)
	if chats, _ = news(lan); len(chats) != 0 {
		t.Errorf("seen, and still news: %v", chats)
	}
	if code, body := f.as(lan.id, "member", bothGrants, http.MethodPost, "/agent-tasks/"+given[0].ID+"/answer", gin.H{"text": "Tháng 12"}); code != http.StatusOK {
		t.Fatalf("answer = %d %s", code, body)
	}
	f.runTask(t, given[0].ID, func(call taskToolCall, _ []string) {
		call(agents.ToolCreateFile, map[string]any{"name": "cong-no", "format": "csv", "columns": []string{"Khách", "Số dư"}, "rows": [][]any{{"Huy", 1500}}})
	})
	report()
	messages = lan.chat(chat)
	done, _ := messages[len(messages)-1]["report"].(map[string]any)
	if len(messages) != 4 || done["kind"] != "done" || messages[3]["text"] == "" || messages[2]["report"].(map[string]any)["open"] == true {
		t.Fatalf("reports = %v", messages)
	}
	if files := fmt.Sprint(done["files"]); !strings.Contains(files, "cong-no.csv") {
		t.Errorf("the files it made = %s", files)
	}
	if _, waiting := news(lan); waiting != 0 {
		t.Errorf("still waits for %v works", waiting)
	}
	// The next turn knows, as something an agent wrote.
	lan.ask(gin.H{"chat_id": chat, "text": "Rồi sao?"}, appChatOK)
	if told := f.told(); !strings.Contains(told, "<bao_cao_trong_chat>") || !strings.Contains(told, "Kế toán nội bộ báo về việc") {
		t.Errorf("the next turn is told = %s", told)
	}
	// A question asked again leaves the reports.
	lan.ask(gin.H{"chat_id": chat, "text": "Hỏi lại", "replace": messages[0]["id"]}, appChatOK)
	if left := lan.chat(chat); len(left) != 4 || left[0]["report"] == nil || left[1]["report"] == nil {
		t.Errorf("after asking again = %v", left)
	}
	// Deleted work leaves nothing here.
	if code, body := f.as(lan.id, "member", bothGrants, http.MethodDelete, "/agent-tasks/"+given[0].ID, nil); code != http.StatusOK {
		t.Fatalf("delete = %d %s", code, body)
	}
	if left := lan.chat(chat); len(left) != 2 {
		t.Errorf("after the work was deleted = %v", left)
	}
	if chats, _ = news(lan); len(chats) != 0 {
		t.Errorf("news of deleted work = %v", chats)
	}
}

// A company's agent takes work from whoever may give it on its page, without
// files, and tells only those who may still read it.
func TestAppChatCompanyAgentWorkMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	lan, minh := f.member(t, "Lan", "member", managerGrant), f.member(t, "Minh", "member", personalGrant)
	var got string
	give := toolOnce(&got, agents.ToolGiveAgentWork, gin.H{"agent": "tra cứu", "goal": "Xem tồn FF901"})
	if minh.ask(gin.H{"text": "Giao Tra cứu"}, give); f.offered(agents.ToolGiveAgentWork) || !strings.Contains(got, "error") {
		t.Errorf("without the grant = %s", got)
	}
	unknown := toolOnce(&got, agents.ToolGiveAgentWork, gin.H{"agent": "Không có", "goal": "x"})
	if _, _, cards := lan.ask(gin.H{"text": "Giao"}, unknown); len(cards) != 0 || !strings.Contains(got, "agent_not_found") || !strings.Contains(got, "Tra cứu") {
		t.Errorf("an unknown agent = %v, %s", cards, got)
	}
	start := func(title string) (chat, id string) {
		t.Helper()
		give := toolOnce(&got, agents.ToolGiveAgentWork, gin.H{"agent": "Tra cứu", "title": title, "goal": "Xem tồn " + title})
		chat, _, cards := lan.ask(gin.H{"text": "@Tra cứu xem tồn " + title, "mentions": []string{f.agentID}}, give)
		if told := f.told(); !strings.Contains(told, `give_agent_work (agent="Tra cứu")`) || len(cards) != 1 {
			t.Fatalf("cards = %v, the tool said %s", cards, got)
		}
		if card := fmt.Sprint(cards[0]); !strings.Contains(card, "readers") {
			t.Errorf("the card does not say who reads the work: %s", card)
		}
		if out := lan.must(http.MethodPost, "/actions/"+cards[0]["id"].(string)+"/confirm", nil, http.StatusOK)["action"].(map[string]any); out["status"] != "done" {
			t.Fatalf("confirmed = %v", out)
		}
		var link models.AppChatTask
		if err := db.DB.Where("tenant_id = ? AND chat_id = ?", f.tenant, chat).Take(&link).Error; err != nil {
			t.Fatal(err)
		}
		return chat, link.RootID
	}
	end := func(id, status string, more map[string]any) {
		t.Helper()
		values := map[string]any{"status": status, "ended_at": time.Now(), "runs": 1}
		for key, value := range more {
			values[key] = value
		}
		if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).Updates(values).Error; err != nil {
			t.Fatal(err)
		}
		if err := reportAppChatWork(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	last := func(chat string) (map[string]any, string) {
		messages := lan.chat(chat)
		report, _ := messages[len(messages)-1]["report"].(map[string]any)
		return report, fmt.Sprint(messages[len(messages)-1]["text"])
	}

	failed, id := start("FF901")
	end(id, agenttask.Failed, map[string]any{"error": "Hết ngân sách"})
	if report, text := last(failed); report["kind"] != "failed" || text != "Hết ngân sách" || report["personal"] != false || report["agent"] != "Tra cứu" {
		t.Errorf("failed = %v %q", report, text)
	}
	// It read customers' data: whoever gave it hears, and their chat is closed
	// to the web.
	private, id := start("FF902")
	end(id, agenttask.Succeeded, map[string]any{"result": "Huy nợ 1500", "data_permissions": "crm"})
	if report, text := last(private); report["kind"] != "done" || report["private"] != true || text != "Huy nợ 1500" {
		t.Errorf("work on customers = %v %q", report, text)
	}
	tools := &appChatTools{person: workspacePerson{tenantID: f.tenant, userID: lan.id}, chatID: private}
	if closed, err := tools.webClosed(t.Context(), tools.person); err != nil || closed == nil || closed.code != "customer_data" {
		t.Errorf("the web after it = %v, %v", closed, err)
	}
	tools.chatID = failed
	if closed, err := tools.webClosed(t.Context(), tools.person); err != nil || closed != nil {
		t.Errorf("the web in another chat = %v, %v", closed, err)
	}
	// The grant is gone by the time it ends.
	gone, id := start("FF903")
	if err := db.DB.Model(&models.UserTenant{}).Where("user_id = ?", lan.id).Update("permissions", `{}`).Error; err != nil {
		t.Fatal(err)
	}
	end(id, agenttask.Succeeded, map[string]any{"result": "Còn 3 cái"})
	if report, text := last(gone); report["hidden"] != true || strings.Contains(fmt.Sprint(report, text), "FF903") || strings.Contains(text, "Còn 3") {
		t.Errorf("without the grant = %v %q", report, text)
	}

	// A chat deleted before its work ends hears of nothing.
	if err := db.DB.Model(&models.UserTenant{}).Where("user_id = ?", lan.id).Update("permissions", managerGrant).Error; err != nil {
		t.Fatal(err)
	}
	deleted, id := start("FF904")
	lan.must(http.MethodDelete, "/chats/"+deleted, nil, http.StatusNoContent)
	end(id, agenttask.Succeeded, map[string]any{"result": "Còn 4 cái"})
	var left int64
	if db.DB.Model(&models.AppChatMessage{}).Where("tenant_id = ? AND chat_id = ?", f.tenant, deleted).Count(&left); left != 0 {
		t.Errorf("a deleted chat got %d messages", left)
	}
	var links int64
	if db.DB.Model(&models.AppChatTask{}).Where("tenant_id = ?", f.tenant).Count(&links); links != 0 {
		t.Errorf("%d links stay", links)
	}
}

// Files of the chat go along with work for the member's own assistant.
func TestAppChatGivesFilesMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	lan := f.member(t, "Lan", "member", personalGrant)
	lan.assistant("Kế toán")
	_, question := lan.send(gin.H{"text": "Của tôi"}, appChatOK, givenFile{"khác.txt", "Khác"})
	elsewhere := question["files"].([]any)[0].(map[string]any)["id"]
	chat, question := lan.send(gin.H{"text": "Đây"}, appChatOK, givenFile{"nợ.csv", "Khách,Số dư\nHuy,1500\n"})
	id := question["files"].([]any)[0].(map[string]any)["id"]
	var got string
	give := func(file any) []map[string]any {
		_, _, cards := lan.ask(gin.H{"chat_id": chat, "text": "Giao kế toán kèm file"},
			toolOnce(&got, agents.ToolMyAssistantWork, gin.H{"action": "give", "assistant": "Kế toán", "goal": "Cộng nợ", "files": []any{file}}))
		return cards
	}
	if cards := give(elsewhere); len(cards) != 0 || !strings.Contains(got, "file_not_found") {
		t.Errorf("a file of another chat goes along: %v, %s", cards, got)
	}
	cards := give(id)
	if len(cards) != 1 || !strings.Contains(fmt.Sprint(cards[0]), "nợ.csv") {
		t.Fatalf("cards = %v, the tool said %s", cards, got)
	}
	if out := lan.must(http.MethodPost, "/actions/"+cards[0]["id"].(string)+"/confirm", nil, http.StatusOK)["action"].(map[string]any); out["status"] != "done" {
		t.Fatalf("confirmed = %v", out)
	}
	var files []models.AgentTaskFile
	if db.DB.Where("tenant_id = ?", f.tenant).Find(&files); len(files) != 1 || files[0].Name != "nợ.csv" || files[0].UploadedBy != lan.id {
		t.Errorf("the work has %+v", files)
	}
}
