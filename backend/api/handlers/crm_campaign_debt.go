package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// GetCampaignDebtDefaults returns the built-in notice texts and the variables
// a debt notice template may use, so the form shows the real defaults.
func GetCampaignDebtDefaults(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"templates": gin.H{
			customerdebt.NoticeUpcoming: customerdebt.NoticeTemplate(customerdebt.NoticeUpcoming),
			customerdebt.NoticeDue:      customerdebt.NoticeTemplate(customerdebt.NoticeDue),
			customerdebt.NoticeOverdue:  customerdebt.NoticeTemplate(customerdebt.NoticeOverdue),
		},
		"overdueDetailedTemplate": customerdebt.DetailedOverdueNotice,
		"variables":               customerdebt.NoticeVariables(),
		"maxUpcomingDays":         engine.CampaignDebtMaxUpcomingDays,
		"maxReminders":            engine.CampaignDebtMaxReminders,
		"maxWindowDays":           engine.CampaignDebtMaxWindowDays,
		"defaultUpcomingDay":      customerdebt.DefaultUpcomingDays,
	})
}

// campaignKind names the campaign type that the type lock compares.
func campaignKind(offer *models.CampaignOfferConfig, debt *models.CampaignDebtConfig, followUp *models.CampaignFollowUpConfig) string {
	switch {
	case followUp != nil:
		return "follow_up"
	case debt != nil:
		return "debt"
	case offer != nil:
		return "offer"
	default:
		return "broadcast"
	}
}

// validateCampaignDebtForm checks a "Nhắc công nợ" campaign: its rules and
// templates, a Zalo OA or personal Zalo channel, and groups of that channel.
func validateCampaignDebtForm(c *gin.Context, tenantID string, body *campaignFormBody) bool {
	if body.Debt == nil {
		return true
	}
	if body.Offer != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "campaign_type_conflict"})
		return false
	}
	if code := engine.NormalizeCampaignDebt(body.Debt); code != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": code})
		return false
	}
	ctx := c.Request.Context()
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Select("id", "channel_type").
		Where("id = ? AND tenant_id = ? AND channel_type IN ?", body.ChannelID, tenantID, []string{"zalo_oa", "personal_zalo_import"}).
		Take(&channel).Error; err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "channel_not_found"})
		return false
	}
	personal := channel.ChannelType == "personal_zalo_import"
	if len(body.Segments) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "debt_invalid_segments"})
		return false
	}
	loc := tenantLocation(tenantID)
	groupIDs := make([]string, 0, len(body.Segments))
	seen := make(map[string]bool, len(body.Segments))
	for _, seg := range body.Segments {
		if seg.GroupID == "" || seen[seg.GroupID] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "debt_invalid_segments"})
			return false
		}
		seen[seg.GroupID] = true
		if (seg.ScheduleKind != "once" && seg.ScheduleKind != "recurring") ||
			(seg.ScheduleKind == "once" && parseISO(seg.RunAt) == nil) ||
			(seg.ScheduleKind == "recurring" && nextCronRun(seg.Cron, loc) == nil) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "offer_invalid_schedule"})
			return false
		}
		groupIDs = append(groupIDs, seg.GroupID)
	}
	var groups []models.CRMGroup
	if err := db.DB.WithContext(ctx).Select("id", "channel_id", "zalo_group_id").
		Where("tenant_id = ? AND id IN ?", tenantID, groupIDs).Find(&groups).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "debt_group_unavailable"})
		return false
	}
	valid := make(map[string]bool, len(groups))
	for _, group := range groups {
		sameChannel := group.ChannelID == body.ChannelID || (!personal && group.ChannelID == "")
		valid[group.ID] = strings.TrimSpace(group.ZaloGroupID) != "" && sameChannel
	}
	for _, id := range groupIDs {
		if !valid[id] {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "debt_group_unavailable"})
			return false
		}
	}
	return true
}

// sendCampaignDebtPersonalNotice posts a debt notice through a personal Zalo
// channel with the same recipients and checks as Cloudify order notices: the
// customer's own group when the account runs the Chatbot, or a draft in the
// supervisor group when it runs Internbot.
func sendCampaignDebtPersonalNotice(cfg *config.Config) func(context.Context, engine.CampaignDebtNotice) (string, error) {
	return func(ctx context.Context, notice engine.CampaignDebtNotice) (string, error) {
		sender, ok := NewPersonalZaloOrderDraftSender(cfg).(*personalZaloOrderDraftSender)
		if !ok || sender == nil {
			return engine.CampaignDebtFailed, errors.New("debt_personal_gateway_unavailable")
		}
		recipients, err := sender.Recipients(ctx, notice.TenantID, notice.CustomerCode, notice.At)
		if err != nil {
			return engine.CampaignDebtFailed, errors.New("debt_personal_send_failed")
		}
		outcome := engine.CampaignDebtSkipped
		for _, to := range recipients {
			if to.ChannelID != notice.ChannelID || (to.CustomerDelivery && to.GroupID != notice.ZaloGroupID) {
				continue
			}
			text := notice.Text
			if !to.CustomerDelivery {
				text = "[Internbot] BẢN NHÁP NHẮC CÔNG NỢ · KH " + notice.CustomerCode + "\n" + text
			}
			sum := sha256.Sum256([]byte(notice.DeliveryID + ":" + to.GroupID))
			err := sender.SendNotice(ctx, notice.TenantID, notice.CustomerCode, notice.At, to, hex.EncodeToString(sum[:]), text)
			switch {
			case err == nil:
				outcome = engine.CampaignDebtSent
			case errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged):
			case errors.Is(err, cloudifyorders.ErrInternbotDraftDeliveryUnknown):
				return engine.CampaignDebtUnknown, nil
			default:
				if outcome == engine.CampaignDebtSent {
					return outcome, nil
				}
				return engine.CampaignDebtFailed, errors.New("debt_personal_send_failed")
			}
			// One notice per customer: the Chatbot group or one Internbot draft.
			if outcome == engine.CampaignDebtSent {
				break
			}
		}
		return outcome, nil
	}
}

// RegisterCampaignDebtSender wires the personal Zalo sender into the
// campaign engine.
func RegisterCampaignDebtSender(cfg *config.Config) {
	engine.RegisterCampaignDebtPersonalSender(sendCampaignDebtPersonalNotice(cfg))
}
