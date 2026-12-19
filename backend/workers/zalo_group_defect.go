package workers

import (
	"context"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// ZaloGroupDefectAllowed applies the same public agent grant to the automatic
// defect recorder, which runs before the normal conversation router.
func ZaloGroupDefectAllowed(ctx context.Context, cfg *config.Config, ch models.Channel, text string) bool {
	if !customercases.EnabledFor(ch.Metadata) {
		return false
	}
	plan, err := agents.PlanTurn(ctx, ch.TenantID, ch.ID, agents.TierPublic)
	if err != nil || plan.Mode == agents.ModeSilent {
		return false
	}
	if plan.NeedsRouting() {
		plan.Route(ctx, ch.TenantID, agentRouterAsk(cfg, ch.TenantID), agents.RouterInput(text))
	}
	return plan.Allows(agents.ToolComplaintRecord)
}
