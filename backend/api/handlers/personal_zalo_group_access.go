package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

// enforcePersonalZaloGroupAccess is the first side-effect boundary for a
// personal-Zalo group turn. Direct chats keep their existing identity flow.
// Group turns must resolve to an explicitly classified CRM group before any
// Internbot, order, verification, follow-up, complaint, work or AI path runs.
func enforcePersonalZaloGroupAccess(c *gin.Context, ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest, internbotOnly, preflight bool, resolved *engine.ZaloGroupAccess) bool {
	if req.ThreadType != personalZaloThreadGroup {
		return false
	}
	channel, mode, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.Status(http.StatusNoContent)
		return true
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !channel.IsActive || channel.ExternalID != req.AccountExternalID {
		c.Status(http.StatusNoContent)
		return true
	}
	if mode.Mode != personalZaloInternbotMode {
		approved, err := personalZaloThreadApproved(ctx, req)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return true
		}
		if !approved {
			c.Status(http.StatusNoContent)
			return true
		}
	}
	access, err := engine.ResolveZaloGroupAccess(ctx, channel, req.ThreadID, req.SenderID)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !access.Allowed {
		c.Status(http.StatusNoContent)
		return true
	}
	// Internbot never drafts a customer reply for staff in a group.
	if mode.Mode == personalZaloInternbotMode && access.Staff {
		c.Status(http.StatusNoContent)
		return true
	}
	*resolved = access
	req.groupAccess = resolved
	if !access.Guest {
		return false
	}
	if preflight || req.DeliveryReceipt != "" || req.TurnCollectionMode != "" || len(req.TurnMessages) != 0 || len(req.InternbotTurnMessages) != 0 {
		c.Status(http.StatusNoContent)
		return true
	}
	// Internbot drafts carry CRM tools and a later delivery authorization.
	// A guest never enters that pipeline or triggers an automatic reply.
	if internbotOnly || mode.Mode == personalZaloInternbotMode {
		c.Status(http.StatusNoContent)
		return true
	}
	latest, enabled, err := personalZaloChatbotChannel(ctx, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !enabled || latest.ID != channel.ID {
		c.Status(http.StatusNoContent)
		return true
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, "chatbot_active")
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if !personalZaloChatbotMasterEnabled(settings) {
		c.Status(http.StatusNoContent)
		return true
	}
	session, err := parsePersonalZaloSessionConfig(channel, cfg)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	addressed := personalZaloGroupMessageAddressed(req, session)
	reply, err := workers.HandleZaloGroupGuest(ctx, cfg, channel, workers.ZaloGroupGuestTurn{
		GroupID: req.ThreadID, SenderID: req.SenderID, SenderName: req.SenderName,
		Text: req.Text, TurnID: personalZaloComplaintTurnID(req), Addressed: addressed,
	})
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
	}
	if reply == "" {
		c.Status(http.StatusNoContent)
	} else {
		writePersonalZaloGroupReply(c, ctx, cfg.EncryptionKey, req, gin.H{"reply": reply}, personalZaloERPIdentity{}, personalZaloDirectGrant{})
	}
	return true
}

// personalZaloGroupAccessForSideEffect rechecks delayed and signed callbacks.
// Guest/customer-intake and internal-group turns cannot reuse customer replies.
func personalZaloGroupAccessForSideEffect(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) (bool, error) {
	if req.ThreadType != personalZaloThreadGroup {
		return true, nil
	}
	access, err := engine.ResolveZaloGroupAccess(ctx, channel, req.ThreadID, req.SenderID)
	if err != nil {
		return false, err
	}
	if initial := req.groupAccess; initial != nil && !initial.Matches(access) {
		return false, nil
	}
	return access.Allowed && !access.Guest && !access.Internal, nil
}
