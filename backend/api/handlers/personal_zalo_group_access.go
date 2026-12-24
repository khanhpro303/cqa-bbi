package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// enforcePersonalZaloGroupAccess is the first side-effect boundary for a
// personal-Zalo group turn. Direct chats keep their existing identity flow.
// Group turns must resolve to an explicitly classified CRM group before any
// Internbot, order, verification, follow-up, complaint, work or AI path runs.
// An allowed sender then continues on the one shared path for its role
// (engine.ResolveZaloGroupAccess), the same as on Zalo OA.
func enforcePersonalZaloGroupAccess(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest, resolved *engine.ZaloGroupAccess) bool {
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
	if err := rememberPersonalZaloSibling(ctx, channel, req.SenderID, req.SenderChannelID); err != nil {
		c.Status(http.StatusServiceUnavailable)
		return true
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
	return false
}

// errPersonalZaloGroupAccessUnbound: a group turn's scope is the access it
// arrived under (req.groupAccess). Whatever builds a group request binds it
// (the chatbot handler on arrival, a delivery check once its signed hash is
// proven) before the turn's identity is derived or a reply is signed from it.
var errPersonalZaloGroupAccessUnbound = errors.New("a personal Zalo group request needs its turn's arrival access")

// personalZaloArrivalAccess returns the group access a group request is
// scoped to. Live checks compare the group against it; nothing re-reads the
// group to decide who the sender is.
func personalZaloArrivalAccess(req personalZaloChatbotRequest) (engine.ZaloGroupAccess, error) {
	if req.groupAccess == nil {
		return engine.ZaloGroupAccess{}, errPersonalZaloGroupAccessUnbound
	}
	return *req.groupAccess, nil
}

// personalZaloGroupAccessForSideEffect rechecks delayed and signed callbacks.
// Internal-group turns cannot reuse customer replies.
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
	return access.Allowed && !access.Internal, nil
}
