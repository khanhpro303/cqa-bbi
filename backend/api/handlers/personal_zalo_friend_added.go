package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
)

const personalZaloNeedsDisplayNameHeader = "X-CQA-Zalo-Needs-Display-Name"

func IngestPersonalZaloFriendAdded(c *gin.Context) {
	ingestPersonalZaloMembershipAdded(c, personalZaloThreadUser)
}

func IngestPersonalZaloGroupJoined(c *gin.Context) {
	ingestPersonalZaloMembershipAdded(c, personalZaloThreadGroup)
}

func ingestPersonalZaloMembershipAdded(c *gin.Context, threadType string) {
	var req struct {
		RequestID         string    `json:"request_id" binding:"required,max=64"`
		TenantID          string    `json:"tenant_id" binding:"required,max=36"`
		ChannelID         string    `json:"channel_id" binding:"required,max=36"`
		AccountExternalID string    `json:"account_external_id"`
		FriendID          string    `json:"friend_id"`
		GroupID           string    `json:"group_id"`
		DisplayName       string    `json:"display_name" binding:"max=255"`
		ObservedAt        time.Time `json:"observed_at"`
	}
	bindErr := c.ShouldBindJSON(&req)
	threadID, errorCode := req.FriendID, "invalid_friend_added"
	if threadType == personalZaloThreadGroup {
		threadID, errorCode = req.GroupID, "invalid_group_joined"
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == threadID {
		displayName = ""
	}
	now := time.Now()
	if bindErr != nil || !personalZaloUIDPattern.MatchString(req.AccountExternalID) ||
		!validPersonalZaloApprovalThread(threadType, threadID) || threadID == req.AccountExternalID ||
		now.Sub(req.ObservedAt) > 2*time.Minute || req.ObservedAt.After(now.Add(30*time.Second)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": errorCode})
		return
	}
	if c.GetString("internal_request_id") != req.RequestID {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "request_id_mismatch"})
		return
	}
	observedAt := req.ObservedAt.UTC().Truncate(time.Millisecond)
	ctx := c.Request.Context()
	var changed, needsDisplayName bool
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		channel, err := lockPersonalZaloRosterChannel(tx, req.TenantID, req.ChannelID)
		if err != nil || !channel.IsActive || channel.ExternalID != req.AccountExternalID {
			return err
		}
		bot, err := decodePersonalZaloInternbotConfig(channel.Metadata)
		if err != nil {
			return err
		}
		sales, _ := parsePersonalZaloSalesAssignmentConfig(channel)
		salesDirect := sales.Enabled && threadType == personalZaloThreadUser
		if !salesDirect {
			if bot.Mode == personalZaloInternbotMode {
				if !bot.Enabled || bot.SupervisorAccountID != channel.ExternalID || observedAt.Before(bot.ActivatedAt.UTC().Truncate(time.Millisecond)) {
					return nil
				}
			} else if !channel.PersonalZaloAutoReplyEnabled {
				return nil
			}
		}

		// The channel lock also serializes this write with snapshots and decisions.
		var state models.PersonalZaloRosterState
		stateColumns := []string{"captured_at"}
		if threadType == personalZaloThreadGroup {
			stateColumns = append(stateColumns, "group_ids")
		}
		err = tx.Select(stateColumns).Where("channel_id = ? AND account_external_id = ?", channel.ID, channel.ExternalID).Take(&state).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if observedAt.Before(state.CapturedAt) {
			return nil
		}
		var row models.PersonalZaloThreadApproval
		err = tx.Where("channel_id = ? AND account_external_id = ? AND thread_type = ? AND thread_id = ?",
			channel.ID, channel.ExternalID, threadType, threadID).Take(&row).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if threadType == personalZaloThreadGroup && state.GroupIDs != "" {
				var groupIDs map[string]bool
				if err := json.Unmarshal([]byte(state.GroupIDs), &groupIDs); err != nil {
					return err
				}
				if groupIDs[threadID] {
					return nil
				}
			}
			row = models.PersonalZaloThreadApproval{
				ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ThreadType: threadType,
				ThreadID: threadID, DisplayName: displayName, Status: personalZaloPending, Present: true, FirstSeenAt: observedAt,
			}
			err = tx.Create(&row).Error
		case err != nil:
			return err
		case row.Present:
			return nil
		default:
			updates := map[string]any{"present": true, "first_seen_at": observedAt}
			if displayName != "" {
				updates["display_name"] = displayName
			}
			if row.Status == personalZaloApproved {
				updates["status"] = personalZaloPending
				updates["decided_at"] = nil
				updates["decided_by"] = ""
			}
			err = tx.Model(&row).Updates(updates).Error
		}
		changed = err == nil
		needsDisplayName = changed && displayName == "" && strings.TrimSpace(row.DisplayName) == ""
		return err
	})
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[personal-zalo] failed to record new %s membership for channel %s: %v", threadType, req.ChannelID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_roster_unavailable"})
		return
	}
	if err == nil && changed {
		publishPersonalZaloMembershipChange(ctx, req.TenantID)
		if needsDisplayName {
			c.Header(personalZaloNeedsDisplayNameHeader, "1")
		}
	}
	c.Status(http.StatusNoContent)
}

func publishPersonalZaloMembershipChange(ctx context.Context, tenantID string) {
	eventCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	realtime.Publish(eventCtx, tenantID, realtime.EventPersonalZaloApprovalsUpdated)
}
