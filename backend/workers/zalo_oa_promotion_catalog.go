package workers

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/legalrag"
)

// Only an authenticated direct message to the whitelisted OA can carry the
// staff ID. Channel routing alone can fall back to the app ID.
func zaloOAPromotionCatalogStaffID(payload ZaloWebhookPayload, channel models.Channel,
	credentials channels.ZaloOACredentials, groupID string, staff models.ZaloWhitelist,
) string {
	if !payload.SignatureVerified || groupID != "" || channel.ChannelType != "zalo_oa" || !channel.IsActive ||
		staff.ID == "" || staff.Status != "active" || staff.TenantID != channel.TenantID ||
		(staff.ChannelID != "" && staff.ChannelID != channel.ID) ||
		payload.Sender.ID == "" || payload.Sender.ID != staff.ZaloUserID {
		return ""
	}
	channelOA, credentialOA := strings.TrimSpace(channel.ExternalID), strings.TrimSpace(credentials.OAId)
	if channelOA != "" && credentialOA != "" && channelOA != credentialOA {
		return ""
	}
	oaID := firstNonBlank(credentialOA, channelOA)
	if payload.Sender.ID == oaID || !validZaloOAReplyScope(credentials, oaID, "", payload) {
		return ""
	}
	return staff.ID
}

// vaultTurnNeedsCredential reports whether a turn uses the company's vault, so
// that it needs the MCP server even in a company without an ERP code for staff:
// training it, or searching it for a staff member whose message was checked.
// So does one that may look up the law, while this server has the store of it.
// native: the agent runs here; tenantRuntime: here or on the company's own
// Langflow.
func vaultTurnNeedsCredential(p *engine.GroupPermissionContext, plan agents.Plan, native, tenantRuntime bool) bool {
	return (native && p.SecondBrain != nil) ||
		(tenantRuntime && p.StaffID != "" && p.WebDealerPromotionOAStaffID == p.StaffID &&
			(plan.Allows(agents.ToolSearchDrive) || legalrag.Configured() && plan.Allows(agents.ToolSearchLaw)))
}
