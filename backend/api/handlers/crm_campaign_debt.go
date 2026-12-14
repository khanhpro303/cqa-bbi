package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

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
		outcome, _, err := sendPersonalCampaignText(ctx, sender, personalCampaignText{
			TenantID: notice.TenantID, ChannelID: notice.ChannelID, ZaloGroupID: notice.ZaloGroupID,
			CustomerCode: notice.CustomerCode, DeliveryID: notice.DeliveryID, At: notice.At, ErrorPrefix: "debt",
			Text: func(to cloudifyorders.InternbotDraftRecipient) string {
				if to.CustomerDelivery {
					return notice.Text
				}
				return "[Internbot] BẢN NHÁP NHẮC CÔNG NỢ · KH " + notice.CustomerCode + "\n" + notice.Text
			},
		})
		return outcome, err
	}
}

// personalCampaignText is one campaign text for one customer through a
// personal Zalo channel. Text picks the words for the destination found.
type personalCampaignText struct {
	TenantID, ChannelID, ZaloGroupID, CustomerCode, DeliveryID string
	At                                                         time.Time
	ErrorPrefix                                                string
	Text                                                       func(cloudifyorders.InternbotDraftRecipient) string
}

// sendPersonalCampaignText sends to the first allowed destination of the
// customer on the campaign's channel: its own group (Chatbot) or one
// Internbot draft. It returns the destination that received the text.
func sendPersonalCampaignText(ctx context.Context, sender *personalZaloOrderDraftSender, msg personalCampaignText) (string, *cloudifyorders.InternbotDraftRecipient, error) {
	recipients, err := sender.Recipients(ctx, msg.TenantID, msg.CustomerCode, msg.At)
	if err != nil {
		return engine.CampaignDebtFailed, nil, errors.New(msg.ErrorPrefix + "_personal_send_failed")
	}
	for _, to := range recipients {
		if to.ChannelID != msg.ChannelID || (to.CustomerDelivery && to.GroupID != msg.ZaloGroupID) {
			continue
		}
		err := sender.SendNotice(ctx, msg.TenantID, msg.CustomerCode, msg.At, to, personalCampaignDeliveryID(msg.DeliveryID, to.GroupID), msg.Text(to))
		switch {
		case err == nil:
			// One text per customer: the Chatbot group or one Internbot draft.
			return engine.CampaignDebtSent, &to, nil
		case errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged):
		case errors.Is(err, cloudifyorders.ErrInternbotDraftDeliveryUnknown):
			return engine.CampaignDebtUnknown, nil, nil
		default:
			return engine.CampaignDebtFailed, nil, errors.New(msg.ErrorPrefix + "_personal_send_failed")
		}
	}
	return engine.CampaignDebtSkipped, nil, nil
}

func personalCampaignDeliveryID(deliveryID, groupID string) string {
	sum := sha256.Sum256([]byte(deliveryID + ":" + groupID))
	return hex.EncodeToString(sum[:])
}

// RegisterCampaignDebtSender wires the personal Zalo sender into the
// campaign engine.
func RegisterCampaignDebtSender(cfg *config.Config) {
	engine.RegisterCampaignDebtPersonalSender(sendCampaignDebtPersonalNotice(cfg))
}
