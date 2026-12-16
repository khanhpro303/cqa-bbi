package workers

import (
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestZaloGroupGuestGrant(t *testing.T) {
	for _, kind := range []string{"zalo_oa", "personal_zalo_import"} {
		ch := models.Channel{ID: "channel", TenantID: "tenant", ChannelType: kind, Metadata: `{"complaint_cases":true}`}
		turn := ZaloGroupGuestTurn{GroupID: "group", SenderID: "stranger", TurnID: "turn"}
		agent := agents.Agent{Key: "public", Tools: []string{"search_knowledge", "lookup_order", "lookup_debt", "order_cart_checkout", "internal_work_commit", agents.ToolComplaintRecord}}
		plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: agent}}
		for _, mode := range []string{"agent", "legacy", "disabled", "no-tool"} {
			switch mode {
			case "legacy":
				plan.Mode = agents.ModeLegacy
			case "disabled":
				ch.Metadata = "{}"
			case "no-tool":
				ch.Metadata = `{"complaint_cases":true}`
				plan.Mode = agents.ModeAgent
				plan.Selection.Agent.Tools = []string{"search_knowledge"}
			}
			p := groupGuestGrant(ch, turn, plan)
			want := mode == "agent" || mode == "legacy"
			if !p.GroupGuest || !p.GroupChat || p.AgentType != "public" || p.CustomerCode != "" || len(p.Groups) != 0 || p.ZaloUserID != turn.SenderID || p.ZaloGroupID != turn.GroupID ||
				p.PersonalZalo != (kind == "personal_zalo_import") || p.Complaints != want || p.DryRun == want || p.ToolAllowed(agents.ToolComplaintRecord) != want || !p.ToolAllowed("search_knowledge") {
				t.Fatalf("%s/%s: %+v", kind, mode, p)
			}
			for _, name := range []string{"lookup_order", "lookup_debt", "order_cart_checkout", "internal_work_commit", "lookup_inventory", "lookup_price", "sepay_report"} {
				if p.ToolAllowed(name) {
					t.Fatalf("%s/%s granted %s", kind, mode, name)
				}
			}
		}
	}
}
