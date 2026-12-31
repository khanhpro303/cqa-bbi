package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	mysql "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

const campaignOfferAITask = PromptCRMCampaignOffer

var (
	matchCampaignOffer        func(context.Context, *config.Config, string, string, int, []string) (offerdata.SalesOfferMatches, error)
	loadCampaignOfferDocument func(context.Context, string, string) (string, error)
)

// RegisterCampaignOfferSources wires the recommender and knowledge reader before
// the campaign scheduler starts. Both packages already depend on engine.
func RegisterCampaignOfferSources(
	match func(context.Context, *config.Config, string, string, int, []string) (offerdata.SalesOfferMatches, error),
	loadDocument func(context.Context, string, string) (string, error),
) {
	matchCampaignOffer, loadCampaignOfferDocument = match, loadDocument
}

type campaignOfferCustomer struct {
	Code     string `json:"-"`
	Name     string `json:"name"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
	match    offerdata.SalesOfferCustomer
}

var errOfferDestinationChanged = errors.New("offer_destination_changed")

type CampaignOfferPreview struct {
	Eligible   int                     `json:"eligible"`
	Skipped    int                     `json:"skipped"`
	Customers  []campaignOfferCustomer `json:"customers"`
	Draft      string                  `json:"draft,omitempty"`
	DraftError string                  `json:"draftError,omitempty"`
}

func PreviewCampaignOffer(ctx context.Context, cfg *config.Config, group models.CRMGroup, channelID string, offer models.CampaignOfferConfig, link string) (CampaignOfferPreview, error) {
	preview := CampaignOfferPreview{Customers: []campaignOfferCustomer{}}
	product, customers, err := campaignOfferAudience(ctx, cfg, group, offer)
	if err != nil {
		return preview, err
	}
	preview.Customers = customers
	for _, customer := range customers {
		if !customer.Eligible {
			preview.Skipped++
			continue
		}
		preview.Eligible++
	}
	for _, customer := range customers {
		if customer.Eligible {
			writer, err := newCampaignOfferWriter(ctx, cfg, group, channelID, offer, product)
			if err == nil {
				preview.Draft, err = writer.draft(ctx, customer, false, link)
			}
			if err != nil {
				preview.DraftError = err.Error()
			}
			return preview, nil
		}
	}
	return preview, nil
}

// CampaignOfferCatalogCheck resolves the configured product without loading any
// customer data, so invalid SKUs can be rejected when saving the campaign.
func CampaignOfferCatalogCheck(ctx context.Context, cfg *config.Config, tenantID string, offer models.CampaignOfferConfig) error {
	if matchCampaignOffer == nil {
		return errors.New("offer_matcher_unavailable")
	}
	_, err := matchCampaignOffer(ctx, cfg, tenantID, offer.SKU, offer.HistoryMonths, nil)
	return err
}

func campaignOfferAudience(ctx context.Context, cfg *config.Config, group models.CRMGroup, offer models.CampaignOfferConfig) (offerdata.SalesOfferProduct, []campaignOfferCustomer, error) {
	var product offerdata.SalesOfferProduct
	if matchCampaignOffer == nil {
		return product, nil, errors.New("offer_matcher_unavailable")
	}
	query := db.DB.WithContext(ctx)
	codes, err := campaignOfferGroupCodes(query, group)
	if err != nil {
		return product, nil, err
	}
	customers := make([]campaignOfferCustomer, 0, len(codes))
	if len(codes) == 0 {
		return product, customers, nil
	}
	match, err := matchCampaignOffer(ctx, cfg, group.TenantID, offer.SKU, offer.HistoryMonths, codes)
	if err != nil {
		return product, nil, err
	}
	var accounts []models.CachedCustomer
	if err := query.Select("ma", "ho_va_ten").Where("tenant_id = ? AND TRIM(SUBSTRING_INDEX(ma, ' - ', 1)) IN ?", group.TenantID, codes).
		Order("updated_at DESC, id ASC").Find(&accounts).Error; err != nil {
		return product, nil, err
	}
	names := make(map[string]string, len(accounts))
	for _, account := range accounts {
		code := offerdata.NormalizeCustomerCode(account.MA)
		if names[code] == "" {
			names[code] = strings.Join(strings.Fields(account.HO_VA_TEN), " ")
		}
	}
	for _, code := range codes {
		insights, found := match.Customers[code]
		if !found {
			insights.Reason = "no_history_in_window"
		}
		name := names[code]
		if name == "" {
			name = code
			if insights.Eligible && strings.Contains(offer.GreetingTemplate, "{{name}}") {
				insights.Eligible, insights.Reason = false, "customer_name_unavailable"
			}
		}
		customers = append(customers, campaignOfferCustomer{Code: code, Name: name, Eligible: insights.Eligible, Reason: insights.Reason, match: insights})
	}
	return match.Product, customers, nil
}

func campaignOfferGroupCodes(query *gorm.DB, group models.CRMGroup) ([]string, error) {
	// The CRM assignments are authoritative, with the primary column as a
	// fallback for existing groups that predate the mapping table.
	var links []models.CRMGroupCustomerCode
	if err := query.Where("tenant_id = ? AND group_id = ?", group.TenantID, group.ID).
		Order("is_primary DESC, customer_code ASC").Find(&links).Error; err != nil {
		return nil, err
	}
	codes := make([]string, 0, len(links))
	seen := map[string]bool{}
	for _, link := range links {
		code := offerdata.NormalizeCustomerCode(link.CustomerCode)
		if code != "" && !seen[code] {
			codes = append(codes, code)
			seen[code] = true
		}
	}
	if primary := offerdata.NormalizeCustomerCode(group.CustomerCode); len(codes) == 0 && primary != "" {
		codes = append(codes, primary)
	}
	return codes, nil
}

type campaignOfferWriter struct {
	group     models.CRMGroup
	channelID string
	offer     models.CampaignOfferConfig
	product   offerdata.SalesOfferProduct
	markdown  string
	ai        TenantAIProvider
}

func newCampaignOfferWriter(ctx context.Context, cfg *config.Config, group models.CRMGroup, channelID string, offer models.CampaignOfferConfig, product offerdata.SalesOfferProduct) (*campaignOfferWriter, error) {
	markdown := offer.ProductMarkdown
	if offer.SourceType == "document" {
		if loadCampaignOfferDocument == nil {
			return nil, errors.New("offer_document_unavailable")
		}
		var err error
		markdown, err = loadCampaignOfferDocument(ctx, group.TenantID, offer.DocumentID)
		if err != nil {
			return nil, errors.New("offer_document_unavailable")
		}
	}
	if strings.TrimSpace(markdown) == "" {
		return nil, errors.New("offer_product_content_missing")
	}
	provider, err := ResolveTenantAIProviderWithTenantKey(group.TenantID, cfg, campaignOfferAITask)
	if err != nil || provider.Client == nil {
		return nil, errors.New("offer_ai_not_configured")
	}
	return &campaignOfferWriter{group: group, channelID: channelID, offer: offer, product: product, markdown: markdown, ai: provider}, nil
}

type offerProfile struct {
	CommunicationStyle string   `json:"communication_style,omitempty"`
	Interests          []string `json:"interests,omitempty"`
}

func (w *campaignOfferWriter) profile(ctx context.Context, code string) (offerProfile, error) {
	var profile offerProfile
	var row models.ChatCustomerProfile
	profileChannelID := w.group.ChannelID
	if profileChannelID == "" {
		profileChannelID = w.channelID
	}
	matches, codeArgs := db.CustomerCodeMatch("customer_code", code)
	err := db.DB.WithContext(ctx).Select("profile").
		Where("tenant_id = ? AND (subject_type = ? OR (subject_type = ? AND subject_id = ? AND channel_id = ?))",
			w.group.TenantID, "user", "group", w.group.ZaloGroupID, profileChannelID).
		Where(matches, codeArgs...).
		Order("last_session_at DESC, updated_at DESC").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return profile, nil
	}
	if err != nil {
		return profile, err
	}
	// Only carry sales-relevant fields into the writing prompt.
	if json.Unmarshal([]byte(row.Profile), &profile) != nil {
		return offerProfile{}, nil
	}
	profile.CommunicationStyle = limitOfferInsight(profile.CommunicationStyle)
	if len(profile.Interests) > 8 {
		profile.Interests = profile.Interests[:8]
	}
	for i := range profile.Interests {
		profile.Interests[i] = limitOfferInsight(profile.Interests[i])
	}
	return profile, nil
}

func limitOfferInsight(value string) string {
	runes := []rune(RedactPersonalZaloSecrets(value))
	if len(runes) > 200 {
		runes = runes[:200]
	}
	return string(runes)
}

func (w *campaignOfferWriter) draft(ctx context.Context, customer campaignOfferCustomer, reminder bool, link string) (string, error) {
	profile, err := w.profile(ctx, customer.Code)
	if err != nil {
		return "", errors.New("offer_customer_profile_error")
	}
	input := struct {
		Instructions         string                      `json:"yeu_cau_bien_tap"`
		Reminder             bool                        `json:"la_tin_nhac_lai,omitempty"`
		ReminderInstructions string                      `json:"yeu_cau_nhac_lai,omitempty"`
		Product              offerdata.SalesOfferProduct `json:"san_pham"`
		Markdown             string                      `json:"tai_lieu_san_pham"`
		Category             []string                    `json:"nhom_hang_phu_hop,omitempty"`
		Profile              offerProfile                `json:"insight_thuong_mai"`
	}{Instructions: w.offer.Prompt, Product: w.product, Markdown: w.markdown, Profile: profile, Category: matchedOfferCategories(customer.match)}
	if reminder {
		input.Reminder, input.ReminderInstructions = true, w.offer.ReminderPrompt
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	callCtx, cancel := context.WithTimeout(WithAIUsageScope(ctx, AIUsageScope{Source: "job", ChannelID: w.channelID, GroupID: w.group.ID}), 40*time.Second)
	defer cancel()
	// The rules are editable in AI Engine (group CRM); the answer's shape is
	// fixed because renderCampaignOffer checks it.
	system := BuildTaskPrompt(w.group.TenantID, PromptCRMCampaignOffer, nil)
	response, err := w.ai.Client.AnalyzeChat(callCtx, system, string(encoded))
	if err != nil {
		return "", errors.New("offer_ai_failed")
	}
	scope, _ := AIUsageScopeFrom(callCtx)
	LogAITaskUsage(w.group.TenantID, campaignOfferAITask, scope, w.ai.Provider, w.ai.Model, response)
	return renderCampaignOffer(w.offer.GreetingTemplate, customer.Name, response.Content, link)
}

func matchedOfferCategories(match offerdata.SalesOfferCustomer) []string {
	if match.MatchedProduct != nil {
		return match.MatchedProduct.Groups
	}
	return nil
}

func renderCampaignOffer(greeting, name, body, link string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 900 || strings.Contains(body, "{{") ||
		strings.Contains(body, "[@") || strings.Contains(body, "{tag}") || strings.HasPrefix(body, "{") {
		return "", errors.New("offer_ai_invalid_draft")
	}
	parts := []string{body}
	if salutation := strings.TrimSpace(strings.ReplaceAll(greeting, "{{name}}", name)); salutation != "" {
		parts = append([]string{salutation}, parts...)
	}
	if link = strings.TrimSpace(link); link != "" {
		parts = append(parts, link)
	}
	content := strings.Join(parts, "\n")
	// Zalo treats certain JSON-looking bodies as raw API payloads. Offers only
	// send plain text and fit in a single Zalo request.
	if strings.HasPrefix(content, "{") || strings.Contains(content, "[@") || utf8.RuneCountInString(content) > 1800 {
		return "", errors.New("offer_invalid_message")
	}
	return content, nil
}

func nextOfferDelivery(rows []models.CampaignOfferDelivery, group models.CRMGroup, startedAt time.Time, maxReminders int) (int, bool) {
	step := 0
	for _, row := range rows {
		if row.DeliveredAt == nil || row.GroupID != group.ID || row.ZaloGroupID != group.ZaloGroupID || !row.DeliveredAt.Before(startedAt) {
			return 0, false
		}
		if row.Step >= step {
			step = row.Step + 1
		}
	}
	return step, step <= maxReminders
}

// Variables for tests: the audience and the writer read the ERP cache and the
// tenant's AI provider.
var (
	loadCampaignOfferAudience = campaignOfferAudience
	openCampaignOfferWriter   = newCampaignOfferWriter
)

func (b *campaignBroadcast) fireOffer(ctx context.Context, group models.CRMGroup, seg models.CampaignSegment, run *models.CampaignRun) {
	if (group.ChannelID != "" && group.ChannelID != b.channel.ID) || (b.personalChannel() && group.ChannelID != b.channel.ID) {
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "offer_group_unavailable"
		return
	}
	offer := *b.campaign.Offer
	product, customers, err := loadCampaignOfferAudience(ctx, b.cfg, group, offer)
	if err != nil {
		run.Status, run.FailCount, run.ErrorMessage = "error", 1, "offer_audience_failed"
		return
	}
	sku := product.SKU
	if sku == "" {
		sku = product.ParentCode
	}
	maxReminders := 0
	occurrence := run.StartedAt
	if !b.manual && seg.ScheduleKind == "recurring" {
		maxReminders = offer.MaxReminders
		if seg.NextRunAt != nil {
			occurrence = *seg.NextRunAt
		}
	}
	var writer *campaignOfferWriter
	var initialSent bool
	// Personal Zalo sends the images with the first offer of this run in the
	// group; Zalo OA sends them once after all the offers.
	personalImagesPending := b.personalChannel() && len(b.campaign.Images()) > 0
	productLabel := campaignOfferProductLabel(product, sku)
	for _, customer := range customers {
		if ctx.Err() != nil {
			run.FailCount++
			run.ErrorMessage = "offer_send_interrupted"
			break
		}
		if campaignDeleted(b.campaign.ID) {
			run.ErrorMessage = errOfferDestinationChanged.Error()
			break
		}
		if !customer.Eligible {
			continue
		}
		var deliveries []models.CampaignOfferDelivery
		if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND campaign_id = ? AND sku = ? AND customer_code = ?",
			b.tenantID, b.campaign.ID, sku, customer.Code).Find(&deliveries).Error; err != nil {
			run.FailCount++
			run.ErrorMessage = "offer_delivery_state_failed"
			continue
		}
		step, proceed := nextOfferDelivery(deliveries, group, occurrence, maxReminders)
		if !proceed {
			continue
		}
		if writer == nil {
			writer, err = openCampaignOfferWriter(ctx, b.cfg, group, b.channel.ID, offer, product)
			if err != nil {
				run.Status, run.FailCount, run.ErrorMessage = "error", 1, err.Error()
				return
			}
		}
		content, err := writer.draft(ctx, customer, step > 0, b.campaign.MessageLink)
		if err != nil {
			run.FailCount++
			run.ErrorMessage = err.Error()
			continue
		}
		err = b.guard(ctx, ActionCampaignOffer, group, []string{customer.Code}, content)
		if errors.Is(err, errSendHeld) {
			continue // no delivery recorded: the next run asks again
		}
		var delivered bool
		if err != nil {
			// Deleted: stop below.
		} else if b.personalChannel() {
			notice := CampaignOfferNotice{
				TenantID: b.tenantID, ChannelID: b.channel.ID, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID,
				CustomerCode: customer.Code, Text: content, At: time.Now(),
				DeliveryID: campaignOfferDeliveryID(b.tenantID, b.campaign.ID, sku, customer.Code, step),
			}
			if personalImagesPending && step == 0 {
				notice.Images = b.campaign.Images()
				notice.Captions = campaignOfferImageCaptions(b.tenantID, productLabel, len(notice.Images))
			}
			notice.DraftText = campaignOfferDraftText(b.tenantID, productLabel, customer, group, content, len(notice.Images))
			var imagesSent int
			delivered, imagesSent, err = b.sendOfferPersonal(ctx, group, seg, notice, sku, step)
			if delivered && len(notice.Images) > 0 {
				personalImagesPending = false
				if imagesSent != len(notice.Images) {
					run.FailCount++
					run.ErrorMessage = "offer_image_failed"
				}
			}
		} else {
			delivered, err = b.sendOffer(ctx, group, seg, sku, customer.Code, step, content)
		}
		if delivered {
			run.SentCount++
			b.delivered = append(b.delivered, customer.Code)
			initialSent = initialSent || step == 0
		}
		if err != nil {
			if errors.Is(err, errOfferDestinationChanged) {
				run.ErrorMessage = errOfferDestinationChanged.Error()
				initialSent = false
				break
			}
			if !delivered {
				run.FailCount++
			}
			run.ErrorMessage = err.Error()
		}
	}
	if initialSent && !b.personalChannel() && !campaignDeleted(b.campaign.ID) {
		attachments := b.offerAttachments(ctx)
		if err := b.sendToGroup(ctx, group.ZaloGroupID, "", attachments); err != nil || len(attachments) != len(b.campaign.Images()) {
			run.FailCount++
			run.ErrorMessage = "offer_image_failed"
		}
	}
	switch {
	case run.ErrorMessage == errOfferDestinationChanged.Error() && run.FailCount == 0:
		run.Status = "skipped"
	case run.ErrorMessage != "":
		run.Status = "error"
	case run.SentCount == 0:
		run.Status = "skipped"
	default:
		run.Status = "success"
	}
}

func (b *campaignBroadcast) offerAttachments(ctx context.Context) []string {
	if !b.offerImagesLoaded {
		b.attachmentIDs = uploadCampaignImages(ctx, b.adapter, b.tenantID, b.campaign.Images())
		b.offerImagesLoaded = true
	}
	return b.attachmentIDs
}

func (b *campaignBroadcast) sendOffer(ctx context.Context, group models.CRMGroup, seg models.CampaignSegment, sku, code string, step int, content string) (bool, error) {
	if err := b.checkOfferDestination(ctx, group, seg.ID, code); err != nil {
		return false, err
	}
	claim, err := b.claimOfferDelivery(ctx, group, sku, code, step)
	if err != nil || claim == nil {
		return false, err
	}
	if id, err := b.adapter.SendTrackedGroupMessage(ctx, group.ZaloGroupID, content); err != nil || id == "" {
		// Zalo's explicit API rejection is safe to retry. A transport error may
		// mean Zalo accepted the message, so keep its reservation.
		var rejection *channels.ZaloAPIError
		if errors.As(err, &rejection) {
			finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := db.DB.WithContext(finishCtx).Delete(claim).Error; err != nil {
				return false, errors.New("offer_delivery_state_failed")
			}
			return false, fmt.Errorf("offer_zalo_rejected (%d)", rejection.Code)
		}
		return false, errors.New("offer_zalo_outcome_unknown")
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := db.DB.WithContext(finishCtx).Model(claim).Update("delivered_at", time.Now()).Error; err != nil {
		return true, errors.New("offer_delivery_state_failed")
	}
	return true, nil
}

// claimOfferDelivery reserves one offer step for a customer before it is
// sent. It returns nil, nil when another run already holds it.
func (b *campaignBroadcast) claimOfferDelivery(ctx context.Context, group models.CRMGroup, sku, code string, step int) (*models.CampaignOfferDelivery, error) {
	claim := &models.CampaignOfferDelivery{ID: uuid.New().String(), TenantID: b.tenantID, CampaignID: b.campaign.ID,
		SKU: sku, CustomerCode: code, Step: step, GroupID: group.ID, ZaloGroupID: group.ZaloGroupID}
	if err := createCampaignRow(db.DB.WithContext(ctx), claim.CampaignID, claim); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errOfferDestinationChanged
		}
		var duplicate *mysql.MySQLError
		if errors.Is(err, gorm.ErrDuplicatedKey) || (errors.As(err, &duplicate) && duplicate.Number == 1062) {
			return nil, nil
		}
		return nil, errors.New("offer_delivery_state_failed")
	}
	return claim, nil
}

func (b *campaignBroadcast) checkOfferDestination(ctx context.Context, group models.CRMGroup, segmentID, code string) error {
	query := db.DB.WithContext(ctx)
	var count int64
	err := query.Table("campaigns AS c").Joins("JOIN campaign_segments s ON s.campaign_id = c.id").
		Where("c.id = ? AND c.tenant_id = ? AND c.status = ? AND c.updated_at = ? AND s.id = ? AND s.group_id = ?",
			b.campaign.ID, b.tenantID, b.campaign.Status, b.campaign.UpdatedAt, segmentID, group.ID).Count(&count).Error
	if err != nil {
		return errors.New("offer_delivery_state_failed")
	}
	if count == 0 {
		return errOfferDestinationChanged
	}
	var current models.CRMGroup
	err = query.Where("tenant_id = ? AND id = ? AND zalo_group_id = ?", b.tenantID, group.ID, group.ZaloGroupID).First(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && current.ChannelID != group.ChannelID) {
		return errOfferDestinationChanged
	}
	if err != nil {
		return errors.New("offer_delivery_state_failed")
	}
	codes, err := campaignOfferGroupCodes(query, current)
	if err != nil {
		return errors.New("offer_delivery_state_failed")
	}
	for _, linked := range codes {
		if linked == code {
			return nil
		}
	}
	return errOfferDestinationChanged
}
