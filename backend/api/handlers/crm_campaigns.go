package handlers

import (
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Campaign image upload limits (mirrored in the frontend MessageComposer).
const (
	maxCampaignImages  = 5
	maxCampaignImageMB = 2
	campaignFilesBase  = "/var/lib/cqa/files"
)

// ---- Response/request DTOs (camelCase to match frontend crm-campaigns/types.ts) ----

type campaignMessageDTO struct {
	Text             string   `json:"text"`
	Link             string   `json:"link,omitempty"`
	Images           []string `json:"images,omitempty"`
	ReminderText     string   `json:"reminderText,omitempty"`
	MentionPlacement string   `json:"mentionPlacement,omitempty"` // prefix | inline
	MentionGreeting  string   `json:"mentionGreeting,omitempty"`
}

type campaignSegmentDTO struct {
	ID             string   `json:"id"`
	GroupID        string   `json:"groupId"`
	GroupName      string   `json:"groupName"`
	ScheduleKind   string   `json:"scheduleKind"`
	Cron           string   `json:"cron,omitempty"`
	RunAt          string   `json:"runAt,omitempty"`
	NextRunAt      string   `json:"nextRunAt,omitempty"`
	MentionMode    string   `json:"mentionMode,omitempty"`    // none | all | selected
	MentionUserIds []string `json:"mentionUserIds,omitempty"` // Zalo user IDs when selected
	// HeldCount is how many customers of a one-time send the AI held, who
	// wait for somebody (SendNow with held=true).
	HeldCount int `json:"heldCount,omitempty"`
}

type campaignDTO struct {
	ID               string                         `json:"id"`
	Name             string                         `json:"name"`
	Description      string                         `json:"description,omitempty"`
	ChannelID        string                         `json:"channelId"`
	Status           string                         `json:"status"`
	Offer            *models.CampaignOfferConfig    `json:"offer,omitempty"`
	Debt             *models.CampaignDebtConfig     `json:"debt,omitempty"`
	FollowUp         *models.CampaignFollowUpConfig `json:"followUp,omitempty"`
	Message          campaignMessageDTO             `json:"message"`
	Segments         []campaignSegmentDTO           `json:"segments"`
	SentThisMonth    int                            `json:"sentThisMonth"`
	PendingFollowUps int                            `json:"pendingFollowUps,omitempty"`
	NextFollowUpAt   string                         `json:"nextFollowUpAt,omitempty"`
	CreatedAt        string                         `json:"createdAt"`
}

type campaignFormSegment struct {
	ID             string   `json:"id"`
	GroupID        string   `json:"groupId"`
	GroupName      string   `json:"groupName"`
	ScheduleKind   string   `json:"scheduleKind"`
	Cron           string   `json:"cron"`
	RunAt          string   `json:"runAt"`
	MentionMode    string   `json:"mentionMode"`
	MentionUserIds []string `json:"mentionUserIds"`
}

type campaignFormBody struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
	ChannelID   string `json:"channelId" binding:"required"`
	Message     struct {
		Text             string   `json:"text"`
		Link             string   `json:"link"`
		Images           []string `json:"images"`
		ReminderText     string   `json:"reminderText"`
		MentionPlacement string   `json:"mentionPlacement"`
		MentionGreeting  string   `json:"mentionGreeting"`
	} `json:"message"`
	Segments []campaignFormSegment          `json:"segments"`
	Offer    *models.CampaignOfferConfig    `json:"offer"`
	Debt     *models.CampaignDebtConfig     `json:"debt"`
	FollowUp *models.CampaignFollowUpConfig `json:"followUp"`
}

// ---- Handlers ----

// ListCampaigns returns all campaigns for the tenant, shaped for the frontend.
func ListCampaigns(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var campaigns []models.Campaign
	if err := db.DB.Preload("Segments").Where("tenant_id = ?", tenantID).
		Order("created_at DESC").Find(&campaigns).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_campaigns"})
		return
	}

	groupNames := loadGroupNames(tenantID)
	sentByCampaign := sentThisMonthByCampaign(tenantID)
	followUps := followUpStateByCampaign(tenantID)

	out := make([]campaignDTO, 0, len(campaigns))
	for i := range campaigns {
		out = append(out, toCampaignDTO(&campaigns[i], groupNames, sentByCampaign[campaigns[i].ID], followUps[campaigns[i].ID]))
	}
	c.JSON(http.StatusOK, out)
}

// CreateCampaign persists a new campaign (status draft) with its segments.
func CreateCampaign(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var body campaignFormBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}
	images, ok := campaignFormImages(c, tenantID, body.Message.Images, nil)
	if !ok {
		return
	}
	if !validateCampaignOfferForm(c, tenantID, &body) || !validateCampaignDebtForm(c, tenantID, &body) {
		return
	}
	if !validateCampaignFollowUpForm(c, tenantID, &body) || !validateCampaignBroadcastPersonalForm(c, tenantID, &body) {
		return
	}

	now := time.Now()
	campaign := models.Campaign{
		ID:                  uuid.New().String(),
		TenantID:            tenantID,
		Name:                body.Name,
		Description:         body.Description,
		ChannelID:           body.ChannelID,
		Status:              "draft",
		MessageText:         body.Message.Text,
		MessageLink:         body.Message.Link,
		MessageImages:       images,
		Offer:               body.Offer,
		Debt:                body.Debt,
		FollowUp:            body.FollowUp,
		MessageReminderText: body.Message.ReminderText,
		MentionPlacement:    normalizeMentionPlacement(body.Message.MentionPlacement),
		MentionGreeting:     strings.TrimSpace(body.Message.MentionGreeting),
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	campaign.Segments = buildSegments(campaign.ID, body.Segments, tenantID, campaign.FollowUp != nil)

	if err := db.DB.Create(&campaign).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_create_campaign"})
		return
	}
	reloadCampaignScheduler()

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "campaign.create", "campaign", campaign.ID,
		fmt.Sprintf("Tạo chiến dịch '%s' (%d phân khúc)", campaign.Name, len(campaign.Segments)), "", c.ClientIP())

	groupNames := loadGroupNames(tenantID)
	c.JSON(http.StatusCreated, toCampaignDTO(&campaign, groupNames, 0, campaignFollowUpState{}))
}

// UpdateCampaign replaces an existing campaign's fields and segments.
func UpdateCampaign(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("id")

	var body campaignFormBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	var campaign models.Campaign
	if err := db.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&campaign).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "campaign_not_found"})
		return
	}
	images, ok := campaignFormImages(c, tenantID, body.Message.Images, campaign.Images())
	if !ok {
		return
	}
	if campaignKind(campaign.Offer, campaign.Debt, campaign.FollowUp) != campaignKind(body.Offer, body.Debt, body.FollowUp) {
		code := "offer_campaign_type_locked"
		if campaign.FollowUp != nil || body.FollowUp != nil {
			code = "follow_up_campaign_type_locked"
		}
		c.JSON(http.StatusConflict, gin.H{"error": code})
		return
	}
	if !validateCampaignOfferForm(c, tenantID, &body) || !validateCampaignDebtForm(c, tenantID, &body) {
		return
	}
	if !validateCampaignFollowUpForm(c, tenantID, &body) || !validateCampaignBroadcastPersonalForm(c, tenantID, &body) {
		return
	}
	if body.FollowUp != nil && campaign.FollowUp != nil {
		body.FollowUp.ActiveSince = campaign.FollowUp.ActiveSince
		if campaign.Status == "active" && (body.FollowUp.Trigger != campaign.FollowUp.Trigger ||
			body.FollowUp.FromStatus != campaign.FollowUp.FromStatus || body.FollowUp.ToStatus != campaign.FollowUp.ToStatus ||
			body.FollowUp.InternalGroupID != campaign.FollowUp.InternalGroupID || body.ChannelID != campaign.ChannelID) {
			changedAt := time.Now().UTC()
			body.FollowUp.ActiveSince = &changedAt
		}
	}

	campaign.Name = body.Name
	campaign.Description = body.Description
	campaign.ChannelID = body.ChannelID
	campaign.MessageText = body.Message.Text
	campaign.MessageLink = body.Message.Link
	campaign.MessageImages = images
	campaign.Offer = body.Offer
	campaign.Debt = body.Debt
	campaign.FollowUp = body.FollowUp
	campaign.MessageReminderText = body.Message.ReminderText
	campaign.MentionPlacement = normalizeMentionPlacement(body.Message.MentionPlacement)
	campaign.MentionGreeting = strings.TrimSpace(body.Message.MentionGreeting)
	campaign.MessageImageName = "" // migrated to MessageImages
	campaign.UpdatedAt = time.Now()

	// If an active campaign is repointed at a missing/disabled channel, demote it to
	// paused — otherwise it would stay "active" while every scheduled send dies at
	// the channel guard (channel_inactive). Mirrors the activation block in
	// SetCampaignStatus so the two paths can never disagree.
	autoPaused := false
	autoPauseReason := ""
	if campaign.Status == "active" {
		if err := assertCampaignChannelActive(campaign.ChannelID, tenantID, true); err != nil &&
			(errors.Is(err, engine.ErrCampaignChannelInactive) || errors.Is(err, engine.ErrCampaignChannelNotFound)) {
			campaign.Status = "paused"
			autoPaused = true
			autoPauseReason = "kênh gửi đã tắt"
		} else if campaign.FollowUp != nil && !campaignFollowUpWatchEnabled(tenantID, campaign.FollowUp.Trigger) {
			campaign.Status = "paused"
			autoPaused = true
			autoPauseReason = "chưa bật theo dõi mốc Cloudify"
		}
	}

	err := db.DB.Transaction(func(tx *gorm.DB) error {
		// Save inserts a row it cannot find, so a campaign deleted since it was
		// read would come back.
		if e := lockCampaign(tx, tenantID, id, &models.Campaign{}); e != nil {
			return e
		}
		if e := tx.Save(&campaign).Error; e != nil {
			return e
		}
		// What a debt or offer send has done stays done; of the others, only a
		// send with customers the AI holds, who still wait for somebody.
		previous := tx.Where("campaign_id = ?", campaign.ID)
		if !campaign.Personalized() {
			previous = previous.Where("held_count > 0")
		}
		var previousSegments []models.CampaignSegment
		if e := previous.Find(&previousSegments).Error; e != nil {
			return e
		}
		if e := tx.Where("campaign_id = ?", campaign.ID).Delete(&models.CampaignSegment{}).Error; e != nil {
			return e
		}
		segs := buildSegments(campaign.ID, body.Segments, tenantID, campaign.FollowUp != nil)
		preserveConsumedOfferSchedules(segs, body.Segments, previousSegments)
		if len(segs) > 0 {
			if e := tx.Create(&segs).Error; e != nil {
				return e
			}
		}
		campaign.Segments = segs
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "campaign_not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_update_campaign"})
		return
	}
	reloadCampaignScheduler()

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "campaign.update", "campaign", campaign.ID,
		fmt.Sprintf("Cập nhật chiến dịch '%s'", campaign.Name), "", c.ClientIP())
	if autoPaused {
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "campaign.auto_paused", "campaign", campaign.ID,
			fmt.Sprintf("Chiến dịch '%s' tự chuyển sang tạm dừng: %s", campaign.Name, autoPauseReason), "", c.ClientIP())
	}

	groupNames := loadGroupNames(tenantID)
	c.JSON(http.StatusOK, toCampaignDTO(&campaign, groupNames, sentThisMonthByCampaign(tenantID)[campaign.ID], followUpStateByCampaign(tenantID)[campaign.ID]))
}

// DeleteCampaign removes a campaign and every row that belongs to it.
func DeleteCampaign(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("id")

	campaign, err := deleteCampaignRows(tenantID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "campaign_not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_delete_campaign"})
		return
	}
	removeCampaignImages(tenantID, campaign.Images())
	reloadCampaignScheduler()

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "campaign.delete", "campaign", id,
		fmt.Sprintf("Xóa chiến dịch '%s'", campaign.Name), "", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// lockCampaign reads the campaign as it is now and holds it until tx ends. It
// returns gorm.ErrRecordNotFound when the campaign was deleted.
func lockCampaign(tx *gorm.DB, tenantID, id string, campaign *models.Campaign) error {
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND tenant_id = ?", id, tenantID).Take(campaign).Error
}

// deleteCampaignRows deletes the campaign and its rows together, and returns the
// campaign as it was when deleted. A sender claims its delivery or segment
// before it checks the campaign, so MySQL can pick this transaction to break a
// deadlock; it is then run again.
func deleteCampaignRows(tenantID, id string) (models.Campaign, error) {
	var campaign models.Campaign
	err := db.TransactionRetryingDeadlock(db.DB, func(tx *gorm.DB) error {
		campaign = models.Campaign{}
		// Wait for a follow-up being queued, then stop any new one.
		if err := lockCampaign(tx, tenantID, id, &campaign); err != nil {
			return err
		}
		if err := tx.Where("campaign_id = ?", id).Delete(&models.CampaignSegment{}).Error; err != nil {
			return err
		}
		// Deliveries go before runs: a send that is finishing updates its
		// delivery first and logs a run only if that row still exists.
		for _, rows := range []any{
			&models.CampaignOfferDelivery{}, &models.CampaignDebtDelivery{}, &models.CampaignFollowUpDelivery{},
			&models.CampaignFollowUpEvent{}, &models.CampaignRun{},
		} {
			if err := tx.Where("campaign_id = ? AND tenant_id = ?", id, tenantID).Delete(rows).Error; err != nil {
				return err
			}
		}
		// Its alerts to staff, and what the AI decided about its messages.
		if err := tx.Where("job_id = ? AND tenant_id = ?", id, tenantID).Delete(&models.NotificationLog{}).Error; err != nil {
			return err
		}
		if err := tx.Where("ref_id = ? AND tenant_id = ?", id, tenantID).Delete(&models.AgentGuardDecision{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.Campaign{}).Error
	})
	return campaign, err
}

// SetCampaignStatus toggles draft/active/paused/done.
func SetCampaignStatus(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("id")

	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	switch req.Status {
	case "draft", "active", "paused", "done":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_status"})
		return
	}

	var campaign models.Campaign
	if err := db.DB.Preload("Segments").Where("id = ? AND tenant_id = ?", id, tenantID).First(&campaign).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "campaign_not_found"})
		return
	}

	// Refuse to activate a campaign whose Zalo OA channel is missing or disabled.
	// Without this guard the scheduler still registers the segment jobs and they
	// fire on schedule, but every send dies at the channel guard in
	// engine.prepareCampaignBroadcast (channel_inactive) — the campaign looks
	// "active" while silently sending nothing. Block it at the source instead.
	if req.Status == "active" {
		if campaign.Personalized() && campaign.Status != "active" && !canActivateCampaignOffer(campaign.Segments, time.Now()) {
			c.JSON(http.StatusConflict, gin.H{"error": "offer_invalid_schedule"})
			return
		}
		if campaign.FollowUp != nil && !campaignFollowUpWatchEnabled(tenantID, campaign.FollowUp.Trigger) {
			c.JSON(http.StatusConflict, gin.H{"error": "follow_up_watch_disabled"})
			return
		}
		if campaign.FollowUp != nil && campaign.FollowUp.Trigger == cloudifyorders.KindDeliveryListCreated {
			var channel models.Channel
			if err := db.DB.WithContext(c.Request.Context()).Where("id = ? AND tenant_id = ?", campaign.ChannelID, tenantID).Take(&channel).Error; err != nil {
				c.JSON(http.StatusConflict, gin.H{"error": "follow_up_internal_target_unavailable"})
				return
			}
			if !authorizeInternalDeliveryCampaign(c, channel, campaign.FollowUp) {
				return
			}
			eligible, err := ValidateCampaignInternalDeliveryTarget(c.Request.Context(), channel, campaign.FollowUp.InternalGroupID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "follow_up_internal_target_unavailable"})
				return
			}
			if !eligible {
				c.JSON(http.StatusConflict, gin.H{"error": "follow_up_internal_target_unavailable"})
				return
			}
		}
		if err := assertCampaignChannelActive(campaign.ChannelID, tenantID, true); err != nil {
			switch {
			case errors.Is(err, engine.ErrCampaignChannelNotFound):
				c.JSON(http.StatusConflict, gin.H{"error": "channel_not_found"})
			case errors.Is(err, engine.ErrCampaignChannelInactive):
				c.JSON(http.StatusConflict, gin.H{"error": "channel_inactive"})
			default:
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_check_channel"})
			}
			return
		}
	}

	oldStatus := campaign.Status
	campaign.Status = req.Status
	campaign.UpdatedAt = time.Now()
	var updateErr error
	if req.Status == "active" && oldStatus != "active" && campaign.FollowUp != nil {
		activated := campaign.UpdatedAt
		campaign.FollowUp.ActiveSince = &activated
		updateErr = db.DB.Model(&campaign).Select("Status", "UpdatedAt", "FollowUp").Updates(&campaign).Error
	} else {
		// Not the segments read above: an edit may have replaced them.
		updateErr = db.DB.Model(&campaign).Omit(clause.Associations).Updates(map[string]interface{}{"status": req.Status, "updated_at": campaign.UpdatedAt}).Error
	}
	if updateErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_update_status"})
		return
	}
	reloadCampaignScheduler()

	if req.Status != oldStatus {
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "campaign.status_changed", "campaign", id,
			fmt.Sprintf("Chiến dịch '%s': trạng thái %s→%s", campaign.Name, oldStatus, req.Status), "", c.ClientIP())
	}

	groupNames := loadGroupNames(tenantID)
	c.JSON(http.StatusOK, toCampaignDTO(&campaign, groupNames, sentThisMonthByCampaign(tenantID)[campaign.ID], followUpStateByCampaign(tenantID)[campaign.ID]))
}

// SendNow broadcasts the campaign message to each segment's GMF group immediately;
// with ?held=true, only again to the customers of one-time sends the AI held.
// It refuses to send if the campaign's Zalo OA channel is inactive.
func SendNow(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("id")

	var campaign models.Campaign
	if err := db.DB.Select("id", "follow_up").Where("id = ? AND tenant_id = ?", id, tenantID).First(&campaign).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "campaign_not_found"})
		return
	}
	if campaign.FollowUp != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "follow_up_send_now_disabled"})
		return
	}

	send, what := engine.SendCampaign, "Gửi chiến dịch ngay"
	if c.Query("held") == "true" {
		send, what = engine.SendHeldCampaign, "Gửi lại cho khách AI đã giữ"
	}
	result, err := send(c.Request.Context(), id, tenantID)
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrCampaignNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "campaign_not_found"})
		case errors.Is(err, engine.ErrCampaignChannelNotFound):
			c.JSON(http.StatusConflict, gin.H{"error": "channel_not_found"})
		case errors.Is(err, engine.ErrCampaignChannelInactive):
			c.JSON(http.StatusConflict, gin.H{"error": "channel_inactive"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
		return
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "campaign.send_now", "campaign", id,
		fmt.Sprintf("%s: %d thành công, %d lỗi, %d AI giữ lại", what, result.Sent, result.Fail, result.Held), "", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{"sent": result.Sent, "fail": result.Fail, "held": result.Held})
}

// UploadCampaignImages accepts up to maxCampaignImages image files (multipart
// field "images"), validates and stores each under
// /var/lib/cqa/files/<tenant>/campaigns/<uuid>.<ext>, and returns the relative
// paths so the frontend can attach them to the campaign payload and render them
// via the existing GET /api/v1/files/<path> route.
func UploadCampaignImages(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	form, err := c.MultipartForm()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_multipart_form"})
		return
	}
	files := form.File["images"]
	if len(files) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no_images"})
		return
	}
	if len(files) > maxCampaignImages {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too_many_images"})
		return
	}

	destDir := filepath.Join(campaignFilesBase, tenantID, engine.CampaignImageDir)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_prepare_storage"})
		return
	}

	saved := make([]string, 0, len(files))
	for _, fh := range files {
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		if !engine.CampaignImageExtensions[ext] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported_image_type", "filename": fh.Filename})
			return
		}
		if fh.Size > maxCampaignImageMB*1024*1024 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "image_too_large", "filename": fh.Filename})
			return
		}
		relPath, err := saveCampaignImage(fh, destDir, tenantID, ext)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_save_image", "filename": fh.Filename})
			return
		}
		saved = append(saved, relPath)
	}

	c.JSON(http.StatusOK, gin.H{"images": saved})
}

// saveCampaignImage writes one uploaded file to destDir under a uuid name and
// returns its tenant-relative path (e.g. "<tenant>/campaigns/<uuid>.jpg").
func saveCampaignImage(fh *multipart.FileHeader, destDir, tenantID, ext string) (string, error) {
	src, err := fh.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()

	name := uuid.New().String() + ext
	fullPath := filepath.Join(destDir, name)
	dst, err := os.Create(fullPath)
	if err != nil {
		return "", err
	}
	defer dst.Close()

	if _, err := io.Copy(dst, src); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%s", tenantID, engine.CampaignImageDir, name), nil
}

// campaignFormImages checks the images of a campaign form and answers the
// request when they are refused. Only the tenant's own uploads can be added; a
// value already stored (an image name from before uploads existed) may stay, and
// is never read.
func campaignFormImages(c *gin.Context, tenantID string, in, stored []string) (models.JSONStringSlice, bool) {
	images := sanitizeCampaignImages(in)
	if len(images) > maxCampaignImages {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too_many_images"})
		return nil, false
	}
	for _, image := range images {
		if !engine.ValidCampaignImage(tenantID, image) && !slices.Contains(stored, image) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_images"})
			return nil, false
		}
	}
	return images, true
}

// removeCampaignImages deletes the uploaded files of a deleted campaign. A path
// comes from the form, so only the tenant's own campaign images qualify, and
// one that another campaign still uses stays.
func removeCampaignImages(tenantID string, paths []string) {
	if len(paths) == 0 {
		return
	}
	var campaigns []models.Campaign
	if err := db.DB.Select("id", "message_images", "message_image_name").
		Where("tenant_id = ?", tenantID).Find(&campaigns).Error; err != nil {
		log.Printf("[campaign] keep deleted campaign's images of tenant %s: %v", tenantID, err)
		return
	}
	used := map[string]bool{}
	for i := range campaigns {
		for _, image := range campaigns[i].Images() {
			used[image] = true
		}
	}
	for _, image := range paths {
		if used[image] || !engine.ValidCampaignImage(tenantID, image) {
			continue
		}
		if err := os.Remove(filepath.Join(campaignOfferImageRoot, image)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("[campaign] remove image %q: %v", image, err)
		}
	}
}

// sanitizeCampaignImages trims, drops blanks, and de-duplicates the image path
// list coming from the form body.
func sanitizeCampaignImages(in []string) models.JSONStringSlice {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make(models.JSONStringSlice, 0, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// normalizeMentionMode validates the per-segment tag mode, defaulting unknown or
// empty values to "none" (no @mention).
func normalizeMentionMode(mode string) string {
	switch strings.TrimSpace(mode) {
	case "all":
		return "all"
	case "selected":
		return "selected"
	default:
		return "none"
	}
}

// normalizeMentionPlacement validates the message-level mention placement,
// defaulting unknown or empty values to "prefix" (lead-in greeting line).
func normalizeMentionPlacement(placement string) string {
	if strings.TrimSpace(placement) == "inline" {
		return "inline"
	}
	return "prefix"
}

// sanitizeMentionUserIDs trims, drops blanks, and de-duplicates the selected
// Zalo user-ID list coming from the form body.
func sanitizeMentionUserIDs(in []string) models.JSONStringSlice {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make(models.JSONStringSlice, 0, len(in))
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// The screen groups long ranges by week or month, so a whole year may come through.
const maxChartDays = 366

// GetCampaignStats aggregates CampaignRun rows for the dashboard.
func GetCampaignStats(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	from := c.Query("from")
	to := c.Query("to")
	campaignID := c.Query("campaignId")

	loc := tenantLocation(tenantID)
	start, end := parseDateRange(from, to, loc)

	runQuery := db.DB.Model(&models.CampaignRun{}).
		Where("tenant_id = ? AND started_at >= ? AND started_at <= ?", tenantID, start, end)
	if campaignID != "" {
		runQuery = runQuery.Where("campaign_id = ?", campaignID)
	}
	var runs []models.CampaignRun
	runQuery.Order("started_at DESC").Find(&runs)

	sentTotal, failTotal := 0, 0
	perDay := map[string]int{}
	for _, r := range runs {
		sentTotal += r.SentCount
		failTotal += r.FailCount
		day := r.StartedAt.In(loc).Format("2006-01-02")
		perDay[day] += r.SentCount
	}

	byDay := buildByDay(start, end, loc, perDay)

	successRate := 100.0
	if sentTotal+failTotal > 0 {
		successRate = float64(sentTotal) / float64(sentTotal+failTotal) * 100
	}

	stats := gin.H{
		"messagesSentThisMonth": sentTotal,
		"successRate":           successRate,
		"byDay":                 byDay,
	}

	if campaignID != "" {
		var campaign models.Campaign
		if err := db.DB.Preload("Segments").Where("id = ? AND tenant_id = ?", campaignID, tenantID).First(&campaign).Error; err != nil {
			c.JSON(http.StatusOK, emptyStats())
			return
		}
		stats["campaignsThisMonth"] = len(campaign.Segments)
		followUpState := followUpStateByCampaign(tenantID)[campaign.ID]
		stats["upcomingRuns"] = countUpcomingRuns([]models.Campaign{campaign}) + followUpState.Pending
		stats["pendingFollowUps"] = followUpState.Pending
		stats["nextFollowUpAt"] = isoOrEmpty(followUpState.Next)
		if campaign.FollowUp != nil {
			stats["followUpDeliveries"] = campaignFollowUpHistory(tenantID, campaignID, start, end)
		}
		lastRun := latestRunAt(runs)
		stats["recent"] = []gin.H{{
			"id":        campaign.ID,
			"name":      campaign.Name,
			"status":    campaign.Status,
			"sent":      sentTotal,
			"fail":      failTotal,
			"lastRunAt": lastRun,
		}}
		if campaign.Debt != nil {
			for _, run := range runs {
				if strings.HasPrefix(run.ErrorMessage, engine.CampaignDebtUnknownCodesPrefix) {
					stats["lastDebtCustomerCodeError"] = run.ErrorMessage
					break
				}
			}
		}
		if (campaign.Personalized() || campaign.FollowUp != nil) && len(runs) > 0 {
			stats["lastRunStatus"] = runs[0].Status
			if runs[0].ErrorMessage != "" {
				stats["lastRunError"] = runs[0].ErrorMessage
			}
		}
		c.JSON(http.StatusOK, stats)
		return
	}

	var campaigns []models.Campaign
	db.DB.Preload("Segments").Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&campaigns)
	stats["campaignsThisMonth"] = len(campaigns)
	followUps := followUpStateByCampaign(tenantID)
	pendingFollowUps := 0
	for _, state := range followUps {
		pendingFollowUps += state.Pending
	}
	stats["upcomingRuns"] = countUpcomingRuns(campaigns) + pendingFollowUps
	stats["pendingFollowUps"] = pendingFollowUps
	stats["recent"] = recentRows(campaigns, runs)

	c.JSON(http.StatusOK, stats)
}

// ---- helpers ----

func buildSegments(campaignID string, in []campaignFormSegment, tenantID string, eventDriven bool) []models.CampaignSegment {
	var loc *time.Location
	if !eventDriven {
		loc = tenantLocation(tenantID)
	}
	out := make([]models.CampaignSegment, 0, len(in))
	for _, s := range in {
		seg := models.CampaignSegment{
			ID:             uuid.New().String(),
			CampaignID:     campaignID,
			GroupID:        s.GroupID,
			ScheduleKind:   s.ScheduleKind,
			Cron:           s.Cron,
			MentionMode:    normalizeMentionMode(s.MentionMode),
			MentionUserIDs: sanitizeMentionUserIDs(s.MentionUserIds),
		}
		if eventDriven {
			seg.ScheduleKind = "event"
			seg.Cron = ""
			seg.MentionMode = "none"
			seg.MentionUserIDs = nil
			out = append(out, seg)
			continue
		}
		// Only the "selected" mode persists an explicit user-ID list; clear it
		// otherwise so a leftover selection can't tag people after switching modes.
		if seg.MentionMode != "selected" {
			seg.MentionUserIDs = nil
		}
		if s.ScheduleKind == "once" {
			if t := parseISO(s.RunAt); t != nil {
				seg.RunAt = t
				seg.NextRunAt = t
			}
		} else if next := nextCronRun(s.Cron, loc); next != nil {
			seg.NextRunAt = next
		}
		out = append(out, seg)
	}
	return out
}

// assertCampaignChannelActive checks that the campaign's Zalo OA channel exists
// and is active, mirroring the guard in engine.prepareCampaignBroadcast so the
// activation path and the send path agree. Returns engine.ErrCampaignChannelNotFound
// or engine.ErrCampaignChannelInactive so callers can map to the same responses.
func assertCampaignChannelActive(channelID, tenantID string, allowPersonal bool) error {
	channelTypes := []string{"zalo_oa"}
	if allowPersonal {
		// Debt notices, product offers and follow-ups may go out through a
		// personal Zalo channel.
		channelTypes = append(channelTypes, "personal_zalo_import")
	}
	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ? AND channel_type IN ?", channelID, tenantID, channelTypes).
		First(&channel).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return engine.ErrCampaignChannelNotFound
		}
		return fmt.Errorf("check campaign channel: %w", err)
	}
	if !channel.IsActive {
		return engine.ErrCampaignChannelInactive
	}
	return nil
}

// validateCampaignBroadcastPersonalForm checks a plain campaign on a
// personal Zalo channel: each group must be synced from that account and
// carry a mã KH, the key the personal Zalo route finds its destination by.
// Zalo OA @tags have no personal Zalo equivalent, so they are cleared.
func validateCampaignBroadcastPersonalForm(c *gin.Context, tenantID string, body *campaignFormBody) bool {
	if body.Offer != nil || body.Debt != nil || body.FollowUp != nil {
		return true
	}
	ctx := c.Request.Context()
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Select("id", "channel_type").
		Where("id = ? AND tenant_id = ?", body.ChannelID, tenantID).Take(&channel).Error; err != nil ||
		channel.ChannelType != "personal_zalo_import" {
		return true
	}
	groupIDs := make([]string, 0, len(body.Segments))
	for i := range body.Segments {
		body.Segments[i].MentionMode, body.Segments[i].MentionUserIds = "none", nil
		groupIDs = append(groupIDs, body.Segments[i].GroupID)
	}
	if len(groupIDs) == 0 {
		return true
	}
	var groups []models.CRMGroup
	if err := db.DB.WithContext(ctx).Select("id", "channel_id", "zalo_group_id").
		Where("tenant_id = ? AND id IN ?", tenantID, groupIDs).Find(&groups).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "broadcast_group_unavailable"})
		return false
	}
	var coded []string
	if err := db.DB.WithContext(ctx).Model(&models.CRMGroupCustomerCode{}).
		Where("tenant_id = ? AND group_id IN ?", tenantID, groupIDs).Distinct().Pluck("group_id", &coded).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "broadcast_group_unavailable"})
		return false
	}
	hasCode := make(map[string]bool, len(coded))
	for _, id := range coded {
		hasCode[id] = true
	}
	valid := make(map[string]bool, len(groups))
	for _, group := range groups {
		valid[group.ID] = group.ChannelID == body.ChannelID && strings.TrimSpace(group.ZaloGroupID) != "" && hasCode[group.ID]
	}
	for _, id := range groupIDs {
		if !valid[id] {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "broadcast_personal_group_unavailable"})
			return false
		}
	}
	return true
}

// reloadCampaignScheduler re-registers campaign segment jobs after a mutation.
func reloadCampaignScheduler() {
	if sched := engine.GetDefaultScheduler(); sched != nil {
		sched.ReloadCampaignJobs()
	}
}

func toCampaignDTO(c *models.Campaign, groupNames map[string]string, sentThisMonth int, followUpState campaignFollowUpState) campaignDTO {
	segs := make([]campaignSegmentDTO, 0, len(c.Segments))
	for _, s := range c.Segments {
		held := 0
		if s.ScheduleKind == "once" {
			held = s.HeldCount // a recurring one asks again by itself
		}
		segs = append(segs, campaignSegmentDTO{
			HeldCount:      held,
			ID:             s.ID,
			GroupID:        s.GroupID,
			GroupName:      groupNames[s.GroupID],
			ScheduleKind:   s.ScheduleKind,
			Cron:           s.Cron,
			RunAt:          isoOrEmpty(s.RunAt),
			NextRunAt:      isoOrEmpty(s.NextRunAt),
			MentionMode:    s.MentionMode,
			MentionUserIds: s.MentionUserIDs,
		})
	}
	return campaignDTO{
		ID:          c.ID,
		Name:        c.Name,
		Description: c.Description,
		ChannelID:   c.ChannelID,
		Status:      c.Status,
		Offer:       c.Offer,
		Debt:        c.Debt,
		FollowUp:    publicFollowUp(c.FollowUp),
		Message: campaignMessageDTO{
			Text:             c.MessageText,
			Link:             c.MessageLink,
			Images:           c.Images(),
			ReminderText:     c.MessageReminderText,
			MentionPlacement: c.MentionPlacement,
			MentionGreeting:  c.MentionGreeting,
		},
		Segments:         segs,
		SentThisMonth:    sentThisMonth,
		PendingFollowUps: followUpState.Pending,
		NextFollowUpAt:   isoOrEmpty(followUpState.Next),
		CreatedAt:        c.CreatedAt.Format(time.RFC3339),
	}
}

func loadGroupNames(tenantID string) map[string]string {
	var groups []models.CRMGroup
	db.DB.Select("id", "name").Where("tenant_id = ?", tenantID).Find(&groups)
	m := make(map[string]string, len(groups))
	for _, g := range groups {
		m[g.ID] = g.Name
	}
	return m
}

// sentThisMonthByCampaign sums successful sends in the current calendar month.
func sentThisMonthByCampaign(tenantID string) map[string]int {
	loc := tenantLocation(tenantID)
	now := time.Now().In(loc)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)

	type row struct {
		CampaignID string
		Total      int
	}
	var rows []row
	db.DB.Model(&models.CampaignRun{}).
		Select("campaign_id, SUM(sent_count) as total").
		Where("tenant_id = ? AND started_at >= ?", tenantID, monthStart).
		Group("campaign_id").Scan(&rows)

	m := make(map[string]int, len(rows))
	for _, r := range rows {
		m[r.CampaignID] = r.Total
	}
	return m
}

func recentRows(campaigns []models.Campaign, runs []models.CampaignRun) []gin.H {
	sentByCampaign := map[string]int{}
	failByCampaign := map[string]int{}
	lastByCampaign := map[string]time.Time{}
	for _, r := range runs {
		sentByCampaign[r.CampaignID] += r.SentCount
		failByCampaign[r.CampaignID] += r.FailCount
		if r.StartedAt.After(lastByCampaign[r.CampaignID]) {
			lastByCampaign[r.CampaignID] = r.StartedAt
		}
	}

	limit := len(campaigns)
	if limit > 5 {
		limit = 5
	}
	out := make([]gin.H, 0, limit)
	for i := 0; i < limit; i++ {
		c := campaigns[i]
		var lastRunAt interface{}
		if t, ok := lastByCampaign[c.ID]; ok {
			lastRunAt = t.Format(time.RFC3339)
		}
		out = append(out, gin.H{
			"id":        c.ID,
			"name":      c.Name,
			"status":    c.Status,
			"sent":      sentByCampaign[c.ID],
			"fail":      failByCampaign[c.ID],
			"lastRunAt": lastRunAt,
		})
	}
	return out
}

func countUpcomingRuns(campaigns []models.Campaign) int {
	now := time.Now()
	count := 0
	for _, c := range campaigns {
		if c.Status != "active" {
			continue
		}
		for _, s := range c.Segments {
			if s.NextRunAt != nil && s.NextRunAt.After(now) {
				count++
			}
		}
	}
	return count
}

func buildByDay(start, end time.Time, loc *time.Location, perDay map[string]int) []gin.H {
	days := []time.Time{}
	cur := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	last := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, loc)
	// A longer range keeps its newest days.
	if first := last.AddDate(0, 0, 1-maxChartDays); cur.Before(first) {
		cur = first
	}
	for !cur.After(last) {
		days = append(days, cur)
		cur = cur.AddDate(0, 0, 1)
	}
	out := make([]gin.H, 0, len(days))
	for _, d := range days {
		key := d.Format("2006-01-02")
		out = append(out, gin.H{"date": key, "sent": perDay[key]})
	}
	return out
}

func latestRunAt(runs []models.CampaignRun) interface{} {
	if len(runs) == 0 {
		return nil
	}
	latest := runs[0].StartedAt
	for _, r := range runs[1:] {
		if r.StartedAt.After(latest) {
			latest = r.StartedAt
		}
	}
	return latest.Format(time.RFC3339)
}

func emptyStats() gin.H {
	return gin.H{
		"campaignsThisMonth":    0,
		"messagesSentThisMonth": 0,
		"successRate":           0,
		"upcomingRuns":          0,
		"byDay":                 []gin.H{},
		"recent":                []gin.H{},
	}
}

// nextCronRun computes the next fire time for a 5-field cron expression in loc.
func nextCronRun(expr string, loc *time.Location) *time.Time {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil
	}
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	sched, err := parser.Parse(expr)
	if err != nil {
		return nil
	}
	next := sched.Next(time.Now().In(loc))
	if next.IsZero() {
		return nil
	}
	return &next
}

func parseISO(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	return nil
}

func isoOrEmpty(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// parseDateRange turns YYYY-MM-DD bounds into [start 00:00, end 23:59:59] in loc.
// Falls back to the trailing 14 days when inputs are missing/invalid.
func parseDateRange(from, to string, loc *time.Location) (time.Time, time.Time) {
	now := time.Now().In(loc)
	end := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, loc)
	start := end.AddDate(0, 0, -13)

	if t, err := time.ParseInLocation("2006-01-02", to, loc); err == nil {
		end = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, loc)
	}
	if t, err := time.ParseInLocation("2006-01-02", from, loc); err == nil {
		start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	}
	if start.After(end) {
		start = end.AddDate(0, 0, -13)
	}
	return start, end
}

// tenantLocation resolves the tenant timezone from app settings (default ICT).
func tenantLocation(tenantID string) *time.Location {
	var setting models.AppSetting
	tz := "Asia/Ho_Chi_Minh"
	if err := db.DB.Where("tenant_id = ? AND setting_key = 'timezone'", tenantID).First(&setting).Error; err == nil && setting.ValuePlain != "" {
		tz = setting.ValuePlain
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	return time.UTC
}
