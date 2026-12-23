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
	channel := models.Channel{ID: req.ChannelID, TenantID: req.TenantID, ChannelType: "personal_zalo_import", ExternalID: req.AccountExternalID}
	userID, err := dongNghiepStaffUser(db.DB.WithContext(ctx), channel, req.SenderID, false)
	if err != nil {
		log.Printf("[my-assistants] channel %s: verify the sender: %v", req.ChannelID, err)
		return nil
	}
	grant, err := agents.OwnAssistants(ctx, req.TenantID, userID, dongNghiepTurnID(req))
	if err != nil {
		log.Printf("[my-assistants] channel %s: read the sender's rights: %v", req.ChannelID, err)
	}
	return grant
}

// personalZaloSenderRule is what the 1:1 classifier reads about a sender who
// runs personal assistants; "" for everyone else.
func personalZaloSenderRule(ctx context.Context, req personalZaloChatbotRequest, identity personalZaloERPIdentity) string {
	return agenttask.AssistantsIntentRule(ctx, req.TenantID, personalZaloAssistants(ctx, req, identity))
}
