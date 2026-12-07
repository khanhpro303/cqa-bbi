package agents

import (
	"strings"
	"testing"
)

// The user's ask (2026-12-07): a customer with an open sales mission is not
// handed wholesale to the sales agent; the agent joins the channel's
// candidates and the coordinator picks per message, while a negotiation
// under way keeps the sales agent in front.
func TestPlanWithSales(t *testing.T) {
	base := Plan{Mode: ModeAgent, Selection: Selection{
		Team:       Team{ID: "oa-team", Name: "Bộ điều phối OA"},
		Agent:      Agent{Key: "orders", Name: "Đơn hàng"},
		Candidates: []Agent{{Key: "orders"}, {Key: "debt"}},
		Reason:     "default",
	}}
	sales := Plan{Mode: ModeAgent, Selection: Selection{
		Team:  Team{ID: "sales-team", PersonaPrompt: "Giọng sales"},
		Agent: Agent{Key: "sale", Kind: KindSales, Description: "Bán hàng."},
	}}

	got := base.WithSales(sales, false, "Đang có nhiệm vụ bán FF800.")
	if got.Selection.Agent.Key != "orders" || got.Selection.Team.ID != "oa-team" || len(got.Selection.Candidates) != 3 {
		t.Fatalf("not engaged: the channel's coordinator still decides: %+v", got.Selection)
	}
	last := got.Selection.Candidates[2]
	if last.Key != "sale" || !strings.Contains(last.Description, "FF800") || !got.NeedsRouting() {
		t.Fatalf("the sales agent must be a candidate with the mission hint: %+v", last)
	}
	if got.Selection.SalesTeam == nil || got.Selection.SalesTeam.ID != "sales-team" {
		t.Fatal("the sales agent keeps the sales coordinator's voice")
	}
	if strings.Contains(sales.Selection.Agent.Description, "FF800") {
		t.Fatal("the sales plan must not change")
	}

	got = base.WithSales(sales, true, "")
	if got.Selection.Agent.Key != "sale" || got.Reason != "sales_mission" || len(got.Selection.Candidates) != 3 {
		t.Fatalf("engaged: the sales agent answers unless the coordinator moves the chat: %+v", got.Selection)
	}

	// A channel with one agent: both become candidates.
	one := base
	one.Selection.Candidates = nil
	if got := one.WithSales(sales, false, ""); len(got.Selection.Candidates) != 2 || !got.NeedsRouting() {
		t.Fatalf("one agent + sales: %+v", got.Selection.Candidates)
	}
	// No agent for customers on the channel: the sales agent answers alone.
	silent := Plan{Mode: ModeSilent}
	if got := silent.WithSales(sales, false, ""); got.Selection.Agent.Key != "sale" || got.Mode != ModeAgent {
		t.Fatalf("silent channel: %+v", got)
	}
	// No sales agent: nothing changes.
	if got := base.WithSales(Plan{Mode: ModeSilent}, true, ""); got.Selection.Agent.Key != "orders" {
		t.Fatalf("no sales agent: %+v", got.Selection)
	}
}
