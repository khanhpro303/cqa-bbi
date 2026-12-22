package agents

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db"
)

// The setup of a turn is what it was planned with, also when the agent, its
// team or a rule is saved again before the run starts.
func TestSetupIsWhatTheTurnHeld(t *testing.T) {
	agent := Agent{ID: "a", Key: "kho", SystemPrompt: "Vai trò.", Tools: []string{"inventory_by_sku"},
		Options: Options{Playbooks: map[string]Playbook{"doi-tra": {Description: "Đổi trả", Content: "Đổi trong bảy ngày."}}}}
	plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: agent, Team: Team{ID: "doi", PersonaPrompt: "Xưng em."}}}
	reply := []PromptPart{
		{Key: "chung", Text: "Trả lời ngắn."},
		{Key: "guides", Text: "Mục lục.", rules: []PromptPart{{Key: "guide:quy-tac-1", Source: "guide", Text: "Báo kho gần nhất."}}},
	}
	ctx := WithSetup(context.Background(), plan.Setup(TierPublic, true, false, reply))
	read := func(tools ...string) (string, Setup) {
		t.Helper()
		body := agentsession.SetupFrom(ctx, "kho", tools)
		var s Setup
		must(t, json.Unmarshal([]byte(body), &s))
		return body, s
	}
	body, s := read("inventory_by_sku", ToolReadAgentPlaybook)
	if again, _ := read("inventory_by_sku", ToolReadAgentPlaybook); again != body {
		t.Error("the same turn reads differently")
	}
	if fewer, _ := read("inventory_by_sku"); fewer == body {
		t.Error("a turn signed with fewer tools has the same setup")
	}
	if s.TeamID != "doi" || s.Tier != TierPublic || !s.AllowQuiet || s.PersonalZalo || len(s.SignedTools) != 2 || s.Agent.ID != "a" {
		t.Errorf("setup = %+v", s)
	}
	var keys []string
	text := ""
	for _, p := range s.Parts() {
		keys, text = append(keys, p.Key), text+p.Text+"\n"
	}
	if want := []string{"agent", "chung", "guides", "guide:quy-tac-1", "playbook:doi-tra"}; !slices.Equal(keys, want) {
		t.Errorf("parts = %v", keys)
	}
	for _, want := range []string{"Xưng em.", "Vai trò.", "Báo kho gần nhất.", "Đổi trong bảy ngày."} {
		if !strings.Contains(text, want) {
			t.Errorf("the setup misses %q", want)
		}
	}
}

// A sales agent brought in by a mission keeps its own team's voice.
func TestSetupNamesTheTeamThatSpeaks(t *testing.T) {
	sales := Team{ID: "ban-hang", PersonaPrompt: "Xưng mình."}
	for kind, want := range map[string]string{KindSales: "ban-hang", "": "doi"} {
		plan := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{Key: "x", Kind: kind}, Team: Team{ID: "doi"}, SalesTeam: &sales}}
		if got := plan.Setup(TierPublic, false, false, nil).TeamID; got != want {
			t.Errorf("kind %q speaks for %q", kind, got)
		}
	}
}

// A sales mission tells the coordinator about one customer. The agent does not
// read it, and its setup stays the same for every customer.
func TestSetupLeavesTheMissionOut(t *testing.T) {
	sales := Agent{ID: "s", Key: "sales", Kind: KindSales, Description: "Bán hàng."}
	setup := func(mission string) string {
		base := Plan{Mode: ModeAgent, Selection: Selection{Agent: Agent{ID: "a", Key: "a"}}}
		plan := base.WithSales(Plan{Mode: ModeAgent, Selection: Selection{Agent: sales}}, true, mission)
		if mission != "" && !strings.Contains(plan.Selection.Agent.Description, mission) {
			t.Fatalf("the coordinator is not told %q", mission)
		}
		body, err := json.Marshal(plan.Setup(TierPublic, false, false, nil))
		must(t, err)
		return string(body)
	}
	one, two := setup("Bán 100 mũ cho KH001"), setup("Bán 50 áo cho KH002")
	if one != two || strings.Contains(one, "KH001") {
		t.Errorf("setups of two missions: %s and %s", one, two)
	}
}

// Every field an edit can change is in the agent's version; a version saved
// before that says so.
func TestRecordedRevisionKeepsTheSetupMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenantID, _ := seedTenant(t, "", "")
	temperature := 0.2
	in := Agent{Key: "kho", Name: "Kho", Audience: AudienceStaff, Runtime: RuntimeNative, Provider: "openai", Model: "gpt-test",
		SystemPrompt: "Vai trò.", Tools: []string{"inventory_by_sku"}, KnowledgeTags: []string{"kho"}, IsActive: true,
		Options: Options{Temperature: &temperature, Playbooks: map[string]Playbook{"tra-ton": {Description: "Tra tồn", Content: "Bản 1."}}}}
	saved, err := SaveAgent(ctx, tenantID, "admin", in)
	must(t, err)
	in.ID, in.Model = saved.ID, "gpt-other"
	in.Options.Playbooks = map[string]Playbook{"tra-ton": {Description: "Tra tồn", Content: "Bản 2."}}
	_, err = SaveAgent(ctx, tenantID, "admin", in)
	must(t, err)
	must(t, db.DB.Exec("INSERT INTO ai_agent_revisions (id, tenant_id, agent_id, name, tools, created_at) VALUES (UUID(), ?, ?, 'Cũ', '[]', ?)",
		tenantID, saved.ID, time.Now().Add(-time.Hour)).Error)

	revs, err := ListRevisions(ctx, tenantID, saved.ID)
	must(t, err)
	if len(revs) != 3 {
		t.Fatalf("%d revisions", len(revs))
	}
	first := revs[1]
	if !first.Complete || first.Audience != AudienceStaff || first.Runtime != RuntimeNative || first.Provider != "openai" || first.Model != "gpt-test" ||
		len(first.Tools) != 1 || len(first.KnowledgeTags) != 1 || first.Options.Temperature == nil || *first.Options.Temperature != temperature ||
		first.Options.Playbooks["tra-ton"].Content != "Bản 1." {
		t.Errorf("first version = %+v", first)
	}
	if revs[0].Model != "gpt-other" || revs[0].Options.Playbooks["tra-ton"].Content != "Bản 2." {
		t.Errorf("second version = %+v", revs[0])
	}
	if old := revs[2]; old.Complete || old.Name != "Cũ" || old.Tools == nil || old.KnowledgeTags == nil {
		t.Errorf("version from before = %+v", old)
	}
}
