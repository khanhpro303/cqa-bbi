package agents

import (
	"context"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A signed turn says which saved agent and team voice it was planned with.
func TestSignedTurnNamesItsSetup(t *testing.T) {
	at := time.UnixMilli(1700000000123)
	agent := FromModel(models.AIAgent{ID: "a", Key: "kho", UpdatedAt: at})
	team := TeamFromModel(models.AITeam{ID: "doi", PersonaPrompt: "Xưng em.", UpdatedAt: at.Add(time.Second)})
	older := TeamFromModel(models.AITeam{ID: "ban-hang", PersonaPrompt: "Xưng mình.", UpdatedAt: at.Add(-time.Second)})
	seller := agent
	seller.Kind = KindSales
	for name, tc := range map[string]struct {
		selection Selection
		team      string
		savedAt   int64
	}{
		"the team was saved last":            {Selection{Agent: agent, Team: team}, "doi", 1700000001123},
		"a sales agent keeps its own voice":  {Selection{Agent: seller, Team: team, SalesTeam: &older}, "ban-hang", 1700000000123},
		"another agent of a mission's turn":  {Selection{Agent: agent, Team: team, SalesTeam: &older}, "doi", 1700000001123},
		"no team (a task given on the app)":  {Selection{Agent: agent}, "", 1700000000123},
		"an agent that was never saved here": {Selection{Agent: Agent{Key: "nháp"}, Team: team}, "doi", 0},
	} {
		var p engine.GroupPermissionContext
		tc.selection.ApplyTo(&p)
		if p.AgentTeamID != tc.team || p.AgentSavedAt != tc.savedAt {
			t.Errorf("%s: team %q saved %d", name, p.AgentTeamID, p.AgentSavedAt)
		}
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
