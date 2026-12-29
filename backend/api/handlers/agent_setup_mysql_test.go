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

// A review describes a guest's run by what the agent is given for a guest: not
// the ERP rules and tools of a verified customer, and a rule for guests edited
// since is told.
func TestReviewDescribesGuestRunsAsGuestsMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.DB.AutoMigrate(&models.AgentSetup{}, &models.AppSetting{}))
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentSession{}, &models.AgentSessionEvent{}, &models.AgentSetup{}, &models.AppSetting{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	agent, err := agents.SaveAgent(ctx, tenant, "owner", agents.Agent{Key: "kho", Name: "Trợ lý kho", Audience: agents.AudienceCustomer,
		SystemPrompt: "Vai trò.", Tools: []string{"search_knowledge", "inventory_by_sku", agents.ToolComplaintRecord}, IsActive: true,
		Options: agents.Options{InlineGuides: true}})
	must(err)
	plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent}}

	at := time.Now().UTC().Truncate(time.Millisecond)
	record := func(setup agents.Setup, grant engine.GroupPermissionContext) string {
		body := agentsession.SetupFrom(agents.WithSetup(ctx, setup), "kho", grant.AgentTools)
		row := models.AgentSetup{ID: agentsession.SetupID(tenant, body), TenantID: tenant, Body: body, CreatedAt: at}
		must(db.DB.Create(&row).Error)
		id := strings.ReplaceAll(pkg.NewUUID(), "-", "")
		must(db.DB.Create(&models.AgentSession{ID: id, TenantID: tenant, Source: agentsession.SourceChat, AgentID: agent.ID, AgentKey: "kho", Tier: agents.TierPublic,
			SetupID: row.ID, Status: agentsession.StatusSucceeded, Title: "Hỏi", Brief: "Bảo hành bao lâu?", Answer: "Dạ một năm.", StartedAt: at, UpdatedAt: at}).Error)
		return "run:" + id
	}
	guest := func(complaints, personalZalo bool) string {
		grant := engine.GroupPermissionContext{TenantID: tenant, AgentType: agents.TierPublic, Complaints: complaints, PersonalZalo: personalZalo}
		plan.Sign(&grant)
		restrictPersonalZaloGuestTools(&grant)
		return record(plan.GuestTurn(&grant, false).Setup, grant)
	}
	asked, complained := guest(false, false), guest(true, true)
	verified := func(narrow func(*engine.GroupPermissionContext)) string {
		grant := engine.GroupPermissionContext{TenantID: tenant, AgentType: agents.TierPublic}
		plan.Sign(&grant)
		narrow(&grant)
		plan := plan.ForGrant(&grant)
		return record(plan.Setup(agents.TierPublic, false, false, plan.ReplyGuideParts(tenant, false, false)), grant)
	}
	customer := verified(func(*engine.GroupPermissionContext) {})
	internal := verified((*engine.GroupPermissionContext).RestrictToKnowledge) // an internal Zalo OA group

	type setup struct {
		ID    string
		Guest bool
		Tools []string
		Parts []agents.PromptPart
	}
	var in struct {
		Setups []setup
		Past   []struct {
			Tools *[]string
			Parts []agents.PromptPart
			Added []string `json:"added_since"`
		} `json:"past_setups"`
		Runs []struct {
			Setup string
			Then  string `json:"setup_then"`
		}
	}
	api := NewAgentSessionsAPI()
	api.Ask = func(_ context.Context, _, _, input string) (string, error) {
		in.Setups, in.Past, in.Runs = nil, nil, nil
		return `{"summary":"Ổn.","findings":[]}`, json.Unmarshal([]byte(input), &in)
	}
	// review returns the setup each run is described by.
	review := func(ids ...string) []setup {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"ids": ids})
		res := sessionCall(agentSessionsRouter(api, tenant, `{"ai_agent_management":"rw","sales_agent_management":"r","ai_engines":"r"}`), http.MethodPost, "/t/agent-sessions/review", string(raw))
		if res.Code != http.StatusOK || len(in.Runs) != len(ids) {
			t.Fatalf("review = %d %s", res.Code, res.Body.String())
		}
		var out []setup
		for _, run := range in.Runs {
			out = append(out, in.Setups[slices.IndexFunc(in.Setups, func(s setup) bool { return s.ID == run.Setup })])
		}
		return out
	}
	reads := func(s setup, key string) bool {
		rule, _ := engine.LookupTaskPrompt(key)
		return slices.ContainsFunc(s.Parts, func(p agents.PromptPart) bool { return p.Title == rule.Title })
	}

	got := review(asked, complained, customer)
	if len(in.Setups) != 3 || len(in.Past) != 0 || !got[0].Guest || !got[1].Guest || got[2].Guest {
		t.Fatalf("setups = %+v, past %+v", in.Setups, in.Past)
	}
	for i, tools := range [][]string{{"search_knowledge"}, {"search_knowledge", agents.ToolComplaintRecord}, agent.Tools} {
		if !equalStringSets(got[i].Tools, tools) || in.Runs[i].Then != "same" {
			t.Errorf("run %d: tools %v, then %q", i, got[i].Tools, in.Runs[i].Then)
		}
		if reads(got[i], engine.PromptGuestKnowledge) != (i < 2) || reads(got[i], engine.PromptPZGuestComplaint) != (i == 1) ||
			reads(got[i], engine.PromptZaloStockFollowUp) != (i == 2) || reads(got[i], engine.PromptComplaintBot) != (i > 0) ||
			reads(got[i], engine.PromptPZKnowledgeImages) != (i == 1) || reads(got[i], engine.PromptKnowledgeImages) != (i != 1) ||
			reads(got[i], engine.PromptGroupAssistant) != (i == 2) || strings.Contains(fmt.Sprint(got[i].Parts), engine.GuestPromotionGuide("")) != (i < 2) {
			t.Errorf("run %d is described with %+v", i, got[i].Parts)
		}
	}

	// A tool a guest never gets changes nothing for a guest.
	agent.Tools = append(agent.Tools, "lookup_debt")
	agent, err = agents.SaveAgent(ctx, tenant, "owner", agent)
	must(err)
	got = review(asked, customer, internal)
	if in.Runs[0].Then != "same" || in.Runs[1].Then == "same" || in.Runs[2].Then != "same" || len(in.Past) != 1 {
		t.Errorf("after a tool was added: runs %+v, past %+v", in.Runs, in.Past)
	}
	// Nor for a turn kept to documents, which is described by them.
	if got[2].Guest || !slices.Equal(got[2].Tools, []string{"search_knowledge"}) || reads(got[2], engine.PromptZaloStockFollowUp) {
		t.Errorf("the turn kept to documents is described with %+v", got[2])
	}

	// An agent that no longer takes complaints has no rule about them.
	agent.Tools = slices.DeleteFunc(agent.Tools, func(tool string) bool { return tool == agents.ToolComplaintRecord })
	agent, err = agents.SaveAgent(ctx, tenant, "owner", agent)
	must(err)
	got = review(complained)
	if in.Runs[0].Then == "same" || len(in.Past) != 1 || in.Past[0].Tools == nil || reads(got[0], engine.PromptPZGuestComplaint) {
		t.Errorf("after complaints were taken away: past %+v, now %+v", in.Past, got)
	}

	rule, _ := engine.LookupTaskPrompt(engine.PromptGuestKnowledge)
	must(db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: rule.SettingKey(), ValuePlain: rule.Instructions + "\n- Mời khách để lại số điện thoại."}).Error)
	got = review(asked)
	if in.Runs[0].Then == "same" || len(in.Past) != 1 || in.Past[0].Tools != nil || len(in.Past[0].Parts) != 1 || in.Past[0].Parts[0].Title != rule.Title ||
		strings.Contains(in.Past[0].Parts[0].Text, "Mời khách để lại") {
		t.Errorf("after the guest rule was edited: runs %+v, past %+v", in.Runs, in.Past)
	}
}
