package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/recommend"
	"github.com/vietbui/chat-quality-agent/tenantpath"
	"github.com/vietbui/chat-quality-agent/worksuggest"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CreateTenantRequest struct {
	Name string `json:"name" binding:"required,min=2,max=255"`
	Slug string `json:"slug" binding:"required,min=2,max=100"`
}

type TenantResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
	// Path is the first segment of the company's page addresses.
	Path          string `json:"path"`
	ChannelsCount int64  `json:"channels_count"`
	JobsCount     int64  `json:"jobs_count"`
	// The tenant list carries the banner photos its cards show.
	Banners        []TenantBanner `json:"banners,omitempty"`
	CanEditBanners bool           `json:"can_edit_banners,omitempty"`
}

var slugRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`)

func ListTenants(c *gin.Context) {
	userID := middleware.GetUserID(c)

	var userTenants []models.UserTenant
	if err := db.DB.Where("user_id = ?", userID).Find(&userTenants).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "fetch_tenants_failed"})
		return
	}

	tenantIDs := make([]string, len(userTenants))
	canEditBanners := make(map[string]bool, len(userTenants))
	for i, ut := range userTenants {
		tenantIDs[i] = ut.TenantID
		canEditBanners[ut.TenantID] = models.HasMemberPermission(ut.Role, ut.Permissions, models.PermSettings, "w")
	}

	if len(tenantIDs) == 0 {
		c.JSON(http.StatusOK, []TenantResponse{})
		return
	}

	var tenants []models.Tenant
	db.DB.Where("id IN ?", tenantIDs).Find(&tenants)

	banners, err := loadTenantBanners(db.DB, tenantIDs...)
	if err != nil {
		log.Printf("list tenants: banners unavailable: %v", err)
	}

	results := make([]TenantResponse, len(tenants))
	for i, t := range tenants {
		var channelsCount, jobsCount int64
		db.DB.Model(&models.Channel{}).Where("tenant_id = ?", t.ID).Count(&channelsCount)
		db.DB.Model(&models.Job{}).Where("tenant_id = ?", t.ID).Count(&jobsCount)
		results[i] = TenantResponse{
			ID:             t.ID,
			Name:           t.Name,
			Slug:           t.Slug,
			Path:           tenantpath.Of(t),
			ChannelsCount:  channelsCount,
			JobsCount:      jobsCount,
			Banners:        banners[t.ID],
			CanEditBanners: canEditBanners[t.ID],
		}
	}

	c.JSON(http.StatusOK, results)
}

func CreateTenant(c *gin.Context) {
	var req CreateTenantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	if !slugRegex.MatchString(req.Slug) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_slug", "details": "slug must be lowercase alphanumeric with hyphens"})
		return
	}

	if !tenantpath.Usable(req.Slug) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "slug_reserved", "details": "slug is already an address of the app"})
		return
	}

	// Check slug uniqueness
	var count int64
	db.DB.Model(&models.Tenant{}).Where("slug = ?", req.Slug).Count(&count)
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "slug_already_exists"})
		return
	}

	now := time.Now()
	tenant := models.Tenant{
		ID:        pkg.NewUUID(),
		Name:      req.Name,
		Slug:      req.Slug,
		Settings:  "{}",
		CreatedAt: now,
		UpdatedAt: now,
	}

	err := db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&tenant).Error; err != nil {
			return err
		}
		return agentswitch.Set(tx, tenant.ID, false)
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "create_tenant_failed"})
		return
	}

	// Add creator as owner
	userID := middleware.GetUserID(c)
	ut := models.UserTenant{
		UserID:   userID,
		TenantID: tenant.ID,
		Role:     "owner",
	}
	db.DB.Create(&ut)

	c.JSON(http.StatusCreated, TenantResponse{
		ID:   tenant.ID,
		Name: tenant.Name,
		Slug: tenant.Slug,
		Path: tenantpath.Of(tenant),
	})
}

func GetTenant(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var tenant models.Tenant
	if err := db.DB.First(&tenant, "id = ?", tenantID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "tenant_not_found"})
		return
	}

	var channelsCount, jobsCount int64
	db.DB.Model(&models.Channel{}).Where("tenant_id = ?", tenantID).Count(&channelsCount)
	db.DB.Model(&models.Job{}).Where("tenant_id = ?", tenantID).Count(&jobsCount)

	c.JSON(http.StatusOK, TenantResponse{
		ID:            tenant.ID,
		Name:          tenant.Name,
		Slug:          tenant.Slug,
		Path:          tenantpath.Of(tenant),
		ChannelsCount: channelsCount,
		JobsCount:     jobsCount,
	})
}

func UpdateTenant(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		Name string `json:"name" binding:"required,min=2,max=255"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	result := db.DB.Model(&models.Tenant{}).Where("id = ?", tenantID).Updates(map[string]interface{}{
		"name":       req.Name,
		"updated_at": time.Now(),
	})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update_tenant_failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "updated"})
}

func DeleteTenant(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant_delete_failed"})
		return
	}
	release, err := recommend.LockTenantDeletion(c.Request.Context(), tenantID)
	if errors.Is(err, recommend.ErrRunning) {
		c.JSON(http.StatusConflict, gin.H{"error": "recommend_refresh_running", "message": "Tenant đang làm mới dữ liệu gợi ý. Hãy thử lại sau khi job kết thúc."})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant_delete_failed"})
		return
	}
	defer release()
	var convIDs []string
	var endDriveAccess func(context.Context)
	err = db.DB.Transaction(func(tx *gorm.DB) error {
		// Lock the tenant first. Writers (work updates, board moves) take it
		// in share mode before their rows; locking it last, after deleting
		// those rows, could deadlock with them.
		var tenant models.Tenant
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
			return err
		}
		channelIDs, err := tenantJourneyChannelIDs(tx, tenantID)
		if err != nil {
			return err
		}
		for _, channelID := range channelIDs {
			if err := eraseChannelJourneySubjects(tx, tenantID, channelID, "cqa_tenant_delete"); err != nil {
				return err
			}
		}
		if err := tx.Where("tenant_id = ?", tenantID).Delete(&models.MessengerIntakeAttribution{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Conversation{}).Where("tenant_id = ?", tenantID).Pluck("id", &convIDs).Error; err != nil {
			return err
		}
		if len(convIDs) > 0 {
			if err := tx.Where("conversation_id IN ?", convIDs).Delete(&models.Message{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("tenant_id = ?", tenantID).Delete(&models.Conversation{}).Error; err != nil {
			return err
		}
		var runIDs []string
		if err := tx.Model(&models.JobRun{}).Where("tenant_id = ?", tenantID).Pluck("id", &runIDs).Error; err != nil {
			return err
		}
		if len(runIDs) > 0 {
			if err := tx.Where("job_run_id IN ?", runIDs).Delete(&models.JobResult{}).Error; err != nil {
				return err
			}
		}
		// The recommender's per-customer data (purchases, cycles, profiles)
		// and its derived tables.
		for _, model := range []interface{}{&models.CustomerPurchase{}, &models.CustomerTasteProfile{}, &models.CustomerRepurchase{}, &models.RecCobuy{}, &models.RecLineStat{}, &models.RecSKUVector{}, &models.CustomerAISummary{}} {
			if err := tx.Where("tenant_id = ?", tenantID).Delete(model).Error; err != nil {
				return err
			}
		}
		managedCases := tx.Model(&models.ManagedInternalWork{}).Select("case_id").Where("tenant_id = ?", tenantID)
		if err := tx.Where("tenant_id = ? AND case_id IN (?)", tenantID, managedCases).Delete(&models.CustomerCaseEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND case_kind = ? AND work_source = ?", tenantID, casework.Kind, casework.ManagedWorkSource).
			Delete(&models.CustomerCase{}).Error; err != nil {
			return err
		}
		for _, model := range []any{
			&models.DongNghiepSession{}, &models.InternalWorkReminderDelivery{}, &models.InternalWorkReminderSchedule{},
			&models.InternalWorkManagerReport{}, &models.InternalWorkNotice{}, &models.CustomerEmail{},
			&models.ManagedInternalWork{}, &models.InternalWorkDeadline{}, &models.InternalWorkBatch{},
			&models.InternalWorkAssignmentGrant{}, &models.InternalWorkStaffProfile{},
			&models.InternalWorkBoardRank{}, &models.InternalWorkBoardList{},
		} {
			if err := tx.Where("tenant_id = ?", tenantID).Delete(model).Error; err != nil {
				return err
			}
		}
		// Agent runs: recorded sessions and browser tasks, with their steps.
		for _, model := range []any{
			&models.AgentSessionEvent{}, &models.AgentSessionLink{}, &models.AgentSession{}, &models.AgentSetup{},
			&models.BrowserTaskLog{}, &models.BrowserTaskStep{}, &models.BrowserTask{}, &models.BrowserLogin{},
			&models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTaskFileReading{}, &models.AgentTask{},
			&models.AgentTaskNotice{}, &models.AgentTaskChat{}, &models.AssistantChat{}, &models.AssistantSchedule{},
			&models.AppChatFile{}, &models.AppChatFileReading{}, &models.AppChatTask{},
			&models.AppChatAction{}, &models.AppChatMessage{}, &models.AppChat{},
			&models.AppChatTelegram{}, &models.AppChatTelegramItem{}, &models.InboxOutgoing{}, &models.InboxRead{},
		} {
			if err := tx.Where("tenant_id = ?", tenantID).Delete(model).Error; err != nil {
				return err
			}
		}
		for _, model := range worksuggest.Models() {
			if err := tx.Where("tenant_id = ?", tenantID).Delete(model).Error; err != nil {
				return err
			}
		}
		for _, model := range []interface{}{&models.JobRun{}, &models.AIUsageLog{}, &models.AIProviderStatus{}, &models.NotificationLog{}, &models.ActivityLog{}, &models.Job{}, &models.AppSetting{}, &models.Channel{}, &models.UserTenant{}, &models.InternalWorkAttachment{}} {
			if err := tx.Where("tenant_id = ?", tenantID).Delete(model).Error; err != nil {
				return err
			}
		}
		// The Drive folder is disconnected, so its copies are purged like those
		// of any other, after the grace period.
		if endDriveAccess, err = drivekb.New(cfg).DeleteTenant(tx, tenantID); err != nil {
			return err
		}
		return tx.Where("id = ?", tenantID).Delete(&models.Tenant{}).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant_delete_failed"})
		return
	}
	endDriveAccess(c.Request.Context())
	if sched := engine.GetDefaultScheduler(); sched != nil {
		sched.ReloadJobs()
	}
	_ = os.RemoveAll(filepath.Join("/var/lib/cqa/files", tenantID))
	_ = casework.RemoveTenantAttachmentArchive(tenantID)

	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}
