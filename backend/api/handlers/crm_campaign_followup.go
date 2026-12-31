package handlers

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

type campaignFollowUpState struct {
	Pending int
	Next    *time.Time
}

func validateCampaignFollowUpForm(c *gin.Context, tenantID string, body *campaignFormBody) bool {
	if body.FollowUp == nil {
		return true
	}
	if body.Offer != nil || body.Debt != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "campaign_type_conflict"})
		return false
	}

	// This marker is owned by the activation endpoint. Never trust a client
	// supplied timestamp because it controls which Cloudify events are eligible.
	body.FollowUp.ActiveSince = nil
	if err := cloudifyorders.ValidateFollowUpConfig(body.FollowUp, body.Message.Text); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "follow_up_invalid_config", "details": err.Error()})
		return false
	}

	var channel models.Channel
	if err := db.DB.WithContext(c.Request.Context()).
		Where("id = ? AND tenant_id = ? AND channel_type IN ?", body.ChannelID, tenantID, []string{"zalo_oa", "personal_zalo_import"}).
		Take(&channel).Error; err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "channel_not_found"})
		return false
	}
	if body.FollowUp.Trigger == cloudifyorders.KindDeliveryListCreated {
		body.FollowUp.InternalGroupID = strings.TrimSpace(body.FollowUp.InternalGroupID)
		if body.FollowUp.InternalGroupID == "" || len(body.Segments) != 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "follow_up_invalid_internal_target"})
			return false
		}
		if !authorizeInternalDeliveryCampaign(c, channel, body.FollowUp) {
			return false
		}
		eligible, err := ValidateCampaignInternalDeliveryTarget(c.Request.Context(), channel, body.FollowUp.InternalGroupID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "follow_up_internal_target_unavailable"})
			return false
		}
		if !eligible {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "follow_up_internal_target_unavailable"})
			return false
		}
		return true
	}
	if strings.TrimSpace(body.FollowUp.InternalGroupID) != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "follow_up_invalid_internal_target"})
		return false
	}

	groupIDs := make([]string, 0, len(body.Segments))
	seen := make(map[string]bool, len(body.Segments))
	for _, segment := range body.Segments {
		id := strings.TrimSpace(segment.GroupID)
		if id == "" || seen[id] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "follow_up_invalid_segments"})
			return false
		}
		seen[id] = true
		groupIDs = append(groupIDs, id)
	}
	if len(groupIDs) == 0 {
		return true
	}

	var groups []models.CRMGroup
	if err := db.DB.WithContext(c.Request.Context()).Select("id", "channel_id", "zalo_group_id").
		Where("tenant_id = ? AND id IN ?", tenantID, groupIDs).Find(&groups).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "follow_up_group_unavailable"})
		return false
	}
	valid := make(map[string]bool, len(groups))
	for _, group := range groups {
		valid[group.ID] = group.ChannelID == body.ChannelID && strings.TrimSpace(group.ZaloGroupID) != ""
	}
	for _, id := range groupIDs {
		if !valid[id] {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "follow_up_group_unavailable"})
			return false
		}
	}
	return true
}

func authorizeInternalDeliveryCampaign(c *gin.Context, channel models.Channel, followUp *models.CampaignFollowUpConfig) bool {
	if channel.ChannelType != "personal_zalo_import" {
		return true
	}
	if !canManagePersonalZaloBotMode(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "follow_up_internal_target_unavailable"})
		return false
	}
	if !followUp.InternalGroupConfirmed {
		c.JSON(http.StatusBadRequest, gin.H{"error": "follow_up_internal_group_confirmation_required"})
		return false
	}
	return true
}

func campaignFollowUpWatchEnabled(tenantID, trigger string) bool {
	settings, err := cloudifyorders.LoadSettings(db.DB, tenantID)
	if err != nil {
		return false
	}
	if cloudifyorders.IsDeliveryKind(trigger) || trigger == cloudifyorders.KindDeliveryListCreated {
		return settings.Delivery.WatchEnabled
	}
	return settings.WatchEnabled
}

func publicFollowUp(config *models.CampaignFollowUpConfig) *models.CampaignFollowUpConfig {
	if config == nil {
		return nil
	}
	public := *config
	public.ActiveSince = nil
	return &public
}

func followUpStateByCampaign(tenantID string) map[string]campaignFollowUpState {
	type row struct {
		CampaignID string
		Pending    int
		Next       *time.Time
	}
	var rows []row
	db.DB.Model(&models.CampaignFollowUpDelivery{}).
		Select("campaign_id, COUNT(*) AS pending, MIN(due_at) AS next").
		Where("tenant_id = ? AND status = ?", tenantID, "pending").
		Group("campaign_id").Scan(&rows)

	states := make(map[string]campaignFollowUpState, len(rows))
	for _, row := range rows {
		states[row.CampaignID] = campaignFollowUpState{Pending: row.Pending, Next: row.Next}
	}
	return states
}

func campaignFollowUpHistory(tenantID, campaignID string, from, to time.Time) []gin.H {
	var rows []models.CampaignFollowUpDelivery
	db.DB.Where("tenant_id = ? AND campaign_id = ?", tenantID, campaignID).
		Where("due_at BETWEEN ? AND ? OR delivered_at BETWEEN ? AND ?", from, to, from, to).
		Select("id", "order_code", "delivery_list_code", "due_at", "status", "reply_status", "reason").
		Order("due_at DESC, id").Limit(50).Find(&rows)
	history := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		reference := row.OrderCode
		if row.DeliveryListCode != "" {
			reference = row.DeliveryListCode
		}
		history = append(history, gin.H{
			"id": row.ID, "orderCode": reference, "dueAt": row.DueAt,
			"status": row.Status, "replyStatus": row.ReplyStatus, "held": row.Reason == engine.HeldReasonCode,
		})
	}
	return history
}
