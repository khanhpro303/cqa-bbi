package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The report checks what the agents of a channel run on: a company whose
// agents all call their own model is not told that Langflow is down.
func TestChatbotHealthFollowsAgentRuntimeMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{}) })
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("DB_PASSWORD", "test")
	t.Setenv("CQA_MESSENGER_JOURNEY_ENABLED", "false")
	t.Setenv("LANGFLOW_API_KEY", "")
	t.Setenv("LANGFLOW_FLOW_ID", "staff-flow")
	t.Setenv("LANGFLOW_PUBLIC_FLOW_ID", "public-flow")
	probes := map[string]int{}
	langflow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flow := strings.TrimPrefix(r.URL.Path, "/api/v1/flows/")
		probes[flow]++
		if r.Header.Get("x-api-key") == "rejected" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if flow == "gone" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"name":"Flow ` + flow + `"}`))
	}))
	defer langflow.Close()
	t.Setenv("LANGFLOW_API_URL", langflow.URL)
	previous, had := agents.RuntimeFor(agents.RuntimeNative)
	agents.RegisterRuntime(agents.RuntimeNative, agentConsoleERPTestRuntime(nil))
	t.Cleanup(func() {
		agents.RegisterRuntime(agents.RuntimeNative, nil)
		if had {
			agents.RegisterRuntime(agents.RuntimeNative, previous)
		}
	})

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setting := func(key, value string) {
		must(db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error)
	}
	must(db.DB.Create(&models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA", IsActive: true,
		CredentialsEncrypted: []byte{}, Metadata: "{}"}).Error)
	setting("ai_api_key_openai", "k")
	agent := func(key, audience, provider, flow string) agents.Agent {
		a := agents.Agent{Key: key, Name: key, Audience: audience, SystemPrompt: "Trả lời.", LangflowFlowID: flow, IsActive: true}
		if a.Runtime = agents.RuntimeLangflow; provider != "" {
			a.Runtime, a.Provider, a.Model = agents.RuntimeNative, provider, "model-1"
		}
		saved, err := agents.SaveAgent(ctx, tenant, "admin", a)
		must(err)
		return saved
	}
	staff := agent("nhan-vien", agents.AudienceStaff, "", "")
	customer := agent("khach", agents.AudienceCustomer, "", "")
	debt := agent("cong-no", agents.AudienceCustomer, "openai", "")
	team, err := agents.SaveTeam(ctx, tenant, "admin", agents.TeamInput{Name: "Mặc định", DefaultAgentID: customer.ID,
		Members: []agents.MemberInput{{AgentID: staff.ID, Enabled: true}, {AgentID: customer.ID, Position: 1, Enabled: true}, {AgentID: debt.ID, Position: 2, Enabled: true}}})
	must(err)
	must(agents.SetDefaultTeam(ctx, tenant, team.ID))

	// answers are the report's rows about what agents run on.
	answers := func() map[string]HealthCheck {
		t.Helper()
		clear(probes)
		w, _ := agentsTestRequest(t, GetChatbotHealth, http.MethodGet, "", tenant, "owner", nil)
		var out struct {
			Checks []HealthCheck `json:"checks"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		got := map[string]HealthCheck{}
		for _, h := range out.Checks {
			if strings.HasPrefix(h.Key, "langflow_") || strings.HasPrefix(h.Key, "native_") || h.Key == "agent" || h.Key == "channel_override" {
				key := h.Key
				if h.Channel != "OA" {
					key = h.Channel + "/" + key
				}
				if _, twice := got[key]; twice {
					t.Errorf("two %s rows: %+v", key, out.Checks)
				}
				got[key] = h
			}
		}
		return got
	}
	want := func(got map[string]HealthCheck, status map[string]string) {
		t.Helper()
		for key, s := range status {
			if got[key].Status != s {
				t.Errorf("%s = %+v, want %s", key, got[key], s)
			}
		}
		if len(got) != len(status) {
			t.Errorf("rows = %+v, want %v", got, status)
		}
	}
	move := func(a *agents.Agent, provider, flow string) {
		t.Helper()
		if a.Runtime = agents.RuntimeLangflow; provider != "" {
			a.Runtime, a.Provider, a.Model = agents.RuntimeNative, provider, "model-1"
		}
		a.LangflowFlowID = flow
		saved, err := agents.SaveAgent(ctx, tenant, "admin", *a)
		must(err)
		*a = saved
	}

	// Each customer agent is checked for its own runtime.
	got := answers()
	want(got, map[string]string{"langflow_private": "ok", "langflow_public": "ok", "native_public": "ok"})
	if h := got["native_public"]; h.Provider != "openai" || !strings.Contains(h.Detail, "cong-no: gọi thẳng OpenAI, model model-1") || h.Channel != "OA" {
		t.Errorf("native row = %+v", h)
	}
	if h := got["langflow_public"]; !strings.Contains(h.Detail, "khach: Flow public-flow") {
		t.Errorf("flow row = %+v", h)
	}

	// An agent's own flow is the one that is checked.
	move(&staff, "", "gone")
	got = answers()
	want(got, map[string]string{"langflow_private": "error", "langflow_public": "ok", "native_public": "ok"})
	if h := got["langflow_private"]; !strings.Contains(h.Fix, "Agents AI") || !strings.Contains(h.Detail, "flow riêng của agent") {
		t.Errorf("own flow row = %+v", h)
	}

	// Nobody on Langflow: it is neither asked nor reported, also with an old
	// connection left on the channel.
	must(db.DB.Model(&models.Channel{}).Where("tenant_id = ?", tenant).Update("metadata", `{"langflow_api_url":"http://127.0.0.1:1","langflow_flow_id":"old"}`).Error)
	move(&staff, "openai", "")
	move(&customer, "openai", "")
	got = answers()
	want(got, map[string]string{"native_private": "ok", "native_public": "ok"})
	if h := got["native_public"]; !strings.Contains(h.Detail, "khach, cong-no: ") {
		t.Errorf("agents on one model share a row: %+v", h)
	}
	if len(probes) != 0 {
		t.Errorf("Langflow was asked for %v", probes)
	}

	// What the last call ran into shows, and whether a backup answers.
	failedAt := time.Now()
	must(db.DB.Create(&models.AIProviderStatus{TenantID: tenant, Provider: "openai", Model: "model-1", Failures: 1, Kind: "quota",
		Code: "HTTP 429 billing_not_active", LastErrorAt: &failedAt}).Error)
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", tenant).Delete(&models.AIProviderStatus{}) })
	got = answers()
	want(got, map[string]string{"native_private": "error", "native_public": "error"})
	if h := got["native_public"]; !strings.Contains(h.Detail, "OpenAI đã hết hạn mức") || !strings.Contains(h.Detail, "billing_not_active") || h.Fix == "" {
		t.Errorf("refused account row = %+v", h)
	}
	setting("ai_api_key_gemini", "k")
	setting(engine.AITaskModelSettingPrefix+engine.AITaskAgentReply, `{"provider":"","model":"","fallbacks":[{"provider":"gemini","model":"gemini-3-flash"}]}`)
	got = answers()
	want(got, map[string]string{"native_private": "warn", "native_public": "warn"})
	if h := got["native_public"]; !strings.Contains(h.Detail, "model dự phòng Gemini / gemini-3-flash") {
		t.Errorf("backup row = %+v", h)
	}
	must(db.DB.Where("tenant_id = ?", tenant).Delete(&models.AIProviderStatus{}).Error)
	must(db.DB.Where("tenant_id = ? AND setting_key IN ?", tenant, []string{"ai_api_key_gemini", engine.AITaskModelSettingPrefix + engine.AITaskAgentReply}).Delete(&models.AppSetting{}).Error)

	// A vendor without a key cannot answer.
	move(&staff, "gemini", "")
	got = answers()
	want(got, map[string]string{"native_private": "error", "native_public": "ok"})
	if h := got["native_private"]; !strings.Contains(h.Detail, "chưa có khoá API Gemini") || h.Fix == "" {
		t.Errorf("row without a key = %+v", h)
	}

	// The sales coordinator's agents answer customers of a mission: one of
	// them on Langflow is checked although no channel's agent runs on it.
	move(&staff, "openai", "")
	seller, err := agents.SaveAgent(ctx, tenant, "admin", agents.Agent{Key: "ban-hang", Name: "ban-hang", Kind: agents.KindSales,
		Audience: agents.AudienceCustomer, SystemPrompt: "Bán hàng.", Runtime: agents.RuntimeLangflow, LangflowFlowID: "gone", IsActive: true})
	must(err)
	got = answers()
	sales := agents.SalesTeamName + "/"
	want(got, map[string]string{"native_private": "ok", "native_public": "ok", sales + "langflow_public": "error"})
	move(&seller, "openai", "")

	setMeta := func(meta string) {
		must(db.DB.Model(&models.Channel{}).Where("tenant_id = ?", tenant).Update("metadata", meta).Error)
	}
	setMeta("{}")

	// A guest is answered from documents on the AI Engine's customer flow
	// and key, never on the agent's own flow: both must be saved there.
	customer.Tools = []string{"search_knowledge"}
	move(&customer, "", "own-customer")
	guest := map[string]string{"native_private": "ok", "native_public": "ok", "langflow_public": "ok", "langflow_guest": "warn", sales + "native_public": "ok"}
	want(answers(), guest)
	setting("ai_engine_langflow_public_flow_id", "guest-flow")
	setting("ai_engine_langflow_token", "saved")
	got = answers()
	guest["langflow_guest"] = "ok"
	want(got, guest)
	if h := got["langflow_guest"]; !strings.Contains(h.Detail, "khach: Flow guest-flow") {
		t.Errorf("guest row = %+v", h)
	}
	// On the same flow as the agent's customers, one row says it all.
	move(&customer, "", "")
	delete(guest, "langflow_guest")
	want(answers(), guest)
	must(db.DB.Where("tenant_id = ? AND setting_key LIKE ?", tenant, "ai_engine_langflow_%").Delete(&models.AppSetting{}).Error)
	customer.Tools = nil

	// A channel key that Langflow rejects heals to the AI Engine's own; a
	// server that cannot be reached does not.
	move(&customer, "", "")
	setMeta(`{"langflow_api_key":"rejected"}`)
	if h := answers()["langflow_public"]; h.Status != "warn" {
		t.Errorf("rejected channel key = %+v", h)
	}
	setMeta(`{"langflow_api_url":"http://127.0.0.1:1"}`)
	t.Setenv("LANGFLOW_API_URL", "")
	if h := answers()["langflow_public"]; h.Status != "error" {
		t.Errorf("unreachable server = %+v", h)
	}
	setMeta("{}")

	// Personal Zalo runs on the AI Engine connection only and refuses a
	// customer flow that is missing or is the staff flow.
	t.Setenv("LANGFLOW_API_URL", langflow.URL)
	must(db.DB.Model(&models.Channel{}).Where("tenant_id = ?", tenant).Updates(map[string]any{"channel_type": "personal_zalo_import", "metadata": `{"langflow_api_key":"rejected"}`}).Error)
	if h := answers()["langflow_public"]; h.Status != "ok" {
		t.Errorf("personal Zalo on the AI Engine connection = %+v", h)
	}
	move(&customer, "", "staff-flow")
	if h := answers()["langflow_public"]; h.Status != "error" || !strings.Contains(h.Detail, "agent cho khách dùng flow nội bộ") {
		t.Errorf("customer agent on the staff flow = %+v", h)
	}
	move(&customer, "", "")
	move(&staff, "", "")
	t.Setenv("LANGFLOW_PUBLIC_FLOW_ID", "")
	got = answers()
	if got["langflow_public"].Status != "error" || got["langflow_private"].Status != "ok" {
		t.Errorf("personal Zalo without a customer flow = %+v", got)
	}
	t.Setenv("LANGFLOW_PUBLIC_FLOW_ID", "staff-flow")
	got = answers()
	if got["langflow_public"].Status != "error" || got["langflow_private"].Status != "error" {
		t.Errorf("personal Zalo with one flow for both = %+v", got)
	}
	move(&staff, "", "own-staff")
	t.Setenv("LANGFLOW_PUBLIC_FLOW_ID", "")
	t.Setenv("LANGFLOW_FLOW_ID", "")
	if h := answers()["langflow_private"]; h.Status != "error" || !strings.Contains(h.Detail, "chưa có flow nào") {
		t.Errorf("personal Zalo with no flow in AI Engine = %+v", h)
	}
}
