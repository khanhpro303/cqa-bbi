package agents

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SalesTeamName is the name the sales coordinator is created with.
const SalesTeamName = "Bộ điều phối bán hàng"

// The sales coordinator ("Bộ điều phối bán hàng") is a team of kind sales.
// It is created with the tenant's first sales agent and every sales agent
// joins it. It is never the team of a channel: it answers a customer, on any
// channel, while the customer has an open sales mission (SalesPlan), and it
// holds how sales agents work with the person in charge of a mission
// (TeamOptions.Sales).

// joinSalesTeam adds a sales agent to the sales coordinator, creating the
// coordinator when the tenant has none.
func joinSalesTeam(tx *gorm.DB, tenantID, actorID, agentID string, now time.Time) error {
	var team models.AITeam
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND kind = ?", tenantID, KindSales).
		Order("created_at, id").First(&team).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		sales := TeamOptions{}.SalesSettings()
		team = models.AITeam{
			ID: uuid.NewString(), TenantID: tenantID, Name: SalesTeamName, Kind: KindSales,
			DefaultAgentID: agentID, IsActive: true, UpdatedBy: actorID, CreatedAt: now, UpdatedAt: now,
			Options: mustJSON(TeamOptions{Sales: &sales}),
		}
		if err := tx.Create(&team).Error; err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	var count int64
	if err := tx.Model(&models.AITeamMember{}).Where("team_id = ? AND agent_id = ?", team.ID, agentID).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	var last struct{ Position int }
	_ = tx.Model(&models.AITeamMember{}).Select("COALESCE(MAX(position), -1) AS position").Where("team_id = ?", team.ID).Scan(&last).Error
	return tx.Create(&models.AITeamMember{TeamID: team.ID, AgentID: agentID, TenantID: tenantID, Position: last.Position + 1, Enabled: true}).Error
}

// SalesTeam returns the tenant's sales coordinator with its active members.
// ok is false when there is none.
func SalesTeam(ctx context.Context, tenantID string) (Team, bool, error) {
	d, err := database(ctx)
	if err != nil {
		return Team{}, false, err
	}
	var row models.AITeam
	err = d.Where("tenant_id = ? AND kind = ?", tenantID, KindSales).Order("created_at, id").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Team{}, false, nil
	}
	if err != nil {
		return Team{}, false, err
	}
	team := TeamFromModel(row)
	if team.Members, err = loadMembers(d, tenantID, team.ID, true); err != nil {
		return Team{}, false, err
	}
	return team, true, nil
}

// SalesSettings returns the sales coordinator's settings, with defaults when
// the tenant has none.
func SalesSettings(ctx context.Context, tenantID string) SalesOptions {
	team, ok, err := SalesTeam(ctx, tenantID)
	if err != nil || !ok {
		return TeamOptions{}.SalesSettings()
	}
	return team.Options.SalesSettings()
}

// SalesPlan is the plan for a customer turn handed to the sales coordinator
// because the customer has an open mission worked on by the sales agent
// agentKey. ok is false (and the channel's own plan stands) when agents are
// off, the coordinator is off or the agent is not one of its active members.
func SalesPlan(ctx context.Context, tenantID, agentKey string) (Plan, bool, error) {
	enabled, err := Enabled(ctx, tenantID)
	if err != nil || !enabled {
		return Plan{}, false, err
	}
	team, ok, err := SalesTeam(ctx, tenantID)
	if err != nil || !ok || !team.IsActive {
		return Plan{}, false, err
	}
	if agentKey == "" {
		// A mission for any sales agent: the coordinator's default.
		sel, ok := team.Pick(AudienceCustomer)
		if !ok || !sel.Agent.IsSales() {
			return Plan{}, false, nil
		}
		sel.Candidates, sel.Reason = []Agent{sel.Agent}, "sales_mission"
		return Plan{Mode: ModeAgent, Selection: sel, Reason: "sales_mission"}, true, nil
	}
	for _, a := range team.Members {
		if a.Key == agentKey && a.IsActive && a.IsSales() {
			sel := Selection{Team: team, Agent: a, Candidates: []Agent{a}, Reason: "sales_mission"}
			return Plan{Mode: ModeAgent, Selection: sel, Reason: "sales_mission"}, true, nil
		}
	}
	return Plan{}, false, nil
}

// WithSales lets the channel's coordinator choose, message by message,
// between its own agents and the sales agent of a customer's mission: the
// sales agent joins the candidates instead of taking every message, so a
// question about debt or an old order still reaches the agent for it. hint
// is added to the sales agent's description for the coordinator. engaged (a
// negotiation under way) makes the sales agent the one that answers when the
// coordinator cannot choose. When the channel has no agent for customers,
// the sales plan answers alone.
func (p Plan) WithSales(sales Plan, engaged bool, hint string) Plan {
	if sales.Mode != ModeAgent {
		return p
	}
	if p.Mode != ModeAgent {
		return sales
	}
	a := sales.Selection.Agent
	if hint = strings.TrimSpace(hint); hint != "" {
		a.Description = strings.TrimSpace(a.Description + " " + hint)
	}
	team := sales.Selection.Team
	p.Selection.SalesTeam = &team
	candidates := make([]Agent, 0, len(p.Selection.Candidates)+1)
	found := false
	for _, c := range p.Selection.Candidates {
		if c.Key == a.Key {
			c, found = a, true
		}
		candidates = append(candidates, c)
	}
	if len(candidates) == 0 {
		candidates = append(candidates, p.Selection.Agent)
		found = p.Selection.Agent.Key == a.Key
	}
	if !found {
		candidates = append(candidates, a)
	}
	p.Selection.Candidates = candidates
	if p.Selection.Agent.Key == a.Key {
		p.Selection.Agent = a
	}
	if engaged {
		p.Selection.Agent, p.Selection.Reason, p.Reason = a, "sales_mission", "sales_mission"
	}
	return p
}

// SalesConsolePlan is the plan for the sales test console: the sales agent
// agentKey answers as it would for a customer with a mission, even while
// Agents AI, the coordinator or the agent itself are off, so it can be tried
// before it goes live. ErrNotFound when there is no such sales agent.
func SalesConsolePlan(ctx context.Context, tenantID, agentKey string) (Plan, error) {
	d, err := database(ctx)
	if err != nil {
		return Plan{}, err
	}
	var row models.AIAgent
	if err := d.Where("tenant_id = ? AND `key` = ? AND kind = ?", tenantID, agentKey, KindSales).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Plan{}, ErrNotFound
		}
		return Plan{}, err
	}
	agent := FromModel(row)
	team, _, err := SalesTeam(ctx, tenantID)
	if err != nil {
		return Plan{}, err
	}
	sel := Selection{Team: team, Agent: agent, Candidates: []Agent{agent}, Reason: "sales_console"}
	return Plan{Mode: ModeAgent, Selection: sel, Reason: "sales_console"}, nil
}
