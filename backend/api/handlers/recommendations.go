package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
			if body["repurchase_cycles"] == nil && hist["repurchase_cycles"] != nil {
				body["repurchase_cycles"] = hist["repurchase_cycles"]
			}
			if body["customer_segment"] == nil && hist["customer_segment"] != nil {
				body["customer_segment"] = hist["customer_segment"]
			}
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

type customerMeta struct {
	Name   string
	Region string
}

// cachedCustomerMeta looks the customers' names and regions up in one query
// (customer labels are "CODE" or "CODE - Name").
func cachedCustomerMeta(ctx context.Context, tenantID string, codes []string) map[string]customerMeta {
	out := map[string]customerMeta{}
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
		cur := out[code]
		if cur.Name == "" {
			cur.Name = strings.TrimSpace(f.HO_VA_TEN)
		}
		if cur.Region == "" {
			cur.Region = strings.TrimSpace(f.REGION)
		}
		out[code] = cur
	}
	return out
}

// cachedCustomerNames looks the customers' names up in one query (customer
// labels are "CODE" or "CODE - Name").
func cachedCustomerNames(ctx context.Context, tenantID string, codes []string) map[string]string {
	meta := cachedCustomerMeta(ctx, tenantID, codes)
	out := make(map[string]string, len(meta))
	for k, v := range meta {
		out[k] = v.Name
	}
	return out
}

func searchCustomerCodes(ctx context.Context, tenantID, q string) []string {
	like := "%" + escapeLike(q) + "%"
	var found []models.CachedCustomer
	if err := db.DB.WithContext(ctx).Select("ma").
		Where("tenant_id = ? AND (ho_va_ten LIKE ? ESCAPE '!' OR ma LIKE ? ESCAPE '!')", tenantID, like, like).
		Limit(500).Find(&found).Error; err != nil {
		return nil
	}
	codes := make([]string, 0, len(found))
	for _, f := range found {
		if code := strings.ToUpper(leadingCustomerCode(f.MA)); code != "" {
			codes = append(codes, code)
		}
	}
	return uniqueStrings(codes)
}

func parseCustomerSegments(raw string) []recommend.Segment {
	if strings.TrimSpace(raw) == "" {
		return []recommend.Segment{}
	}
	var out []recommend.Segment
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []recommend.Segment{}
	}
	return out
}

type rfmSegmentAggRow struct {
	RFMSegment      string  `gorm:"column:rfm_segment"`
	Customers       int64   `gorm:"column:customers"`
	VectorCustomers int64   `gorm:"column:vector_customers"`
	Monetary        float64 `gorm:"column:monetary"`
}

type rfmSegmentSummary struct {
	Segment         string  `json:"segment"`
	Customers       int64   `json:"customers"`
	DueCustomers    int64   `json:"due_customers"`
	VectorCustomers int64   `json:"vector_customers"`
	Monetary        float64 `json:"monetary"`
}

type cycleStatusSummary struct {
	Cycles    int64 `json:"cycles"`
	Customers int64 `json:"customers"`
}

var rfmSegmentOrder = []string{
	"Khách VIP",
	"Khách trung thành",
	"Khách mới / ít nhập",
	"Cần chăm sóc",
	"Có nguy cơ rời bỏ",
	"Lâu không nhập",
}

func buildRFMSegmentSummary(rows []rfmSegmentAggRow, dueMap map[string]int64) []rfmSegmentSummary {
	bySeg := make(map[string]rfmSegmentSummary, len(rows))
	var extras []string
	for _, r := range rows {
		seg := strings.TrimSpace(r.RFMSegment)
		cur := bySeg[seg]
		cur.Segment = seg
		cur.Customers += r.Customers
		cur.VectorCustomers += r.VectorCustomers
		cur.Monetary += r.Monetary
		cur.DueCustomers += dueMap[r.RFMSegment]
		bySeg[seg] = cur
		known := false
		for _, k := range rfmSegmentOrder {
			if k == seg {
				known = true
				break
			}
		}
		if !known {
			extras = append(extras, seg)
		}
	}
	sort.Strings(extras)
	out := make([]rfmSegmentSummary, 0, len(bySeg))
	for _, k := range rfmSegmentOrder {
		if item, ok := bySeg[k]; ok {
			out = append(out, item)
		}
	}
	for _, k := range uniqueStrings(extras) {
		if item, ok := bySeg[k]; ok {
			out = append(out, item)
		}
	}
	if item, ok := bySeg[""]; ok {
		out = append(out, item)
	}
	return out
}

func loadCustomerInsightBreakdowns(ctx context.Context, tenantID, runID string) ([]rfmSegmentSummary, map[string]cycleStatusSummary, error) {
	var segRows []rfmSegmentAggRow
	if err := db.DB.WithContext(ctx).Table("customer_taste_profiles").
		Select("rfm_segment, COUNT(*) AS customers, SUM(CASE WHEN dims > 0 THEN 1 ELSE 0 END) AS vector_customers, COALESCE(SUM(monetary), 0) AS monetary").
		Where("tenant_id = ? AND run_id = ?", tenantID, runID).
		Group("rfm_segment").Scan(&segRows).Error; err != nil {
		return nil, nil, err
	}
	var dueSegRows []struct {
		RFMSegment   string `gorm:"column:rfm_segment"`
		DueCustomers int64  `gorm:"column:due_customers"`
	}
	if err := db.DB.WithContext(ctx).Table("customer_repurchase_cycles AS c").
		Select("p.rfm_segment, COUNT(DISTINCT c.customer_code) AS due_customers").
		Joins("JOIN customer_taste_profiles AS p ON p.tenant_id = c.tenant_id AND p.run_id = c.run_id AND p.customer_code = c.customer_code").
		Where("c.tenant_id = ? AND c.run_id = ? AND c.status IN ?", tenantID, runID, []string{recommend.CycleDueSoon, recommend.CycleOverdue}).
		Group("p.rfm_segment").Scan(&dueSegRows).Error; err != nil {
		return nil, nil, err
	}
	dueMap := make(map[string]int64, len(dueSegRows))
	for _, d := range dueSegRows {
		dueMap[d.RFMSegment] = d.DueCustomers
	}

	var cycRows []struct {
		Status    string `gorm:"column:status"`
		Cycles    int64  `gorm:"column:cycles"`
		Customers int64  `gorm:"column:customers"`
	}
	if err := db.DB.WithContext(ctx).Table("customer_repurchase_cycles").
		Select("status, COUNT(*) AS cycles, COUNT(DISTINCT customer_code) AS customers").
		Where("tenant_id = ? AND run_id = ?", tenantID, runID).
		Group("status").Scan(&cycRows).Error; err != nil {
		return nil, nil, err
	}
	cycleSummary := make(map[string]cycleStatusSummary, len(cycRows))
	for _, r := range cycRows {
		cycleSummary[r.Status] = cycleStatusSummary{Cycles: r.Cycles, Customers: r.Customers}
	}
	return buildRFMSegmentSummary(segRows, dueMap), cycleSummary, nil
}

// ListRecommendCustomerInsights returns the Insights khách overview:
// RFM segment breakdown, cycle status breakdown, and a paginated customer list
// with taste groups and repurchase urgency.
func ListRecommendCustomerInsights(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	page, perPage := pageParams(c)
	filter := strings.TrimSpace(c.Query("filter"))
	sortBy := strings.TrimSpace(c.Query("sort"))
	segment := strings.TrimSpace(c.Query("segment"))
	q := strings.TrimSpace(c.Query("q"))

	switch filter {
	case "", "all", "due", "overdue", "due_soon", "lapsed", "with_profile":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_filter"})
		return
	}
	var orderClause string
	switch sortBy {
	case "", "urgency":
		orderClause = "COALESCE(cyc.overdue_count, 0) DESC, COALESCE(cyc.due_soon_count, 0) DESC, COALESCE(cyc.max_urgency, 0) DESC, p.monetary DESC, p.orders DESC, p.customer_code ASC"
	case "monetary":
		orderClause = "p.monetary DESC, p.orders DESC, p.customer_code ASC"
	case "orders":
		orderClause = "p.frequency DESC, p.orders DESC, p.monetary DESC, p.customer_code ASC"
	case "recent":
		orderClause = "p.recency_days ASC, p.monetary DESC, p.customer_code ASC"
	case "due_count":
		orderClause = "(COALESCE(cyc.overdue_count, 0) + COALESCE(cyc.due_soon_count, 0)) DESC, COALESCE(cyc.overdue_count, 0) DESC, p.monetary DESC, p.customer_code ASC"
	case "code":
		orderClause = "p.customer_code ASC"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_sort"})
		return
	}

	active, err := recommend.LoadActiveRun(ctx, db.DB, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}
	if active.RunID == "" {
		c.JSON(http.StatusOK, gin.H{
			"customers":     []gin.H{},
			"total":         0,
			"page":          page,
			"per_page":      perPage,
			"rfm_segments":  []rfmSegmentSummary{},
			"cycle_summary": map[string]cycleStatusSummary{},
		})
		return
	}

	rfmSegments, cycleSummary, err := loadCustomerInsightBreakdowns(ctx, tenantID, active.RunID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}

	cycleAggSQL := `LEFT JOIN (
		SELECT customer_code,
			COUNT(*) AS cycles_count,
			SUM(CASE WHEN status = 'overdue' THEN 1 ELSE 0 END) AS overdue_count,
			SUM(CASE WHEN status = 'due_soon' THEN 1 ELSE 0 END) AS due_soon_count,
			SUM(CASE WHEN status = 'lapsed' THEN 1 ELSE 0 END) AS lapsed_count,
			MAX(urgency) AS max_urgency
		FROM customer_repurchase_cycles
		WHERE tenant_id = ? AND run_id = ?
		GROUP BY customer_code
	) cyc ON cyc.customer_code = p.customer_code`

	applyFilters := func(tx *gorm.DB, includeCycleJoin bool) *gorm.DB {
		tx = tx.Where("p.tenant_id = ? AND p.run_id = ?", tenantID, active.RunID)
		if includeCycleJoin {
			tx = tx.Joins(cycleAggSQL, tenantID, active.RunID)
		}
		if segment != "" {
			tx = tx.Where("p.rfm_segment = ?", segment)
		}
		if q != "" {
			codeLike := "%" + escapeLike(strings.ToUpper(q)) + "%"
			matchedCodes := searchCustomerCodes(ctx, tenantID, q)
			if len(matchedCodes) > 0 {
				tx = tx.Where("(p.customer_code LIKE ? ESCAPE '!' OR p.customer_code IN ?)", codeLike, matchedCodes)
			} else {
				tx = tx.Where("p.customer_code LIKE ? ESCAPE '!'", codeLike)
			}
		}
		switch filter {
		case "due":
			tx = tx.Where("(COALESCE(cyc.overdue_count, 0) + COALESCE(cyc.due_soon_count, 0)) > 0")
		case "overdue":
			tx = tx.Where("COALESCE(cyc.overdue_count, 0) > 0")
		case "due_soon":
			tx = tx.Where("COALESCE(cyc.due_soon_count, 0) > 0")
		case "lapsed":
			tx = tx.Where("COALESCE(cyc.lapsed_count, 0) > 0")
		case "with_profile":
			tx = tx.Where("p.dims > 0")
		}
		return tx
	}

	needCycleJoinForCount := filter == "due" || filter == "overdue" || filter == "due_soon" || filter == "lapsed"
	var total int64
	if err := applyFilters(db.DB.WithContext(ctx).Table("customer_taste_profiles AS p"), needCycleJoinForCount).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
		return
	}

	type insightRow struct {
		CustomerCode string     `gorm:"column:customer_code"`
		Dims         int        `gorm:"column:dims"`
		Orders       int        `gorm:"column:orders"`
		Lines        int        `gorm:"column:lines"`
		LastOrderAt  *time.Time `gorm:"column:last_order_at"`
		Segments     string     `gorm:"column:segments"`
		RecencyDays  int        `gorm:"column:recency_days"`
		Frequency    int        `gorm:"column:frequency"`
		Monetary     float64    `gorm:"column:monetary"`
		RFM          string     `gorm:"column:rfm"`
		RFMSegment   string     `gorm:"column:rfm_segment"`
		CyclesCount  int64      `gorm:"column:cycles_count"`
		OverdueCount int64      `gorm:"column:overdue_count"`
		DueSoonCount int64      `gorm:"column:due_soon_count"`
		LapsedCount  int64      `gorm:"column:lapsed_count"`
	}

	var rows []insightRow
	offset := (page - 1) * perPage
	if int64(offset) < total {
		err := applyFilters(db.DB.WithContext(ctx).Table("customer_taste_profiles AS p"), true).
			Select(`p.customer_code, p.dims, p.orders, p.` + "`lines`" + `, p.last_order_at, p.segments,
				p.recency_days, p.frequency, p.monetary, p.rfm, p.rfm_segment,
				COALESCE(cyc.cycles_count, 0) AS cycles_count,
				COALESCE(cyc.overdue_count, 0) AS overdue_count,
				COALESCE(cyc.due_soon_count, 0) AS due_soon_count,
				COALESCE(cyc.lapsed_count, 0) AS lapsed_count`).
			Order(orderClause).Offset(offset).Limit(perPage).Scan(&rows).Error
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
			return
		}
	}

	codes := make([]string, 0, len(rows))
	for _, r := range rows {
		codes = append(codes, r.CustomerCode)
	}
	meta := cachedCustomerMeta(ctx, tenantID, codes)

	type dueLinePreview struct {
		Line      string    `json:"line"`
		Status    string    `json:"status"`
		NextDueAt time.Time `json:"next_due_at"`
		AvgQty    float64   `json:"avg_qty"`
	}
	dueByCustomer := map[string][]dueLinePreview{}
	if len(codes) > 0 {
		var dueRows []models.CustomerRepurchase
		if err := db.DB.WithContext(ctx).
			Select("customer_code, line_key, status, next_due_at, avg_qty").
			Where("tenant_id = ? AND run_id = ? AND customer_code IN ? AND status IN ?",
				tenantID, active.RunID, codes, []string{recommend.CycleOverdue, recommend.CycleDueSoon}).
			Order("urgency DESC, next_due_at ASC, id ASC").
			Find(&dueRows).Error; err == nil {
			for _, d := range dueRows {
				key := strings.ToUpper(d.CustomerCode)
				if len(dueByCustomer[key]) >= 3 {
					continue
				}
				dueByCustomer[key] = append(dueByCustomer[key], dueLinePreview{
					Line: d.LineKey, Status: d.Status, NextDueAt: d.NextDueAt, AvgQty: d.AvgQty,
				})
			}
		}
	}

	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		key := strings.ToUpper(r.CustomerCode)
		m := meta[key]
		dueLines := dueByCustomer[key]
		if dueLines == nil {
			dueLines = []dueLinePreview{}
		}
		out = append(out, gin.H{
			"customer_code":  r.CustomerCode,
			"name":           m.Name,
			"region":         m.Region,
			"has_vector":     r.Dims > 0,
			"orders":         r.Orders,
			"lines":          r.Lines,
			"last_order_at":  r.LastOrderAt,
			"recency_days":   r.RecencyDays,
			"frequency":      r.Frequency,
			"monetary":       r.Monetary,
			"rfm":            r.RFM,
			"rfm_segment":    r.RFMSegment,
			"top_groups":     parseCustomerSegments(r.Segments),
			"cycles_count":   r.CyclesCount,
			"overdue_count":  r.OverdueCount,
			"due_soon_count": r.DueSoonCount,
			"lapsed_count":   r.LapsedCount,
			"due_lines":      dueLines,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"customers":     out,
		"total":         total,
		"page":          page,
		"per_page":      perPage,
		"rfm_segments":  rfmSegments,
		"cycle_summary": cycleSummary,
	})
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
