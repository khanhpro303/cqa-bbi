package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	nativeMoveCustomerFlow = "11111111-1111-4111-8111-111111111111"
	nativeMoveStaffFlow    = "22222222-2222-4222-8222-222222222222"
)

// nativeMoveFixture is a workspace whose agents run on a Langflow server, with
// an OpenAI key that answers for every model but "gpt-gone".
type nativeMoveFixture struct {
	tenant         string
	langflow       *httptest.Server
	langflowCalls  atomic.Int32
	modelCalls     atomic.Int32
	move           NativeMove
	customer, sale agents.Agent
}

func newNativeMoveFixture(t *testing.T) *nativeMoveFixture {
	t.Helper()
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("k", 32))
	t.Setenv("DB_PASSWORD", "test-only")
	f := &nativeMoveFixture{tenant: connectAgentsConsoleMySQL(t)}
	previous, _ := agents.RuntimeFor(agents.RuntimeNative)
	agents.RegisterRuntime(agents.RuntimeNative, &consoleRuntime{text: "Dạ."})
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, previous) })

	f.langflow = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.langflowCalls.Add(1)
		model := "gpt-5-mini"
		if strings.HasSuffix(r.URL.Path, nativeMoveStaffFlow) {
			model = "gpt-5.4-mini"
		}
		_, _ = io.WriteString(w, `{"name":"Flow","data":{"nodes":[{"id":"Agent-1","data":{"node":{"template":{"system_prompt":{"value":""},"model":{"_input_type":"ModelInput",
			"value":[{"name":"`+model+`","provider":"OpenAI"}],"options":[{"name":"`+model+`","provider":"OpenAI"}]}}}}}],"edges":[]}}`)
	}))
	t.Cleanup(f.langflow.Close)
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.modelCalls.Add(1)
		var req struct {
			Model string `json:"model"`
			Tools []any  `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Tools) == 0 {
			t.Errorf("the trial must offer a tool: %v %+v", err, req)
		}
		if req.Model == "gpt-gone" {
			http.Error(w, `{"error":{"message":"no such model"}}`, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"model":"`+req.Model+`","choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	t.Cleanup(vendor.Close)
	for key, value := range map[string]string{
		"ai_provider": "claude", "ai_api_key_openai": "test-only-key", "ai_base_url_openai": vendor.URL + "/v1",
		"ai_engine_langflow_url": f.langflow.URL, "ai_engine_langflow_token": "test-only-token",
		"ai_engine_langflow_flow_id": nativeMoveStaffFlow, "ai_engine_langflow_public_flow_id": nativeMoveCustomerFlow,
	} {
		f.set(t, key, value)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.move = NewNativeMove(cfg)
	f.customer = f.agent(t, agents.Agent{Key: "khach", Name: "Bot khách", Audience: agents.AudienceCustomer, SystemPrompt: "Trả lời khách.", LangflowFlowID: "own-flow"})
	f.sale = f.agent(t, agents.Agent{Key: "sales", Name: "Bot sales", Kind: agents.KindSales, SystemPrompt: "Bán hàng."})
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.BrowserTask{}) })
	return f
}

func (f *nativeMoveFixture) set(t *testing.T, key, value string) {
	t.Helper()
	if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: f.tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
		t.Fatal(err)
	}
}

func (f *nativeMoveFixture) agent(t *testing.T, a agents.Agent) agents.Agent {
	t.Helper()
	a.IsActive = true
	saved, err := agents.SaveAgent(t.Context(), f.tenant, "admin", a)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func (f *nativeMoveFixture) stored(t *testing.T, id string) agents.Agent {
	t.Helper()
	a, err := agents.GetAgent(t.Context(), f.tenant, id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f *nativeMoveFixture) apply(t *testing.T, rows ...gin.H) map[string]map[string]any {
	t.Helper()
	w, out := agentsTestRequest(t, f.move.Apply, http.MethodPost, "", f.tenant, "owner", gin.H{"agents": rows})
	if w.Code != http.StatusOK {
		t.Fatalf("move = %d %s", w.Code, w.Body)
	}
	results := map[string]map[string]any{}
	for _, row := range out["results"].([]any) {
		result := row.(map[string]any)
		results[result["id"].(string)] = result
	}
	return results
}

// grant gives the agent a browser permission on Langflow, as the settings of
// an older release stored it.
func (f *nativeMoveFixture) grant(t *testing.T, agentID string) browseragent.Policies {
	t.Helper()
	policies := browseragent.Policies{DB: db.DB}
	_, err := policies.Save(t.Context(), f.tenant, browseragent.Policy{Enabled: true, OpenSites: true, MaxTokens: 1000, MaxSeconds: 60,
		Grants: map[string]browseragent.Grant{agentID: {Enabled: true, Runtime: agents.RuntimeLangflow, FlowID: "browser-flow", Tools: []string{"browser_click"}}}})
	if err != nil {
		t.Fatal(err)
	}
	return policies
}

func TestNativeMovePreviewMySQL(t *testing.T) {
	f := newNativeMoveFixture(t)
	staff := f.agent(t, agents.Agent{Key: "noi-bo", Name: "Bot nội bộ", Audience: agents.AudienceStaff})
	f.agent(t, agents.Agent{Key: "xong", Name: "Đã native", Audience: agents.AudienceStaff, Runtime: agents.RuntimeNative,
		Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Xong."})

	rows := func(handler gin.HandlerFunc, role string) map[string]map[string]any {
		t.Helper()
		w, out := agentsTestRequest(t, handler, http.MethodGet, "", f.tenant, role, nil)
		if w.Code != http.StatusOK || out["native_available"] != true {
			t.Fatalf("preview = %d %s", w.Code, w.Body)
		}
		byID := map[string]map[string]any{}
		for _, row := range out["agents"].([]any) {
			byID[row.(map[string]any)["id"].(string)] = row.(map[string]any)
		}
		return byID
	}

	got := rows(f.move.Preview, "owner")
	if len(got) != 3 {
		t.Fatalf("only the agents on Langflow are listed: %v", got)
	}
	if row := got[f.customer.ID]; row["provider"] != "openai" || row["model"] != "gpt-5-mini" || row["same_model"] != true || len(row["blockers"].([]any)) != 0 {
		t.Errorf("customer agent = %v", row)
	}
	if row := got[staff.ID]; row["model"] != "gpt-5.4-mini" || len(row["blockers"].([]any)) != 1 || row["blockers"].([]any)[0] != "prompt" {
		t.Errorf("an agent whose prompt lives in the flow = %v", row)
	}
	if f.modelCalls.Load() != 0 {
		t.Errorf("a preview must not call the models")
	}

	// Someone who manages Sales agents only sees those.
	sales := rows(func(c *gin.Context) {
		c.Set("tenant_permissions", `{"`+models.PermSalesAgentManagement+`":"rw"}`)
		f.move.Preview(c)
	}, "member")
	if len(sales) != 1 || sales[f.sale.ID] == nil {
		t.Errorf("sales manager sees %v", sales)
	}

	// With Langflow gone the page still works: the default model is offered,
	// and a missing key for it is said.
	f.langflow.Close()
	if row := rows(f.move.Preview, "owner")[f.customer.ID]; row["provider"] != "claude" || row["same_model"] != false ||
		len(row["blockers"].([]any)) != 1 || row["blockers"].([]any)[0] != "key" {
		t.Errorf("customer agent without Langflow = %v", row)
	}
}

func TestNativeMoveApplyMySQL(t *testing.T) {
	f := newNativeMoveFixture(t)
	noPrompt := f.agent(t, agents.Agent{Key: "trong", Name: "Không prompt", Audience: agents.AudienceStaff})
	busy := f.agent(t, agents.Agent{Key: "ban", Name: "Đang mở web", Audience: agents.AudienceStaff, SystemPrompt: "Mở web."})
	if err := db.DB.Create(&models.BrowserTask{ID: pkg.NewUUID(), TenantID: f.tenant, AgentID: busy.ID, CreatedBy: "user-1", Runtime: agents.RuntimeLangflow,
		Goal: "Xem đơn", EntryURL: "https://example.org", Origins: []byte("[]"), Status: browseragent.WaitingForHuman, Approval: []byte("{}")}).Error; err != nil {
		t.Fatal(err)
	}
	policies := f.grant(t, f.customer.ID)

	got := f.apply(t,
		gin.H{"id": f.customer.ID, "provider": "openai", "model": "gpt-5-mini"},
		gin.H{"id": f.sale.ID, "provider": "openai", "model": "gpt-gone"},
		gin.H{"id": noPrompt.ID, "provider": "openai", "model": "gpt-5-mini"},
		gin.H{"id": busy.ID, "provider": "openai", "model": "gpt-5-mini"},
		gin.H{"id": "la", "provider": "openai", "model": "gpt-5-mini"})

	for id, want := range map[string]string{f.sale.ID: "model_missing", noPrompt.ID: "prompt", busy.ID: "browser_tasks", "la": "not_found"} {
		if got[id]["ok"] != false || got[id]["error"] != want {
			t.Errorf("%s = %v, want %s", id, got[id], want)
		}
	}
	for _, id := range []string{f.sale.ID, noPrompt.ID, busy.ID} {
		if a := f.stored(t, id); a.Runtime != agents.RuntimeLangflow || a.Provider != "" {
			t.Errorf("an agent that could not move changed: %+v", a)
		}
	}
	if got[f.customer.ID]["ok"] != true || got[f.customer.ID]["warning"] != nil {
		t.Fatalf("customer agent = %v", got[f.customer.ID])
	}
	moved := f.stored(t, f.customer.ID)
	if moved.Runtime != agents.RuntimeNative || moved.Provider != "openai" || moved.Model != "gpt-5-mini" ||
		moved.LangflowFlowID != "own-flow" || moved.SystemPrompt != "Trả lời khách." || !moved.IsActive {
		t.Errorf("moved agent = %+v", moved)
	}
	if calls := f.modelCalls.Load(); calls != 2 {
		t.Errorf("each model is tried once, got %d requests", calls)
	}
	policy, err := policies.Load(t.Context(), f.tenant)
	if grant := policy.Grants[f.customer.ID]; err != nil || !grant.Enabled || grant.Runtime != agents.RuntimeNative || len(grant.Tools) != 1 {
		t.Errorf("browser permission after the move = %+v %v", grant, err)
	}
	if revisions, err := agents.ListRevisions(t.Context(), f.tenant, f.customer.ID); err != nil || len(revisions) != 2 {
		t.Errorf("the move must leave a revision to go back to: %d %v", len(revisions), err)
	}

	// Doing it again changes nothing and costs nothing.
	if again := f.apply(t, gin.H{"id": f.customer.ID, "provider": "openai", "model": "gpt-gone"}); again[f.customer.ID]["ok"] != true {
		t.Errorf("a native agent = %v", again)
	}
	if calls := f.modelCalls.Load(); calls != 2 {
		t.Errorf("a native agent must not be tried again, got %d requests", calls)
	}

	// A sales manager may not move another kind of agent.
	w, out := agentsTestRequest(t, func(c *gin.Context) {
		c.Set("tenant_permissions", `{"`+models.PermSalesAgentManagement+`":"rw"}`)
		f.move.Apply(c)
	}, http.MethodPost, "", f.tenant, "member", gin.H{"agents": []gin.H{{"id": busy.ID, "provider": "openai", "model": "gpt-5-mini"}}})
	if row := out["results"].([]any)[0].(map[string]any); w.Code != http.StatusOK || row["error"] != "permission_denied" || row["name"] != "" {
		t.Errorf("sales manager moving a staff agent = %d %v", w.Code, row)
	}
}

// An agent may go back to its flow while Langflow answers, and never to one
// that is gone. An agent that never left it can still be edited.
func TestSavingAnAgentOnLangflowMySQL(t *testing.T) {
	f := newNativeMoveFixture(t)
	policies := f.grant(t, f.customer.ID)
	save := func(id string, a agents.Agent) (int, map[string]any) {
		t.Helper()
		w, out := agentsTestRequest(t, func(c *gin.Context) {
			if id == "" {
				CreateAIAgent(c)
				return
			}
			c.Params = append(c.Params, gin.Param{Key: "agentId", Value: id})
			UpdateAIAgent(c)
		}, http.MethodPut, "", f.tenant, "owner", a)
		return w.Code, out
	}
	grantRuntime := func() string {
		policy, err := policies.Load(t.Context(), f.tenant)
		if err != nil {
			t.Fatal(err)
		}
		return policy.Grants[f.customer.ID].Runtime + "/" + policy.Grants[f.customer.ID].FlowID
	}

	onNative := f.customer
	onNative.Runtime, onNative.Provider, onNative.Model = agents.RuntimeNative, "openai", "gpt-gone"
	if code, out := save(f.customer.ID, onNative); code != http.StatusBadRequest || out["field"] != "model" || f.stored(t, f.customer.ID).Runtime != agents.RuntimeLangflow {
		t.Fatalf("to a model that does not answer = %d %v", code, out)
	}
	onNative.Provider, onNative.Model = "gemini", "gemini-2.0-flash"
	if code, out := save(f.customer.ID, onNative); code != http.StatusBadRequest || out["field"] != "provider" || f.modelCalls.Load() != 1 {
		t.Fatalf("to a vendor without a key = %d %v after %d calls", code, out, f.modelCalls.Load())
	}
	onNative.Provider, onNative.Model = "openai", "gpt-5-mini"
	task := models.BrowserTask{ID: pkg.NewUUID(), TenantID: f.tenant, AgentID: f.customer.ID, Runtime: agents.RuntimeLangflow, Status: browseragent.Queued}
	if err := db.DB.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	if code, out := save(f.customer.ID, onNative); code != http.StatusBadRequest || out["field"] != "runtime" {
		t.Fatalf("with a browser task under way = %d %v", code, out)
	}
	if err := db.DB.Delete(&task).Error; err != nil {
		t.Fatal(err)
	}
	if code, out := save(f.customer.ID, onNative); code != http.StatusOK || grantRuntime() != "native/browser-flow" {
		t.Fatalf("to native in the editor = %d %v, browser permission on %s", code, out, grantRuntime())
	}
	if code, out := save(f.customer.ID, f.customer); code != http.StatusOK || grantRuntime() != "langflow/browser-flow" {
		t.Fatalf("back while Langflow answers = %d %v, browser permission on %s", code, out, grantRuntime())
	}
	if code, _ := save(f.customer.ID, onNative); code != http.StatusOK {
		t.Fatal("to native again")
	}
	calls := f.modelCalls.Load()
	if code, _ := save(f.customer.ID, onNative); code != http.StatusOK || f.modelCalls.Load() != calls {
		t.Errorf("editing a native agent = %d, and it called the model %d more times", code, f.modelCalls.Load()-calls)
	}

	f.langflow.Close()
	if code, out := save(f.customer.ID, f.customer); code != http.StatusBadRequest || out["field"] != "runtime" {
		t.Errorf("back to a Langflow that is gone = %d %v", code, out)
	}
	if a := f.stored(t, f.customer.ID); a.Runtime != agents.RuntimeNative {
		t.Errorf("the refused agent changed: %+v", a)
	}
	fresh := agents.Agent{Key: "moi", Name: "Mới", Audience: agents.AudienceStaff, SystemPrompt: "Mới.", IsActive: true}
	fresh.Runtime = agents.RuntimeLangflow
	if code, out := save("", fresh); code != http.StatusBadRequest || out["field"] != "runtime" {
		t.Errorf("a new agent on a Langflow that is gone = %d %v", code, out)
	}
	fresh.Runtime, fresh.Provider, fresh.Model = "", "openai", "gpt-5-mini"
	if code, out := save("", fresh); code != http.StatusOK || out["runtime"] != agents.RuntimeNative {
		t.Errorf("a new agent is native unless it says otherwise: %d %v", code, out)
	}
	renamed := f.sale
	renamed.Name, renamed.Runtime = "Bot sales mới", ""
	if code, out := save(f.sale.ID, renamed); code != http.StatusOK || out["runtime"] != agents.RuntimeLangflow {
		t.Errorf("editing an agent that never left Langflow = %d %v", code, out)
	}
}

// The first agents answer on the workspace's default model, so the switch
// stays off until that model has an API key.
func TestFirstAgentsNeedAModelMySQL(t *testing.T) {
	f := newNativeMoveFixture(t)
	if err := db.DB.Where("tenant_id = ? AND kind = ?", f.tenant, "").Delete(&models.AIAgent{}).Error; err != nil {
		t.Fatal(err)
	}
	turnOn := func() (int, map[string]any) {
		w, out := agentsTestRequest(t, SaveAIAgentSettings, http.MethodPut, "", f.tenant, "owner", gin.H{"enabled": true})
		return w.Code, out
	}
	provider := func(name string) {
		t.Helper()
		if err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", f.tenant, "ai_provider").Update("value_plain", name).Error; err != nil {
			t.Fatal(err)
		}
	}

	for name, field := range map[string]string{"claude": "provider", "9router": "model"} {
		provider(name)
		if code, out := turnOn(); code != http.StatusBadRequest || out["field"] != field || out["message"] == "" {
			t.Errorf("turning on with %s and no key or model = %d %v", name, code, out)
		}
		if w, _ := agentsTestRequest(t, MigrateAIAgents, http.MethodPost, "", f.tenant, "owner", nil); w.Code != http.StatusBadRequest {
			t.Errorf("making the first agents with %s = %d", name, w.Code)
		}
	}
	if on, err := agents.Enabled(t.Context(), f.tenant); err != nil || on {
		t.Errorf("a refused switch must stay off: %t %v", on, err)
	}
	provider("openai")
	if code, out := turnOn(); code != http.StatusOK || out["enabled"] != true {
		t.Fatalf("turning on with a key = %d %v", code, out)
	}
	provider("claude")
	if code, _ := turnOn(); code != http.StatusOK {
		t.Errorf("a workspace that has agents may always turn them on: %d", code)
	}
}
