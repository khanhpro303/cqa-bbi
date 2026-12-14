package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

// "Chào hàng sản phẩm mới" through a personal Zalo channel. The texts are the
// same AI drafts as on Zalo OA; the personal Zalo gateway sends them to the
// same places as Cloudify order notices: the customer's group when the
// account runs the Chatbot, or a draft in the supervisor group when it runs
// Internbot. Product images follow the first offer of a run in each group,
// one message each with an editable caption.

// CampaignOfferNotice is one offer (or reminder) for one customer of a group.
type CampaignOfferNotice struct {
	TenantID     string
	ChannelID    string
	GroupID      string
	ZaloGroupID  string
	CustomerCode string
	DeliveryID   string
	// Text goes to the customer's group (Chatbot). DraftText is the same
	// text in the Internbot draft frame for the supervisor group.
	Text      string
	DraftText string
	// Images are stored campaign image paths (tenant/campaigns/<file>),
	// sent after the text with Captions[i].
	Images   []string
	Captions []string
	At       time.Time
}

// CampaignOfferPersonalResult tells how an offer went: Status is one of the
// CampaignDebt* outcomes, ImagesSent counts the images that went out.
type CampaignOfferPersonalResult struct {
	Status     string
	ImagesSent int
}

var sendCampaignOfferPersonal func(context.Context, CampaignOfferNotice) (CampaignOfferPersonalResult, error)

// RegisterCampaignOfferPersonalSender wires the personal Zalo offer sender
// (implemented next to the gateway client) before the scheduler starts.
func RegisterCampaignOfferPersonalSender(send func(context.Context, CampaignOfferNotice) (CampaignOfferPersonalResult, error)) {
	sendCampaignOfferPersonal = send
}

func campaignOfferDeliveryID(tenantID, campaignID, sku, code string, step int) string {
	data, _ := json.Marshal([]string{"campaign-offer", tenantID, campaignID, sku, strings.ToUpper(code), strconv.Itoa(step)})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// campaignOfferProductLabel names the offered product in staff-facing texts.
func campaignOfferProductLabel(product offerdata.SalesOfferProduct, sku string) string {
	parts := []string{}
	if sku = strings.TrimSpace(sku); sku != "" {
		parts = append(parts, sku)
	}
	if line := strings.TrimSpace(product.Line); line != "" && !strings.EqualFold(line, sku) {
		parts = append(parts, line)
	}
	return strings.Join(parts, " · ")
}

// campaignOfferDraftText frames an offer for the Internbot supervisor group.
func campaignOfferDraftText(tenantID, product string, customer campaignOfferCustomer, group models.CRMGroup, content string, images int) string {
	text := FillMessageTemplate(TaskPromptText(tenantID, PromptCRMCampaignOfferDraft), map[string]string{
		"san_pham": product, "ma_kh": customer.Code, "khach": customer.Name, "nhom": strings.TrimSpace(group.Name),
		"so_anh": strconv.Itoa(images), "noi_dung": content,
	}, map[string]bool{"neu_co_anh": images > 0})
	text = strings.TrimSpace(text)
	if !strings.Contains(text, content) {
		// A template without {noi_dung} must never drop the offer itself.
		text = strings.TrimSpace(text + "\n\n" + content)
	}
	return text
}

// campaignOfferImageCaptions fills the caption template for each image.
func campaignOfferImageCaptions(tenantID, product string, count int) []string {
	template := TaskPromptText(tenantID, PromptCRMCampaignOfferImageCaption)
	captions := make([]string, count)
	for i := range captions {
		caption := strings.TrimSpace(FillMessageTemplate(template, map[string]string{
			"san_pham": product, "so": strconv.Itoa(i + 1), "tong": strconv.Itoa(count),
		}, nil))
		if caption == "" {
			caption = product
		}
		if caption == "" {
			caption = strconv.Itoa(i+1) + "/" + strconv.Itoa(count)
		}
		captions[i] = caption
	}
	return captions
}

// sendOfferPersonal sends one offer through the personal Zalo gateway with
// the same reservation as Zalo OA: a claim row per campaign, product,
// customer and step; released when the send surely did not happen.
func (b *campaignBroadcast) sendOfferPersonal(ctx context.Context, group models.CRMGroup, seg models.CampaignSegment, notice CampaignOfferNotice, sku string, step int) (bool, int, error) {
	if err := b.checkOfferDestination(ctx, group, seg.ID, notice.CustomerCode); err != nil {
		return false, 0, err
	}
	claim, err := b.claimOfferDelivery(ctx, group, sku, notice.CustomerCode, step)
	if err != nil || claim == nil {
		return false, 0, err
	}
	release := func() error {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := db.DB.WithContext(finishCtx).Delete(claim).Error; err != nil {
			return errors.New("offer_delivery_state_failed")
		}
		return nil
	}
	if sendCampaignOfferPersonal == nil {
		if err := release(); err != nil {
			return false, 0, err
		}
		return false, 0, errors.New("offer_personal_sender_unavailable")
	}
	result, err := sendCampaignOfferPersonal(ctx, notice)
	switch result.Status {
	case CampaignDebtSent:
	case CampaignDebtUnknown:
		return false, 0, errors.New("offer_zalo_outcome_unknown")
	case CampaignDebtSkipped:
		if err := release(); err != nil {
			return false, 0, err
		}
		return false, 0, errors.New("offer_personal_target_unavailable")
	default:
		if rErr := release(); rErr != nil {
			return false, 0, rErr
		}
		if err == nil {
			err = errors.New("offer_personal_send_failed")
		}
		return false, 0, err
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := db.DB.WithContext(finishCtx).Model(claim).Update("delivered_at", time.Now()).Error; err != nil {
		return true, result.ImagesSent, errors.New("offer_delivery_state_failed")
	}
	return true, result.ImagesSent, nil
}
