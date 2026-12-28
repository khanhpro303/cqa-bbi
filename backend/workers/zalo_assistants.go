package workers

import (
	"context"
	"log"
	"time"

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
	chat, first, last, err := zaloOAOwnChat(ctx, payload, channel, credentials, activeSessionID, staffUser)
	if err != nil {
		log.Printf("[my-assistants] channel %s: verify the sender: %v", channel.ID, err)
		return nil
	}
	grant, err := agents.TurnAssistants(ctx, chat, complaintTurnID(channel.ID, payload), first, last)
	if err != nil {
		log.Printf("[my-assistants] channel %s: read the sender's rights: %v", channel.ID, err)
	}
	if grant != nil && grant.ChatID != "" {
		agents.NoteOwnLinks(ctx, channel.TenantID, chat.UserID, payload.Message.Text)
	}
	return grant
}

// zaloOASecondBrain lets a staff member with the right to train the company's
// vault do so from the same chat; nil for everyone else.
func zaloOASecondBrain(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) *engine.SecondBrainGrant {
	chat, first, _, err := zaloOAOwnChat(ctx, payload, channel, credentials, activeSessionID, staffUser)
	if err != nil {
		log.Printf("[second-brain] channel %s: verify the sender: %v", channel.ID, err)
		return nil
	}
	// A turn collected from several messages has each on lines of its own.
	grant, err := agents.TurnSecondBrain(ctx, chat, []string{payload.Message.Text}, first)
	if err != nil {
		log.Printf("[second-brain] channel %s: read the sender's rights: %v", channel.ID, err)
	}
	return grant
}

// zaloOAOwnChat is the chat a message came from, whose user is "" unless they
// are proven, and when the first and last message of the turn were sent.
// staffUser is as for zaloOAAssistants.
func zaloOAOwnChat(ctx context.Context, payload ZaloWebhookPayload, channel models.Channel, credentials channels.ZaloOACredentials,
	activeSessionID, staffUser string) (chat agents.PersonalChat, first, last time.Time, err error) {
	if staffUser == "" && verifiedCollectedZaloOAInbox(payload, channel, credentials, activeSessionID) {
		if staffUser, err = exactZaloOAStaffUser(ctx, channel, payload.Sender.ID); err != nil {
			return chat, first, last, err
		}
	}
	last, _ = strictZaloWebhookTime(payload.Timestamp)
	first = last
	if payload.CollectedSinceMS > 0 {
		first = time.UnixMilli(payload.CollectedSinceMS)
	}
	return agents.PersonalChat{TenantID: channel.TenantID, ChannelID: channel.ID, SenderID: payload.Sender.ID, UserID: staffUser}, first, last, nil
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
