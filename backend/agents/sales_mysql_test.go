package agents

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A Sales agent serves customers only, always has the mission tools, and
// lives in the sales coordinator, which is created with the first one and is
// never a channel's team.
func TestSalesAgentsAndCoordinatorMySQL(t *testing.T) {
	connectTestMySQL(t)
	ctx := context.Background()
	tenant, chans := seedTenant(t, "Prompt khách hàng", "Prompt nội bộ")
	if _, err := MigrateLegacy(ctx, tenant, "u1"); err != nil {
		t.Fatal(err)
	}
	must(t, SetEnabled(ctx, tenant, "u1", true))
	if _, ok, err := SalesTeam(ctx, tenant); err != nil || ok {
		t.Fatalf("no sales coordinator before a sales agent: ok=%v err=%v", ok, err)
	}

	sales, err := SaveAgent(ctx, tenant, "u1", Agent{Key: "sale-tap-su", Name: "Sale tập sự", Kind: KindSales,
		Audience: AudienceAll, Tools: []string{"search_products"}, SystemPrompt: "Bạn là sale.", IsActive: true})
	must(t, err)
	if sales.Audience != AudienceCustomer {
		t.Fatalf("sales agent audience = %s, want customer", sales.Audience)
	}
	for _, tool := range append(SalesRequiredTools, "search_products") {
		if !slices.Contains(sales.Tools, tool) {
			t.Fatalf("sales agent lacks %s: %v", tool, sales.Tools)
		}
	}
	team, ok, err := SalesTeam(ctx, tenant)
	if err != nil || !ok || !team.IsSales() || len(team.Members) != 1 || team.Members[0].ID != sales.ID {
		t.Fatalf("sales coordinator not created with the agent: ok=%v err=%v team=%+v", ok, err, team)
	}
	if s := team.Options.SalesSettings(); s.QuestionHours != 4 || s.Report != SalesReportKey || s.NoManagerQuestions {
		t.Fatalf("sales defaults = %+v", s)
	}

	// The kind is fixed; the tools stay required on every save.
	sales.Kind, sales.Tools = "", []string{"search_products"}
	sales, err = SaveAgent(ctx, tenant, "u1", sales)
	must(t, err)
	if !sales.IsSales() || !slices.Contains(sales.Tools, ToolSalesMissionAsk) {
		t.Fatalf("saving changed the sales agent: %+v", sales)
	}
	// A second sales agent joins the same coordinator.
	second, err := SaveAgent(ctx, tenant, "u1", Agent{Key: "sale-xa-ton", Name: "Xả tồn", Kind: KindSales, SystemPrompt: "x", IsActive: true})
	must(t, err)
	if team, _, _ = SalesTeam(ctx, tenant); len(team.Members) != 2 {
		t.Fatalf("second agent did not join: %+v", team.Members)
	}
	var teams int64
	db.DB.Model(&models.AITeam{}).Where("tenant_id = ? AND kind = ?", tenant, KindSales).Count(&teams)
	if teams != 1 {
		t.Fatalf("%d sales coordinators", teams)
	}

	// Ordinary agents never get the mission tools.
	plain, err := SaveAgent(ctx, tenant, "u1", Agent{Key: "kho", Name: "Kho", Audience: AudienceCustomer,
		Tools: []string{"inventory_by_sku", ToolSalesMissionOffer}, IsActive: true})
	must(t, err)
	if slices.Contains(plain.Tools, ToolSalesMissionOffer) {
		t.Fatalf("ordinary agent kept a mission tool: %v", plain.Tools)
	}

	// Members stay in their kind of team.
	var verr *ValidationError
	_, err = SaveTeam(ctx, tenant, "u1", TeamInput{ID: team.ID, Name: team.Name, Members: []MemberInput{{AgentID: sales.ID, Enabled: true}, {AgentID: plain.ID, Enabled: true}}})
	if !errors.As(err, &verr) {
		t.Fatalf("ordinary agent joined the sales coordinator: %v", err)
	}
	_, err = SaveTeam(ctx, tenant, "u1", TeamInput{Name: "Thường", Members: []MemberInput{{AgentID: sales.ID, Enabled: true}}})
	if !errors.As(err, &verr) {
		t.Fatalf("sales agent joined an ordinary team: %v", err)
	}
	// The sales settings are saved with the coordinator only.
	saved, err := SaveTeam(ctx, tenant, "u1", TeamInput{ID: team.ID, Name: team.Name,
		Options: TeamOptions{Sales: &SalesOptions{QuestionHours: 8, Report: SalesReportAll, ContactChannelID: chans[1]}},
		Members: []MemberInput{{AgentID: sales.ID, Enabled: true, Position: 0}, {AgentID: second.ID, Enabled: true, Position: 1}}})
	must(t, err)
	if s := saved.Options.SalesSettings(); s.QuestionHours != 8 || s.Report != SalesReportAll || s.ContactChannelID != chans[1] {
		t.Fatalf("sales settings not saved: %+v", s)
	}
	if got := SalesSettings(ctx, tenant); got.QuestionHours != 8 {
		t.Fatalf("SalesSettings = %+v", got)
	}

	// Never a channel's team or the default.
	if err := SetChannelTeam(ctx, tenant, chans[0], team.ID); !errors.As(err, &verr) {
		t.Fatalf("sales coordinator set on a channel: %v", err)
	}
	if err := SetDefaultTeam(ctx, tenant, team.ID); !errors.As(err, &verr) {
		t.Fatalf("sales coordinator made default: %v", err)
	}
	if plan, err := PlanTurn(ctx, tenant, chans[0], TierPublic); err != nil || plan.Selection.Team.IsSales() {
		t.Fatalf("channel plan uses the sales coordinator: %v %+v", err, plan)
	}

	// SalesPlan answers with the mission's agent, or the default one.
	plan, ok, err := SalesPlan(ctx, tenant, "sale-xa-ton")
	if err != nil || !ok || plan.Selection.Agent.Key != "sale-xa-ton" || plan.NeedsRouting() || !plan.Selection.Team.IsSales() {
		t.Fatalf("SalesPlan(sale-xa-ton) = %+v ok=%v err=%v", plan, ok, err)
	}
	if plan, ok, _ = SalesPlan(ctx, tenant, ""); !ok || !plan.Selection.Agent.IsSales() {
		t.Fatalf("SalesPlan default = %+v ok=%v", plan, ok)
	}
	if _, ok, _ = SalesPlan(ctx, tenant, "kho"); ok {
		t.Fatal("an ordinary agent must not answer as the sales coordinator")
	}
	must(t, SetEnabled(ctx, tenant, "u1", false))
	if _, ok, _ = SalesPlan(ctx, tenant, "sale-tap-su"); ok {
		t.Fatal("sales coordinator answered with agents off")
	}

	// Deleting a sales agent takes it out of the coordinator; the
	// coordinator stays while it has agents.
	must(t, DeleteAgent(ctx, tenant, second.ID))
	if err := DeleteTeam(ctx, tenant, team.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("coordinator with agents deleted: %v", err)
	}
	must(t, DeleteAgent(ctx, tenant, sales.ID))
	must(t, DeleteTeam(ctx, tenant, team.ID))
}
