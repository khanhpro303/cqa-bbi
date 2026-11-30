package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
)

func IngestPersonalZaloFriendAdded(c *gin.Context) {
	var req struct {
		RequestID         string    `json:"request_id" binding:"required,max=64"`
		TenantID          string    `json:"tenant_id" binding:"required,max=36"`
		ChannelID         string    `json:"channel_id" binding:"required,max=36"`
		AccountExternalID string    `json:"account_external_id"`
		FriendID          string    `json:"friend_id"`
		ObservedAt        time.Time `json:"observed_at"`
	}
	now := time.Now()
	if c.ShouldBindJSON(&req) != nil || !personalZaloUIDPattern.MatchString(req.AccountExternalID) ||
		!personalZaloUIDPattern.MatchString(req.FriendID) || req.FriendID == req.AccountExternalID ||
		now.Sub(req.ObservedAt) > 2*time.Minute || req.ObservedAt.After(now.Add(30*time.Second)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_friend_added"})
		return
	}
	if c.GetString("internal_request_id") != req.RequestID {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "request_id_mismatch"})
		return
	}
	observedAt := req.ObservedAt.UTC().Truncate(time.Millisecond)
	ctx := c.Request.Context()
	var changed bool
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		channel, err := lockPersonalZaloRosterChannel(tx, req.TenantID, req.ChannelID)
		if err != nil || !channel.IsActive || channel.ExternalID != req.AccountExternalID {
			return err
		}
		bot, err := decodePersonalZaloInternbotConfig(channel.Metadata)
		if err != nil {
			return err
		}
		if bot.Mode == personalZaloInternbotMode {
			if !bot.Enabled || bot.SupervisorAccountID != channel.ExternalID || observedAt.Before(bot.ActivatedAt.UTC().Truncate(time.Millisecond)) {
				return nil
			}
		} else if !channel.PersonalZaloAutoReplyEnabled {
			return nil
		}

		// The channel lock also serializes this write with snapshots and decisions.
		var state models.PersonalZaloRosterState
		err = tx.Where("channel_id = ? AND account_external_id = ?", channel.ID, channel.ExternalID).Take(&state).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if observedAt.Before(state.CapturedAt) {
			return nil
		}
		var row models.PersonalZaloThreadApproval
		err = tx.Where("channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ?",
			channel.ID, channel.ExternalID, personalZaloThreadUser, req.FriendID).Take(&row).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			row = models.PersonalZaloThreadApproval{
				ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ThreadType: personalZaloThreadUser,
				ThreadID: req.FriendID, Status: personalZaloPending, Present: true, FirstSeenAt: observedAt,
			}
			err = tx.Create(&row).Error
		case err != nil:
			return err
		case row.Present:
			return nil
		default:
			updates := map[string]any{"present": true, "first_seen_at": observedAt}
			if row.Status == personalZaloApproved {
				updates["status"] = personalZaloPending
				updates["decided_at"] = nil
				updates["decided_by"] = ""
			}
			err = tx.Model(&row).Updates(updates).Error
		}
		changed = err == nil
		return err
	})
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[personal-zalo] failed to record new friend for channel %s: %v", req.ChannelID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_roster_unavailable"})
		return
	}
	if err == nil && changed {
		eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		realtime.Publish(eventCtx, req.TenantID, realtime.EventPersonalZaloApprovalsUpdated)
	}
	c.Status(http.StatusNoContent)
}
