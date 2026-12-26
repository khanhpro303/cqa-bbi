package handlers

import (
	"context"
	"log"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// personalZaloAssistants lets a staff member run their personal assistants
// from their 1:1 chat on personal Zalo, in Chatbot and Internbot mode alike;
// nil for everyone else, whose turn is then as if assistants did not exist.
// The gateway signs its requests, so the sender is who it says; which member
// that is comes from the channel's staff list or a verified link, as for
// Đồng nghiệp.
func personalZaloAssistants(ctx context.Context, req personalZaloChatbotRequest, identity personalZaloERPIdentity) *engine.AssistantsGrant {
	if identity.AgentType != agents.TierPrivate || req.ThreadType != personalZaloThreadUser || req.SenderID != req.ThreadID {
		return nil
	}
	userID, err := personalZaloAssistantsUser(ctx, req)
	if err != nil {
		log.Printf("[my-assistants] channel %s: verify the sender: %v", req.ChannelID, err)
		return nil
	}
	grant, err := agents.TurnAssistants(ctx, agents.PersonalChat{TenantID: req.TenantID, ChannelID: req.ChannelID, SenderID: req.SenderID, UserID: userID},
		dongNghiepTurnID(req), personalZaloTurnMessages(req)[0].SentAt, req.SentAt)
	if err != nil {
		log.Printf("[my-assistants] channel %s: read the sender's rights: %v", req.ChannelID, err)
	}
	if grant != nil && grant.ChatID != "" {
		agents.NoteOwnLinks(ctx, req.TenantID, userID, req.Text)
	}
	return grant
}

// personalZaloAssistantsUser is the member the sender of a 1:1 message is now.
func personalZaloAssistantsUser(ctx context.Context, req personalZaloChatbotRequest) (string, error) {
	channel := models.Channel{ID: req.ChannelID, TenantID: req.TenantID, ChannelType: "personal_zalo_import", ExternalID: req.AccountExternalID}
	return dongNghiepStaffUser(db.DB.WithContext(ctx), channel, req.SenderID, false)
}

// personalZaloAssistantsStill reports whether a reply made under grant may
// still go to the sender (agents.PersonalChat.StillGranted).
func personalZaloAssistantsStill(ctx context.Context, req personalZaloChatbotRequest, grant *engine.AssistantsGrant) (bool, error) {
	if grant == nil {
		return true, nil
	}
	userID, err := personalZaloAssistantsUser(ctx, req)
	if err != nil {
		return false, err
	}
	return agents.PersonalChat{TenantID: req.TenantID, ChannelID: req.ChannelID, SenderID: req.SenderID, UserID: userID}.StillGranted(ctx, grant)
}

// personalZaloSenderRule is what the 1:1 classifier reads about a sender who
// runs personal assistants; "" for everyone else.
func personalZaloSenderRule(ctx context.Context, req personalZaloChatbotRequest, identity personalZaloERPIdentity) string {
	return agenttask.AssistantsIntentRule(ctx, req.TenantID, personalZaloAssistants(ctx, req, identity))
}
