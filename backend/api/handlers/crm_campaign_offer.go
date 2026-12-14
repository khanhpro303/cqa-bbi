package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/recommend"
	"gorm.io/gorm"
)

func normalizeCampaignOffer(offer *models.CampaignOfferConfig) string {
	offer.SKU = strings.TrimSpace(offer.SKU)
	if offer.SKU == "" || utf8.RuneCountInString(offer.SKU) > 150 {
		return "offer_invalid_sku"
	}
	if offer.HistoryMonths == 0 {
		offer.HistoryMonths = 12
	}
	if offer.HistoryMonths < 1 || offer.HistoryMonths > 24 {
		return "offer_invalid_history_months"
	}
	offer.GreetingTemplate = strings.TrimSpace(offer.GreetingTemplate)
	if offer.GreetingTemplate == "" {
		offer.GreetingTemplate = "Chào {{name}},"
	}
	plainGreeting := strings.ReplaceAll(offer.GreetingTemplate, "{{name}}", "")
	if strings.Count(offer.GreetingTemplate, "{{name}}") > 1 || strings.ContainsAny(plainGreeting, "{}\r\n") ||
		strings.Contains(plainGreeting, "[@") || utf8.RuneCountInString(offer.GreetingTemplate) > 200 {
		return "offer_invalid_greeting"
	}
	offer.Prompt = strings.TrimSpace(offer.Prompt)
	offer.ReminderPrompt = strings.TrimSpace(offer.ReminderPrompt)
	if utf8.RuneCountInString(offer.Prompt) > 4000 || utf8.RuneCountInString(offer.ReminderPrompt) > 4000 {
		return "offer_invalid_prompt"
	}
	if offer.MaxReminders < 0 || offer.MaxReminders > 10 {
		return "offer_invalid_reminders"
	}
	if offer.MaxReminders == 0 {
		offer.ReminderPrompt = ""
	}
	offer.ProductMarkdown = strings.TrimSpace(offer.ProductMarkdown)
	offer.WebsiteURL = strings.TrimSpace(offer.WebsiteURL)
	offer.DocumentID = strings.TrimSpace(offer.DocumentID)
	offer.SourceFilename = strings.TrimSpace(offer.SourceFilename)
	switch offer.SourceType {
	case "document":
		if offer.DocumentID == "" || len(offer.DocumentID) > 36 {
			return "offer_document_unavailable"
		}
		offer.ProductMarkdown, offer.WebsiteURL, offer.SourceFilename = "", "", ""
		return ""
	case "website":
		if len(offer.WebsiteURL) > 2048 {
			return "offer_invalid_website"
		}
		if _, err := knowledge.ParseSourceURL(offer.WebsiteURL); err != nil {
			return "offer_invalid_website"
		}
		offer.DocumentID, offer.SourceFilename = "", ""
	case "manual":
		offer.DocumentID, offer.WebsiteURL = "", ""
		if utf8.RuneCountInString(offer.SourceFilename) > 255 {
			return "offer_invalid_source"
		}
	default:
		return "offer_invalid_source"
	}
	if offer.ProductMarkdown == "" {
		return "offer_product_content_missing"
	}
	if utf8.RuneCountInString(offer.ProductMarkdown) > campaignOfferSourceMaxRunes {
		return "offer_source_too_long"
	}
	return ""
}

func validCampaignOfferLink(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	parsed, err := url.Parse(raw)
	return err == nil && len(raw) <= 512 && parsed.Hostname() != "" && parsed.User == nil &&
		(parsed.Scheme == "https" || parsed.Scheme == "http") && !strings.ContainsAny(raw, " \t\r\n")
}

func validCampaignOfferImage(tenantID, value string) bool {
	parts := strings.Split(value, "/")
	if len(parts) != 3 || parts[0] != tenantID || parts[1] != campaignImageSubdir {
		return false
	}
	extension := path.Ext(parts[2])
	if !allowedCampaignImageExt[extension] {
		return false
	}
	name := strings.TrimSuffix(parts[2], extension)
	_, err := uuid.Parse(name)
	return len(name) == 36 && err == nil
}

func canActivateCampaignOffer(segments []models.CampaignSegment, now time.Time) bool {
	hasUpcoming := false
	for _, segment := range segments {
		if segment.NextRunAt == nil {
			continue
		}
		if segment.ScheduleKind == "once" && !segment.NextRunAt.After(now) {
			return false
		}
		hasUpcoming = true
	}
	return hasUpcoming
}

func preserveConsumedOfferSchedules(next []models.CampaignSegment, form []campaignFormSegment, previous []models.CampaignSegment) {
	consumed := make(map[string]models.CampaignSegment)
	for _, segment := range previous {
		if segment.ScheduleKind == "once" && segment.NextRunAt == nil && segment.RunAt != nil {
			consumed[segment.ID] = segment
		}
	}
	for i, segment := range next {
		previous, ok := consumed[form[i].ID]
		if ok && segment.GroupID == previous.GroupID && segment.RunAt != nil && segment.RunAt.Equal(*previous.RunAt) {
			next[i].NextRunAt = nil
		}
	}
}

func validateCampaignOfferForm(c *gin.Context, tenantID string, body *campaignFormBody) bool {
	if body.Offer == nil {
		return true
	}
	if code := normalizeCampaignOffer(body.Offer); code != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": code})
		return false
	}
	if !validCampaignOfferLink(body.Message.Link) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "offer_invalid_link"})
		return false
	}
	for _, value := range sanitizeCampaignImages(body.Message.Images) {
		if !validCampaignOfferImage(tenantID, value) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "offer_invalid_images"})
			return false
		}
	}
	if len(body.Segments) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "offer_invalid_segments"})
		return false
	}
	loc := tenantLocation(tenantID)
	groupIDs := make([]string, 0, len(body.Segments))
	seenGroups := make(map[string]bool, len(body.Segments))
	for _, seg := range body.Segments {
		if seg.GroupID == "" || seenGroups[seg.GroupID] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "offer_invalid_segments"})
			return false
		}
		seenGroups[seg.GroupID] = true
		if (seg.ScheduleKind != "once" && seg.ScheduleKind != "recurring") ||
			(seg.ScheduleKind == "once" && parseISO(seg.RunAt) == nil) ||
			(seg.ScheduleKind == "recurring" && nextCronRun(seg.Cron, loc) == nil) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "offer_invalid_schedule"})
			return false
		}
		groupIDs = append(groupIDs, seg.GroupID)
	}
	ctx := c.Request.Context()
	// Offers go out through a Zalo OA or a personal Zalo channel (Chatbot
	// into the customer's group, Internbot as a supervisor draft).
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Select("id", "channel_type").
		Where("id = ? AND tenant_id = ? AND channel_type IN ?", body.ChannelID, tenantID, []string{"zalo_oa", "personal_zalo_import"}).
		Take(&channel).Error; err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "channel_not_found"})
		return false
	}
	personal := channel.ChannelType == "personal_zalo_import"
	var destinations []models.CRMGroup
	if err := db.DB.WithContext(ctx).Select("id", "channel_id", "zalo_group_id").
		Where("tenant_id = ? AND id IN ?", tenantID, groupIDs).Find(&destinations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "offer_group_unavailable"})
		return false
	}
	validGroups := make(map[string]bool, len(destinations))
	for _, group := range destinations {
		sameChannel := group.ChannelID == body.ChannelID || (!personal && group.ChannelID == "")
		validGroups[group.ID] = strings.TrimSpace(group.ZaloGroupID) != "" && sameChannel
	}
	for _, id := range groupIDs {
		if !validGroups[id] {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "offer_group_unavailable"})
			return false
		}
	}
	if body.Offer.SourceType == "document" {
		if _, err := LoadCampaignOfferDocumentText(ctx, tenantID, body.Offer.DocumentID); err != nil {
			code := "offer_document_unavailable"
			if errors.Is(err, ErrCampaignOfferSourceTooLong) {
				code = "offer_source_too_long"
			}
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": code})
			return false
		}
	}
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "offer_catalog_unavailable"})
		return false
	}
	if err = engine.CampaignOfferCatalogCheck(ctx, cfg, tenantID, *body.Offer); err != nil {
		if errors.Is(err, recommend.ErrSalesOfferProduct) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "offer_invalid_sku"})
		} else {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "offer_catalog_unavailable"})
		}
		return false
	}
	return true
}

func PreviewCampaignOffer(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 192<<10)
		var body struct {
			GroupID   string                      `json:"groupId" binding:"required"`
			ChannelID string                      `json:"channelId" binding:"required"`
			Link      string                      `json:"link"`
			Offer     *models.CampaignOfferConfig `json:"offer" binding:"required"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		if code := normalizeCampaignOffer(body.Offer); code != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": code})
			return
		}
		if !validCampaignOfferLink(body.Link) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "offer_invalid_link"})
			return
		}
		tenantID := middleware.GetTenantID(c)
		if err := assertCampaignChannelActive(body.ChannelID, tenantID, true); err != nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "offer_group_unavailable"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 80*time.Second)
		defer cancel()
		var group models.CRMGroup
		err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, body.GroupID).First(&group).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "offer_group_unavailable"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "offer_preview_failed"})
			return
		}
		if group.ChannelID != "" && group.ChannelID != body.ChannelID {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "offer_group_unavailable"})
			return
		}
		preview, err := engine.PreviewCampaignOffer(ctx, cfg, group, body.ChannelID, *body.Offer, body.Link)
		switch {
		case err == nil:
			c.JSON(http.StatusOK, preview)
		case errors.Is(err, recommend.ErrSalesOfferProduct):
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "offer_invalid_sku"})
		case errors.Is(err, recommend.ErrSalesOfferHistory):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "offer_history_unavailable"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "offer_preview_failed"})
		}
	}
}
