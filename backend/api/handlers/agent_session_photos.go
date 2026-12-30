package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// requesterPhoto answers {avatar: photo URL} for who asked for one run, "" when
// there is none. The page asks after it has the run, so a slow provider never
// holds it back. Who may see the run may see the photo.
func (a AgentSessionsAPI) requesterPhoto(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), conversationAvatarBudget)
	defer cancel()
	session, _, err := a.Hub.Get(ctx, agentSessionViewer(c), c.Param("sessionId"))
	switch {
	case errors.Is(err, agentsession.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "agent_session_not_found"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"avatar": sessionRequesterPhoto(ctx, a.Config, middleware.GetTenantID(c), *session)})
}

// sessionRequesterPhoto finds the photo as the Messages page does for who wrote
// a message: a CQA user's own, the one CQA has of a staff member, then what the
// channel gives (peerPhotosOf), which is kept for both pages.
func sessionRequesterPhoto(ctx context.Context, cfg *config.Config, tenantID string, session agentsession.Session) string {
	person := session.Requester
	if person == nil {
		return ""
	}
	if person.Kind == "user" {
		return person.Avatar
	}
	if cfg == nil || session.Channel == nil || !personalZaloUIDPattern.MatchString(person.ID) {
		return ""
	}
	var channel models.Channel
	database := db.DB.WithContext(ctx)
	if err := database.Where("id = ? AND tenant_id = ?", session.Channel.ID, tenantID).First(&channel).Error; err != nil {
		return "" // the channel is gone
	}
	if person.Kind == "staff" {
		photos, err := zaloStaffPhotos(database, channel, []string{person.ID})
		if err != nil {
			log.Printf("[agent-sessions] staff photo: channel=%s err=%v", channel.ID, err)
		}
		if photo := photos[person.ID]; photo != "" {
			return photo
		}
	}
	return peerPhotosOf(ctx, cfg, channel, []conversationPeer{{threadType: personalZaloThreadUser, id: person.ID}})[senderPhotoKey(channel, person.ID)]
}
