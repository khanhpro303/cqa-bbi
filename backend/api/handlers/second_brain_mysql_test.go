package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// trainedVault is a vault that keeps its drafts in MySQL as drivekb does, for
// a workspace with a connected folder.
func trainedVault(t *testing.T, tenant string) *vaultStub {
	t.Helper()
	tables := []any{&models.DriveKnowledgeSource{}, &models.DriveNoteDraft{}}
	if err := db.DB.AutoMigrate(append(tables, &models.KnowledgeAccessTag{}, &models.InternalWorkStaffProfile{}, &models.GoogleIdentity{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range tables {
			db.DB.Where("tenant_id = ?", tenant).Delete(table)
		}
	})
	if err := db.DB.Create(&models.DriveKnowledgeSource{TenantID: tenant, Enabled: true, MaxFileKB: 1024}).Error; err != nil {
		t.Fatal(err)
	}
	staff := []models.KnowledgeAccessTag{{Tag: "noi-bo", Audience: models.AccessInternal}}
	v := &vaultStub{vault: drivekb.Vault{Rules: "Hỏi quyền trước khi ghi", RulesVersion: "abc", Folders: []string{"quy-trinh"}, Tags: staff, CanEdit: true, CanCreate: true}}
	v.draft = func(req drivekb.DraftRequest) (drivekb.Draft, error) {
		if req.RulesVersion != "abc" {
			return drivekb.Draft{}, &drivekb.Refusal{Code: "read_rules_first", Message: "Đọc nguyên tắc trước."}
		}
		now := time.Now()
		db.DB.Model(&models.DriveNoteDraft{}).Where("tenant_id = ? AND user_id = ? AND status = ?", tenant, req.UserID, models.NoteDraft).Update("status", models.NoteReplaced)
		d := models.DriveNoteDraft{ID: pkg.NewUUID(), TenantID: tenant, UserID: req.UserID, Status: models.NoteDraft, IsNew: true, Name: req.Name + ".md", Path: "quy-trinh/" + req.Name + ".md",
			Content: req.Content, Preview: req.Content, Work: req.Work, By: req.By, Tags: models.KnowledgeTagList{"noi-bo"}, TagsBefore: models.KnowledgeTagList{},
			Done: models.KnowledgeTagList{}, Skipped: models.KnowledgeTagList{}, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
		if req.InZalo {
			d.Code, d.Turn = fmt.Sprint(1000+len(v.asked)), req.Turn
			d.Preview = req.Show(drivekb.Draft{DriveNoteDraft: d, After: staff, LogLine: "- hôm nay: " + req.Work})
		}
		v.drafts = append([]models.DriveNoteDraft{d}, v.drafts...)
		return drivekb.Draft{DriveNoteDraft: d, After: staff, Wider: true, LogLine: "- hôm nay: " + req.Work}, db.DB.Create(&d).Error
	}
	v.save = func(id string) (d models.DriveNoteDraft, err error) {
		if err := db.DB.Model(&models.DriveNoteDraft{}).Where("id = ? AND status = ?", id, models.NoteDraft).
			Updates(map[string]any{"status": models.NoteSaved, "done": models.KnowledgeTagList{drivekb.StepNote, drivekb.StepLog, drivekb.StepLoad}}).Error; err != nil {
			return d, err
		}
		err = db.DB.Take(&d, "id = ?", id).Error
		return d, err
	}
	useVault(t, v)
	return v
}

func draftStatus(t *testing.T, id string) string {
	t.Helper()
	var d models.DriveNoteDraft
	if err := db.DB.Take(&d, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return d.Status
}

// A member with the right trains the vault from the in-app chat: the bot gets
// the skill and the rules, the draft waits on a card, and a press saves it.
func TestSecondBrainInTheAppMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	lan := f.member(t, "Lan", "member", `{"second_brain":"rw"}`)
	minh := f.member(t, "Minh", "member", `{"knowledge":"rw","settings":"rw"}`)
	offered := func(m *appChatMember) (names []string) {
		for _, name := range appChatToolList(m.must(http.MethodGet, "", nil, http.StatusOK)) {
			if agents.IsSecondBrainTool(name) {
				names = append(names, name)
			}
		}
		return names
	}
	if names := offered(lan); len(names) != 0 {
		t.Errorf("offered without a folder: %v", names)
	}
	v := trainedVault(t, f.tenant)
	if names := offered(lan); !slices.Equal(names, []string{agents.ToolSecondBrainRead, agents.ToolSecondBrainDraft}) {
		t.Errorf("offered %v", names)
	}
	if names := offered(minh); len(names) != 0 {
		t.Errorf("without the right: %v", names)
	}

	var got string
	lan.ask(gin.H{"text": "Ghi vào second brain giúp"}, toolOnce(&got, agents.ToolSecondBrainRead, gin.H{}))
	if !strings.Contains(got, "CÚ PHÁP MARKDOWN CỦA OBSIDIAN") || !strings.Contains(got, "Hỏi quyền trước khi ghi") || !strings.Contains(got, `"rules_version":"abc"`) || !strings.Contains(got, `"person":"Lan"`) {
		t.Errorf("opened with %s", got)
	}
	minh.ask(gin.H{"text": "Ghi vào second brain giúp"}, toolOnce(&got, agents.ToolSecondBrainRead, gin.H{}))
	if strings.Contains(got, "Hỏi quyền") {
		t.Errorf("without the right it reads %s", got)
	}
	// A turn without the right hears nothing of the vault, a turn with it hears
	// when to use it and not remember.
	turn := func(m *appChatMember) string {
		m.ask(gin.H{"text": "Chào"}, func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
			return appChatSays("Chào"), nil
		})
		tools, _ := json.Marshal(f.seen[0].Tools)
		return f.seen[0].System + string(tools)
	}
	if told := turn(minh); strings.Contains(told, "second_brain") || strings.Contains(told, "second brain") || !strings.Contains(told, `"remember"`) {
		t.Errorf("without the right the turn has %s", told)
	}
	if told := turn(lan); !strings.Contains(told, "không gọi remember") || !strings.Contains(told, "Riêng second_brain_draft thì hỏi trước") {
		t.Errorf("with the right the turn has %s", told)
	}

	note := gin.H{"rules_version": "abc", "folder": "quy-trinh", "name": "Đổi trả", "content": "---\ntags:\n  - quyen/noi-bo\n---\n> Đổi trong 7 ngày", "work": "tạo ghi chú đổi trả"}
	if _, _, cards := lan.ask(gin.H{"text": "Ghi"}, toolOnce(&got, agents.ToolSecondBrainDraft, gin.H{"name": "x"})); len(cards) != 0 || !strings.Contains(got, "read_rules_first") {
		t.Errorf("drafted without the rules: %v, %s", cards, got)
	}
	chat, _, first := lan.ask(gin.H{"text": "Ghi"}, toolOnce(&got, agents.ToolSecondBrainDraft, note))
	if len(first) != 1 || !strings.Contains(got, "waiting_confirmation") || len(v.saved) != 0 {
		t.Fatalf("cards = %v, the tool said %s, saved %v", first, got, v.saved)
	}
	if asked := v.asked[len(v.asked)-1]; asked.UserID != lan.id || asked.By != "Lan" || asked.InZalo || asked.Folder != "quy-trinh" || asked.Work != "tạo ghi chú đổi trả" {
		t.Errorf("asked for %+v", asked)
	}
	raw, _ := json.Marshal(first[0]["card"])
	var card appChatCard
	if err := json.Unmarshal(raw, &card); err != nil {
		t.Fatal(err)
	}
	if want := []appChatField{{"note_action", "create", true}, {"note_readers", "internal", true}, {"log_line", "- hôm nay: tạo ghi chú đổi trả", false}}; !slices.Equal(card.Fields, want) ||
		card.Body != note["content"] {
		t.Errorf("card = %+v", card)
	}

	// A newer draft takes back the card of the older one.
	older := v.drafts[0].ID
	_, _, second := lan.ask(gin.H{"chat_id": chat, "text": "Sửa lại"}, toolOnce(&got, agents.ToolSecondBrainDraft, note))
	if draftStatus(t, older) != models.NoteReplaced {
		t.Error("the older draft still waits")
	}
	lan.must(http.MethodPost, actionPath(first)+"/confirm", nil, http.StatusConflict)
	// Without the right any more, a press does nothing.
	grant := func(permissions string) {
		if err := db.DB.Model(&models.UserTenant{}).Where("user_id = ?", lan.id).Update("permissions", permissions).Error; err != nil {
			t.Fatal(err)
		}
	}
	grant(`{}`)
	lan.must(http.MethodPost, actionPath(second)+"/confirm", nil, http.StatusForbidden)
	grant(`{"second_brain":"rw"}`)
	if len(v.saved) != 0 {
		t.Fatalf("saved %v", v.saved)
	}
	done := lan.must(http.MethodPost, actionPath(second)+"/confirm", nil, http.StatusOK)["action"].(map[string]any)
	if done["status"] != "done" || !strings.Contains(done["result"].(string), "Đã tạo ghi chú quy-trinh/Đổi trả.md. Đã ghi thêm vào LOG.md.") || len(v.saved) != 1 {
		t.Errorf("saved %v: %v", v.saved, done)
	}

	// A card that is turned down takes its draft along.
	_, _, third := lan.ask(gin.H{"chat_id": chat, "text": "Ghi thêm"}, toolOnce(&got, agents.ToolSecondBrainDraft, note))
	lan.must(http.MethodPost, actionPath(third)+"/dismiss", nil, http.StatusOK)
	if status := draftStatus(t, v.drafts[0].ID); status != models.NoteExpired || len(v.saved) != 1 {
		t.Errorf("turned down: %s, saved %v", status, v.saved)
	}

	// Nobody can agree to a draft whose card went with its chat.
	waiting := func() bool {
		lan.ask(gin.H{"text": "Ghi vào second brain giúp"}, toolOnce(&got, agents.ToolSecondBrainRead, gin.H{}))
		return strings.Contains(got, "waiting_confirmation")
	}
	lan.ask(gin.H{"chat_id": chat, "text": "Ghi thêm"}, toolOnce(&got, agents.ToolSecondBrainDraft, note))
	if !waiting() {
		t.Errorf("the draft on a card is not told of: %s", got)
	}
	lan.must(http.MethodDelete, "/chats/"+chat, nil, http.StatusNoContent)
	if waiting() {
		t.Errorf("a draft without a card still waits: %s", got)
	}
}

// actionPath is the route of the card that is left at the end of a turn.
func actionPath(cards []map[string]any) string {
	for _, card := range slices.Backward(cards) {
		if card["status"] == "pending" {
			return "/actions/" + card["id"].(string)
		}
	}
	return "/actions/none"
}

// On Zalo a member trains the vault from their own chat. The code they type
// saves the draft, whatever the bot calls.
func TestSecondBrainOnPersonalZaloMySQL(t *testing.T) {
	f := newChatFixture(t)
	channel, message := personalZaloStaffChat(t, f)
	v := trainedVault(t, f.tenant)
	flow := engine.LangflowConfig{APIURL: "https://langflow.test", APIKey: "k", FlowID: "private", PublicFlowID: "public",
		APIKeySource: engine.LangflowSourceTenant, FlowIDSource: engine.LangflowSourceTenant, PublicFlowIDSource: engine.LangflowSourceTenant}
	staff := personalZaloERPIdentity{ID: "staff-2", AgentType: agents.TierPrivate, StaffUserID: "user-2"}
	sign := func(req personalZaloChatbotRequest, identity personalZaloERPIdentity) (personalZaloDirectGrant, *engine.GroupPermissionContext) {
		t.Helper()
		identity.SecondBrain = personalZaloSecondBrain(t.Context(), req, identity)
		grant, err := preparePersonalZaloDirectGrant(t.Context(), f.cfg, req, identity, flow, "s", nil, agentstest.Plan("Hỗ trợ nhân viên."), false)
		if err != nil {
			t.Fatal(err)
		}
		p, err := engine.VerifyPermissionToken(grant.permission, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		return grant, p
	}
	call := func(p *engine.GroupPermissionContext, tool string, args map[string]any) (map[string]any, bool) {
		t.Helper()
		raw := map[string]json.RawMessage{}
		for key, value := range args {
			raw[key], _ = json.Marshal(value)
		}
		result := handleSecondBrainTool(t.Context(), f.tenant, agents.TierPrivate, p, tool, raw)
		var body map[string]any
		if err := json.Unmarshal([]byte(result["content"].([]gin.H)[0]["text"].(string)), &body); err != nil {
			t.Fatal(err)
		}
		return body, result["isError"].(bool)
	}

	// Without the right nothing of the turn differs.
	f.member(t, "user-2", `{}`)
	req := message("99112")
	plainGrant, plain := sign(req, staff)
	if plain.SecondBrain != nil || slices.ContainsFunc(plain.AgentTools, agents.IsSecondBrainTool) {
		t.Fatalf("granted without the right: %+v", plain.AgentTools)
	}
	rule := personalZaloSenderRule(t.Context(), req, staff)
	f.member(t, "user-2", `{"second_brain":"rw"}`)
	granted, p := sign(req, staff)
	if p.SecondBrain == nil || p.SecondBrain.UserID != "user-2" || len(p.SecondBrain.Codes) != 0 ||
		!slices.Equal(p.AgentTools, append(slices.Clone(plain.AgentTools), agents.SecondBrainTools...)) || granted.prompt != plainGrant.prompt || granted.replyGuide != plainGrant.replyGuide {
		t.Fatalf("grant = %+v, tools %v", p.SecondBrain, p.AgentTools)
	}
	training := staff
	training.SecondBrain = granted.secondBrain
	if told := personalZaloSenderRule(t.Context(), req, training); !strings.HasPrefix(told, rule) || !strings.Contains(told, "second brain") || strings.Contains(rule, "second brain") {
		t.Errorf("the classifier reads %q, before %q", told, rule)
	}
	var listed []string
	for _, tool := range visibleSecondBrainMCPTools(agents.TierPrivate, mcpTurn{permissions: p}) {
		listed = append(listed, tool.Name)
	}
	if !slices.Equal(listed, agents.SecondBrainTools) || len(visibleSecondBrainMCPTools(agents.TierPublic, mcpTurn{permissions: p})) != 0 || len(visibleSecondBrainMCPTools(agents.TierPrivate, mcpTurn{permissions: plain})) != 0 {
		t.Errorf("listed %v", listed)
	}
	group := req
	group.ThreadType, group.ThreadID = personalZaloThreadGroup, "5001"
	for name, c := range map[string]struct {
		req      personalZaloChatbotRequest
		identity personalZaloERPIdentity
	}{"in a group": {group, staff}, "a customer": {req, personalZaloERPIdentity{ID: "c1", AgentType: agents.TierPublic}}, "an unlinked sender": {message("99999"), staff}} {
		if grant := personalZaloSecondBrain(t.Context(), c.req, c.identity); grant != nil {
			t.Errorf("%s: %+v", name, grant)
		}
	}

	opened, failed := call(p, agents.ToolSecondBrainRead, nil)
	if failed || !strings.Contains(fmt.Sprint(opened["skill"]), "second_brain_draft") || opened["rules_version"] != "abc" {
		t.Fatalf("opened with %v", opened)
	}
	note := map[string]any{"rules_version": "abc", "folder": "quy-trinh", "name": "Đổi trả", "content": "Đổi trong 7 ngày", "work": "tạo ghi chú"}
	if out, failed := call(p, agents.ToolSecondBrainRead, map[string]any{"note_id": "closed"}); !failed || out["error"] != "not_found" || !strings.Contains(fmt.Sprint(out["message"]), "mời họ nhắn ở Hỏi CQA, đừng tạo ghi chú mới thay thế") {
		t.Errorf("a note that Zalo must not show: %v", out)
	}
	draft, failed := call(p, agents.ToolSecondBrainDraft, note)
	code := v.drafts[0].Code
	if failed || len(code) != 4 || strings.Contains(fmt.Sprint(draft), code) || draft["readers"] != "mọi nhân viên" || !v.asked[0].InZalo {
		t.Fatalf("draft = %v", draft)
	}
	// The app puts the draft under whatever the bot says, only in this turn.
	reply := agents.ShowNoteDraft(t.Context(), f.tenant, granted.secondBrain, "Bạn xem giúp nhé.")
	order := "LƯU " + code
	if !strings.HasPrefix(reply, "Bạn xem giúp nhé.\n\nGhi chú mới: quy-trinh/Đổi trả.md\nAi đọc được: mọi nhân viên\n\nĐổi trong 7 ngày\n") || !strings.Contains(reply, "\n\nNhắn "+order+" trước ") {
		t.Errorf("reply = %q", reply)
	}
	later, _ := sign(message("99112"), staff)
	if got := agents.ShowNoteDraft(t.Context(), f.tenant, later.secondBrain, "Dạ."); got != "Dạ." {
		t.Errorf("another turn shows %q", got)
	}
	if again, failed := call(p, agents.ToolSecondBrainRead, map[string]any{"draft_id": v.drafts[0].ID}); failed || strings.Contains(fmt.Sprint(again), code) || !slices.Equal(v.shown, []string{v.drafts[0].ID + " " + p.SecondBrain.Turn}) {
		t.Errorf("looking at it again: %v, shown %v", again, v.shown)
	}
	// A draft that has run out is not shown as if it could still be saved.
	expires := func(at time.Time) {
		if err := db.DB.Model(&models.DriveNoteDraft{}).Where("id = ?", v.drafts[0].ID).Update("expires_at", at).Error; err != nil {
			t.Fatal(err)
		}
	}
	expires(time.Now().Add(-time.Second))
	if late, failed := call(p, agents.ToolSecondBrainRead, map[string]any{"draft_id": v.drafts[0].ID}); failed || late["status"] != noteExpired || late["content"] != nil || len(v.shown) != 1 {
		t.Errorf("too late: %v, shown %v", late, v.shown)
	}
	expires(time.Now().Add(time.Hour))
	// The bot saving in the same turn, or making up a code, saves nothing.
	for _, args := range []map[string]any{nil, {"code": code}, {"codes": []string{code}}} {
		if out, _ := call(p, agents.ToolSecondBrainSave, args); out["status"] != "nothing_saved" || len(v.saved) != 0 {
			t.Errorf("%v saved %v: %v", args, v.saved, out)
		}
	}
	yes := message("99112")
	yes.Text = order + " nhé"
	_, agreed := sign(yes, staff)
	saved, failed := call(agreed, agents.ToolSecondBrainSave, nil)
	if results := fmt.Sprint(saved["results"]); failed || len(v.saved) != 1 || !strings.Contains(results, "Đã tạo ghi chú quy-trinh/Đổi trả.md") {
		t.Errorf("saved %v: %v", v.saved, saved)
	}

	// Rights and the Zalo link are asked again at every call.
	refused := func(why, code string) {
		t.Helper()
		if out, failed := call(p, agents.ToolSecondBrainRead, nil); !failed || out["error"] != code {
			t.Errorf("%s: %v", why, out)
		}
	}
	f.member(t, "user-2", `{}`)
	refused("the right is gone", "permission_denied")
	f.member(t, "user-2", `{"second_brain":"rw"}`)
	if err := db.DB.Model(&models.ZaloWhitelist{}).Where("channel_id = ? AND zalo_user_id = ?", channel.ID, "99112").Update("user_id", "user-1").Error; err != nil {
		t.Fatal(err)
	}
	refused("the Zalo account is someone else's", "permission_denied")
	for name, change := range map[string]func(*engine.GroupPermissionContext){
		"a test turn": func(p *engine.GroupPermissionContext) { p.DryRun = true },
		"a group":     func(p *engine.GroupPermissionContext) { p.GroupChat = true },
		"a task":      func(p *engine.GroupPermissionContext) { p.AgentTaskID = "t" },
		"no grant":    func(p *engine.GroupPermissionContext) { p.SecondBrain = nil },
	} {
		other := *p
		change(&other)
		if out, failed := call(&other, agents.ToolSecondBrainRead, nil); !failed || out["error"] != "forbidden_token" {
			t.Errorf("%s: %v", name, out)
		}
	}
}

// Chatbot and Internbot both answer staff in their own chat. Whatever the bot
// says there, also that it hands over, the draft it made ends the reply.
func TestPersonalZaloShowsNoteDraftMySQL(t *testing.T) {
	f := newChatFixture(t)
	testRedis(t)
	channel, message := personalZaloStaffChat(t, f)
	trainedVault(t, f.tenant)
	f.member(t, "user-2", `{"second_brain":"rw"}`)
	rightsRead := 0 // only agents.TurnSecondBrain counts the folders in a turn
	if err := db.DB.Callback().Query().After("gorm:query").Register("test:rights_read", func(tx *gorm.DB) {
		if tx.Statement.Table == (models.DriveKnowledgeSource{}).TableName() {
			rightsRead++
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove("test:rights_read") })
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("no network in this test") })
	t.Cleanup(func() {
		http.DefaultTransport = transport
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.DriveNoteDraft{})
		db.DB.Where("channel_id = ?", channel.ID).Delete(&models.PersonalZaloInternbotRoster{})
	})
	team, agent := pkg.NewUUID(), pkg.NewUUID()
	for _, row := range []any{
		&models.AIAgent{ID: agent, TenantID: f.tenant, Key: "noi-bo", Name: "Nội bộ", Audience: agents.AudienceStaff, Runtime: agents.RuntimeNative, Provider: "openai", Model: "fixture",
			SystemPrompt: "Nội bộ.", IsActive: true, Tools: "[]", KnowledgeTags: "[]", Options: "{}"},
		&models.AITeam{ID: team, TenantID: f.tenant, Name: "Nội bộ", IsActive: true, Options: "{}"},
		&models.AITeamMember{TeamID: team, AgentID: agent, TenantID: f.tenant, Enabled: true},
		&models.PersonalZaloInternbotRoster{ChannelID: channel.ID, AccountExternalID: channel.ExternalID, CapturedAt: time.Now(), Groups: `[{"id":"5009","name":"Giám sát"}]`},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DB.AutoMigrate(&models.OrderAction{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.OrderAction{}) })
	says, order, text := "", false, "ghi vào second brain: đổi trong 7 ngày"
	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, old) })
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
		p, err := engine.VerifyPermissionToken(in.PermissionToken, stockFixtureSigningKey)
		if err != nil || p.SecondBrain == nil || p.SecondBrain.Turn == "" {
			t.Errorf("the agent runs with %+v, %v", p, err)
			return agents.RunResult{Text: says}, nil
		}
		now, none := time.Now(), models.KnowledgeTagList{}
		if err := db.DB.Create(&models.DriveNoteDraft{ID: pkg.NewUUID(), TenantID: f.tenant, UserID: "user-2", Status: models.NoteDraft, Code: "4821", Turn: p.SecondBrain.Turn,
			Preview: "Ghi chú mới: a.md\n\nNhắn LƯU 4821", TagsBefore: none, Tags: none, Done: none, Skipped: none, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Error(err)
		}
		if order {
			action := &models.OrderAction{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: channel.ID, WorkKey: chatOrderWorkKey(p), ZaloUserID: "99112", Status: orderactions.StatusPending,
				Kind: orderactions.KindCreate, Summary: "📝 XÁC NHẬN ĐƠN HÀNG\n1. MU01 x 2", Payload: "{}", CreatedAt: now, UpdatedAt: now}
			if err := stagePersonalZaloOrder(ctx, p, action, ""); err != nil {
				t.Error(err)
			}
		}
		return agents.RunResult{Text: says}, nil
	}))
	handler := newPersonalZaloChatbotHandler(f.cfg, time.Now)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/turn", func(c *gin.Context) {
		c.Set("internal_request_id", c.GetHeader("X-Request-ID"))
		handler(c)
	})
	internbot, err := json.Marshal(personalZaloInternbotConfig{Mode: personalZaloInternbotMode, Enabled: true, SupervisorGroupID: "5009", Version: "v1",
		ActivatedAt: time.Now().Add(-time.Hour), SupervisorAccountID: channel.ExternalID})
	if err != nil {
		t.Fatal(err)
	}
	botAnswers(t, channel, `{"casual_full_agent_turns":5,"handover_alert_group_id":"5009"}`)
	last := 700
	mode, want := "", http.StatusOK
	ask := func() (got struct {
		Reply           string
		DeliveryReceipt string `json:"delivery_receipt"`
	}) {
		t.Helper()
		last++
		req := message("99112")
		req.SupportsInternbot, req.SupportsTurnCollection, req.TurnCollectionMode = true, true, "chatbot"
		req.MessageID, req.Text = fmt.Sprint(last), text
		req.TurnMessages = []personalZaloRecentMessage{{MessageID: req.MessageID, SenderID: "99112", SentAt: req.SentAt, Text: req.Text}}
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		turn := httptest.NewRequest(http.MethodPost, "/turn", bytes.NewReader(body))
		turn.Header.Set("X-Request-ID", req.RequestID)
		out := httptest.NewRecorder()
		rightsRead = 0
		if router.ServeHTTP(out, turn); rightsRead != 1 {
			t.Errorf("%s: the right to train was read %d times in one turn", mode, rightsRead)
		}
		if _ = json.Unmarshal(out.Body.Bytes(), &got); out.Code != want {
			t.Errorf("%s, asked %q the bot says %q: %d %s", mode, text, says, out.Code, out.Body)
		}
		return got
	}
	for _, mode = range []string{"chatbot", "internbot"} {
		on := map[string]any{"ai_team_id": team}
		if mode == "internbot" {
			on["personal_zalo_auto_reply_enabled"], on["metadata"] = false, string(internbot)
		}
		if err := db.DB.Model(&models.Channel{}).Where("id = ?", channel.ID).Updates(on).Error; err != nil {
			t.Fatal(err)
		}
		draft := "Ghi chú mới: a.md\n\nNhắn LƯU 4821"
		order = false
		for _, says = range []string{"Bạn xem giúp nhé.", engine.HumanReviewMarker} {
			if got := ask(); !strings.HasSuffix(got.Reply, "\n\n"+draft) || strings.Contains(got.Reply, engine.HumanReviewMarker) {
				t.Errorf("%s, the bot says %q: %q", mode, says, got.Reply)
			}
		}
		for _, says = range []string{"", engine.ZaloQuietReply} {
			if got := ask(); got.Reply != draft {
				t.Errorf("%s, the bot says %q: %q", mode, says, got.Reply)
			}
		}
		// An order of the same turn goes out as it was staged, so that it can
		// be confirmed, and the person hears that a draft waits.
		order, says = true, "Em lên đơn và soạn ghi chú rồi."
		got := ask()
		switch mode {
		case "chatbot":
			if got.DeliveryReceipt == "" || !strings.Contains(got.Reply, "MU01 x 2") || !strings.Contains(got.Reply, orderactions.ConfirmationInstruction) ||
				!strings.HasSuffix(got.Reply, "\n\n"+agents.NoteDraftWaits) || strings.Contains(got.Reply, "4821") {
				t.Errorf("with an order: receipt %q, %q", got.DeliveryReceipt, got.Reply)
			}
		case "internbot": // there it is only simulated, with nothing to confirm
			if !strings.Contains(got.Reply, "MU01 x 2") || !strings.HasSuffix(got.Reply, "\n\n"+draft) {
				t.Errorf("with a simulated order: %q", got.Reply)
			}
		}
		// How customers are handed to staff is something to write down too.
		order, says, text = false, "Bạn xem giúp nhé.", "ghi vào second brain: khách báo lỗi khoá mũ thì chụp ảnh rồi chuyển cho nhân viên bảo hành"
		if got := ask(); !strings.HasSuffix(got.Reply, "\n\n"+draft) {
			t.Errorf("%s, a lesson about handing over: %q", mode, got.Reply)
		}
		text = "ghi vào second brain: đổi trong 7 ngày"
	}
	// The code of a draft that waits opens a closed chat, as the draft says.
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", channel.ID).Updates(map[string]any{"personal_zalo_auto_reply_enabled": true,
		"metadata": `{"session_keyword":"chào bot","casual_full_agent_turns":5,"handover_alert_group_id":"5009"}`}).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		text, status string
		want         int
	}{{"LƯU 4821", models.NoteDraft, http.StatusOK}, {"LƯU 9999", models.NoteDraft, http.StatusNoContent}, {"LƯU 4821", models.NoteSaved, http.StatusNoContent},
		{"đổi trong 7 ngày", models.NoteDraft, http.StatusNoContent}} {
		db.RedisClient.Del(t.Context(), personalZaloSessionKey(message("99112")))
		if err := db.DB.Model(&models.DriveNoteDraft{}).Where("tenant_id = ?", f.tenant).Update("status", c.status).Error; err != nil {
			t.Fatal(err)
		}
		mode, text, want = "a closed chat, draft "+c.status, c.text, c.want
		ask()
	}
}
