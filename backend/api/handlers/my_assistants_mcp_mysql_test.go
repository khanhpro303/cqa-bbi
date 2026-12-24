package handlers

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// chatFixture is a workspace where people run their assistants by chat, each
// from the Zalo account zalo-<user> they confirmed on channel.
type chatFixture struct {
	*taskERPFixture
	channel string
}

func newChatFixture(t *testing.T) chatFixture {
	t.Helper()
	f := chatFixture{personalFixture(t), pkg.NewUUID()}
	f.member(t, "user-2", personalGrant)
	if err := db.DB.Create(&models.Channel{ID: f.channel, TenantID: f.tenant, Name: "Zalo OA", ChannelType: "zalo_oa", ExternalID: f.channel, IsActive: true,
		Metadata: "{}", CredentialsEncrypted: []byte("x")}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.ZaloWhitelist{}, &models.AssistantChat{}, &models.Channel{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	for _, user := range []string{"user-1", "user-2"} {
		f.link(t, "zalo-"+user, user)
		f.confirm(t, f.channel, "zalo-"+user, user)
	}
	return f
}

// link makes a Zalo account a person's in the company's staff list.
func (f chatFixture) link(t *testing.T, zalo, user string) {
	t.Helper()
	db.DB.Where("tenant_id = ? AND channel_id = ? AND zalo_user_id = ?", f.tenant, f.channel, zalo).Delete(&models.ZaloWhitelist{})
	if err := db.DB.Create(&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel, UserID: user, ZaloUserID: zalo, Name: user, Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
}

// confirm has the person say the account is theirs.
func (f chatFixture) confirm(t *testing.T, channel, zalo, user string) {
	t.Helper()
	now := time.Now()
	if err := db.DB.Create(&models.AssistantChat{ID: pkg.NewUUID(), TenantID: f.tenant, UserID: user, ChannelID: channel, SenderID: zalo, ConfirmedAt: &now, CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
}

// turn is what a message (id) from a Zalo account is signed with.
func (f chatFixture) turn(zalo, user, id string) *engine.GroupPermissionContext {
	p := engine.GroupPermissionContext{TenantID: f.tenant, ChannelID: f.channel, ZaloUserID: zalo, AgentType: agents.TierPrivate, PersonalZalo: true,
		Assistants: &engine.AssistantsGrant{UserID: user, TurnID: id, ChatID: "chat-of-" + user}}
	agents.Selection{Agent: agents.Agent{Key: "noi-bo"}}.ApplyTo(&p)
	return &p
}

// member adds a person to the workspace, or changes what they may do.
func (f chatFixture) member(t *testing.T, user, permissions string) {
	t.Helper()
	if err := db.DB.FirstOrCreate(&models.User{ID: user, Email: user + "@example.com", PasswordHash: "x", Name: user}, "id = ?", user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Save(&models.UserTenant{UserID: user, TenantID: f.tenant, Role: "member", Permissions: permissions}).Error; err != nil {
		t.Fatal(err)
	}
}

// say calls a tool as the agent does while it answers one message (turn) of
// user, and returns the answer and whether the tool refused.
func (f chatFixture) say(t *testing.T, user, turn, tool string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	return f.call(t, f.turn("zalo-"+user, user, turn), tool, args)
}

func (f chatFixture) call(t *testing.T, p *engine.GroupPermissionContext, tool string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	raw := map[string]json.RawMessage{}
	for key, value := range args {
		raw[key], _ = json.Marshal(value)
	}
	result := handleAssistantTool(t.Context(), f.tenant, agents.TierPrivate, p, tool, raw)
	var body map[string]any
	if err := json.Unmarshal([]byte(result["content"].([]gin.H)[0]["text"].(string)), &body); err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return body, result["isError"].(bool)
}

// chatOn is a channel whose bot user writes to in their own chat, as Zalo user
// zaloID.
func (f chatFixture) chatOn(t *testing.T, user, zaloID, channelType, metadata string) string {
	t.Helper()
	if err := db.DB.AutoMigrate(&models.Channel{}, &models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}, &models.PersonalZaloThreadApproval{}); err != nil {
		t.Fatal(err)
	}
	id, account := pkg.NewUUID(), strconv.FormatInt(time.Now().UnixNano(), 10)
	channel := models.Channel{ID: id, TenantID: f.tenant, ChannelType: channelType, ExternalID: account, Name: channelType, IsActive: true,
		PersonalZaloAutoReplyEnabled: true, Metadata: metadata, CredentialsEncrypted: []byte("x")}
	now := time.Now()
	for _, row := range []any{&channel,
		&models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: channel.ID, UserID: user, ZaloUserID: zaloID, Status: "active"},
		&models.PersonalZaloThreadApproval{ChannelID: channel.ID, AccountExternalID: account, ThreadType: "user", ThreadID: zaloID, Status: "approved", Present: true, FirstSeenAt: now},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		db.DB.Where("id = ?", channel.ID).Delete(&models.Channel{})
		db.DB.Where("channel_id = ?", channel.ID).Delete(&models.ZaloWhitelist{})
		db.DB.Where("channel_id = ?", channel.ID).Delete(&models.PersonalZaloThreadApproval{})
	})
	return channel.ID
}

// ok is say for a call that must work; refused for one that must not, with
// the code the agent reads.
func (f chatFixture) ok(t *testing.T, user, turn, tool string, args map[string]any) map[string]any {
	t.Helper()
	body, failed := f.say(t, user, turn, tool, args)
	if failed {
		t.Fatalf("%s %v = %v", tool, args, body)
	}
	return body
}

func (f chatFixture) refused(t *testing.T, user, turn, tool string, args map[string]any, code string) map[string]any {
	t.Helper()
	body, failed := f.say(t, user, turn, tool, args)
	if !failed || body["error"] != code {
		t.Errorf("%s %v = %v, want %s", tool, args, body, code)
	}
	if message, _ := body["message"].(string); message == "" {
		t.Errorf("%s %v: %s says nothing the agent can pass on", tool, args, code)
	}
	return body
}

// waits parks a task on a question.
func (f chatFixture) waits(t *testing.T, id string, q agenttask.Question) {
	t.Helper()
	until := time.Now().Add(time.Hour)
	q.Until = &until
	question, _ := json.Marshal(q)
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).
		UpdateColumns(map[string]any{"status": agenttask.WaitingHuman, "question": question, "wait_until": until}).Error; err != nil {
		t.Fatal(err)
	}
}

// People make and change their assistants by chat, with the page's checks.
func TestSaveMyAssistantByChatMySQL(t *testing.T) {
	f := newChatFixture(t)
	for key, value := range map[string]string{"ai_provider": "openai", "ai_model": "gpt-company", ai.ProviderAPIKeySettingKey("9router"): "key", ai.ProviderAPIKeySettingKey("gemini"): "key"} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	out := f.ok(t, "user-1", "m1", agents.ToolMyAssistants, map[string]any{"options": true})
	if len(out["assistants"].([]any)) != 0 || len(out["options"].(map[string]any)["tools"].([]any)) == 0 {
		t.Errorf("a person without assistants reads %v", out)
	}

	out = f.ok(t, "user-1", "m2", agents.ToolSaveMyAssistant, map[string]any{"name": "Trợ lý số liệu", "description": "Tổng hợp đơn",
		"instructions": "Tổng hợp đơn theo ngày.", "tools": []string{agents.ToolLookupOrder}})
	saved := out["saved"].(map[string]any)
	if out["created"] != true || saved["provider"] != "openai" || saved["model"] != "gpt-company" || saved["is_active"] != true {
		t.Errorf("created = %v, want the company's AI", out)
	}
	f.ok(t, "user-1", "m3", agents.ToolSaveMyAssistant, map[string]any{"name": "Điều phối", "instructions": "Chia việc.",
		"teammates": []string{" trợ lý SỐ LIỆU "}, "budget_usd": 1.5})
	// An edit changes what it names and keeps the rest.
	f.ok(t, "user-1", "m4", agents.ToolSaveMyAssistant, map[string]any{"assistant": "Điều phối", "description": "Chia việc", "model": "gpt-mine"})
	edited := f.ok(t, "user-1", "m4", agents.ToolSaveMyAssistant, map[string]any{"assistant": "điều phối", "description": "Trưởng nhóm",
		"name": "", "instructions": " ", "provider": "", "model": ""})
	shown := f.ok(t, "user-1", "m4", agents.ToolMyAssistants, map[string]any{"assistant": "Điều phối"})
	for _, out := range []map[string]any{edited, shown} {
		if previous := out["previous"].(map[string]any); previous["description"] != "Chia việc" || previous["instructions"] != "Chia việc." || previous["model"] != "gpt-mine" ||
			!slices.Equal(previous["teammates"].([]any), []any{"Trợ lý số liệu"}) {
			t.Errorf("previous = %v, want the assistant before the edit", previous)
		}
	}
	lead := shown["assistant"].(map[string]any)
	if lead["description"] != "Trưởng nhóm" || lead["instructions"] != "Chia việc." || lead["budget_usd"] != 1.5 || lead["model"] != "gpt-mine" ||
		!slices.Equal(lead["teammates"].([]any), []any{"Trợ lý số liệu"}) {
		t.Errorf("edited = %v", lead)
	}
	// The page shows what chat made.
	if list := f.staff(t, "user-1", http.MethodGet, "/my-assistants", nil, http.StatusOK)["assistants"].([]any); len(list) != 2 {
		t.Errorf("the page lists %v", list)
	}

	for name, c := range map[string]struct {
		args map[string]any
		code string
	}{
		"a taken name":             {map[string]any{"name": "TRỢ LÝ số liệu", "instructions": "x"}, "invalid_assistant"},
		"no instructions":          {map[string]any{"name": "Trống"}, "invalid_assistant"},
		"over the cap":             {map[string]any{"name": "Đắt", "instructions": "x", "budget_usd": 50}, "invalid_assistant"},
		"a tool that needs a chat": {map[string]any{"name": "Sai", "instructions": "x", "tools": []string{agents.ToolLookupDebt}}, "invalid_assistant"},
		"a provider with no key":   {map[string]any{"name": "Sai", "instructions": "x", "provider": "claude"}, "invalid_assistant"},
		"no model to default to":   {map[string]any{"name": "Sai", "instructions": "x", "provider": "9router"}, "needs_model"},
		"an unknown teammate":      {map[string]any{"name": "Sai", "instructions": "x", "teammates": []string{"Tra cứu"}}, "assistant_not_found"},
		"an unknown assistant":     {map[string]any{"assistant": "Tra cứu", "description": "x"}, "assistant_not_found"},
		"tools that are no list":   {map[string]any{"name": "Sai", "tools": "lookup_order"}, "invalid_arguments"},
	} {
		t.Run(name, func(t *testing.T) { f.refused(t, "user-1", "m5", agents.ToolSaveMyAssistant, c.args, c.code) })
	}
	f.ok(t, "user-1", "m6", agents.ToolSaveMyAssistant, map[string]any{"name": "Thứ ba", "instructions": "x"})
	f.refused(t, "user-1", "m7", agents.ToolSaveMyAssistant, map[string]any{"name": "Thứ tư", "instructions": "x"}, "too_many_assistants")

	// A colleague sees and changes only their own.
	if out := f.ok(t, "user-2", "m8", agents.ToolMyAssistants, nil); len(out["assistants"].([]any)) != 0 {
		t.Errorf("a colleague reads %v", out)
	}
	f.refused(t, "user-2", "m8", agents.ToolSaveMyAssistant, map[string]any{"assistant": "Điều phối", "description": "Chiếm"}, "assistant_not_found")
}

// One message gives an assistant one task, however often it is processed;
// the person follows, answers and stops their own work only.
func TestMyAssistantWorkByChatMySQL(t *testing.T) {
	f := newChatFixture(t)
	for _, name := range []string{"Số liệu", "Soạn thảo"} {
		f.ok(t, "user-1", "m1", agents.ToolSaveMyAssistant, map[string]any{"name": name, "instructions": "Làm việc được giao."})
	}
	give := func(assistant, goal string) map[string]any {
		return map[string]any{"action": "give", "assistant": assistant, "title": "Báo cáo", "goal": goal}
	}
	const work = agents.ToolMyAssistantWork
	id := f.ok(t, "user-1", "m2", work, give("số liệu", "Đếm đơn hôm nay"))["task"].(map[string]any)["task_id"].(string)
	again := f.ok(t, "user-1", "m2", work, give("Số liệu", "Đếm đơn trong ngày"))
	if again["already_given"] != true || again["task"].(map[string]any)["task_id"] != id || again["goal"] != "Đếm đơn hôm nay" {
		t.Errorf("the same message gave %v", again)
	}
	other := f.ok(t, "user-1", "m2", work, give("Soạn thảo", "Soạn thư"))["task"].(map[string]any)["task_id"].(string)
	if other == id {
		t.Error("two assistants got one task")
	}
	f.refused(t, "user-1", "m3", work, give("Số liệu", "Việc thứ ba"), "too_many_open_tasks")
	f.refused(t, "user-1", "m3", work, give("Tra cứu", "Việc của công ty"), "assistant_not_found")

	var given models.AgentTask
	if err := db.DB.Where("id = ?", id).Take(&given).Error; err != nil || given.OwnerUserID != "user-1" || given.CreatedBy != "user-1" || given.Status != agenttask.Queued {
		t.Errorf("task = %+v, %v", given, err)
	}
	if list := f.ok(t, "user-1", "m3", agents.ToolMyAssistants, nil); len(list["tasks"].([]any)) != 2 {
		t.Errorf("work = %v", list)
	}

	// What it asks reaches the person, and their answer lets it go on.
	f.waits(t, id, agenttask.Question{Kind: agenttask.AskQuestion, Text: "Tính cả đơn huỷ không?", Options: []string{"Có", "Không"}})
	prompt := agenttask.AssistantsPrompt(t.Context(), &engine.GroupPermissionContext{TenantID: f.tenant,
		Assistants: &engine.AssistantsGrant{UserID: "user-1", TurnID: "m4", ChatID: "chat"}})
	for _, want := range []string{"- Số liệu", "- Soạn thảo", id, "Tính cả đơn huỷ không?", "Có / Không"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q: %s", want, prompt)
		}
	}
	answer := map[string]any{"action": "answer", "task_id": id, "text": "Không"}
	for _, action := range []string{"answer", "stop", "reject", "raise_budget"} {
		f.refused(t, "user-2", "m4", work, map[string]any{"action": action, "task_id": id, "text": "x"}, "not_found")
	}
	f.refused(t, "user-2", "m4", agents.ToolMyAssistants, map[string]any{"task_id": id}, "not_found")
	f.refused(t, "user-1", "m4", work, map[string]any{"action": "raise_budget", "task_id": id, "budget_usd": 3}, "task_changed")
	f.ok(t, "user-1", "m4", work, answer)
	f.refused(t, "user-1", "m4", work, answer, "task_changed")
	// The message processed again does not answer what is asked since.
	f.waits(t, id, agenttask.Question{Kind: agenttask.AskQuestion, Text: "Tính cả hàng trả không?"})
	f.refused(t, "user-1", "m4", work, answer, "already_answered")
	f.ok(t, "user-1", "m4b", work, answer)

	f.waits(t, id, agenttask.Question{Kind: agenttask.AskBudget, Text: "Cần thêm ngân sách", BudgetUSD: 2, SpentUSD: 2})
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumn("spent_usd", 2).Error; err != nil {
		t.Fatal(err)
	}
	f.refused(t, "user-1", "m5", work, map[string]any{"action": "answer", "task_id": id, "text": "ừ"}, "needs_budget")
	for _, usd := range []float64{2, 500} {
		if out := f.refused(t, "user-1", "m5", work, map[string]any{"action": "raise_budget", "task_id": id, "budget_usd": usd}, "invalid_request"); !strings.Contains(out["message"].(string), "trên 2.00") {
			t.Errorf("raise to %v: %v, want the range", usd, out)
		}
	}
	if got := (errBudgetRange{5.03, 5}).Error(); strings.Contains(got, "phải trên") {
		t.Errorf("with the cap spent the person hears %q", got)
	}
	f.ok(t, "user-1", "m5", work, map[string]any{"action": "raise_budget", "task_id": id, "budget_usd": 3})
	if err := db.DB.Where("id = ?", id).Take(&given).Error; err != nil || given.BudgetUSD != 3 || given.Status != agenttask.Queued {
		t.Errorf("after raising = %+v, %v", given, err)
	}

	// An email leaves only from the page, where the person reads it.
	mail := agenttask.Question{Kind: agenttask.AskApproval, Text: "Gửi thư?", Action: &agenttask.Action{ID: pkg.NewUUID(), Tool: agents.ToolSendEmail, Args: json.RawMessage(`{}`)}}
	f.waits(t, other, mail)
	f.refused(t, "user-1", "m6", work, map[string]any{"action": "answer", "task_id": other, "text": "gửi đi"}, "approve_on_page")
	f.refused(t, "user-1", "m6", work, map[string]any{"action": "approve", "task_id": other}, "invalid_arguments")
	f.ok(t, "user-1", "m6", work, map[string]any{"action": "reject", "task_id": other, "text": "Sai người nhận"})

	f.ok(t, "user-1", "m7", work, map[string]any{"action": "stop", "task_id": other})
	f.refused(t, "user-1", "m7", work, map[string]any{"action": "stop", "task_id": other}, "task_changed")
	if task := f.ok(t, "user-1", "m7", agents.ToolMyAssistants, map[string]any{"task_id": other})["task"].(map[string]any); task["status"] != agenttask.Cancelled || task["goal"] != "Soạn thư" {
		t.Errorf("stopped = %v", task)
	}

	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumn("result", strings.Repeat("số ", 3000)).Error; err != nil {
		t.Fatal(err)
	}
	if task := f.ok(t, "user-1", "m7", agents.ToolMyAssistants, map[string]any{"task_id": id})["task"].(map[string]any); task["result_note"] == nil {
		t.Error("a result that was cut reads as whole")
	}

	f.ok(t, "user-1", "m8", agents.ToolSaveMyAssistant, map[string]any{"assistant": "Soạn thảo", "is_active": false})
	f.refused(t, "user-1", "m8", work, give("Soạn thảo", "Việc mới"), "assistant_off")

	var logged []models.ActivityLog
	db.DB.Where("tenant_id = ? AND resource_id IN ?", f.tenant, []string{id, other}).Find(&logged)
	for _, row := range logged {
		if strings.Contains(row.Detail, "Báo cáo") {
			t.Errorf("the activity log, open to colleagues, tells %q", row.Detail)
		}
	}
}

// The bot writes back in the chat work was given in only where it can write
// first and the company lets it, and the person is told which it is.
func TestWorkByChatIsReportedWhereTheBotCanWriteMySQL(t *testing.T) {
	f := newChatFixture(t)
	limits := agenttask.Limits{PersonalOpen: 10}
	if err := agenttask.SaveLimits(t.Context(), db.DB, f.tenant, limits); err != nil {
		t.Fatal(err)
	}
	f.ok(t, "user-1", "m0", agents.ToolSaveMyAssistant, map[string]any{"name": "Kho", "instructions": "Đếm kho."})
	oa := f.chatOn(t, "user-1", "10001", "zalo_oa", "{}")
	chatbot := f.chatOn(t, "user-1", "10001", "personal_zalo_import", `{"chatbot_mode":"chatbot"}`)
	internbot := f.chatOn(t, "user-1", "10001", "personal_zalo_import", `{"chatbot_mode":"internbot"}`)
	for _, channel := range []string{oa, chatbot, internbot} {
		f.confirm(t, channel, "10001", "user-1")
	}
	give := func(channel, turn string) (string, string) {
		t.Helper()
		p := f.turn("10001", "user-1", turn)
		p.ChannelID = channel
		body, failed := f.call(t, p, agents.ToolMyAssistantWork, map[string]any{"action": "give", "assistant": "Kho", "goal": "Đếm " + turn})
		if failed {
			t.Fatalf("give on %q: %v", channel, body)
		}
		var chat models.AssistantChat
		if err := db.DB.Where("id IN (?)", db.DB.Model(&models.AgentTaskChat{}).Select("chat_id").Where("root_id = ?", body["task"].(map[string]any)["task_id"])).
			Limit(1).Find(&chat).Error; err != nil {
			t.Fatal(err)
		}
		return chat.ChannelID, body["notice"].(string)
	}
	for turn, c := range map[string]struct {
		channel string
		writes  bool
	}{"oa": {oa, true}, "chatbot": {chatbot, true}, "internbot": {internbot, false}} {
		want := ""
		if c.writes {
			want = c.channel
		}
		if channel, notice := give(c.channel, turn); channel != want || strings.Contains(notice, "tự nhắn vào đoạn chat này") != c.writes {
			t.Errorf("%s: notices on %q, told %q", turn, channel, notice)
		}
	}
	limits.PersonalNoticesOff = true
	if err := agenttask.SaveLimits(t.Context(), db.DB, f.tenant, limits); err != nil {
		t.Fatal(err)
	}
	if channel, notice := give(oa, "off"); channel != "" || strings.Contains(notice, "tự nhắn vào đoạn chat này") {
		t.Errorf("turned off: notices on %q, told %q", channel, notice)
	}
}

// Rights are read at each call: a grant signed before they were taken away
// opens nothing.
func TestMyAssistantsByChatFollowRightsMySQL(t *testing.T) {
	f := newChatFixture(t)
	f.ok(t, "user-2", "m1", agents.ToolSaveMyAssistant, map[string]any{"name": "Riêng", "instructions": "x"})
	f.member(t, "user-2", `{"personal_assistants":"r"}`)
	for _, tool := range agents.AssistantTools {
		f.refused(t, "user-2", "m1", tool, nil, "permission_denied")
	}
	f.member(t, "user-2", personalGrant)
	if err := agents.SetEnabled(t.Context(), f.tenant, "user-1", false); err != nil {
		t.Fatal(err)
	}
	f.refused(t, "user-2", "m2", agents.ToolMyAssistantWork, map[string]any{"action": "give", "assistant": "Riêng", "goal": "x"}, "ai_agents_off")
}

// Whose Zalo account it is, managers write in the staff list; the account runs
// a person's assistants only once that person, signed in on the app, opened
// the link this chat was sent and said it is theirs.
func TestAssistantsWaitForThePersonToConfirmTheirZaloMySQL(t *testing.T) {
	f := newChatFixture(t)
	t.Setenv("APP_URL", "https://app.test")
	f.ok(t, "user-2", "m1", agents.ToolSaveMyAssistant, map[string]any{"name": "Kho mật", "instructions": "x"})
	f.link(t, "zalo-new", "user-2")
	ask := func(user string) string {
		t.Helper()
		body, failed := f.call(t, f.turn("zalo-new", user, "m2"), agents.ToolMyAssistants, nil)
		if raw, _ := json.Marshal(body); !failed || body["error"] != "confirm_zalo" || strings.Contains(string(raw), "Kho mật") {
			t.Fatalf("before confirming = %v", body)
		}
		_, id, ok := strings.Cut(body["message"].(string), "/my-assistants?zalo=")
		if !ok || len(id) != 36 {
			t.Fatalf("no link to confirm in %v", body)
		}
		return id
	}
	id := ask("user-2")
	if again := ask("user-2"); again != id {
		t.Errorf("asked again with another link: %s, %s", id, again)
	}
	grant := &engine.AssistantsGrant{UserID: "user-2", TurnID: "m2"}
	p := f.turn("zalo-new", "user-2", "m2")
	p.Assistants = grant
	for name, prompt := range map[string]string{"agent": agenttask.AssistantsPrompt(t.Context(), p), "classifier": agenttask.AssistantsIntentRule(t.Context(), f.tenant, grant)} {
		if strings.Contains(prompt, "Kho mật") || !strings.Contains(prompt, "chưa được xác nhận") {
			t.Errorf("the %s of an unconfirmed chat reads %s", name, prompt)
		}
	}

	// A colleague, an unknown link and a reader confirm nothing.
	path := "/my-assistants/chats/" + id
	f.staff(t, "user-1", http.MethodGet, path, nil, http.StatusNotFound)
	f.staff(t, "user-1", http.MethodPost, path+"/confirm", nil, http.StatusNotFound)
	f.staff(t, "user-2", http.MethodPost, "/my-assistants/chats/"+pkg.NewUUID()+"/confirm", nil, http.StatusNotFound)
	if code, _ := f.as("user-2", "member", `{"personal_assistants":"r"}`, http.MethodPost, path+"/confirm", nil); code != http.StatusForbidden {
		t.Errorf("confirmed with a read-only right: %d", code)
	}
	if view := f.staff(t, "user-2", http.MethodGet, path, nil, http.StatusOK); view["channel"] != "Zalo OA" || view["confirmed_at"] != nil || view["sender_id"] != nil {
		t.Errorf("the page shows %v", view)
	}
	ask("user-2")
	if view := f.staff(t, "user-2", http.MethodPost, path+"/confirm", nil, http.StatusOK); view["confirmed_at"] == nil {
		t.Errorf("confirmed = %v", view)
	}
	f.staff(t, "user-2", http.MethodPost, path+"/confirm", nil, http.StatusOK) // pressed twice
	if body, failed := f.call(t, f.turn("zalo-new", "user-2", "m3"), agents.ToolMyAssistants, nil); failed || len(body["assistants"].([]any)) != 1 {
		t.Errorf("after confirming = %v", body)
	}

	// Linked to someone else, also in the middle of a turn, the account opens
	// nothing of the first person, and the second confirms for themselves.
	f.link(t, "zalo-new", "user-1")
	if body, failed := f.call(t, f.turn("zalo-new", "user-2", "m3"), agents.ToolMyAssistants, nil); !failed || body["error"] != "permission_denied" {
		t.Errorf("after the account was linked to someone else = %v", body)
	}
	f.staff(t, "user-2", http.MethodGet, path, nil, http.StatusNotFound)
	if other := ask("user-1"); other == id {
		t.Error("one confirmation serves two people")
	}
}

// What a task read of the company's customers stays with those who may read
// it, in the chat as on the page.
func TestAssistantsInChatFollowDataRightsMySQL(t *testing.T) {
	f := newChatFixture(t)
	const rights = `{"personal_assistants":"rw","orders":"r"}`
	f.member(t, "user-2", rights)
	f.ok(t, "user-2", "m1", agents.ToolSaveMyAssistant, map[string]any{"name": "Đơn", "instructions": "x"})
	id := f.ok(t, "user-2", "m2", agents.ToolMyAssistantWork, map[string]any{"action": "give", "assistant": "Đơn", "goal": "Tra đơn"})["task"].(map[string]any)["task_id"].(string)
	f.waits(t, id, agenttask.Question{Kind: agenttask.AskQuestion, Text: "Khách ABC nợ 5 triệu, tính luôn không?"})
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumns(map[string]any{"data_permissions": "orders", "result": "Khách ABC"}).Error; err != nil {
		t.Fatal(err)
	}
	read := func() string {
		t.Helper()
		list := f.ok(t, "user-2", "m3", agents.ToolMyAssistants, nil)
		raw, _ := json.Marshal(list)
		grant := &engine.AssistantsGrant{UserID: "user-2", TurnID: "m3", ChatID: "chat"}
		p := f.turn("zalo-user-2", "user-2", "m3")
		return string(raw) + agenttask.AssistantsPrompt(t.Context(), p) + agenttask.AssistantsIntentRule(t.Context(), f.tenant, grant)
	}
	if got := read(); strings.Count(got, "Khách ABC") != 3 {
		t.Errorf("with the right the question is missing: %s", got)
	}
	f.ok(t, "user-2", "m3", agents.ToolMyAssistants, map[string]any{"task_id": id})
	// A part an assistant named after what it read.
	part, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	part.ID, part.ParentID, part.Title, part.DataPermissions, part.CreatedAt = pkg.NewUUID(), id, "Nhắc Khách ABC trả nợ", "", part.CreatedAt.Add(time.Second)
	if err := db.DB.Create(&part).Error; err != nil {
		t.Fatal(err)
	}
	if got := read(); !strings.Contains(got, part.Title) {
		t.Errorf("with the right the part's name is missing: %s", got)
	}
	f.member(t, "user-2", personalGrant)
	if got := read(); strings.Contains(got, "Khách ABC") || !strings.Contains(got, id) || !strings.Contains(got, part.ID) {
		t.Errorf("without the right the chat reads %s", got)
	}
	f.refused(t, "user-2", "m3", agents.ToolMyAssistants, map[string]any{"task_id": id}, "data_restricted")
	f.refused(t, "user-2", "m3", agents.ToolMyAssistantWork, map[string]any{"action": "answer", "task_id": id, "text": "ừ"}, "data_restricted")
}

// The page shows what became of the bot's messages between the steps of the
// work, though the work's own history does not have it.
func TestPageShowsTheMessagesAboutWorkMySQL(t *testing.T) {
	f := newChatFixture(t)
	f.ok(t, "user-1", "m1", agents.ToolSaveMyAssistant, map[string]any{"name": "Kho", "instructions": "Đếm kho."})
	id := f.ok(t, "user-1", "m2", agents.ToolMyAssistantWork, map[string]any{"action": "give", "assistant": "Kho", "goal": "Đếm kho"})["task"].(map[string]any)["task_id"].(string)
	f.waits(t, id, agenttask.Question{Kind: agenttask.AskQuestion, Text: "Kho nào?"})
	task, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Second)
	if err := db.DB.Create(&models.AgentTaskNotice{TaskID: id, Runs: task.Runs, Status: task.Status, TenantID: f.tenant, ChatID: "chat", SentAt: &at, Note: "Đã nhắn Zalo cho người giao.", ClosedAt: &at, CreatedAt: at}).Error; err != nil {
		t.Fatal(err)
	}
	if err := AgentTaskStore().Note(t.Context(), task, agenttask.EventAnswered, agenttask.UserActor("user-1"), "Kho Quận 7", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.AgentTaskEvent{}).Where("task_id = ? AND kind = ?", id, agenttask.EventAnswered).UpdateColumn("at", at.Add(time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	var tree struct {
		Events []agentTaskEventView `json:"events"`
	}
	_, body := f.as("user-1", "member", personalGrant, http.MethodGet, "/agent-tasks/"+id, nil)
	if err := json.Unmarshal([]byte(body), &tree); err != nil {
		t.Fatal(err)
	}
	kinds := make([]string, len(tree.Events))
	for i, e := range tree.Events {
		kinds[i] = e.Kind
	}
	if n := len(kinds); n < 3 || kinds[n-2] != "notified" || kinds[n-1] != agenttask.EventAnswered || tree.Events[n-2].Text == "" {
		t.Errorf("the page lists %v: %s", kinds, body)
	}
}
