package handlers

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// UpdatePersonalZaloApprovalDisplayName fills the name for the same membership observation.
func UpdatePersonalZaloApprovalDisplayName(c *gin.Context) {
	var req struct {
		RequestID         string    `json:"request_id" binding:"required,max=64"`
		TenantID          string    `json:"tenant_id" binding:"required,max=36"`
		ChannelID         string    `json:"channel_id" binding:"required,max=36"`
		AccountExternalID string    `json:"account_external_id"`
		ThreadType        string    `json:"thread_type"`
		ThreadID          string    `json:"thread_id"`
		DisplayName       string    `json:"display_name" binding:"required,max=255"`
		ObservedAt        time.Time `json:"observed_at"`
	}
	now := time.Now()
	if c.ShouldBindJSON(&req) != nil || !personalZaloUIDPattern.MatchString(req.AccountExternalID) ||
		!validPersonalZaloApprovalThread(req.ThreadType, req.ThreadID) || req.ThreadID == req.AccountExternalID ||
		now.Sub(req.ObservedAt) > 2*time.Minute || req.ObservedAt.After(now.Add(30*time.Second)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_approval_display_name"})
		return
	}
	name := strings.TrimSpace(req.DisplayName)
	if name == "" || name == req.ThreadID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_approval_display_name"})
		return
	}
	if c.GetString("internal_request_id") != req.RequestID {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "request_id_mismatch"})
		return
	}
	ctx := c.Request.Context()
	var changed bool
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		channel, err := lockPersonalZaloRosterChannel(tx, req.TenantID, req.ChannelID)
		if err != nil || !channel.IsActive || channel.ExternalID != req.AccountExternalID {
			return err
		}
		result := tx.Model(&models.PersonalZaloThreadApproval{}).
			Where("channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ?",
				channel.ID, channel.ExternalID, req.ThreadType, req.ThreadID).
			Where("present = ? AND first_seen_at = ? AND display_name = ''", true, req.ObservedAt.UTC().Truncate(time.Millisecond)).
			UpdateColumn("display_name", name)
		changed = result.RowsAffected != 0
		return result.Error
	})
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[personal-zalo] failed to update approval name for channel %s: %v", req.ChannelID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_roster_unavailable"})
		return
	}
	if err == nil && changed {
		publishPersonalZaloMembershipChange(ctx, req.TenantID)
	}
	c.Status(http.StatusNoContent)
}
