package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A plain CRM campaign ("gửi tin thường") through a personal Zalo channel.
// The message and images are the campaign's own, as on Zalo OA; the
// personal Zalo gateway sends them to the same places as offers and debt
// notices: the customer's group when the account runs the Chatbot, or a
// draft in the supervisor group when it runs Internbot. The destination is
// found by the group's mã KH, so a group must carry one. Zalo OA @tags have
// no personal Zalo equivalent and are left out.

// CampaignDebtDraftText frames a debt notice for the Internbot supervisor
// group with the editable template; the notice itself is never dropped.
func CampaignDebtDraftText(tenantID, customerCode, content string) string {
	text := strings.TrimSpace(FillMessageTemplate(TaskPromptText(tenantID, PromptCRMCampaignDebtDraft),
		map[string]string{"ma_kh": customerCode, "noi_dung": content}, nil))
	if !strings.Contains(text, content) {
		text = strings.TrimSpace(text + "\n\n" + content)
	}
	return text
}

// campaignBroadcastDraftText frames a plain campaign for the Internbot
// supervisor group.
func campaignBroadcastDraftText(tenantID string, campaign *models.Campaign, group models.CRMGroup, code, content string, images int) string {
	text := strings.TrimSpace(FillMessageTemplate(TaskPromptText(tenantID, PromptCRMCampaignBroadcastDraft), map[string]string{
		"chien_dich": strings.TrimSpace(campaign.Name), "ma_kh": code, "nhom": strings.TrimSpace(group.Name),
		"so_anh": strconv.Itoa(images), "noi_dung": content,
	}, map[string]bool{"neu_co_anh": images > 0}))
	if !strings.Contains(text, content) {
		text = strings.TrimSpace(text + "\n\n" + content)
	}
	return text
}

// campaignBroadcastImageCaptions fills the caption template for each image.
func campaignBroadcastImageCaptions(tenantID, name string, count int) []string {
	template := TaskPromptText(tenantID, PromptCRMCampaignBroadcastImageCaption)
	captions := make([]string, count)
	for i := range captions {
		caption := strings.TrimSpace(FillMessageTemplate(template, map[string]string{
			"chien_dich": strings.TrimSpace(name), "so": strconv.Itoa(i + 1), "tong": strconv.Itoa(count),
		}, nil))
		if caption == "" {
			caption = strconv.Itoa(i+1) + "/" + strconv.Itoa(count)
		}
		captions[i] = caption
	}
	return captions
}

// campaignBroadcastDeliveryID names one run's send to one group, so a retry
// of the same run never posts twice while each scheduled run sends again.
func campaignBroadcastDeliveryID(tenantID, campaignID, runID string) string {
	data, _ := json.Marshal([]string{"campaign-broadcast", tenantID, campaignID, runID})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// groupPrimaryCustomerCode returns the group's main mã KH (the primary one,
// else the first by code), or "".
func groupPrimaryCustomerCode(ctx context.Context, tenantID, groupID string) (string, error) {
	var codes []models.CRMGroupCustomerCode
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND group_id = ?", tenantID, groupID).
		Order("is_primary DESC").Order("customer_code").Limit(1).Find(&codes).Error; err != nil {
		return "", err
	}
	if len(codes) == 0 {
		return "", nil
	}
	return strings.TrimSpace(codes[0].CustomerCode), nil
}

// fireBroadcastPersonal sends a plain campaign to one group through the
// personal Zalo gateway and fills run's outcome.
func (b *campaignBroadcast) fireBroadcastPersonal(ctx context.Context, group models.CRMGroup, seg models.CampaignSegment, run *models.CampaignRun) {
	fail := func(message string) {
		run.Status, run.FailCount, run.SentCount, run.ErrorMessage = "error", 1, 0, message
	}
	if group.ChannelID != b.channel.ID {
		fail("group_not_on_channel")
		return
	}
	code, err := groupPrimaryCustomerCode(ctx, b.tenantID, group.ID)
	if err != nil {
		fail("group_customer_code_unavailable")
		return
	}
	if code == "" {
		fail("group_has_no_customer_code")
		return
	}
	if sendCampaignOfferPersonal == nil {
		fail("broadcast_personal_sender_unavailable")
		return
	}
	// Reminders never carry images, as on Zalo OA.
	content, images := pickContent(b.content, b.campaign.Images(), b.reminderContent, segmentHasSuccessfulRun(b.tenantID, seg.ID))
	content = applyMentions(content, nil, b.campaign.MentionPlacement, b.campaign.MentionGreeting)
	if strings.TrimSpace(content) == "" {
		fail("broadcast_empty_message")
		return
	}
	codes, err := db.ReadGroupCustomerCodes(ctx, b.tenantID, []string{group.ID})
	if err != nil {
		// The guard must see the group's real codes: nothing is sent.
		fail("group_customer_code_unavailable")
		return
	}
	if err := b.guard(ctx, ActionCampaignBroadcast, group, codes, content); err != nil {
		skipBroadcast(run, err)
		return
	}
	result, err := sendCampaignOfferPersonal(ctx, CampaignOfferNotice{
		TenantID: b.tenantID, ChannelID: b.channel.ID, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID,
		CustomerCode: code, DeliveryID: campaignBroadcastDeliveryID(b.tenantID, b.campaign.ID, run.ID),
		Text:      content,
		DraftText: campaignBroadcastDraftText(b.tenantID, b.campaign, group, code, content, len(images)),
		Images:    images, Captions: campaignBroadcastImageCaptions(b.tenantID, b.campaign.Name, len(images)),
		At: time.Now(),
	})
	switch result.Status {
	case CampaignDebtSent:
		b.textSent = true
		if result.ImagesSent < len(images) {
			fail(fmt.Sprintf("text sent but %d/%d image(s) failed", len(images)-result.ImagesSent, len(images)))
			return
		}
		run.Status, run.SentCount, run.FailCount = "success", 1, 0
	case CampaignDebtUnknown:
		fail("broadcast_zalo_outcome_unknown")
	case CampaignDebtSkipped:
		fail("broadcast_personal_target_unavailable")
	default:
		message := "broadcast_personal_send_failed"
		if err != nil {
			message = err.Error()
		}
		fail(message)
	}
}
