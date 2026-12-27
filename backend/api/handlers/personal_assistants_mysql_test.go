package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	personalGrant = `{"personal_assistants":"rw"}`
	managerGrant  = `{"ai_agent_management":"rw"}`
	bothGrants    = `{"personal_assistants":"rw","ai_agent_management":"rw"}`
)

func personalFixture(t *testing.T) *taskERPFixture {
	t.Helper()
	f := newTaskERPFixture(t, nil)
	encrypted, err := pkg.Encrypt([]byte("sk-fixture"), stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: ai.ProviderAPIKeySettingKey("openai"), ValueEncrypted: encrypted}).Error; err != nil {
		t.Fatal(err)
	}
	return f
}

// staff is a request of a member with the personal grant only.
func (f *taskERPFixture) staff(t *testing.T, user, method, path string, body any, want int) map[string]any {
	t.Helper()
	code, raw := f.as(user, "member", personalGrant, method, path, body)
	if code != want {
		t.Fatalf("%s %s as %s = %d %s, want %d", method, path, user, code, raw, want)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func assistantDraft(name string, more map[string]any) map[string]any {
	draft := map[string]any{"name": name, "system_prompt": "Bạn là " + name, "provider": "openai", "model": "gpt-5-mini", "is_active": true}
	for key, value := range more {
		draft[key] = value
	}
	return draft
}

// The creator decides what an assistant is: prompt, tools, model, budget and
// who it works with. The server refuses only what could not work or passes
// what the company allows.
func TestMyAssistantsMySQL(t *testing.T) {
	f := personalFixture(t)
	options := f.staff(t, "user-1", http.MethodGet, "/my-assistants/options", nil, http.StatusOK)
	limits := options["limits"].(map[string]any)
	if limits["agents"] != 3.0 || limits["open_tasks"] != 2.0 || limits["budget_usd"] != 2.0 || limits["max_budget_usd"] != 5.0 {
		t.Errorf("limits = %v", limits)
	}
	if providers := options["providers"].([]any); len(providers) != 1 || providers[0].(map[string]any)["provider"] != "openai" {
		t.Errorf("providers = %v, want the one with a key", providers)
	}
	if len(options["tools"].([]any)) == 0 || options["enabled"] != true {
		t.Error("no tools to tick")
	}

	clerk := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý số liệu",
		map[string]any{"tools": []string{agents.ToolLookupOrder}, "budget_usd": 1.5}), http.StatusOK)
	lead := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Điều phối", map[string]any{"delegates": []any{clerk["id"]}}), http.StatusOK)
	list := f.staff(t, "user-1", http.MethodGet, "/my-assistants", nil, http.StatusOK)["assistants"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["system_prompt"] != "Bạn là Trợ lý số liệu" || list[0].(map[string]any)["budget_usd"] != 1.5 ||
		!slices.Equal(list[1].(map[string]any)["delegates"].([]any), []any{clerk["id"]}) {
		t.Errorf("assistants = %v", list)
	}
	if others := f.staff(t, "user-2", http.MethodGet, "/my-assistants", nil, http.StatusOK)["assistants"].([]any); len(others) != 0 {
		t.Errorf("a colleague's list = %v", others)
	}

	for name, c := range map[string]struct {
		draft map[string]any
		field string
	}{
		"over the cap":             {map[string]any{"budget_usd": 5.5}, "budget_usd"},
		"below zero":               {map[string]any{"budget_usd": -1}, "options.task_budget_usd"},
		"a provider with no key":   {map[string]any{"provider": "claude", "model": "claude-sonnet-5"}, "provider"},
		"no model":                 {map[string]any{"model": ""}, "model"},
		"a tool that needs a chat": {map[string]any{"tools": []string{agents.ToolLookupDebt}}, "tools"},
		"a company agent as mate":  {map[string]any{"delegates": []string{f.agentID}}, "delegates"},
	} {
		if out := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Sai", c.draft), http.StatusBadRequest); out["field"] != c.field {
			t.Errorf("%s: field = %v, want %s", name, out["field"], c.field)
		}
	}

	f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Thứ ba", nil), http.StatusOK)
	if out := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Thứ tư", nil), http.StatusConflict); out["error"] != "too_many_assistants" || out["limit"] != 3.0 {
		t.Errorf("a fourth assistant = %v", out)
	}
	id := lead["id"].(string)
	if out := f.staff(t, "user-1", http.MethodPut, "/my-assistants/"+id, assistantDraft("Trưởng nhóm", nil), http.StatusOK); out["name"] != "Trưởng nhóm" || len(out["delegates"].([]any)) != 0 {
		t.Errorf("edited = %v", out)
	}
	f.staff(t, "user-2", http.MethodPut, "/my-assistants/"+id, assistantDraft("Chiếm", nil), http.StatusNotFound)
	f.staff(t, "user-2", http.MethodDelete, "/my-assistants/"+id, nil, http.StatusNotFound)
	f.staff(t, "user-1", http.MethodPut, "/my-assistants/"+f.agentID, assistantDraft("Chiếm", nil), http.StatusNotFound)
	f.staff(t, "user-1", http.MethodDelete, "/my-assistants/"+id, nil, http.StatusOK)

	for permissions, want := range map[string]int{managerGrant: http.StatusForbidden, `{"personal_assistants":"r"}`: http.StatusForbidden} {
		if code, body := f.as("user-1", "member", permissions, http.MethodPost, "/my-assistants", assistantDraft("Không quyền", nil)); code != want {
			t.Errorf("save with %s = %d %s", permissions, code, body)
		}
	}
	if listed, err := agents.ListAgents(t.Context(), f.tenant); err != nil || len(listed) != 1 || listed[0].ID != f.agentID {
		t.Errorf("the company's agents = %v, %v", listed, err)
	}
}

// Deleting an assistant stops what it was on, takes it out of its colleagues'
// teams, and the activity log, open to colleagues, names neither it nor its work.
func TestDeleteMyAssistantMySQL(t *testing.T) {
	f := personalFixture(t)
	clerk := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý số liệu", nil), http.StatusOK)["id"].(string)
	draft := assistantDraft("Điều phối", map[string]any{"delegates": []string{clerk}})
	lead := f.staff(t, "user-1", http.MethodPost, "/my-assistants", draft, http.StatusOK)["id"].(string)
	give := func(agent string) string {
		return f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": agent, "goal": "Soạn đơn xin nghỉ"}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
	}
	stopped, kept := give(clerk), give(lead)

	f.staff(t, "user-1", http.MethodDelete, "/my-assistants/"+clerk, nil, http.StatusOK)
	list := f.staff(t, "user-1", http.MethodGet, "/my-assistants", nil, http.StatusOK)
	work := list["work"].([]any)
	if len(work) != 1 || work[0].(map[string]any)["task_id"] != kept {
		t.Errorf("work after the delete = %v, want only %s (not %s)", work, kept, stopped)
	}
	left := list["assistants"].([]any)[0].(map[string]any)
	if len(left["delegates"].([]any)) != 0 {
		t.Errorf("still gives work to a deleted assistant: %v", left["delegates"])
	}
	f.staff(t, "user-1", http.MethodPut, "/my-assistants/"+lead, left, http.StatusOK) // as the form sends it back

	var details []string
	if err := db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ?", f.tenant).Pluck("detail", &details).Error; err != nil || len(details) < 5 {
		t.Fatal(details, err)
	}
	for _, detail := range details {
		if strings.Contains(detail, "nghỉ") || strings.Contains(detail, "Điều phối") || strings.Contains(detail, "số liệu") {
			t.Errorf("the activity log tells colleagues %q", detail)
		}
	}
}

// A personal task stays with its owner. Whoever manages the company's agents
// sees that it is there and may stop it, but does not read it or answer it.
func TestPersonalTasksAccessMySQL(t *testing.T) {
	f := personalFixture(t)
	mine := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý", map[string]any{"budget_usd": 1.5}), http.StatusOK)["id"].(string)
	give := func(agent, goal string) map[string]any { return map[string]any{"agent_id": agent, "goal": goal} }
	created := f.staff(t, "user-1", http.MethodPost, "/agent-tasks", give(mine, "Soạn báo cáo riêng"), http.StatusCreated)["task"].(map[string]any)
	id := created["id"].(string)
	if created["budget_usd"] != 1.5 || created["agent"].(map[string]any)["name"] != "Trợ lý" {
		t.Errorf("task = %v", created)
	}
	company, err := AgentTaskStore().CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: f.agentID, Goal: "Việc công ty"}, "user-1", agenttask.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}

	// Who may give work to whom.
	f.staff(t, "user-2", http.MethodPost, "/agent-tasks", give(mine, "Mượn"), http.StatusBadRequest)
	f.staff(t, "user-1", http.MethodPost, "/agent-tasks", give(f.agentID, "Dùng agent công ty"), http.StatusForbidden)
	if code, body := f.as("user-1", "member", managerGrant, http.MethodPost, "/agent-tasks", give(mine, "Hết quyền")); code != http.StatusForbidden {
		t.Errorf("without the personal grant = %d %s", code, body)
	}
	over := give(mine, "Quá hạn mức")
	over["budget_usd"] = 5.5
	f.staff(t, "user-1", http.MethodPost, "/agent-tasks", over, http.StatusBadRequest)
	f.staff(t, "user-1", http.MethodPost, "/agent-tasks", give(mine, "Việc thứ hai"), http.StatusCreated)
	if out := f.staff(t, "user-1", http.MethodPost, "/agent-tasks", give(mine, "Việc thứ ba"), http.StatusConflict); out["error"] != "agent_task_too_many_open" {
		t.Errorf("a third open task = %v", out)
	}

	// What each assistant is on, for its owner's page.
	home := f.staff(t, "user-1", http.MethodGet, "/my-assistants", nil, http.StatusOK)
	if work := home["work"].([]any); len(work) != 2 || work[0].(map[string]any)["assistant_id"] != mine || work[1].(map[string]any)["root_id"] != id {
		t.Errorf("work = %v", work)
	}
	if others := f.staff(t, "user-2", http.MethodGet, "/my-assistants", nil, http.StatusOK)["work"].([]any); len(others) != 0 {
		t.Errorf("a colleague's work = %v", others)
	}

	// Whose lists show it.
	for _, c := range []struct {
		user, grant, scope string
		code               int
		personal, company  bool
	}{
		{"user-1", personalGrant, "?scope=mine", 200, true, false},
		{"user-2", personalGrant, "?scope=mine", 200, false, false},
		{"user-1", personalGrant, "", 403, false, false},
		{"user-1", personalGrant, "?scope=personal", 403, false, false},
		{"user-2", managerGrant, "", 200, false, true},
		{"user-2", managerGrant, "?scope=personal", 200, true, false},
		{"user-2", managerGrant, "?scope=mine", 403, false, false},
		{"user-1", bothGrants, "?scope=all", 400, false, false},
	} {
		code, body := f.as(c.user, "member", c.grant, http.MethodGet, "/agent-tasks"+c.scope, nil)
		if code != c.code || strings.Contains(body, id) != c.personal || strings.Contains(body, company.ID) != c.company {
			t.Errorf("%s with %s lists %q = %d %s", c.user, c.grant, c.scope, code, body)
		}
	}
	if _, body := f.as("user-1", "member", personalGrant, http.MethodGet, "/agent-tasks/agents?scope=mine", nil); !strings.Contains(body, mine) || strings.Contains(body, f.agentID) ||
		!strings.Contains(body, `"budget_usd":1.5`) || !strings.Contains(body, `"max_budget_usd":5`) {
		t.Errorf("agents to give to = %s", body)
	}
	if _, body := f.as("user-1", "member", bothGrants, http.MethodGet, "/agent-tasks/agents", nil); strings.Contains(body, mine) || !strings.Contains(body, f.agentID) {
		t.Errorf("the company's agents to give to = %s", body)
	}

	// Only its owner and the workspace owner read what it says: a manager, an
	// admin too, sees the name the owner gave it, if any.
	named, err := AgentTaskStore().CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: mine, OwnerUserID: "user-1",
		Title: "Việc tháng này", Goal: "Xem lại lương của Lan", Expected: "Bảng lương", Inputs: json.RawMessage(`{"thang":"mười hai"}`)}, "user-1", agenttask.Limits{PersonalOpen: 9})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", named.ID).Update("result", "Lan được tăng lương").Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		user, role, grant string
		reads             bool
	}{{"user-1", "member", personalGrant, true}, {"user-2", "member", managerGrant, false}, {"user-2", "admin", managerGrant, false}, {"user-9", "owner", "", true}} {
		scope := "?scope=personal"
		if c.user == "user-1" {
			scope = "?scope=mine"
		}
		_, list := f.as(c.user, c.role, c.grant, http.MethodGet, "/agent-tasks"+scope, nil)
		_, tree := f.as(c.user, c.role, c.grant, http.MethodGet, "/agent-tasks/"+named.ID, nil)
		_, untitled := f.as(c.user, c.role, c.grant, http.MethodGet, "/agent-tasks/"+id, nil)
		for where, body := range map[string]string{"the list": list, "the task": tree} {
			if !strings.Contains(body, "Việc tháng này") || strings.Contains(body, `"restricted":true`) == c.reads ||
				strings.Contains(body, "lương của Lan") != c.reads || strings.Contains(body, "Bảng lương") != c.reads || strings.Contains(body, "mười hai") != c.reads {
				t.Errorf("%s (%s), %s = %s", c.user, c.role, where, body)
			}
		}
		if strings.Contains(tree, "tăng lương") != c.reads || strings.Contains(list+untitled, "Soạn báo cáo riêng") != c.reads || !strings.Contains(untitled, `"status":"queued"`) {
			t.Errorf("%s (%s) = %s %s", c.user, c.role, tree, untitled)
		}
	}
	if err := AgentTaskStore().Cancel(t.Context(), f.tenant, named.ID, agenttask.UserActor("user-1")); err != nil {
		t.Fatal(err)
	}

	// Who may do what to it.
	until := time.Now().Add(time.Hour)
	question, _ := json.Marshal(agenttask.Question{Kind: agenttask.AskQuestion, Text: "Tuần nào?", Until: &until})
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumns(map[string]any{"status": agenttask.WaitingHuman, "question": question, "wait_until": until}).Error; err != nil {
		t.Fatal(err)
	}
	reply := map[string]any{"text": "Tuần này"}
	for _, c := range []struct {
		name, user, grant  string
		read, answer, stop int
	}{
		{"a colleague", "user-2", personalGrant, 404, 404, 404},
		{"a manager", "user-2", managerGrant, 200, 403, 0},
		{"a manager who reads", "user-2", `{"ai_agent_management":"r"}`, 200, 403, 403},
		{"the owner without the grant", "user-1", managerGrant, 404, 404, 404},
		{"the owner", "user-1", personalGrant, 200, 0, 0},
	} {
		if code, body := f.as(c.user, "member", c.grant, http.MethodGet, "/agent-tasks/"+id, nil); code != c.read {
			t.Errorf("%s reads = %d %s", c.name, code, body)
		}
		if _, body := f.as(c.user, "member", c.grant, http.MethodGet, "/agent-tasks/"+id, nil); strings.Contains(body, `"can_answer":true`) != (c.answer == 0) {
			t.Errorf("%s: can_answer in %s", c.name, body)
		}
		if c.answer != 0 {
			if code, body := f.as(c.user, "member", c.grant, http.MethodPost, "/agent-tasks/"+id+"/answer", reply); code != c.answer {
				t.Errorf("%s answers = %d %s", c.name, code, body)
			}
		}
		if c.stop != 0 {
			if code, body := f.as(c.user, "member", c.grant, http.MethodPost, "/agent-tasks/"+id+"/cancel", nil); code != c.stop {
				t.Errorf("%s stops = %d %s", c.name, code, body)
			}
		}
	}
	if code, body := f.as("user-1", "member", personalGrant, http.MethodGet, "/agent-tasks/"+company.ID, nil); code != http.StatusNotFound {
		t.Errorf("a company task with the personal grant = %d %s", code, body)
	}
	if inbox := f.staff(t, "user-1", http.MethodGet, "/agent-tasks/inbox?scope=mine", nil, http.StatusOK)["tasks"].([]any); len(inbox) != 1 {
		t.Errorf("inbox = %v", inbox)
	}
	f.staff(t, "user-1", http.MethodPost, "/agent-tasks/"+id+"/answer", reply, http.StatusOK)
	if code, body := f.as("user-2", "member", managerGrant, http.MethodPost, "/agent-tasks/"+id+"/cancel", nil); code != http.StatusOK {
		t.Errorf("a manager stops it = %d %s", code, body)
	}
	if code, body := f.as("user-2", "admin", managerGrant, http.MethodDelete, "/agent-tasks/"+id, nil); code != http.StatusForbidden {
		t.Errorf("a manager deletes it = %d %s", code, body)
	}
	f.staff(t, "user-1", http.MethodDelete, "/agent-tasks/"+id, nil, http.StatusOK)
	if code, body := f.as("user-9", "owner", "", http.MethodDelete, "/agent-tasks/"+named.ID, nil); code != http.StatusOK {
		t.Errorf("the workspace owner deletes one = %d %s", code, body)
	}
}

// The person an agent works for watches its runs, live and past; nobody
// needs the managers' page for that, and no other run opens through it.
func TestPersonalTaskSessionMySQL(t *testing.T) {
	f := personalFixture(t)
	mine := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý", nil), http.StatusOK)["id"].(string)
	id := f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": mine, "goal": "Soạn báo cáo"}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
	path := "/agent-tasks/" + id + "/session"
	f.staff(t, "user-1", http.MethodGet, path, nil, http.StatusNotFound) // no run yet

	task, ok, err := AgentTaskStore().Claim(t.Context(), f.tenant, id, time.Now(), time.Minute)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	now := time.Now()
	save := func(turn, status string) string {
		run := models.AgentSession{ID: strings.ReplaceAll(pkg.NewUUID(), "-", ""), TenantID: f.tenant, Source: "task", AgentID: mine, Status: status,
			TurnID: turn, StartedAt: now, UpdatedAt: now, RequesterID: "user-1"}
		event := models.AgentSessionEvent{TenantID: f.tenant, SessionID: run.ID, At: now, Kind: "tool", Name: "lookup_order", Status: "ok"}
		for _, row := range []any{&run, &event} {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		return run.ID
	}
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.AgentSession{})
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.AgentSessionEvent{})
	})
	live, foreign := save(agentTaskTurnID(id, task.Runs), "running"), save("agent-task:"+pkg.NewUUID()+":1", "succeeded")

	for _, query := range []string{"", "?id=run:" + live} {
		out := f.staff(t, "user-1", http.MethodGet, path+query, nil, http.StatusOK)
		if out["session"].(map[string]any)["id"] != "run:"+live || len(out["events"].([]any)) != 1 {
			t.Errorf("session%s = %v", query, out)
		}
		if who := out["session"].(map[string]any)["requester"].(map[string]any)["name"]; who != "Người giao" {
			t.Errorf("the run is asked for by %v", who)
		}
	}
	f.staff(t, "user-1", http.MethodGet, path+"?id=run:"+foreign, nil, http.StatusNotFound)
	f.staff(t, "user-2", http.MethodGet, path, nil, http.StatusNotFound)
	if code, body := f.as("user-2", "member", managerGrant, http.MethodGet, path, nil); code != http.StatusForbidden {
		t.Errorf("a manager who is not an admin = %d %s", code, body)
	}
	if code, body := f.as("user-9", "owner", "", http.MethodGet, path, nil); code != http.StatusOK {
		t.Errorf("the workspace owner = %d %s", code, body)
	}

	// Giving the company's agents work does not open the managers' page.
	company, err := AgentTaskStore().CreateRoot(t.Context(), agenttask.NewTask{TenantID: f.tenant, AgentID: f.agentID, Goal: "Việc công ty"}, "user-1", agenttask.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	save(agentTaskTurnID(company.ID, 0), "running")
	if code, body := f.as("user-1", "member", managerGrant, http.MethodGet, "/agent-tasks/"+company.ID+"/session", nil); code != http.StatusForbidden {
		t.Errorf("a run of the company's agent = %d %s", code, body)
	}
}

// Someone who lost the right to the customer data their assistant read sees
// only how the work goes, as a colleague would, and the work reads no more.
func TestPersonalTaskFollowsTheOwnersDataRightsMySQL(t *testing.T) {
	f := personalFixture(t)
	mine := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý", nil), http.StatusOK)["id"].(string)
	id := f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": mine, "goal": "Xem công nợ"}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
	until := time.Now().Add(time.Hour)
	question, _ := json.Marshal(agenttask.Question{Kind: agenttask.AskQuestion, Text: "Nợ 1500, gửi ai?", Until: &until})
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumns(map[string]any{
		"status": agenttask.WaitingHuman, "question": question, "wait_until": until, "data_permissions": "jobs,crm"}).Error; err != nil {
		t.Fatal(err)
	}
	const withData = `{"personal_assistants":"rw","crm":"r","jobs":"r"}`
	for _, c := range []struct {
		name, grant string
		sees        bool
	}{{"with the rights", withData, true}, {"after losing them", personalGrant, false}} {
		for _, path := range []string{"/agent-tasks/" + id, "/agent-tasks?scope=mine"} {
			if code, body := f.as("user-1", "member", c.grant, http.MethodGet, path, nil); code != http.StatusOK || strings.Contains(body, "1500") != c.sees {
				t.Errorf("%s, %s = %d %s", c.name, path, code, body)
			}
		}
		if _, body := f.as("user-1", "member", c.grant, http.MethodGet, "/agent-tasks/inbox?scope=mine", nil); strings.Contains(body, "1500") != c.sees {
			t.Errorf("%s: inbox = %s", c.name, body)
		}
	}
	for method, path := range map[string]string{http.MethodGet: "/session", http.MethodPost: "/answer"} {
		if code, body := f.as("user-1", "member", personalGrant, method, "/agent-tasks/"+id+path, map[string]any{"text": "Gửi kế toán"}); code != http.StatusForbidden {
			t.Errorf("%s after losing the rights = %d %s", path, code, body)
		}
	}

	// Nor may they send an email about that data, or read what a part is called.
	approval, _ := json.Marshal(agenttask.Question{Kind: agenttask.AskApproval, Text: "Gửi email?", Until: &until, Action: &agenttask.Action{ID: "send-1", Tool: agents.ToolSendEmail}})
	if err := db.DB.Model(&models.AgentTask{}).Where("id = ?", id).UpdateColumn("question", approval).Error; err != nil {
		t.Fatal(err)
	}
	if code, body := f.as("user-1", "member", personalGrant, http.MethodPost, "/agent-tasks/"+id+"/answer", map[string]any{"decision": "approve", "approval_id": "send-1"}); code != http.StatusForbidden {
		t.Errorf("approve after losing the rights = %d %s", code, body)
	}
	if now, err := AgentTaskStore().Get(t.Context(), f.tenant, id); err != nil || now.Status != agenttask.WaitingHuman {
		t.Errorf("the refused approval left the task %s (%v)", now.Status, err)
	}
	part := models.AgentTask{ID: pkg.NewUUID(), TenantID: f.tenant, RootID: id, ParentID: id, AgentID: mine, OwnerUserID: "user-1", CreatedBy: "user-1",
		Title: "Khách nợ 1500", Goal: "x", Status: agenttask.Queued, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := db.DB.Create(&part).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		grant string
		sees  bool
	}{{withData, true}, {personalGrant, false}} {
		if code, body := f.as("user-1", "member", c.grant, http.MethodGet, "/my-assistants", nil); code != http.StatusOK || strings.Contains(body, "Khách nợ 1500") != c.sees || !strings.Contains(body, part.ID) {
			t.Errorf("assistants with %s = %d %s", c.grant, code, body)
		}
	}

	if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Updates(map[string]any{"role": "member", "permissions": personalGrant}).Error; err != nil {
		t.Fatal(err)
	}
	task, err := AgentTaskStore().Get(t.Context(), f.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := agents.GetAnyAgent(t.Context(), f.tenant, mine)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	defer agents.RegisterRuntime(agents.RuntimeNative, old)
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(func(context.Context, agents.RunInput) (agents.RunResult, error) {
		t.Error("the model was called")
		return agents.RunResult{}, nil
	}))
	if _, err := AgentTaskExec(f.cfg)(t.Context(), agenttask.Turn{Task: task, Agent: agent}); !errors.Is(err, agents.ErrPermanent) || !strings.Contains(err.Error(), "dữ liệu") {
		t.Errorf("a run after losing the rights: %v", err)
	}
}
