package workers

import (
	"context"
	"fmt"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ZaloGroupDefectAllowed applies the same public agent grant to the automatic
// defect recorder, which runs before the normal conversation router.
// A database error reading the plan is returned as such, for the turn to be
// retried, never as "no".
func ZaloGroupDefectAllowed(ctx context.Context, cfg *config.Config, ch models.Channel, text string) (bool, error) {
	if !customercases.EnabledFor(ch.Metadata) {
		return false, nil
	}
	plan, err := agents.PlanTurn(ctx, ch.TenantID, ch.ID, agents.TierPublic)
	if err != nil {
		return false, fmt.Errorf("plan the group defect turn: %w", err)
	}
	if plan.Mode == agents.ModeSilent {
		return false, nil
	}
	if plan.NeedsRouting() {
		plan.Route(ctx, ch.TenantID, agentRouterAsk(cfg, ch.TenantID), agents.RouterInput(text))
	}
	return plan.Allows(agents.ToolComplaintRecord), nil
}
