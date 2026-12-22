package handlers

import (
	"slices"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Today's setup is planned with the grant the turn would get today: a tool
// added since brings its rules, unless the turn was kept to documents.
func TestSetupTodayFollowsTheGrantOfTheTurn(t *testing.T) {
	for name, tc := range map[string]struct {
		inline, documentsOnly, added bool
	}{
		"guides on demand":              {added: true},
		"guides inline":                 {inline: true, added: true},
		"documents only":                {documentsOnly: true},
		"documents only, guides inline": {inline: true, documentsOnly: true},
	} {
		t.Run(name, func(t *testing.T) {
			agent := agents.Agent{ID: "a", Key: "kho", SystemPrompt: "Vai trò.", Tools: []string{"search_knowledge", "lookup_order"}, Options: agents.Options{InlineGuides: tc.inline}}
			at := func(agent agents.Agent) agents.Setup {
				plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent}}
				grant := engine.GroupPermissionContext{AgentType: agents.TierPublic}
				plan.Sign(&grant)
				if tc.documentsOnly {
					grant.RestrictToKnowledge()
				}
				plan = plan.ForGrant(&grant)
				out := plan.Setup(agents.TierPublic, false, false, plan.ReplyGuideParts("t", false, false))
				out.SignedTools = grant.AgentTools
				return out
			}
			texts := func(s agents.Setup) (out []string) {
				for _, p := range s.Parts() {
					out = append(out, p.Key+": "+p.Text)
				}
				return out
			}
			was := at(agent)
			agent.Tools = append(slices.Clone(agent.Tools), "inventory_by_sku", "order_cart_update")
			got, want := texts(*setupToday("t", agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent}}, was)), texts(at(agent))
			if !slices.Equal(got, want) {
				t.Errorf("today = %v, a turn now gets %v", got, want)
			}
			if added := !slices.Equal(got, texts(was)); added != tc.added {
				t.Errorf("rules changed since = %v (%v, then %v)", added, got, texts(was))
			}
		})
	}
}
