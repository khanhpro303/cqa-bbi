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
	chat := agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: payload.Sender.ID, UserID: staffUser}
	grant, err := agents.OwnAssistants(ctx, chat, complaintTurnID(channel.ID, payload))
	if err != nil {
		log.Printf("[my-assistants] channel %s: read the sender's rights: %v", channel.ID, err)
	}
	if grant != nil {
		grant.FilesLost = zaloOASentFilesLost(ctx, payload, chat)
	}
	return grant
}

// zaloOAAssistantsStill reports whether a reply made under grant may still go
// to senderID (agents.PersonalChat.StillGranted).
func zaloOAAssistantsStill(ctx context.Context, channel models.Channel, senderID string, grant *engine.AssistantsGrant) (bool, error) {
	if grant == nil {
		return true, nil
	}
	userID, err := exactZaloOAStaffUser(ctx, channel, senderID)
	if err != nil {
		return false, err
	}
	return agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: senderID, UserID: userID}.StillGranted(ctx, grant)
}
