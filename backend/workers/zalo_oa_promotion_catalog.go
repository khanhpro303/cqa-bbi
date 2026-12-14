package workers

import (
	"strings"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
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
