package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

// Job editors see only approved and confirmed destinations, never the full roster.
func ListJobZaloGroups(c *gin.Context) {
	ctx := c.Request.Context()
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND channel_type = ? AND is_active = ?", middleware.GetTenantID(c), c.Param("channelId"), "personal_zalo_import", true).Take(&ch).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}
	groups, err := personalzaloalerts.ListGroups(ctx, ch, true)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_alert_groups_unavailable"})
		return
	}
	c.JSON(http.StatusOK, groups)
}
