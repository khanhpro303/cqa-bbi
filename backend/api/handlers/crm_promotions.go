package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/promotions"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const PromotionJobType = "b2b_promotion_sync"
const promotionSchedule = "*/10 * * * *"
const promotionJobManagedMessage = "Quản lý tác vụ này tại CRM → Khách hàng → Khuyến mãi B2B."

var promotionService *promotions.Service

// SetPromotionService wires the same tenant catalog into CRM, jobs and AI at startup.
func SetPromotionService(service *promotions.Service) { promotionService = service }

func promotionJobID(tenantID string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(PromotionJobType+"/"+tenantID)).String()
}

// EnsureCRMPromotionJob starts discovery for a newly configured workspace while
// retaining the schedule selected by an operator for an existing job.
func EnsureCRMPromotionJob(ctx context.Context, tenantID string) error {
	if !promotionService.ConfiguredFor(tenantID) {
		return nil
	}
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return seedPromotionJob(tx, tenantID)
	})
}

func seedPromotionJob(tx *gorm.DB, tenantID string) error {
	now := time.Now()
	job := models.Job{
		ID: promotionJobID(tenantID), TenantID: tenantID, Name: "Đồng bộ khuyến mãi B2B", JobType: PromotionJobType,
		Description:     "Phát hiện chương trình từ CDP và cập nhật khuyến mãi đã duyệt cho đại lý.",
		InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]", OutputSchedule: "instant",
		ScheduleType: "cron", ScheduleCron: promotionSchedule, IsActive: true, CreatedAt: now, UpdatedAt: now,
	}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job)
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	return tx.Model(&job).Update("notify_on_error", false).Error
}

type promotionJobStatus struct {
	ID            string     `json:"id"`
	IsActive      bool       `json:"is_active"`
	LastRunStatus string     `json:"last_run_status"`
	LastRunAt     *time.Time `json:"last_run_at"`
}

func loadPromotionJob(ctx context.Context, tenantID string) (*promotionJobStatus, error) {
	var job promotionJobStatus
	err := db.DB.WithContext(ctx).Model(&models.Job{}).Where("id = ? AND tenant_id = ? AND job_type = ?", promotionJobID(tenantID), tenantID, PromotionJobType).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &job, err
}

func ListCRMPromotions(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	if promotionService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	request := promotions.LookupRequest{
		CustomerCode:   leadingCustomerCode(c.Query("customer_code")),
		Search:         strings.TrimSpace(c.Query("search")),
		IncludeStale:   true,
		IncludePending: middleware.IsTenantManager(c),
	}
	if len(request.CustomerCode) > 100 || len(request.Search) > 300 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_filter"})
		return
	}
	catalog, err := promotionService.Lookup(ctx, tenantID, request)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	// Staff without CRM management permissions need audience type, never the
	// complete list of configured customer codes for every promotion.
	for i := range catalog.Programs {
		if audience := catalog.Programs[i].Audience; audience != nil {
			displayAudience := *audience
			displayAudience.CustomerCodes = nil
			catalog.Programs[i].Audience = &displayAudience
		}
	}
	job, err := loadPromotionJob(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	c.JSON(http.StatusOK, struct {
		promotions.Catalog
		Job *promotionJobStatus `json:"job,omitempty"`
	}{Catalog: catalog, Job: job})
}

func GetCRMPromotionConfig(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	if promotionService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	approvals, revision, err := promotionService.Approvals(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	job, err := loadPromotionJob(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	botAccess, err := loadPromotionBotAccess(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotion_bot_access_unavailable"})
		return
	}
	if approvals == nil {
		approvals = []promotions.Approval{}
	}
	c.JSON(http.StatusOK, gin.H{"configured": promotionService.ConfiguredFor(tenantID), "approvals": approvals,
		"approval_revision": revision, "job": job, "bot_access": botAccess})
}

func SaveCRMPromotionConfig(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	if promotionService == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	var req struct {
		Approvals        *[]promotions.Approval `json:"approvals" binding:"required"`
		ScheduleEnabled  *bool                  `json:"schedule_enabled"`
		ApprovalRevision *uint64                `json:"approval_revision"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body", "message": "Cấu hình khuyến mãi không hợp lệ."})
		return
	}
	if req.ScheduleEnabled != nil && *req.ScheduleEnabled && !promotionService.ConfiguredFor(tenantID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "source_not_configured", "message": "Cần kết nối CDP chỉ đọc để bật lịch."})
		return
	}
	id := promotionJobID(tenantID)
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := promotionService.WithDB(tx).SaveApprovals(ctx, tenantID, *req.Approvals, req.ApprovalRevision); err != nil {
			if !errors.Is(err, promotions.ErrSourceUnavailable) || req.ScheduleEnabled == nil || *req.ScheduleEnabled || len(*req.Approvals) != 0 {
				return err
			}
			// An existing job can be turned off after the source is unbound.
			result := tx.Model(&models.Job{}).Where("id = ? AND tenant_id = ? AND job_type = ?", id, tenantID, PromotionJobType).
				Update("is_active", false)
			if result.Error == nil && result.RowsAffected == 0 {
				return err
			}
			return result.Error
		}
		if err := seedPromotionJob(tx, tenantID); err != nil || req.ScheduleEnabled == nil {
			return err
		}
		// Use a map because GORM omits false bool values with model defaults.
		return tx.Model(&models.Job{}).Where("id = ? AND tenant_id = ? AND job_type = ?", id, tenantID, PromotionJobType).
			Updates(map[string]any{"is_active": *req.ScheduleEnabled, "notify_on_error": false}).Error
	})
	if errors.Is(err, promotions.ErrSourceUnavailable) {
		c.JSON(http.StatusForbidden, gin.H{"error": "source_not_configured", "message": "Kết nối CDP chưa được gán cho workspace này."})
		return
	}
	if errors.Is(err, promotions.ErrApprovalRevisionConflict) {
		c.JSON(http.StatusConflict, gin.H{"error": "approvals_changed", "message": "Danh sách duyệt đã thay đổi. Vui lòng tải lại cấu hình."})
		return
	}
	if errors.Is(err, promotions.ErrProgramNotDiscovered) {
		c.JSON(http.StatusConflict, gin.H{"error": "promotion_not_discovered", "message": "Cần đồng bộ chương trình từ CDP trước khi duyệt."})
		return
	}
	if errors.Is(err, promotions.ErrInvalidApprovals) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_approvals", "message": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	if scheduler := engine.GetDefaultScheduler(); scheduler != nil {
		scheduler.ReloadJobs()
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm.promotions.configure", "job", id, "Cập nhật cấu hình khuyến mãi B2B", "", c.ClientIP())
	GetCRMPromotionConfig(c)
}

func RefreshCRMPromotions(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	if promotionService == nil || !promotionService.ConfiguredFor(tenantID) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "source_not_configured", "message": "Chưa cấu hình kết nối CDP chỉ đọc."})
		return
	}
	var job models.Job
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND job_type = ?", promotionJobID(tenantID), tenantID, PromotionJobType).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = EnsureCRMPromotionJob(ctx, tenantID)
		if err == nil {
			err = db.DB.WithContext(ctx).First(&job, "id = ? AND tenant_id = ? AND job_type = ?", promotionJobID(tenantID), tenantID, PromotionJobType).Error
			if scheduler := engine.GetDefaultScheduler(); err == nil && scheduler != nil {
				scheduler.ReloadJobs()
			}
		}
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	_, count, err := syncPromotionJob(ctx, job)
	if errors.Is(err, promotions.ErrRunning) {
		c.JSON(http.StatusConflict, gin.H{"error": "running", "message": "Đang có lượt đồng bộ khuyến mãi."})
		return
	}
	if errors.Is(err, promotions.ErrApprovalsChanged) {
		c.JSON(http.StatusConflict, gin.H{"error": "approvals_changed", "message": "Phạm vi đã thay đổi trong lúc đồng bộ. Vui lòng chạy lại."})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "sync_failed", "message": "Chưa thể đồng bộ khuyến mãi. Xem trạng thái kết nối và thử lại."})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm.promotions.sync", "job", job.ID, "Đồng bộ khuyến mãi B2B", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"job_id": job.ID, "program_count": count})
}

func RunPromotionJob(ctx context.Context, job models.Job) (*models.JobRun, error) {
	run, _, err := syncPromotionJob(ctx, job)
	if errors.Is(err, promotions.ErrRunning) {
		return nil, nil
	}
	return run, err
}

func syncPromotionJob(ctx context.Context, job models.Job) (*models.JobRun, int, error) {
	if promotionService == nil || !promotionService.ConfiguredFor(job.TenantID) {
		return nil, 0, errors.New("CDP promotion source is not configured")
	}
	started := time.Now()
	count, refreshErr := promotionService.Refresh(ctx, job.TenantID)
	if errors.Is(refreshErr, promotions.ErrRunning) {
		return nil, 0, refreshErr
	}
	finished := time.Now()
	message := fmt.Sprintf("Đã đọc %d chương trình từ CDP.", count)
	run := models.JobRun{
		ID: uuid.NewString(), JobID: job.ID, TenantID: job.TenantID, StartedAt: started,
		FinishedAt: &finished, Status: "success", CreatedAt: started,
	}
	if refreshErr != nil {
		run.Status = "error"
		message = "Chưa thể đồng bộ khuyến mãi từ nguồn CDP."
		run.ErrorMessage = message
	}
	summaryFields := map[string]any{"message": message}
	if refreshErr == nil {
		summaryFields["program_count"] = count
	}
	summary, _ := json.Marshal(summaryFields)
	run.Summary = string(summary)
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := db.DB.WithContext(writeCtx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&run).Error; err != nil {
			return err
		}
		return tx.Model(&models.Job{}).Where("id = ? AND tenant_id = ?", job.ID, job.TenantID).
			Where("last_run_at IS NULL OR last_run_at <= ?", started).
			Updates(map[string]any{"last_run_at": started, "last_run_status": run.Status}).Error
	})
	if err != nil {
		return nil, count, err
	}
	return &run, count, refreshErr
}
