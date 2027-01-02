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

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/worksuggest"
)

// looks runs "Đề xuất hôm nay" with a model that answers what it is asked, by
// whether it looks for the managers. It returns what the model was given.
func (f *suggestionFixture) looks(t *testing.T, budget float64, answer func(managers bool, step int, last string) ai.ToolChatResponse) (run *models.JobRun, asked map[bool][]ai.ToolChatRequest) {
	t.Helper()
	SetAppChat(f.api)
	asked = map[bool][]ai.ToolChatRequest{}
	was := workSuggestionModel
	t.Cleanup(func() { workSuggestionModel = was })
	workSuggestionModel = func(string, *config.Config) (native.Model, error) {
		return native.Model{Provider: "openai", Model: "gpt-5-mini", Client: appChatModelStub(func(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
			raw, _ := json.Marshal(req.Messages[0])
			managers := strings.Contains(string(raw), "Chủ công ty và quản trị viên")
			asked[managers] = append(asked[managers], req)
			return answer(managers, len(asked[managers]), req.Messages[len(req.Messages)-1].Text), nil
		})}, nil
	}
	f.boss.call(http.MethodPut, "/work-suggestion-settings", gin.H{"on": true, "app": true, "cron": "0 7 * * *", "budget_usd": budget}, http.StatusOK)
	var job models.Job
	if err := db.DB.Take(&job, "id = ?", workSuggestionJobID(f.tenant)).Error; err != nil {
		t.Fatal(err)
	}
	runner := NewWorkSuggestionRunner(f.cfg)
	runner.Ask = func(context.Context, string, string, string, string) (string, error) { return `{"same":[]}`, nil }
	if run, _ = runner.Run(t.Context(), job); run == nil { // what stopped it is in the run
		t.Fatal("it did not run")
	}
	return run, asked
}

func offeredTools(req ai.ToolChatRequest) map[string]ai.ToolSpec {
	out := map[string]ai.ToolSpec{}
	for _, tool := range req.Tools {
		out[tool.Name] = tool
	}
	return out
}

// The AI looks through the app with the reading tools of the in-app chat, each
// time as the person it looks for, and a page it cites is where a suggestion
// leads.
func TestWorkSuggestionLookMySQL(t *testing.T) {
	f := newSuggestionFixture(t)
	source := ""
	run, asked := f.looks(t, 1, func(managers bool, step int, last string) ai.ToolChatResponse {
		if !managers {
			return appChatSays(`{"suggestions":[]}`)
		}
		switch step {
		case 1:
			return appChatCalls(agents.ToolAppFind, gin.H{"module": "complaints"})
		case 2:
			if !strings.Contains(last, "Mũ bị xước") || strings.Contains(last, `"actions"`) {
				t.Errorf("the complaints = %s", last)
			}
			source, _, _ = strings.Cut(strings.TrimPrefix(last, "["), "]")
			return appChatCalls(agents.ToolAppDo, gin.H{"action": "channel_sync", "id": f.channel})
		case 3:
			if strings.Contains(last, "card") || !strings.Contains(last, "error") {
				t.Errorf("it pressed a button: %s", last)
			}
			return appChatCalls(agents.ToolAppFind, gin.H{"module": "my_schedules"})
		case 4:
			if !strings.Contains(last, "error") {
				t.Errorf("it reads what is one person's own: %s", last)
			}
			return appChatCalls(agents.ToolSuggestWork, gin.H{"suggestions": []gin.H{
				{"title": "Trả lời khiếu nại mũ xước", "why": "đang mở, chưa ai nhận", "todo": "Giao người xử lý", "tool": "channel_sync", "sure": true,
					"because": []gin.H{{"source": source, "id": f.complaint, "saw": "1 khiếu nại chưa ai nhận"}}}}, "note": "theo dõi khiếu nại mũ"})
		}
		t.Errorf("asked again when it had suggested: %s", last)
		return appChatSays("xong")
	})
	if run.Status != "success" || len(asked[true]) != 4 || len(asked[false]) != 2 { // Lan and Minh, each alone
		t.Fatalf("run = %+v, asked %d and %d", run, len(asked[true]), len(asked[false]))
	}

	first := asked[true][0]
	tools := offeredTools(first)
	for _, name := range []string{agents.ToolSuggestWork, agents.ToolAppRead, agents.ToolAppFind, "cqa_list_conversations", "cqa_search_messages"} {
		if _, ok := tools[name]; !ok {
			t.Errorf("it has no %s", name)
		}
	}
	for name := range tools {
		if name != agents.ToolSuggestWork && !strings.HasPrefix(name, "cqa_") && !agents.ReadsForLook(name) {
			t.Errorf("it is offered %s", name)
		}
	}
	words, _ := json.Marshal(tools[agents.ToolAppFind].Parameters)
	for _, module := range f.api.pages.readable(workspacePerson{agentTaskGrant: agentTaskGrant{role: "admin", permissions: "{}"}, tenantID: f.tenant}) {
		if listed := strings.Contains(string(words), `"`+module.Name+`"`); listed != (module.NotForLook == "") {
			t.Errorf("the page %s is offered: %v", module.Name, listed)
		}
	}
	if glance, _ := json.Marshal(first.Messages[0]); !strings.Contains(string(glance), "L1") {
		t.Errorf("it begins without the numbers of the pages: %s", glance)
	}
	member := offeredTools(asked[false][0])
	if _, ok := member["cqa_list_complaints"]; ok {
		t.Error("it looks for a member with more than their rights")
	}
	if _, ok := member["cqa_list_conversations"]; !ok {
		t.Error("it looks for a member with less than their rights")
	}

	list := f.boss.call(http.MethodGet, "/work-suggestions", nil, http.StatusOK)["suggestions"].([]any)
	if len(list) != 1 {
		t.Fatalf("suggestions = %v", list)
	}
	got := list[0].(map[string]any)
	if because := got["evidence"].([]any)[0].(map[string]any); because["page"] != "chat-memory?tab=cases" || because["saw"] != "1 khiếu nại chưa ai nhận" || because["customer"] != true || because["title"] != "Khiếu nại" || got["tool"] != "app_do:channel_sync" {
		t.Errorf("suggestion = %v", got)
	}
	if seen := f.lan.call(http.MethodGet, "/work-suggestions", nil, http.StatusOK)["suggestions"].([]any); len(seen) != 0 {
		t.Errorf("a member sees the managers' %v", seen)
	}

	// Every call is billed to the task, and what it read is on no page.
	var billed, recorded int64
	db.DB.Model(&models.AIUsageLog{}).Where("tenant_id = ? AND task = ?", f.tenant, engine.PromptWorkSuggestions).Count(&billed)
	db.DB.Model(&models.AgentSession{}).Where("tenant_id = ?", f.tenant).Count(&recorded)
	if billed != int64(len(asked[true])+len(asked[false])) || recorded != 0 {
		t.Errorf("billed %d calls, recorded %d sessions", billed, recorded)
	}
	lookers := f.boss.call(http.MethodGet, "/work-suggestion-settings", nil, http.StatusOK)["lookers"].([]any)
	if pages := fmt.Sprint(lookers[0].(map[string]any)["pages"]); !strings.Contains(pages, "Khiếu nại") {
		t.Errorf("pages = %s", pages)
	}
}

// Near the end of the day's budget a round is told to say what it has, and at
// the end of it nothing is asked any more.
func TestWorkSuggestionLookKeepsToTheBudgetMySQL(t *testing.T) {
	f := newSuggestionFixture(t)
	spend := func(usd float64) {
		if err := db.DB.Create(&models.AIUsageLog{ID: pkg.NewUUID(), TenantID: f.tenant, Task: engine.PromptWorkSuggestions, Provider: "openai", Model: "gpt-5-mini", CostUSD: usd, CreatedAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	spend(0.5)
	_, asked := f.looks(t, 1, func(managers bool, step int, last string) ai.ToolChatResponse {
		switch {
		case managers && step == 1:
			spend(0.4)
			return appChatCalls(agents.ToolAppFind, gin.H{"module": "complaints"})
		case managers && step == 2:
			if !strings.Contains(last, "stop_looking") || strings.Contains(last, "Mũ bị xước") {
				t.Errorf("near the end it still reads: %s", last)
			}
			spend(0.5)
			return appChatCalls(agents.ToolSuggestWork, gin.H{"suggestions": []gin.H{}})
		}
		return appChatSays("xong")
	})
	if len(asked[true]) != 2 || len(asked[false]) != 0 {
		t.Errorf("asked %d and %d times past the budget", len(asked[true]), len(asked[false]))
	}
	state := f.boss.call(http.MethodGet, "/work-suggestion-settings", nil, http.StatusOK)
	if problem := state["lookers"].([]any)[1].(map[string]any)["problem"]; problem != worksuggest.ProblemBudget || state["spent_usd"].(float64) < 1.4 {
		t.Errorf("state = %v", state)
	}
}

// Calls that cost a good part of the day's budget leave enough of it to say what
// they found, and what was opened says whose words it has.
func TestWorkSuggestionLookSuggestsBeforeTheMoneyIsGoneMySQL(t *testing.T) {
	f := newSuggestionFixture(t)
	f.looks(t, 1, func(managers bool, step int, last string) ai.ToolChatResponse {
		if err := db.DB.Create(&models.AIUsageLog{ID: pkg.NewUUID(), TenantID: f.tenant, Task: engine.PromptWorkSuggestions, Provider: "openai", Model: "gpt-5-mini", CostUSD: 0.28, CreatedAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(last, "stop_looking") {
			return appChatCalls(agents.ToolAppRead, gin.H{"module": "complaints"})
		}
		return appChatCalls(agents.ToolSuggestWork, gin.H{"suggestions": []gin.H{{"title": "Xử lý khiếu nại", "why": "Còn khiếu nại mở", "todo": "Xem lại", "because": []string{"L1"}}}})
	})
	list := f.boss.call(http.MethodGet, "/work-suggestions", nil, http.StatusOK)["suggestions"].([]any)
	if len(list) != 1 {
		t.Fatalf("the budget is gone with %d suggestions", len(list))
	}
}

// The page of the complaints has customers' words, whichever tool opens it.
func TestWorkSuggestionSourcesSayWhoseWordsTheyHave(t *testing.T) {
	for page, customers := range map[string]bool{"chat-memory?tab=cases": true, "jobs": false} {
		if got := appPageSource(worksuggest.Source{Title: "x", Page: page}); got.Customers != customers || got.Title == "x" {
			t.Errorf("%s = %+v", page, got)
		}
	}
}

// A suggestion that a button of a page does is done in a chat whose first
// answer prepares that button's card and no other.
func TestWorkSuggestionWithAButtonMySQL(t *testing.T) {
	f := newSuggestionFixture(t)
	SetAppChat(f.api)
	id := f.suggestion(t, "Đồng bộ kênh")
	db.DB.Model(&models.WorkSuggestion{}).Where("id = ?", id).Update("tool", "app_do:channel_sync")
	refused := ""
	chatID, _, cards := f.boss.ask(gin.H{"text": "Làm giúp", "suggestion_id": id}, toolOnce(&refused, agents.ToolAppDo, gin.H{"action": "channel_rename", "id": f.channel, "fields": `{"name":"Khác"}`}))
	if len(cards) != 0 || !strings.Contains(refused, "not_this_suggestion") {
		t.Fatalf("the first answer prepared something else: %v, %s", cards, refused)
	}
	// Told to, it does that in the next answer.
	if _, _, cards = f.boss.ask(gin.H{"text": "Đổi tên đi", "chat_id": chatID}, toolOnce(&refused, agents.ToolAppDo, gin.H{"action": "channel_rename", "id": f.channel, "fields": `{"name":"Khác"}`})); len(cards) != 1 {
		t.Errorf("what the person asked for is refused: %s", refused)
	}

	got := ""
	_, _, cards = f.boss.ask(gin.H{"text": "Làm giúp", "suggestion_id": id}, toolOnce(&got, agents.ToolAppDo, gin.H{"action": "channel_sync", "id": f.channel, "fields": "{}"}))
	if len(cards) != 1 {
		t.Fatalf("no card for the suggestion's button: %s", got)
	}
	raw, _ := json.Marshal(gin.H{"action": "channel_sync"})
	other, _ := json.Marshal(gin.H{"action": "channel_rename"})
	boss := workspacePerson{tenantID: f.tenant, userID: f.boss.id}
	for _, c := range []struct {
		arguments []byte
		open      int
	}{{other, 1}, {raw, 0}} {
		suggestionDone(t.Context(), boss, models.AppChatAction{Tool: agents.ToolAppDo, Arguments: c.arguments, Status: appchat.Succeeded, ChatID: chatID, TenantID: f.tenant, UserID: f.boss.id})
		if list := f.boss.call(http.MethodGet, "/work-suggestions", nil, http.StatusOK)["suggestions"].([]any); len(list) != c.open {
			t.Errorf("after %s: %d open", c.arguments, len(list))
		}
	}
}

// What a suggestion may name is what the person may do, a button as well as a
// tool.
func TestWorkSuggestionToolsFollowTheRightsMySQL(t *testing.T) {
	f := newSuggestionFixture(t)
	SetAppChat(f.api)
	names := func(role, permissions string) (out []string) {
		for _, tool := range workSuggestionTools(t.Context(), worksuggest.Person{TenantID: f.tenant, UserID: f.boss.id, Role: role, Permissions: permissions}) {
			if tool.Does == "" {
				t.Errorf("%s says nothing of what it does", tool.Name)
			}
			out = append(out, tool.Name)
		}
		return out
	}
	all := names("admin", `{}`)
	for _, name := range []string{agents.ToolInternalWorkPlan, "app_do:channel_sync", "app_do:document_reindex"} {
		if !slices.Contains(all, name) {
			t.Errorf("an admin is not offered %s: %v", name, all)
		}
	}
	for _, name := range []string{"app_do:customer_delete", "app_do:message_send", "app_do:campaign_send_now"} {
		if slices.Contains(all, name) {
			t.Errorf("a suggestion may name %s", name)
		}
	}
	if some := names("member", `{"messages":"r","work_suggestions":"rw"}`); slices.ContainsFunc(some, func(name string) bool { return strings.HasPrefix(name, "app_do:") }) {
		t.Errorf("a reader is offered %v", some)
	}
}

// How often things were done is read on the page too, for who may open the log.
func TestAppChatReadsActivityAndSessionsMySQL(t *testing.T) {
	f := newSuggestionFixture(t)
	now := time.Now()
	for _, row := range []any{
		&models.ActivityLog{ID: pkg.NewUUID(), TenantID: f.tenant, UserID: f.lan.id, UserEmail: "lan@example.test", Action: "channel.sync", ResourceType: "channel", ResourceID: f.channel, Detail: "Lan bấm đồng bộ", CreatedAt: now},
		&models.ChatSession{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, ConversationID: pkg.NewUUID(), SubjectType: "user", SubjectID: "z-khach", CustomerName: "Cô Ba", AgentType: "public", Status: "summarized", Summary: "Hỏi giá mũ",
			StartedAt: now, LastActivityAt: now, Intents: "[]", Products: "[]", Issues: `[{"type":"price","severity":"high","detail":"chê giá","evidence":"mũ gì mắc dữ vậy"}]`, CreatedAt: now, UpdatedAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.ChatSession{}) })
	if _, got := f.boss.find(gin.H{"module": "activity_logs"}); !strings.Contains(got, `"channel.sync"`) || strings.Contains(got, "lan@") || strings.Contains(got, "Lan bấm") {
		t.Errorf("activity = %s", got)
	}
	if _, got := f.boss.find(gin.H{"module": "activity_logs", "id": "channel.sync"}); !strings.Contains(got, f.channel) {
		t.Errorf("what it was done to = %s", got)
	}
	if _, got := f.lan.find(gin.H{"module": "activity_logs"}); strings.Contains(got, "channel.sync") {
		t.Errorf("without the right to the log: %s", got)
	}
	if _, got := f.lan.find(gin.H{"module": "chat_sessions"}); !strings.Contains(got, "Cô Ba") || !strings.Contains(got, "Hỏi giá mũ") || !strings.Contains(got, "mắc dữ vậy") {
		t.Errorf("sessions = %s", got)
	}

	// The staff's Zalo bot tells them too, without what the customer wrote.
	id, said, chat := f.suggestion(t, "Gọi lại Cô Ba"), pkg.NewUUID(), pkg.NewUUID()
	for _, row := range []any{
		&models.Conversation{ID: chat, TenantID: f.tenant, ChannelID: f.channel, ExternalConversationID: "z-khach", ExternalUserID: "z-khach", CustomerName: "Cô Ba", Metadata: "{}", CreatedAt: now, UpdatedAt: now},
		&models.Message{ID: said, TenantID: f.tenant, ConversationID: chat, ExternalMessageID: "k1", SenderType: "customer", SenderName: "Cô Ba", Content: "mũ gì mắc dữ vậy", ContentType: "text", Attachments: "[]", RawData: "{}", SentAt: now, CreatedAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.DB.Model(&models.WorkSuggestion{}).Where("id = ?", id).Updates(map[string]any{"audience": worksuggest.Managers, "group_id": "", "conversation_id": chat,
		"evidence": []byte(`[{"message_id":"` + said + `","conversation_id":"` + chat + `"}]`)})
	person, err := appChatPerson(t.Context(), appchat.Owner{TenantID: f.tenant, UserID: f.boss.id})
	if err != nil {
		t.Fatal(err)
	}
	for _, where := range []string{"", fromZalo} {
		person.from = where
		for _, module := range []string{"chat_sessions", "work_suggestions"} {
			body, err := f.api.pages.find(t.Context(), person, map[string]json.RawMessage{"module": json.RawMessage(`"` + module + `"`)})
			raw, _ := json.Marshal(body)
			if quoted := strings.Contains(string(raw), "mắc dữ vậy"); err != nil || quoted != (where == "") || !strings.Contains(string(raw), "Cô Ba") {
				t.Errorf("%s from %q: quotes the customer %v, %v: %s", module, where, quoted, err, raw)
			}
		}
	}
}

// A page that is new to the look says what it holds of chats: the AI
// reads by itself, and a row of a chat among colleagues is not for it.
func TestEveryPageOfTheLookSaysWhoseChatsItHolds(t *testing.T) {
	// Rows that are no chat and tell of none but by a name.
	none := []string{"campaigns", "crm_groups", "customers", "staff", "channels", "jobs", "complaints", "service_quality", "bank_transactions", "documents", "sales_missions",
		"shipments", "ai_teams", "notification_routes", "activity_logs"}
	for _, m := range appPageModules {
		if said := slices.Contains(none, m.Name); said == (m.Chat != nil || m.NotForLook != "") {
			t.Errorf("%s: say Chat, NotForLook, or list it here as one without chats", m.Name)
		}
	}
}

// Neither a colleague waiting to be let in on a Zalo of their own, nor a chat of
// staff with a bot, is among what the AI looks at, or among the sessions with
// customers.
func TestWorkSuggestionLookLeavesStaffOutMySQL(t *testing.T) {
	f := newSuggestionFixture(t)
	now, own := time.Now(), pkg.NewUUID()
	session := func(name, kind, subject, agent string) *models.ChatSession {
		return &models.ChatSession{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, ConversationID: pkg.NewUUID(), SubjectType: kind, SubjectID: subject, CustomerName: name, AgentType: agent, Status: "summarized", Summary: "x",
			StartedAt: now, LastActivityAt: now, Intents: "[]", Products: "[]", Issues: "[]", CreatedAt: now, UpdatedAt: now}
	}
	for _, row := range []any{
		&models.Channel{ID: own, TenantID: f.tenant, ChannelType: "personal_zalo_import", Name: "Zalo của Lan", ExternalID: "2000", CredentialsEncrypted: []byte("x"), IsActive: true, Metadata: `{"` + models.StaffZaloKey + `":true}`},
		&models.PersonalZaloThreadApproval{ChannelID: own, AccountExternalID: "2000", ThreadType: "user", ThreadID: "9", DisplayName: "BAN_CUA_LAN", Status: personalZaloPending, Present: true, FirstSeenAt: now},
		session("KHACH", "user", "z-khach", "public"), session("NHAN_VIEN_HOI_BOT", "user", "z-nghi-viec", "private"),
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatalf("%T: %v", row, err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("channel_id = ?", own).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.ChatSession{})
	})
	var read string
	f.looks(t, 1, func(managers bool, step int, last string) ai.ToolChatResponse {
		if managers {
			read += last
			switch step {
			case 1:
				return appChatCalls(agents.ToolAppFind, gin.H{"module": "zalo_approvals"})
			case 2:
				return appChatCalls(agents.ToolAppFind, gin.H{"module": "chat_sessions"})
			}
		}
		return appChatSays(`{"suggestions":[]}`)
	})
	if !strings.Contains(read, "KHACH") || strings.Contains(read, "BAN_CUA_LAN") || strings.Contains(read, "NHAN_VIEN_HOI_BOT") {
		t.Errorf("the AI reads %s", read)
	}
	if _, got := f.boss.find(gin.H{"module": "zalo_approvals"}); !strings.Contains(got, "BAN_CUA_LAN") { // who asks reads what their rights open
		t.Errorf("approvals = %s", got)
	}
	if _, got := f.boss.find(gin.H{"module": "chat_sessions"}); !strings.Contains(got, "KHACH") || strings.Contains(got, "NHAN_VIEN_HOI_BOT") {
		t.Errorf("sessions with customers = %s", got)
	}
}
