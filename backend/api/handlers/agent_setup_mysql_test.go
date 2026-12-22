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

	"github.com/vietbui/chat-quality-agent/agentreview"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A run keeps what its agent was given, and a review after an edit reads both
// that and what changed since.
func TestRecordedRunKeepsItsSetupMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, m := range []any{&models.AgentSession{}, &models.AgentSessionEvent{}, &models.AgentSetup{}} {
			db.DB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	agent, err := agents.SaveAgent(ctx, tenant, "owner", agents.Agent{Key: "kho", Name: "Trợ lý kho", Audience: agents.AudienceCustomer,
		SystemPrompt: "Vai trò bản một.", Tools: []string{"inventory_by_sku", "search_products", "lookup_order", "search_knowledge"}, IsActive: true,
		Options: agents.Options{Playbooks: map[string]agents.Playbook{
			"doi-tra": {Description: "Đổi trả", Content: "Đổi trong bảy ngày.", ToolsSource: agents.GuideToolsManual, Tools: []string{"lookup_order"}},
			"bao-gia": {Description: "Báo giá", Content: "Báo theo size.", ToolsSource: agents.GuideToolsManual, Tools: []string{"search_products"}},
		}}})
	must(err)
	team, err := agents.SaveTeam(ctx, tenant, "owner", agents.TeamInput{Name: "Đội kho", PersonaPrompt: "Xưng em.", DefaultAgentID: agent.ID,
		Members: []agents.MemberInput{{AgentID: agent.ID, Enabled: true}}})
	must(err)

	// What the turn signs is what the setup is described from.
	signed := func() (agents.Plan, agentsession.SetupRef) {
		t.Helper()
		now, err := agents.TeamByID(ctx, tenant, team.ID)
		must(err)
		plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Team: now, Agent: now.Members[0]}}
		p := engine.GroupPermissionContext{TenantID: tenant, AgentType: agents.TierPublic}
		plan.Sign(&p)
		meta := engine.PermissionRunMeta(&p, agentsession.Meta{})
		return plan, agentsession.SetupRef{TenantID: tenant, AgentID: agent.ID, TeamID: meta.TeamID, Tier: meta.Tier, SavedAt: meta.AgentSavedAt}
	}
	_, ref := signed()
	body, err := AgentRunSetup(ctx, ref)
	must(err)
	for range 5 {
		if again, err := AgentRunSetup(ctx, ref); err != nil || again != body {
			t.Fatalf("the same setup reads differently: %v", err)
		}
	}
	var setup agentreview.Setup
	must(json.Unmarshal([]byte(body), &setup))
	var keys []string
	for _, part := range setup.Parts {
		if slices.Contains(keys, part.Key) {
			t.Errorf("two parts are called %s", part.Key)
		}
		keys = append(keys, part.Key)
	}
	for _, want := range []string{"Xưng em.", "Vai trò bản một.", "Đổi trong bảy ngày.", "Báo theo size."} {
		if !strings.Contains(body, want) {
			t.Errorf("the setup misses %q", want)
		}
	}
	if setup.TeamID != team.ID || setup.Runtime != agents.RuntimeLangflow || len(setup.Tools) != 4 {
		t.Errorf("setup = %+v", setup)
	}

	id := strings.ReplaceAll(pkg.NewUUID(), "-", "")
	at := time.Now().UTC().Truncate(time.Millisecond)
	setupID := agentsession.SetupID(tenant, body)
	must(db.DB.Create(&models.AgentSetup{ID: setupID, TenantID: tenant, Body: body, CreatedAt: at, LastUsedAt: at}).Error)
	must(db.DB.Create(&models.AgentSession{ID: id, TenantID: tenant, Source: agentsession.SourceChat, AgentID: agent.ID, Tier: agents.TierPublic, SetupID: setupID,
		Status: agentsession.StatusSucceeded, Title: "Hỏi", Brief: "Đổi được không?", Answer: "Dạ được.", StartedAt: at, UpdatedAt: at}).Error)

	input := ""
	api := NewAgentSessionsAPI()
	api.Ask = func(_ context.Context, _, _, in string) (string, error) {
		input = in
		return `{"summary":"Ổn.","findings":[]}`, nil
	}
	type setupRead struct {
		AtRun bool `json:"at_run"`
		Parts []agents.PromptPart
		Now   *struct {
			AgentGone bool `json:"agent_gone"`
			Tools     []string
			Parts     []agents.PromptPart
		}
	}
	review := func() setupRead {
		t.Helper()
		res := sessionCall(agentSessionsRouter(api, tenant, `{"ai_agent_management":"rw","ai_engines":"r"}`), http.MethodPost, "/t/agent-sessions/review", `{"ids":["run:`+id+`"]}`)
		var in struct{ Setups []setupRead }
		if err := json.Unmarshal([]byte(input), &in); res.Code != http.StatusOK || err != nil || len(in.Setups) != 1 {
			t.Fatalf("review = %d %s, %v", res.Code, res.Body.String(), err)
		}
		return in.Setups[0]
	}
	if s := review(); !s.AtRun || s.Now != nil {
		t.Errorf("nothing changed, the AI was told %+v", s.Now)
	}

	// Saved after the turn was planned: that run gets no setup, the next one
	// a setup of its own, and the review of the first still reads its own.
	time.Sleep(5 * time.Millisecond)
	agent.SystemPrompt = "Vai trò bản hai."
	_, err = agents.SaveAgent(ctx, tenant, "owner", agent)
	must(err)
	if _, err := AgentRunSetup(ctx, ref); !errors.Is(err, agentsession.ErrSetupChanged) {
		t.Errorf("setup of a turn planned before the edit = %v", err)
	}
	_, ref = signed()
	if next, err := AgentRunSetup(ctx, ref); err != nil || next == body || !strings.Contains(next, "Vai trò bản hai.") {
		t.Errorf("setup after the edit: %v", err)
	}
	s := review()
	if !s.AtRun || !strings.Contains(s.Parts[0].Text, "Vai trò bản một.") || s.Now == nil || len(s.Now.Tools) != 0 || len(s.Now.Parts) != 1 || !strings.Contains(s.Now.Parts[0].Text, "Vai trò bản hai.") {
		t.Errorf("after the edit the AI was told %+v, now %+v", s.Parts[0], s.Now)
	}

	if _, err := AgentRunSetup(ctx, agentsession.SetupRef{TenantID: pkg.NewUUID(), AgentID: agent.ID, SavedAt: ref.SavedAt}); !errors.Is(err, agentsession.ErrSetupChanged) {
		t.Errorf("another tenant's agent = %v", err)
	}
}
