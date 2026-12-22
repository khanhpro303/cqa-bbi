package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A run keeps what its turn was planned with, also when a rule or the agent
// is saved again before it starts, and a review tells what was different.
func TestRecordedRunKeepsItsSetupMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.AutoMigrate(&models.AgentSetup{}))
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentSession{}, &models.AgentSessionEvent{}, &models.AgentSetup{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	agent, err := agents.SaveAgent(ctx, tenant, "owner", agents.Agent{Key: "kho", Name: "Trợ lý kho", Audience: agents.AudienceCustomer,
		SystemPrompt: "Vai trò bản một.", Tools: []string{"inventory_by_sku", "lookup_order"}, IsActive: true,
		Options: agents.Options{Playbooks: map[string]agents.Playbook{
			"doi-tra": {Description: "Đổi trả", Content: "Đổi trong bảy ngày.", ToolsSource: agents.GuideToolsManual, Tools: []string{"lookup_order"}},
		}}})
	must(err)
	team, err := agents.SaveTeam(ctx, tenant, "owner", agents.TeamInput{Name: "Đội kho", PersonaPrompt: "Xưng em.", DefaultAgentID: agent.ID,
		Members: []agents.MemberInput{{AgentID: agent.ID, Enabled: true}}})
	must(err)
	must(agents.SetDefaultTeam(ctx, tenant, team.ID))

	now, err := agents.TeamByID(ctx, tenant, team.ID)
	must(err)
	plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Team: now, Agent: now.Members[0]}}
	grant := engine.GroupPermissionContext{TenantID: tenant, AgentType: agents.TierPublic}
	plan.Sign(&grant)
	planned := agents.WithSetup(ctx, plan.Setup(agents.TierPublic, false, false, plan.ReplyGuideParts(tenant, false, false)))
	body := agentsession.SetupFrom(planned, "kho", grant.AgentTools)

	id := strings.ReplaceAll(pkg.NewUUID(), "-", "")
	at := time.Now().UTC().Truncate(time.Millisecond)
	setupID := agentsession.SetupID(tenant, body)
	must(db.DB.Create(&models.AgentSetup{ID: setupID, TenantID: tenant, Body: body, CreatedAt: at}).Error)
	must(db.DB.Create(&models.AgentSession{ID: id, TenantID: tenant, Source: agentsession.SourceChat, AgentID: agent.ID, AgentKey: "kho", Tier: agents.TierPublic,
		SetupID: setupID, Status: agentsession.StatusSucceeded, Title: "Hỏi", Brief: "Đổi được không?", Answer: "Dạ được.", StartedAt: at, UpdatedAt: at}).Error)

	input := ""
	api := NewAgentSessionsAPI()
	api.Ask = func(_ context.Context, _, _, in string) (string, error) {
		input = in
		return `{"summary":"Ổn.","findings":[]}`, nil
	}
	type past struct {
		AgentGone bool `json:"agent_gone"`
		Tools     *[]string
		RunsOn    *string `json:"runs_on"`
		Parts     []agents.PromptPart
		Added     []string `json:"added_since"`
	}
	review := func() (string, []past) {
		t.Helper()
		res := sessionCall(agentSessionsRouter(api, tenant, `{"ai_agent_management":"rw","sales_agent_management":"r","ai_engines":"r"}`), http.MethodPost, "/t/agent-sessions/review", `{"ids":["run:`+id+`"]}`)
		var in struct {
			Past []past `json:"past_setups"`
			Runs []struct {
				Then string `json:"setup_then"`
			}
		}
		if err := json.Unmarshal([]byte(input), &in); res.Code != http.StatusOK || err != nil || len(in.Runs) != 1 {
			t.Fatalf("review = %d %s, %v", res.Code, res.Body.String(), err)
		}
		return in.Runs[0].Then, in.Past
	}
	if then, p := review(); then != "same" || len(p) != 0 {
		t.Errorf("nothing changed, the AI was told %q %+v", then, p)
	}

	agent.SystemPrompt, agent.Tools = "Vai trò bản hai.", []string{"inventory_by_sku"}
	_, err = agents.SaveAgent(ctx, tenant, "owner", agent)
	must(err)
	if got := agentsession.SetupFrom(planned, "kho", grant.AgentTools); got != body {
		t.Error("an edit after the turn was planned changed its setup")
	}
	then, p := review()
	if then == "same" || len(p) != 1 || p[0].Tools == nil || len(*p[0].Tools) != 2 || p[0].RunsOn != nil || len(p[0].Parts) == 0 ||
		!strings.Contains(p[0].Parts[0].Text, "Vai trò bản một.") {
		t.Errorf("after the edit the AI was told %q %+v", then, p)
	}

	// Deleted, and its key given to a new agent: the run is not that one's.
	must(db.DB.Where("tenant_id = ?", tenant).Delete(&models.AITeamMember{}).Error)
	must(db.DB.Where("id = ?", agent.ID).Delete(&models.AIAgent{}).Error)
	_, err = agents.SaveAgent(ctx, tenant, "owner", agents.Agent{Key: "kho", Name: "Kho mới", Audience: agents.AudienceCustomer, SystemPrompt: "Khác hẳn.", IsActive: true})
	must(err)
	if _, p := review(); len(p) != 1 || !p[0].AgentGone || strings.Contains(input, "Khác hẳn.") {
		t.Errorf("after the agent was deleted the AI was told %+v", p)
	}
}
