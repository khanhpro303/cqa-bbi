package workers

import (
	"context"
	"log"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// zaloOAAssistants lets a staff member run their personal assistants from
// their 1:1 chat with the OA; nil for everyone else, whose turn is then as if
// assistants did not exist. staffUser is the verified sender of a message
// that came alone; one that was collected from several is verified here.
func zaloOAAssistants(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) *engine.AssistantsGrant {
	if staffUser == "" && verifiedCollectedZaloOAInbox(payload, channel, credentials, activeSessionID) {
		var err error
		if staffUser, err = exactZaloOAStaffUser(ctx, channel, payload.Sender.ID); err != nil {
			log.Printf("[my-assistants] channel %s: verify the sender: %v", channel.ID, err)
			return nil
		}
	}
	// The tools are served with the staff tier's ERP credential.
	if staffUser == "" || erpAgentTokenFor(channel.TenantID, agents.TierPrivate) == "" {
		return nil
	}
	grant, err := agents.OwnAssistants(ctx, channel.TenantID, staffUser, complaintTurnID(channel.ID, payload))
	if err != nil {
		log.Printf("[my-assistants] channel %s: read the sender's rights: %v", channel.ID, err)
	}
	return grant
}
