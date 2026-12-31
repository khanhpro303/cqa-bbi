package handlers

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const internbotFixtureSupervisors = "700555"

// becomeInternbot has the fixture's personal Zalo account draft instead of
// answering customers, with what else metadata holds.
func (f dongNghiepFixture) becomeInternbot(t *testing.T, metadata map[string]any) {
	t.Helper()
	stored := map[string]any{}
	writePersonalZaloInternbotConfig(stored, personalZaloInternbotConfig{Mode: personalZaloInternbotMode, Enabled: true, SupervisorGroupID: internbotFixtureSupervisors,
		Version: "v1", ActivatedAt: time.Now().Add(-time.Hour), SupervisorAccountID: f.channel.ExternalID})
	maps.Copy(stored, metadata)
	raw, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	f.setChannel(t, map[string]any{"metadata": string(raw), "personal_zalo_auto_reply_enabled": false, "is_active": true})
	if err := db.DB.Save(&models.PersonalZaloInternbotRoster{ChannelID: f.channel.ID, AccountExternalID: f.channel.ExternalID, CapturedAt: time.Now(),
		Groups: `[{"id":"` + internbotFixtureSupervisors + `","name":"Giám sát"}]`}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("channel_id = ?", f.channel.ID).Delete(&models.PersonalZaloInternbotRoster{}) })
}

func (f dongNghiepFixture) setChannel(t *testing.T, values map[string]any) {
	t.Helper()
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", f.channel.ID).Updates(values).Error; err != nil {
		t.Fatal(err)
	}
}

// internbotMessage is the token of one new message a staff member writes to
// the Internbot.
func (f dongNghiepFixture) internbotMessage(sender, user string) *engine.GroupPermissionContext {
	p := f.message(sender)
	p.InternalWorkTurnID = ""
	p.StaffMessage = &engine.StaffMessage{UserID: user, TurnID: "m" + uuid.NewString()[:35], TurnAt: time.Now().Unix()}
	return p
}

// giveMia has the manager assign Mia a work while the channel still answers
// everyone: an Internbot cannot tell her of a new one.
func (f dongNghiepFixture) giveMia(t *testing.T, title string) models.CustomerCase {
	t.Helper()
	batch, err := casework.CreateManagedBatch(t.Context(), casework.ManagedCreateInput{TenantID: f.tenant, CreatorUserID: f.manager,
		IdempotencyKey: title, Title: title, AssigneeUserIDs: []string{f.mia}, At: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return batch.Work[0].CustomerCase
}

func (f dongNghiepFixture) statusOf(t *testing.T, work models.CustomerCase) string {
	t.Helper()
	var row models.CustomerCase
	if err := db.DB.Select("status").Where("id = ?", work.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.Status
}

func (f dongNghiepFixture) offered(t *testing.T, tier string, p *engine.GroupPermissionContext) (names []string) {
	t.Helper()
	for _, tool := range visibleDongNghiepMCPTools(t.Context(), f.tenant, tier, mcpTurn{permissions: p}) {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// A staff member writing 1:1 to an Internbot looks up and updates their real
// work. What needs a place to remind people from is not offered, and what else
// is for Đồng nghiệp's own chat stays there.
func TestInternbotStaffWorkToolsMySQL(t *testing.T) {
	f := newDongNghiepFixture(t, "personal_zalo_import")
	work := f.giveMia(t, "Kiểm kho nón LS2")
	f.becomeInternbot(t, nil)
	// Whether this account's chats are approved is for a bot that answers
	// customers: an Internbot answers its staff without it.
	if err := db.DB.Where("channel_id = ?", f.channel.ID).Delete(&models.PersonalZaloThreadApproval{}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	mine := func() *engine.GroupPermissionContext { return f.internbotMessage(dongNghiepFixtureMia, f.mia) }

	want := []string{agents.ToolInternalWorkFind, agents.ToolInternalWorkProgress}
	if got := f.offered(t, agents.TierPrivate, mine()); !slices.Equal(got, want) {
		t.Fatalf("tools = %v, want %v", got, want)
	}
	found, refused := callDongNghiepTool(t, ctx, f.tenant, mine(), agents.ToolInternalWorkFind, map[string]any{"mine": "assigned_to_me"})
	if raw, _ := json.Marshal(found); refused || !strings.Contains(string(raw), work.DisplayRef()) {
		t.Fatalf("find = %s", raw)
	}
	for _, tool := range []string{agents.ToolInternalWorkPlan, agents.ToolInternalWorkCommit, agents.ToolInternalWorkReminder} {
		if body, refused := callDongNghiepTool(t, ctx, f.tenant, mine(), tool, map[string]any{"title": "x", "ref": work.DisplayRef(), "now": true}); !refused || body["error"] != "forbidden_token" {
			t.Errorf("%s = %v", tool, body)
		}
	}
	turn := mcpTurn{permissions: mine()}
	turn.permissions.AgentTools = agents.AllToolNames()
	for name, tools := range map[string][]erpMCPTool{
		"app reading":     visibleAppReadMCPTools(ctx, f.tenant, agents.TierPrivate, turn),
		"internal groups": visibleInternalGroupMCPTools(ctx, f.tenant, agents.TierPrivate, turn),
	} {
		if len(tools) > 0 {
			t.Errorf("%s is offered: %v", name, tools)
		}
	}

	// Orders and complaints of the draft are simulated; the work is not.
	simulated := mine()
	simulated.Simulate = true
	if got := f.offered(t, agents.TierPrivate, simulated); !slices.Equal(got, want) {
		t.Fatalf("tools with complaints on = %v, want %v", got, want)
	}
	done, refused := callDongNghiepTool(t, ctx, f.tenant, simulated, agents.ToolInternalWorkProgress, map[string]any{"ref": work.DisplayRef(), "status": "resolved", "note": "đủ hàng"})
	if refused || done["assigner_notified"] != true || f.statusOf(t, work) != "resolved" {
		t.Fatalf("progress = %v, status %s", done, f.statusOf(t, work))
	}
}

// Every other turn has no internal work on an Internbot.
func TestInternbotWorkRefusesOthersMySQL(t *testing.T) {
	f := newDongNghiepFixture(t, "personal_zalo_import")
	work := f.giveMia(t, "Lau kệ")
	f.becomeInternbot(t, nil)
	refuses := func(t *testing.T, tier string, p *engine.GroupPermissionContext) map[string]any {
		t.Helper()
		if got := f.offered(t, tier, p); len(got) > 0 {
			t.Errorf("tools = %v", got)
		}
		body, refused := callDongNghiepTool(t, t.Context(), f.tenant, p, agents.ToolInternalWorkProgress, map[string]any{"ref": work.DisplayRef(), "status": "resolved"})
		if !refused || f.statusOf(t, work) != "open" {
			t.Errorf("written: %v", body)
		}
		return body
	}
	mine := func() *engine.GroupPermissionContext { return f.internbotMessage(dongNghiepFixtureMia, f.mia) }
	for name, change := range map[string]func(p *engine.GroupPermissionContext){
		"someone else's account":    func(p *engine.GroupPermissionContext) { p.StaffMessage.UserID = f.manager },
		"no account":                func(p *engine.GroupPermissionContext) { p.StaffMessage.UserID = "" },
		"no message":                func(p *engine.GroupPermissionContext) { p.StaffMessage.TurnID = "" },
		"no time":                   func(p *engine.GroupPermissionContext) { p.StaffMessage.TurnAt = 0 },
		"a customer":                func(p *engine.GroupPermissionContext) { p.ZaloUserID = "99333" },
		"the public tier":           func(p *engine.GroupPermissionContext) { p.AgentType = agents.TierPublic },
		"a group":                   func(p *engine.GroupPermissionContext) { p.GroupChat, p.ZaloGroupID = true, "700900" },
		"another workspace":         func(p *engine.GroupPermissionContext) { p.TenantID = uuid.NewString() },
		"another agent":             func(p *engine.GroupPermissionContext) { p.AgentKey = "tra-cuu" },
		"an agent without the tool": func(p *engine.GroupPermissionContext) { p.AgentTools = []string{"find_customer"} },
		"a test turn":               func(p *engine.GroupPermissionContext) { p.DryRun = true },
		"a draft for a customer":    func(p *engine.GroupPermissionContext) { p.StaffMessage, p.Simulate = nil, true },
	} {
		t.Run(name, func(t *testing.T) {
			p := mine()
			change(p)
			refuses(t, agents.TierPrivate, p)
		})
	}

	for name, change := range map[string]func(t *testing.T){
		"answers customers":  func(t *testing.T) { f.setChannel(t, map[string]any{"personal_zalo_auto_reply_enabled": true}) },
		"no Internbot":       func(t *testing.T) { f.setChannel(t, map[string]any{"metadata": `{"sync_scope":"direct"}`}) },
		"Internbot is off":   func(t *testing.T) { f.becomeInternbot(t, map[string]any{"internbot_enabled": false}) },
		"channel turned off": func(t *testing.T) { f.setChannel(t, map[string]any{"is_active": false}) },
	} {
		t.Run(name, func(t *testing.T) {
			change(t)
			refuses(t, agents.TierPrivate, mine())
			f.becomeInternbot(t, nil)
		})
	}
	f.becomeInternbot(t, nil) // the roster goes with the subtests

	t.Run("not linked to an account", func(t *testing.T) {
		link := func(user string) {
			t.Helper()
			if err := db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", f.tenant, dongNghiepFixtureMia).Update("user_id", user).Error; err != nil {
				t.Fatal(err)
			}
		}
		link("")
		if body := refuses(t, agents.TierPrivate, mine()); body["message"] != engine.StaffAccountUnlinked {
			t.Errorf("they are not told why: %v", body)
		}
		link(f.mia)
	})

	// The channel changes between the check and the write.
	caller, ok := internbotWorkMCPScope(t.Context(), f.tenant, agents.TierPrivate, mine())
	if !ok {
		t.Fatal("Mia is not served")
	}
	confirm := func() error {
		return db.DB.Transaction(func(tx *gorm.DB) error { return caller.confirm(tx, time.Now()) })
	}
	for name, values := range map[string]map[string]any{
		"answers customers meanwhile": {"personal_zalo_auto_reply_enabled": true},
		"turned off meanwhile":        {"is_active": false},
	} {
		f.setChannel(t, values)
		if err := confirm(); !errors.Is(err, casework.ErrManagedForbidden) {
			t.Errorf("%s: confirm = %v", name, err)
		}
		f.becomeInternbot(t, nil)
	}
	if err := confirm(); err != nil {
		t.Fatalf("confirm = %v", err)
	}

	// Đồng nghiệp's own chat is as it was: every tool, and none when the turn
	// is simulated.
	f.setChannel(t, map[string]any{"metadata": `{"sync_scope":"direct"}`, "personal_zalo_auto_reply_enabled": true})
	if got := f.offered(t, agents.TierPrivate, f.message(dongNghiepFixtureMia)); len(got) != 5 {
		t.Errorf("Chatbot tools = %v", got)
	}
	simulated := f.message(dongNghiepFixtureMia)
	simulated.Simulate = true
	refuses(t, agents.TierPrivate, simulated)
}

// The whole turn: the person writes to the Internbot, its agent is told that a
// colleague reads the answer, updates the work and they get the answer.
func TestInternbotStaffChatUpdatesWorkMySQL(t *testing.T) {
	chat := newQuotedWorkChat(t, "personal_zalo_import")
	chat.routed = chat.agent.Key
	work := chat.giveMia(t, "Kiểm kho nón LS2")
	chat.becomeInternbot(t, map[string]any{"casual_full_agent_turns": 5, customercases.MetaEnabled: true})
	group := &groupWorkChat{quotedWorkChat: chat} // posts as the gateway does
	say := func(id, text string) string {
		t.Helper()
		chat.prompt = ""
		at := time.Now()
		return group.post(t, personalZaloChatbotRequest{SchemaVersion: personalZaloDirectProtocol, RequestID: "fixture", TenantID: chat.tenant, ChannelID: chat.channel.ID,
			AccountExternalID: dongNghiepFixtureOA, ThreadType: personalZaloThreadUser, ThreadID: dongNghiepFixtureMia, SenderID: dongNghiepFixtureMia,
			SenderName: "Mia", MessageID: id, SentAt: at, Text: text, SupportsInternbot: true, SupportsTurnCollection: true, TurnCollectionMode: "chatbot",
			TurnMessages:   []personalZaloRecentMessage{{MessageID: id, SenderID: dongNghiepFixtureMia, SentAt: at, Text: text}},
			RecentMessages: []personalZaloRecentMessage{{MessageID: "6999", SenderID: dongNghiepFixtureMia, SentAt: at.Add(-time.Minute), Text: "chào em"}}})
	}
	chat.answer = func(call func(string, map[string]any) (map[string]any, bool), _ string) string {
		if body, refused := call(agents.ToolInternalWorkProgress, map[string]any{"ref": work.DisplayRef(), "status": "resolved"}); refused {
			t.Errorf("progress = %v", body)
		}
		return "Đã ghi xong việc " + work.DisplayRef() + "."
	}
	if reply := say("7001", "chị kiểm kho nón LS2 xong rồi"); reply != "Đã ghi xong việc "+work.DisplayRef()+"." || chat.statusOf(t, work) != "resolved" {
		t.Fatalf("reply = %q, status %s", reply, chat.statusOf(t, work))
	}
	text := func(key string) string { return engine.TaskPromptText(chat.tenant, key) }
	rules := func(key string) string { return engine.TaskPromptInstructions(chat.tenant, key) }
	for _, want := range []string{text(engine.PromptPZInternbotStaffDraft), rules(engine.PromptInternalWorkInternbot),
		"Người đang nhắn: Bbi Mia Mỹ Anh", rules(engine.PromptPZInternbotStaffRecent), "chào em"} {
		if !strings.Contains(chat.prompt, want) {
			t.Errorf("the agent is not told %.120q", want)
		}
	}
	for _, other := range []string{text(engine.PromptPZInternbotDraft), rules(engine.PromptPZInternbotRecent),
		rules(engine.PromptInternalWorkGuide), text(engine.PromptInternalWorkUnlinked)} {
		if strings.Contains(chat.prompt, other) {
			t.Errorf("the agent is told %.120q", other)
		}
	}

	// Without a CQA account the agent knows why it cannot, and gets no guide.
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", chat.tenant, dongNghiepFixtureMia).Update("user_id", "").Error; err != nil {
		t.Fatal(err)
	}
	chat.answer = nil
	say("7002", "còn việc nào của chị không")
	if !strings.Contains(chat.prompt, text(engine.PromptInternalWorkUnlinked)) || !strings.Contains(chat.prompt, text(engine.PromptPZInternbotStaffDraft)) ||
		strings.Contains(chat.prompt, rules(engine.PromptInternalWorkInternbot)) {
		t.Error("an unlinked colleague's agent is not told why it has no work tools")
	}
}
