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
	s := recommend.LoadSettings(tenantID)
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

// recommendJobTemplate is the tenant's refresh job as the page creates it.
func recommendJobTemplate(tenantID, cronExpr string, enabled bool) models.Job {
	now := time.Now()
	return models.Job{
		ID: recommendJobID(tenantID), TenantID: tenantID, Name: "Gợi ý sản phẩm: làm mới hằng đêm", JobType: recommend.JobType,
		Description: "Mỗi lần chạy đọc lại lịch sử nhập hàng của khách để tính: khách nào sắp đến hạn nhập lại, " +
			"hàng nào hay được mua kèm nhau, khẩu vị của từng khách. Bot dùng kết quả của lần chạy gần nhất khi gợi ý sản phẩm.",
		InputChannelIDs: "[]", RulesConfig: "[]", Outputs: "[]", OutputSchedule: "instant",
		ScheduleType: "cron", ScheduleCron: cronExpr, IsActive: enabled, NotifyOnError: false,
		CreatedAt: now, UpdatedAt: now,
	}
}

// ensureRecommendJob returns the tenant's refresh job, creating the page's
// own job (schedule off) when there is none.
func ensureRecommendJob(tenantID string) (models.Job, error) {
	var job models.Job
	err := db.DB.Where("tenant_id = ? AND job_type = ?", tenantID, recommend.JobType).
		Order(clause.Expr{SQL: "id = ? DESC", Vars: []interface{}{recommendJobID(tenantID)}}).First(&job).Error
	if err == nil {
		return job, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return job, err
	}
	job = recommendJobTemplate(tenantID, defaultRecommendCron, false)
	// Insert and clear the GORM bool defaults before a scheduler can see
	// the job. An existing row, including a concurrently scheduled one, wins.
	err = db.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 1 {
			if err := tx.Model(&models.Job{}).Where("id = ?", job.ID).Updates(map[string]interface{}{"is_active": false, "notify_on_error": false}).Error; err != nil {
				return err
			}
		}
		return tx.Where("id = ? AND tenant_id = ?", job.ID, tenantID).First(&job).Error
	})
	return job, err
}

// EnsureRecommendJob returns the id of the tenant's refresh job (the job
// dashboard), creating it with the schedule off when missing.
func EnsureRecommendJob(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	job, err := ensureRecommendJob(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"job_id": job.ID})
}

// startRecommendJob starts a recorded refresh of the job now.
func startRecommendJob(c *gin.Context, job models.Job) {
	if recommendRunner == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "unavailable"})
		return
	}
	if err := recommendRunner.StartJob(job); err != nil {
		if errors.Is(err, recommend.ErrRunning) {
			c.JSON(http.StatusConflict, gin.H{"error": "running", "message": "Đang có một lần làm mới chạy, chờ xong rồi thử lại."})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "refresh_failed", "message": err.Error()})
		return
	}
	db.LogActivity(job.TenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "recommend.refresh", "job", job.ID, "Làm mới dữ liệu gợi ý sản phẩm", "", c.ClientIP())
	c.JSON(http.StatusAccepted, gin.H{"started": true, "job_id": job.ID})
}

// RefreshRecommendations starts layer 1 now, in the background, recorded as
// a run of the tenant's refresh job.
func RefreshRecommendations(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	job, err := ensureRecommendJob(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "refresh_failed"})
		return
	}
	startRecommendJob(c, job)
}

// ListRecommendCustomers lists customers with a taste profile for the test
// console picker.
func ListRecommendCustomers(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	q := strings.TrimSpace(c.Query("q"))
	var rows []models.CustomerTasteProfile
	query := db.DB.WithContext(c.Request.Context()).Select("customer_code, orders, `lines`, last_order_at, rfm, rfm_segment").Where("tenant_id = ?", tenantID)
	if q != "" {
		query = query.Where("customer_code LIKE ? ESCAPE '!'", "%"+escapeLike(strings.ToUpper(q))+"%")
	}
	if err := query.Order("orders DESC").Limit(50).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	codes := make([]string, 0, len(rows))
	for _, r := range rows {
		codes = append(codes, r.CustomerCode)
	}
	names := cachedCustomerNames(c.Request.Context(), tenantID, codes)
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{"customer_code": r.CustomerCode, "name": names[strings.ToUpper(r.CustomerCode)], "orders": r.Orders, "lines": r.Lines, "last_order_at": r.LastOrderAt,
			"rfm": r.RFM, "rfm_segment": r.RFMSegment})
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
		Stock: liveStock(tenantID, cfg), ShowStock: true, UseSalesStats: true, Debug: true,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "recommend_failed", "message": err.Error()})
		return
	}
	if req.WithHistory && len(codes) > 0 {
		if hist, err := runPurchaseHistory(ctx, tenantID, codes, historyDefaultMonths, true, nil); err == nil {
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
		JobID   string `json:"job_id"`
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
	var job models.Job
	var err error
	if req.JobID == "" {
		job, err = ensureRecommendJob(tenantID)
	} else {
		err = db.DB.Where("id = ? AND tenant_id = ? AND job_type = ?", req.JobID, tenantID, recommend.JobType).First(&job).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "job_not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	err = db.DB.Transaction(func(tx *gorm.DB) error {
		// Keep the same job ID and run history when changing its schedule.
		if err := tx.Model(&job).Updates(map[string]interface{}{
			"schedule_type": "cron", "schedule_cron": expr, "is_active": req.Enabled,
		}).Error; err != nil {
			return err
		}
		// Any other recommendation job for this tenant should remain off.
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

// cachedCustomerNames looks the customers' names up in one query (customer
// labels are "CODE" or "CODE - Name").
func cachedCustomerNames(ctx context.Context, tenantID string, codes []string) map[string]string {
	out := map[string]string{}
	codes = uniqueStrings(codes)
	if len(codes) == 0 {
		return out
	}
	q := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID)
	cond := db.DB.Where("1 = 0")
	for _, code := range codes {
		cond = cond.Or("ma LIKE ? ESCAPE '!'", escapeLike(code)+" - %")
	}
	cond = cond.Or("ma IN ?", codes)
	var found []models.CachedCustomer
	if err := q.Where(cond).Limit(len(codes) * 5).Find(&found).Error; err != nil {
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

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := in[:0:0]
	for _, v := range in {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// recommendRowLimit caps the page's cycle and rule tables.
const recommendRowLimit = 200

// ListRepurchaseCycles lists the customers' repurchase cycles (layer 1.2) of
// the run in use, most urgent first. status: due (due soon or overdue),
// due_soon, overdue, lapsed, not_due or empty for all; q matches the
// customer code or the line.
func ListRepurchaseCycles(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	base := db.DB.WithContext(ctx).Model(&models.CustomerRepurchase{}).Where("tenant_id = ? AND run_id = "+recommend.ActiveRunSQL, tenantID, tenantID)
	var counts []struct {
		Status string
		N      int64
	}
	if err := base.Session(&gorm.Session{}).Select("status, COUNT(*) AS n").Group("status").Scan(&counts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	query := base.Session(&gorm.Session{})
	switch status := c.Query("status"); status {
	case "":
	case "due":
		query = query.Where("status IN ?", []string{recommend.CycleDueSoon, recommend.CycleOverdue})
	case recommend.CycleDueSoon, recommend.CycleOverdue, recommend.CycleLapsed, recommend.CycleNotDue:
		query = query.Where("status = ?", status)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_status"})
		return
	}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		like := "%" + escapeLike(q) + "%"
		query = query.Where("(customer_code LIKE ? ESCAPE '!' OR line_key LIKE ? ESCAPE '!')", "%"+escapeLike(strings.ToUpper(q))+"%", like)
	}
	var rows []models.CustomerRepurchase
	if err := query.Order("urgency DESC, next_due_at ASC, id ASC").Limit(recommendRowLimit).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	codes := make([]string, 0, len(rows))
	for _, r := range rows {
		codes = append(codes, r.CustomerCode)
	}
	names := cachedCustomerNames(ctx, tenantID, codes)
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{"customer_code": r.CustomerCode, "name": names[strings.ToUpper(r.CustomerCode)], "line": r.LineKey, "orders": r.OrderDays,
			"interval_days": r.IntervalDays, "variation": r.Variation, "avg_qty": r.AvgQty, "last_order_at": r.LastOrderAt, "next_due_at": r.NextDueAt,
			"status": r.Status, "urgency": r.Urgency})
	}
	byStatus := gin.H{}
	for _, ct := range counts {
		byStatus[ct.Status] = ct.N
	}
	c.JSON(http.StatusOK, gin.H{"cycles": out, "counts": byStatus, "limit": recommendRowLimit})
}

// ListCobuyRules lists the "bought together" rules (layer 1.3) of the run in
// use; q matches either line.
func ListCobuyRules(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	query := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ? AND run_id = "+recommend.ActiveRunSQL, tenantID, tenantID)
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		like := "%" + escapeLike(q) + "%"
		query = query.Where("(line_a LIKE ? ESCAPE '!' OR line_b LIKE ? ESCAPE '!')", like, like)
	}
	order := "pair_baskets DESC, confidence DESC, id ASC"
	switch c.Query("sort") {
	case "confidence":
		order = "confidence DESC, pair_baskets DESC, id ASC"
	case "lift":
		order = "lift DESC, pair_baskets DESC, id ASC"
	}
	var rows []models.RecCobuy
	if err := query.Order(order).Limit(recommendRowLimit).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"rules": rows, "limit": recommendRowLimit})
}
