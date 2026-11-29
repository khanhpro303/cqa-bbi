package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/recommend"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The recommendations page: settings, status of the nightly refresh, a
// manual refresh, and a test console.

var recommendRunner *recommend.Runner

// SetRecommendRunner gives the page the runner main registered for the job.
func SetRecommendRunner(r *recommend.Runner) { recommendRunner = r }

// GetRecommendSettings returns the tenant's settings and the defaults.
func GetRecommendSettings(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var allowed []string
	if cfg, err := config.Load(); err == nil {
		allowed, _ = recommend.AllowedSalesTenants(tenantID, cfg.RecommendSalesTenants)
	}
	c.JSON(http.StatusOK, gin.H{"settings": recommend.LoadSettings(tenantID), "defaults": recommend.DefaultSettings(), "sales_tenant": recommend.LoadSalesTenant(tenantID), "sales_tenants_allowed": allowed})
}

// SaveRecommendSalesSource links the tenant to its tenant_code in the sales
// warehouse (owner only: it decides whose sales the bot reads).
func SaveRecommendSalesSource(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var req struct {
		SalesTenant string `json:"sales_tenant"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "config"})
		return
	}
	allowed, err := recommend.AllowedSalesTenants(tenantID, cfg.RecommendSalesTenants)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	if err := recommend.SaveSalesTenant(tenantID, req.SalesTenant, allowed); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_sales_tenant", "message": err.Error()})
		return
	}
	code := strings.TrimSpace(req.SalesTenant)
	recommend.InvalidateCatalog(tenantID)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "recommend.sales_source.updated", "settings", recommend.SalesSourceKey, "Gắn DB bán hàng cho gợi ý sản phẩm: "+code, "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"sales_tenant": code})
}

// SaveRecommendSettings validates and stores the settings.
func SaveRecommendSettings(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var s recommend.Settings
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	cleaned := s.ExcludedGroups[:0]
	for _, g := range s.ExcludedGroups {
		if g = strings.TrimSpace(g); g != "" {
			cleaned = append(cleaned, g)
		}
	}
	s.ExcludedGroups = cleaned
	if err := recommend.SaveSettings(tenantID, s); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_settings", "message": err.Error()})
		return
	}
	recommend.InvalidateCatalog(tenantID)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "recommend.settings.updated", "settings", recommend.SettingKey, "Cập nhật cài đặt gợi ý sản phẩm", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"settings": s})
}

// GetRecommendStatus returns the last refresh and the stored data sizes.
func GetRecommendStatus(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var jobs []models.Job
	db.DB.Select("id, name, schedule_type, schedule_cron, is_active, last_run_at, last_run_status").
		Where("tenant_id = ? AND job_type = ?", tenantID, recommend.JobType).Find(&jobs)
	// The page's own job first: it is the one the schedule form edits.
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].ID == recommendJobID(tenantID) && jobs[j].ID != jobs[i].ID })
	c.JSON(http.StatusOK, gin.H{
		"status": recommend.LoadStatus(tenantID),
		"counts": recommend.LoadCounts(c.Request.Context(), tenantID),
		"jobs":   jobs,
	})
}

// RefreshRecommendations starts layer 1 now, in the background.
func RefreshRecommendations(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	if recommendRunner == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "unavailable"})
		return
	}
	if err := recommendRunner.Start(tenantID); err != nil {
		if errors.Is(err, recommend.ErrRunning) {
			c.JSON(http.StatusConflict, gin.H{"error": "running", "message": "Đang có một lần làm mới chạy, chờ xong rồi thử lại."})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "refresh_failed", "message": err.Error()})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "recommend.refresh", "job", recommend.JobType, "Làm mới dữ liệu gợi ý sản phẩm", "", c.ClientIP())
	c.JSON(http.StatusAccepted, gin.H{"started": true})
}

// ListRecommendCustomers lists customers with a taste profile for the test
// console picker.
func ListRecommendCustomers(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	q := strings.TrimSpace(c.Query("q"))
	var rows []models.CustomerTasteProfile
	query := db.DB.WithContext(c.Request.Context()).Select("customer_code, orders, lines, last_order_at").Where("tenant_id = ?", tenantID)
	if q != "" {
		query = query.Where("customer_code LIKE ? ESCAPE '!'", "%"+escapeLike(strings.ToUpper(q))+"%")
	}
	if err := query.Order("orders DESC").Limit(50).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	names := cachedCustomerNames(c.Request.Context(), tenantID, rows)
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{"customer_code": r.CustomerCode, "name": names[strings.ToUpper(r.CustomerCode)], "orders": r.Orders, "lines": r.Lines, "last_order_at": r.LastOrderAt})
	}
	c.JSON(http.StatusOK, gin.H{"customers": out})
}

// TestRecommendations runs the recommender for a chosen customer and
// products, as staff would see it, with scores.
func TestRecommendations(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var req struct {
		CustomerCode string   `json:"customer_code"`
		Products     []string `json:"products"`
		Goal         string   `json:"goal"`
		Limit        int      `json:"limit"`
		WithHistory  bool     `json:"with_history"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	var codes []string
	if code := recommend.NormalizeCustomerCode(req.CustomerCode); code != "" {
		codes = []string{code}
	}
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "config"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	body, err := runRecommendation(ctx, recommendInput{
		TenantID: tenantID, Codes: codes, Products: req.Products, Goal: req.Goal, Limit: req.Limit,
		Stock: liveStock(tenantID, cfg), ShowStock: true, Debug: true,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "recommend_failed", "message": err.Error()})
		return
	}
	if req.WithHistory && len(codes) > 0 {
		if hist, err := runPurchaseHistory(ctx, tenantID, codes, historyDefaultMonths, true); err == nil {
			body["history"] = hist["history"]
		}
	}
	c.JSON(http.StatusOK, body)
}

const defaultRecommendCron = "30 1 * * *"

// SaveRecommendSchedule turns the nightly refresh job on or off and sets its
// time. The page keeps one job of type product_recommendations per tenant;
// it also shows on the Jobs page.
func SaveRecommendSchedule(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var req struct {
		Enabled bool   `json:"enabled"`
		Cron    string `json:"cron"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	expr := strings.TrimSpace(req.Cron)
	if expr == "" {
		expr = defaultRecommendCron
	}
	if _, err := cron.ParseStandard(expr); err != nil || len(strings.Fields(expr)) != 5 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_cron", "message": "Lịch chạy cần đúng 5 trường cron, ví dụ 30 1 * * *."})
		return
	}
	now := time.Now()
	// One job per tenant under a fixed id, so two saves at once cannot make
	// two jobs.
	job := models.Job{
		ID: recommendJobID(tenantID), TenantID: tenantID, Name: "Gợi ý sản phẩm: làm mới hằng đêm", JobType: recommend.JobType,
		Description:     "Đồng bộ vector sản phẩm, lịch sử nhập hàng 24 tháng và vector khẩu vị của từng khách.",
		InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]", OutputSchedule: "instant",
		ScheduleType: "cron", ScheduleCron: expr, IsActive: req.Enabled, NotifyOnError: false,
		CreatedAt: now, UpdatedAt: now,
	}
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			DoUpdates: clause.AssignmentColumns([]string{"schedule_type", "schedule_cron", "updated_at"}),
		}).Create(&job).Error; err != nil {
			return err
		}
		// GORM skips a false bool that has a column default on insert.
		if err := tx.Model(&models.Job{}).Where("id = ?", job.ID).Update("is_active", req.Enabled).Error; err != nil {
			return err
		}
		// Any other job of this type (made on the Jobs page) would run the
		// same refresh again.
		return tx.Model(&models.Job{}).Where("tenant_id = ? AND job_type = ? AND id <> ?", tenantID, recommend.JobType, job.ID).
			Update("is_active", false).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	if sched := engine.GetDefaultScheduler(); sched != nil {
		sched.ReloadJobs()
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "recommend.schedule.updated", "job", job.ID, "Lịch làm mới gợi ý sản phẩm: "+expr, "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"job_id": job.ID, "enabled": req.Enabled, "cron": expr})
}

// recommendJobID is the fixed id of a tenant's nightly refresh job.
func recommendJobID(tenantID string) string {
	sum := sha256.Sum256([]byte("recommend-job/" + tenantID))
	h := hex.EncodeToString(sum[:16])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// escapeLike escapes LIKE wildcards with '!'.
func escapeLike(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// cachedCustomerNames looks the profiles' customer names up in one query
// (customer labels are "CODE" or "CODE - Name").
func cachedCustomerNames(ctx context.Context, tenantID string, rows []models.CustomerTasteProfile) map[string]string {
	out := map[string]string{}
	if len(rows) == 0 {
		return out
	}
	codes := make([]string, 0, len(rows))
	q := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID)
	cond := db.DB.Where("1 = 0")
	for _, r := range rows {
		codes = append(codes, r.CustomerCode)
		cond = cond.Or("ma LIKE ? ESCAPE '!'", escapeLike(r.CustomerCode)+" - %")
	}
	cond = cond.Or("ma IN ?", codes)
	var found []models.CachedCustomer
	if err := q.Where(cond).Limit(len(rows) * 5).Find(&found).Error; err != nil {
		return out
	}
	for _, f := range found {
		code := strings.ToUpper(leadingCustomerCode(f.MA))
		if _, ok := out[code]; !ok {
			out[code] = strings.TrimSpace(f.HO_VA_TEN)
		}
	}
	return out
}
