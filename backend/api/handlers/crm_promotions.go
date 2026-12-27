package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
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

const (
	PromotionJobType          = "b2b_promotion_sync"
	WebDealerPromotionJobType = "web_dealer_promotion_sync"
)
const promotionSchedule = "*/10 * * * *"
const promotionJobManagedMessage = "Quản lý tác vụ này tại CRM → Khuyến mãi B2B."

var promotionService, webDealerPromotionService *promotions.Service

// SetPromotionService wires the same tenant catalog into CRM, jobs and AI at startup.
func SetPromotionService(service *promotions.Service) { promotionService = service }

func SetWebDealerPromotionService(service *promotions.Service) { webDealerPromotionService = service }

type promotionJobSource struct {
	source, jobType, label, jobName, description string
	service                                      *promotions.Service
}

func promotionSourceForJob(jobType string) promotionJobSource {
	if jobType == WebDealerPromotionJobType {
		return promotionJobSource{promotions.SourceWebDealer, jobType, "Web Dealer", "Đồng bộ khuyến mãi Web Dealer",
			"Web đại lý (WordPress): lấy thể lệ và phạm vi đại lý, bot dùng để tư vấn mà không cần duyệt trong CRM.", webDealerPromotionService}
	}
	return promotionJobSource{promotions.SourceMiniApp, PromotionJobType, "CDP", "Đồng bộ khuyến mãi Mini App",
		"Mini App (CDP): lấy chương trình khuyến mãi, cần duyệt trong CRM thì bot mới dùng để tư vấn.", promotionService}
}

func requestedPromotionSource(c *gin.Context) (promotionJobSource, bool) {
	switch c.Query("source") {
	case "", promotions.SourceMiniApp:
		return promotionSourceForJob(PromotionJobType), true
	case promotions.SourceWebDealer:
		return promotionSourceForJob(WebDealerPromotionJobType), true
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_source", "message": "Nguồn khuyến mãi không hợp lệ."})
		return promotionJobSource{}, false
	}
}

func hasPromotionSource(tenantID string) bool {
	return promotionService.ConfiguredFor(tenantID) || webDealerPromotionService.ConfiguredFor(tenantID)
}

func isPromotionJob(jobType string) bool {
	return jobType == PromotionJobType || jobType == WebDealerPromotionJobType
}

func (s promotionJobSource) id(tenantID string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(s.jobType+"/"+tenantID)).String()
}

func promotionJobID(tenantID string) string {
	return promotionSourceForJob(PromotionJobType).id(tenantID)
}

// EnsureCRMPromotionJob starts discovery for a newly configured workspace. An
// existing job keeps the schedule selected by an operator and takes the current
// name and description, which only this file defines.
func EnsureCRMPromotionJob(ctx context.Context, tenantID string) error {
	return ensurePromotionJob(ctx, tenantID, promotionSourceForJob(PromotionJobType))
}

func EnsureCRMWebDealerPromotionJob(ctx context.Context, tenantID string) error {
	return ensurePromotionJob(ctx, tenantID, promotionSourceForJob(WebDealerPromotionJobType))
}

func ensurePromotionJob(ctx context.Context, tenantID string, source promotionJobSource) error {
	if !source.service.ConfiguredFor(tenantID) {
		return nil
	}
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := seedPromotionJob(tx, tenantID, source); err != nil {
			return err
		}
		return tx.Model(&models.Job{}).Where("id = ? AND tenant_id = ? AND job_type = ?", source.id(tenantID), tenantID, source.jobType).
			UpdateColumns(map[string]any{"name": source.jobName, "description": source.description}).Error
	})
}

func seedPromotionJob(tx *gorm.DB, tenantID string, source promotionJobSource) error {
	now := time.Now()
	job := models.Job{
		ID: source.id(tenantID), TenantID: tenantID, Name: source.jobName, JobType: source.jobType,
		Description:     source.description,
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

func loadPromotionJob(ctx context.Context, tenantID string, source promotionJobSource) (*promotionJobStatus, error) {
	var job promotionJobStatus
	err := db.DB.WithContext(ctx).Model(&models.Job{}).Where("id = ? AND tenant_id = ? AND job_type = ?", source.id(tenantID), tenantID, source.jobType).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &job, err
}

func ListCRMPromotions(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	source, ok := requestedPromotionSource(c)
	if !ok {
		return
	}
	if source.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	request := promotions.LookupRequest{
		CustomerCode:    leadingCustomerCode(c.Query("customer_code")),
		Search:          strings.TrimSpace(c.Query("search")),
		IncludeStale:    true,
		IncludePending:  source.source == promotions.SourceMiniApp && middleware.IsTenantManager(c),
		IncludeUpcoming: source.source == promotions.SourceWebDealer,
	}
	if len(request.CustomerCode) > 100 || len(request.Search) > 300 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_filter"})
		return
	}
	catalog, err := source.service.Lookup(ctx, tenantID, request)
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
	job, err := loadPromotionJob(ctx, tenantID, source)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	products, err := crmPromotionProducts(ctx, tenantID, catalog)
	if err != nil {
		log.Printf("[crm-promotions] load cached products for tenant %s: %v", tenantID, err)
	}
	c.JSON(http.StatusOK, struct {
		promotions.Catalog
		Job      *promotionJobStatus            `json:"job,omitempty"`
		Products map[string]crmPromotionProduct `json:"products,omitempty"`
	}{Catalog: catalog, Job: job, Products: products})
}

type crmPromotionProduct struct {
	Name          string  `json:"name,omitempty"`
	ImageURL      string  `json:"image_url,omitempty"`
	RetailPrice   float64 `json:"retail_price,omitempty"`
	ParentCode    string  `json:"parent_code,omitempty"`
	ParentWebName string  `json:"parent_web_name,omitempty"`
}

func crmPromotionProducts(ctx context.Context, tenantID string, catalog promotions.Catalog) (map[string]crmPromotionProduct, error) {
	seen := make(map[string]bool)
	var skus []string
	addSKU := func(raw string) {
		sku := strings.ToUpper(strings.TrimSpace(raw))
		if sku != "" && !seen[sku] {
			seen[sku] = true
			skus = append(skus, sku)
		}
	}
	for _, programs := range [][]promotions.Program{catalog.Programs, catalog.PendingPrograms} {
		for _, program := range programs {
			for _, condition := range program.Conditions {
				for _, group := range [][]string{condition.BuySKUs, condition.GiftSKUs, condition.DiscountSKUs} {
					for _, sku := range group {
						addSKU(sku)
					}
				}
				for _, slot := range condition.BuySlots {
					for _, sku := range slot {
						addSKU(sku)
					}
				}
				for sku := range condition.DiscountPercentBySKU {
					addSKU(sku)
				}
			}
		}
	}
	products := make(map[string]crmPromotionProduct)
	webNames := make(map[string]string)
	slices.Sort(skus)
	for batch := range slices.Chunk(skus, 200) {
		var rows []models.CachedProduct
		if err := db.DB.WithContext(ctx).Select("ma", "ma_cha", "ten", "ten_dong_bo_web", "link_anh", "don_gia_ban").
			Where("tenant_id = ? AND ma IN ?", tenantID, batch).Order("ma, updated_at DESC, id").Find(&rows).Error; err != nil {
			return products, err
		}
		for _, row := range rows {
			sku := strings.ToUpper(strings.TrimSpace(row.MA))
			if !seen[sku] {
				continue
			}
			product := products[sku]
			if product.Name == "" {
				product.Name = strings.TrimSpace(row.TEN)
				if product.Name == "" {
					product.Name = strings.TrimSpace(row.TEN_DONG_BO_WEB)
				}
			}
			if product.ImageURL == "" {
				product.ImageURL = strings.TrimSpace(row.LINK_ANH)
			}
			if product.RetailPrice == 0 && row.DON_GIA_BAN > 0 {
				product.RetailPrice = row.DON_GIA_BAN
			}
			if product.ParentCode == "" {
				product.ParentCode = strings.ToUpper(strings.TrimSpace(row.MA_CHA))
			}
			if webNames[sku] == "" {
				webNames[sku] = strings.TrimSpace(row.TEN_DONG_BO_WEB)
			}
			products[sku] = product
		}
	}
	return products, fillCRMPromotionParentNames(ctx, tenantID, skus, products, webNames)
}

func fillCRMPromotionParentNames(ctx context.Context, tenantID string, skus []string, products map[string]crmPromotionProduct, webNames map[string]string) error {
	fallbackNames := make(map[string]string)
	var parentCodes []string
	for _, sku := range skus {
		parent := products[sku].ParentCode
		if parent == "" || webNames[parent] != "" {
			continue
		}
		if fallback, seen := fallbackNames[parent]; !seen || fallback == "" {
			if !seen {
				parentCodes = append(parentCodes, parent)
			}
			fallbackNames[parent] = webNames[sku]
		}
	}
	var lookupErr error
	for batch := range slices.Chunk(parentCodes, 200) {
		var rows []models.CachedProduct
		lookupErr = db.DB.WithContext(ctx).Select("ma", "ten_dong_bo_web").
			Where("tenant_id = ? AND ma IN ? AND TRIM(ten_dong_bo_web) <> ''", tenantID, batch).
			Order("ma, updated_at DESC, id").Find(&rows).Error
		if lookupErr != nil {
			break
		}
		for _, row := range rows {
			code := strings.ToUpper(strings.TrimSpace(row.MA))
			if _, requested := fallbackNames[code]; requested && webNames[code] == "" {
				webNames[code] = strings.TrimSpace(row.TEN_DONG_BO_WEB)
			}
		}
	}
	for sku, product := range products {
		parent := product.ParentCode
		if parent == "" {
			parent = sku
		}
		product.ParentWebName = webNames[parent]
		if product.ParentWebName == "" {
			product.ParentWebName = fallbackNames[parent]
		}
		products[sku] = product
	}
	return lookupErr
}

func GetCRMPromotionConfig(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	source, ok := requestedPromotionSource(c)
	if !ok {
		return
	}
	if source.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	approvals := []promotions.Approval{}
	var revision uint64
	if source.source == promotions.SourceMiniApp {
		var err error
		approvals, revision, err = source.service.Approvals(ctx, tenantID)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
			return
		}
	}
	job, err := loadPromotionJob(ctx, tenantID, source)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	if approvals == nil {
		approvals = []promotions.Approval{}
	}
	c.JSON(http.StatusOK, gin.H{"source": source.source, "configured": source.service.ConfiguredFor(tenantID), "approvals": approvals,
		"approval_revision": revision, "job": job})
}

func SaveCRMPromotionConfig(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	source, ok := requestedPromotionSource(c)
	if !ok {
		return
	}
	if source.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "promotions_unavailable"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	var req struct {
		Approvals        *[]promotions.Approval `json:"approvals"`
		ScheduleEnabled  *bool                  `json:"schedule_enabled"`
		ApprovalRevision *uint64                `json:"approval_revision"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (source.source == promotions.SourceMiniApp && req.Approvals == nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body", "message": "Cấu hình khuyến mãi không hợp lệ."})
		return
	}
	if source.source == promotions.SourceWebDealer && (req.ScheduleEnabled == nil || (req.Approvals != nil && len(*req.Approvals) > 0)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body", "message": "Phạm vi Web Dealer được quản lý trên WordPress. Chọn bật hoặc tắt lịch đồng bộ."})
		return
	}
	configured := source.service.ConfiguredFor(tenantID)
	if req.ScheduleEnabled != nil && *req.ScheduleEnabled && !configured {
		c.JSON(http.StatusBadRequest, gin.H{"error": "source_not_configured", "message": "Cần kết nối " + source.label + " chỉ đọc để bật lịch."})
		return
	}
	id := source.id(tenantID)
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job := tx.Model(&models.Job{}).Where("id = ? AND tenant_id = ? AND job_type = ?", id, tenantID, source.jobType)
		var approvalErr error
		if source.source == promotions.SourceMiniApp {
			approvalErr = source.service.WithDB(tx).SaveApprovals(ctx, tenantID, *req.Approvals, req.ApprovalRevision)
		} else if !configured {
			approvalErr = promotions.ErrSourceUnavailable
		}
		if approvalErr != nil {
			if !errors.Is(approvalErr, promotions.ErrSourceUnavailable) || req.ScheduleEnabled == nil || *req.ScheduleEnabled || (req.Approvals != nil && len(*req.Approvals) != 0) {
				return approvalErr
			}
			// An existing job can be turned off after the source is unbound.
			result := job.Update("is_active", false)
			if result.Error == nil && result.RowsAffected == 0 {
				return approvalErr
			}
			return result.Error
		}
		if err := seedPromotionJob(tx, tenantID, source); err != nil || req.ScheduleEnabled == nil {
			return err
		}
		// Use a map because GORM omits false bool values with model defaults.
		return job.Updates(map[string]any{"is_active": *req.ScheduleEnabled, "notify_on_error": false}).Error
	})
	if errors.Is(err, promotions.ErrSourceUnavailable) {
		c.JSON(http.StatusForbidden, gin.H{"error": "source_not_configured", "message": "Kết nối " + source.label + " chưa được gán cho workspace này."})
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
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm.promotions.configure", "job", id, "Cập nhật cấu hình khuyến mãi "+source.label, "", c.ClientIP())
	GetCRMPromotionConfig(c)
}

func RefreshCRMPromotions(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	source, ok := requestedPromotionSource(c)
	if !ok {
		return
	}
	if !source.service.ConfiguredFor(tenantID) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "source_not_configured", "message": "Chưa cấu hình kết nối " + source.label + " chỉ đọc."})
		return
	}
	var job models.Job
	jobID := source.id(tenantID)
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND job_type = ?", jobID, tenantID, source.jobType).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = ensurePromotionJob(ctx, tenantID, source)
		if err == nil {
			err = db.DB.WithContext(ctx).First(&job, "id = ? AND tenant_id = ? AND job_type = ?", jobID, tenantID, source.jobType).Error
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
	if errors.Is(err, promotions.ErrWebDealerNotReady) {
		c.JSON(http.StatusConflict, gin.H{"error": "source_not_ready", "message": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "sync_failed", "message": "Chưa thể đồng bộ khuyến mãi. Xem trạng thái kết nối và thử lại."})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm.promotions.sync", "job", job.ID, source.jobName, "", c.ClientIP())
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
	source := promotionSourceForJob(job.JobType)
	if !source.service.ConfiguredFor(job.TenantID) || source.id(job.TenantID) != job.ID {
		return nil, 0, promotions.ErrSourceUnavailable
	}
	started := time.Now()
	count, refreshErr := source.service.Refresh(ctx, job.TenantID)
	if errors.Is(refreshErr, promotions.ErrRunning) {
		return nil, 0, refreshErr
	}
	finished := time.Now()
	message := fmt.Sprintf("Đã đọc %d chương trình từ %s.", count, source.label)
	run := models.JobRun{
		ID: uuid.NewString(), JobID: job.ID, TenantID: job.TenantID, StartedAt: started,
		FinishedAt: &finished, Status: "success", CreatedAt: started,
	}
	if refreshErr != nil {
		run.Status = "error"
		message = "Chưa thể đồng bộ khuyến mãi từ nguồn " + source.label + "."
		if errors.Is(refreshErr, promotions.ErrWebDealerNotReady) {
			message = refreshErr.Error()
		}
		run.ErrorMessage = message
	}
	summaryFields := map[string]any{"message": message, "source": source.source}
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
