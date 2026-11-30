package recommend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// JobType is the Jobs page type of the nightly refresh (layer 1).
const JobType = "product_recommendations"

// StatusKey is the app_settings key holding the last refresh's Status.
const StatusKey = "recommend_status"

// runTimeout stays under the 30 minutes the scheduler gives a job.
const runTimeout = 28 * time.Minute

// Status is the outcome of the last refresh, shown on the page.
type Status struct {
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OK         bool      `json:"ok"`
	Error      string    `json:"error,omitempty"`
	Warnings   []string  `json:"warnings,omitempty"`
	SKUVectors int       `json:"sku_vectors"`
	Purchases  int       `json:"purchases"`
	Profiles   int       `json:"profiles"`
	Lifecycles int       `json:"lifecycles"`
	// Cycles, CobuyRules and Baskets are the sizes of layers 1.2 and 1.3.
	Cycles         int    `json:"cycles"`
	CobuyRules     int    `json:"cobuy_rules"`
	Baskets        int    `json:"baskets"`
	SkippedBaskets int    `json:"skipped_baskets,omitempty"`
	HistorySince   string `json:"history_since"`
	// SalesTenant is the sales-warehouse tenant_code the history came
	// from, "" when the tenant is not linked.
	SalesTenant string `json:"sales_tenant,omitempty"`
}

// Lifecycler reads SKU lifecycle buckets.
type Lifecycler interface {
	Lifecycles(ctx context.Context) (map[string]string, error)
}

// Runner refreshes vectors, history and profiles. Fields are swappable in
// tests.
type Runner struct {
	History   HistorySource
	Lifecycle Lifecycler
	// Vectors returns the tenant's vector fetcher, or nil when the product
	// embedding store is not set up.
	Vectors func(tenantID string) VectorFetcher
	Now     func() time.Time
	// AllowList returns RECOMMEND_SALES_TENANTS; each run re-checks the
	// stored link against it (nil skips the check, in tests).
	AllowList func() string
}

// NewRunner builds the production runner from the app config.
func NewRunner(cfg *config.Config) *Runner {
	pg := PostgresHistory{URL: cfg.PostgresURL}
	return &Runner{
		AllowList: func() string { return cfg.RecommendSalesTenants },
		History:   pg,
		Lifecycle: pg,
		Vectors: func(tenantID string) VectorFetcher {
			embed, ok := engine.AstraProductEmbeddingConfig(cfg.AstraDBAPIEndpoint, cfg.AstraDBToken, cfg.AstraDBKeyspace, cfg.AstraDBProductCollection)
			if !ok {
				return nil
			}
			return func(ctx context.Context, fn func(engine.ProductVector) error) error {
				return engine.EachProductVector(ctx, embed, tenantID, fn)
			}
		},
		Now: time.Now,
	}
}

var refreshLocks sync.Map // tenantID → *sync.Mutex

func refreshLock(tenantID string) *sync.Mutex {
	lockAny, _ := refreshLocks.LoadOrStore(tenantID, &sync.Mutex{})
	return lockAny.(*sync.Mutex)
}

// Running reports whether a refresh of the tenant is under way.
func (rn *Runner) Running(tenantID string) bool {
	lock := refreshLock(tenantID)
	if lock.TryLock() {
		lock.Unlock()
		return false
	}
	return true
}

// ErrRunning is returned when a refresh of the tenant is already under way.
var ErrRunning = errors.New("đang có một lần làm mới khác chạy")

// begin takes the tenant's refresh locks: a process mutex and a MySQL named
// lock, so two servers (replicas, an overlapping deploy) never refresh the
// same tenant at once. ErrRunning when either is held.
func (rn *Runner) begin(ctx context.Context, tenantID string) (*refreshHold, error) {
	hold, err := lockRefresh(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var tenant models.Tenant
	if err := db.DB.WithContext(ctx).Select("id").First(&tenant, "id = ?", tenantID).Error; err != nil {
		hold.release()
		return nil, fmt.Errorf("kiểm tra tenant trước khi làm mới: %w", err)
	}
	return hold, nil
}

// LockTenantDeletion serializes deleting a tenant with its recommendation
// refresh. The caller must release the lock after its delete transaction.
func LockTenantDeletion(ctx context.Context, tenantID string) (func(), error) {
	hold, err := lockRefresh(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return hold.release, nil
}

func lockRefresh(ctx context.Context, tenantID string) (*refreshHold, error) {
	lock := refreshLock(tenantID)
	if !lock.TryLock() {
		return nil, ErrRunning
	}
	lk, ok, err := acquireDBLock(ctx, db.DB, "cqa_recommend:"+tenantID)
	if err != nil {
		lock.Unlock()
		return nil, fmt.Errorf("khoá làm mới: %w", err)
	}
	if !ok {
		lock.Unlock()
		return nil, ErrRunning
	}
	return &refreshHold{db: lk, local: lock}, nil
}

// refreshHold is a tenant's pair of refresh locks.
type refreshHold struct {
	db    *dbLock
	local *sync.Mutex
}

func (h *refreshHold) release() {
	h.db.Release()
	h.local.Unlock()
}

// ErrLockLost: the database lock was lost mid-refresh (its connection
// dropped), so another server may be refreshing; nothing is published.
var ErrLockLost = errors.New("mất khoá làm mới (kết nối MySQL bị ngắt); bỏ kết quả lần này")

// Refresh runs layer 1 for a tenant: copy product vectors, pull the sales
// history window, rebuild every taste profile. It stores and returns the
// status; err is set when the refresh could not finish.
func (rn *Runner) Refresh(ctx context.Context, tenantID string) (Status, error) {
	hold, err := rn.begin(ctx, tenantID)
	if err != nil {
		return Status{}, err
	}
	defer hold.release()
	return rn.refresh(ctx, tenantID, hold)
}

// Start takes the locks now and refreshes in the background; ErrRunning
// when a refresh is already under way here or on another server.
func (rn *Runner) Start(tenantID string) error {
	lockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hold, err := rn.begin(lockCtx, tenantID)
	if err != nil {
		return err
	}
	go func() {
		defer hold.release()
		_, _ = rn.refresh(context.Background(), tenantID, hold)
	}()
	return nil
}

func (rn *Runner) refresh(ctx context.Context, tenantID string, hold *refreshHold) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	s := LoadSettings(tenantID)
	now := rn.Now()
	st := Status{StartedAt: now}
	since := now.AddDate(0, -s.HistoryMonths, 0)
	st.HistorySince = since.Format(dateLayout)
	link, err := loadSalesTenant(db.DB, tenantID)
	st.SalesTenant = link
	fail := func(step string, err error) (Status, error) {
		st.Error = step + ": " + err.Error()
		st.FinishedAt = rn.Now()
		saveStatus(db.DB, tenantID, st)
		log.Printf("[recommend] refresh tenant=%s failed at %s: %v", tenantID, step, err)
		return st, fmt.Errorf("%s", st.Error)
	}
	revoked := false
	if st.SalesTenant != "" && rn.AllowList != nil {
		allowed, err := AllowedSalesTenants(tenantID, rn.AllowList())
		if err != nil {
			// Unknown, not revoked: keep the data in use.
			return fail("kiểm tra danh sách mã DB bán hàng", err)
		}
		revoked = !contains(allowed, st.SalesTenant)
	}
	if revoked {
		// The operator revoked this link: read nothing, publish nothing new.
		st.Warnings = append(st.Warnings, "Mã tenant DB bán hàng \""+link+"\" không còn trong danh sách máy chủ cho phép (RECOMMEND_SALES_TENANTS): bỏ qua lịch sử.")
		st.SalesTenant = ""
	}
	linked := st.SalesTenant != ""
	if !linked {
		st.Warnings = append(st.Warnings, "Tenant chưa được gắn với DB bán hàng (chủ sở hữu đặt ở trang Gợi ý sản phẩm): bỏ qua lịch sử nhập hàng và vòng đời sản phẩm.")
	}
	if err != nil {
		return fail("đọc trạng thái dữ liệu", err)
	}
	prev, err := LoadActiveRun(ctx, db.DB, tenantID)
	if err != nil {
		return fail("đọc trạng thái dữ liệu", err)
	}

	lifecycle := map[string]string{}
	if rn.Lifecycle != nil && linked {
		if m, err := rn.Lifecycle.Lifecycles(ctx); err != nil {
			st.Warnings = append(st.Warnings, "Không đọc được vòng đời sản phẩm: "+err.Error())
		} else {
			lifecycle = m
			st.Lifecycles = len(m)
		}
	}
	if fetch := rn.Vectors(tenantID); fetch != nil {
		n, err := SyncSKUVectors(ctx, db.DB, tenantID, fetch, lifecycle)
		if err != nil {
			return fail("đồng bộ vector sản phẩm", err)
		}
		st.SKUVectors = n
	} else {
		st.Warnings = append(st.Warnings, "Chưa cấu hình kho vector sản phẩm (Astra): dùng vector đã lưu.")
	}

	// Unlinked: publish an empty run (no history, no profiles).
	run := ActiveRun{}
	if linked {
		runID, n, err := StageHistory(ctx, db.DB, tenantID, st.SalesTenant, since, rn.History)
		if err != nil {
			return fail("đọc lịch sử bán hàng", err)
		}
		run = ActiveRun{RunID: runID, Rows: n, Since: st.HistorySince, Months: s.HistoryMonths, SalesTenant: st.SalesTenant}
		if prev.SalesTenant == st.SalesTenant {
			run.PrevRunID = prev.RunID
		}
		if err := checkStaged(prev, n, s.HistoryMonths, st.SalesTenant); err != nil {
			dropStaged(tenantID, runID)
			return fail("đọc lịch sử bán hàng", err)
		}
	}
	st.Purchases = run.Rows
	built, err := BuildModels(ctx, db.DB, tenantID, run.RunID, s, now)
	if err != nil {
		dropStaged(tenantID, run.RunID)
		return fail("tính vector khẩu vị", err)
	}
	profiles := built.Profiles
	if run.RunID != "" {
		if err := StageModels(ctx, db.DB, built); err != nil {
			dropStaged(tenantID, run.RunID)
			return fail("lưu chu kỳ nhập và ma trận mua kèm", err)
		}
	}
	if !hold.db.Held(ctx) {
		dropStaged(tenantID, run.RunID)
		return fail("lưu vector khẩu vị", ErrLockLost)
	}
	if err := CommitRefresh(ctx, db.DB, tenantID, profiles, run, prev, link, now); err != nil {
		if errors.Is(err, ErrSourceChanged) || errors.Is(err, ErrRunMoved) {
			dropStaged(tenantID, run.RunID)
			return fail("lưu vector khẩu vị", err)
		}
		// The COMMIT may have reached MySQL even though its reply did not:
		// read the pointer under a lock so a finishing commit is seen. An
		// unlinked run is "" and counts as published when the pointer is
		// empty too.
		probeCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		cur, lerr := activeRunLocked(probeCtx, db.DB, tenantID)
		cancel()
		if lerr != nil || cur.RunID != run.RunID || (run.RunID == "" && prev.RunID == "") {
			dropStaged(tenantID, run.RunID)
			return fail("lưu vector khẩu vị", err)
		}
		log.Printf("[recommend] tenant=%s commit reported %v but run %q is active: treating as published", tenantID, err, run.RunID)
	}
	if hold.db.Held(ctx) {
		PurgeOldRuns(ctx, db.DB, tenantID, run, now)
	} else {
		log.Printf("[recommend] tenant=%s lost the refresh lock after publishing: old runs are purged by the next refresh", tenantID)
	}
	st.Profiles = 0
	for _, p := range profiles {
		if p.Dims > 0 {
			st.Profiles++
		}
	}
	st.Cycles, st.CobuyRules, st.Baskets, st.SkippedBaskets = len(built.Cycles), len(built.Cobuy), built.Baskets, built.SkippedBaskets
	if built.SkippedBaskets > 0 {
		st.Warnings = append(st.Warnings, fmt.Sprintf("Bỏ qua %d ngày nhập có hơn %d dòng khi tính ma trận mua kèm (đơn gom hàng).", built.SkippedBaskets, s.CobuyMaxBasketLines))
	}
	InvalidateCatalog(tenantID)
	st.OK = true
	st.FinishedAt = rn.Now()
	saveStatus(db.DB, tenantID, st)
	log.Printf("[recommend] refresh tenant=%s vectors=%d purchases=%d profiles=%d cycles=%d cobuy=%d", tenantID, st.SKUVectors, st.Purchases, st.Profiles, st.Cycles, st.CobuyRules)
	return st, nil
}

// dropStaged deletes an unpublished run's rows, unless readers already point
// at it (or that cannot be checked).
func dropStaged(tenantID, runID string) {
	if runID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cur, err := activeRunLocked(ctx, db.DB, tenantID)
	if err != nil || cur.RunID == runID || cur.PrevRunID == runID {
		return
	}
	purgeRuns(ctx, db.DB, tenantID, "run_id = ?", runID)
	purgeModels(ctx, db.DB, tenantID, "run_id = ?", runID)
}

// Run is the Jobs page entry point.
func (rn *Runner) Run(ctx context.Context, job models.Job) (*models.JobRun, error) {
	now := rn.Now()
	run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: job.TenantID, StartedAt: now, Status: "running", Summary: "{}", CreatedAt: now}
	if err := db.DB.Create(&run).Error; err != nil {
		return nil, fmt.Errorf("failed to create job run: %w", err)
	}
	st, err := rn.Refresh(ctx, job.TenantID)
	status := "success"
	msg := fmt.Sprintf("Gợi ý sản phẩm: %d vector SKU, %d dòng lịch sử, %d khách có vector khẩu vị, %d chu kỳ nhập, %d luật mua kèm", st.SKUVectors, st.Purchases, st.Profiles, st.Cycles, st.CobuyRules)
	updates := map[string]interface{}{}
	if err != nil {
		status = "error"
		msg = "Gợi ý sản phẩm lỗi: " + err.Error()
		updates["error_message"] = err.Error()
		run.ErrorMessage = err.Error()
	}
	summary, _ := json.Marshal(map[string]interface{}{
		"message": msg, "warnings": st.Warnings,
		"conversations_found": st.Purchases, "conversations_analyzed": st.Profiles, "conversations_passed": st.Profiles,
	})
	finished := rn.Now()
	updates["status"], updates["finished_at"], updates["summary"] = status, &finished, string(summary)
	db.DB.Model(&run).Updates(updates)
	run.Status, run.FinishedAt, run.Summary = status, &finished, string(summary)
	db.DB.Model(&models.Job{}).Where("id = ?", job.ID).Updates(map[string]interface{}{"last_run_at": &finished, "last_run_status": status, "updated_at": finished})
	db.LogActivity(job.TenantID, "", "system", "job.run.completed", "job", job.ID, fmt.Sprintf("Job '%s': %s", job.Name, msg), "", "")
	return &run, err
}

func saveStatus(gdb *gorm.DB, tenantID string, st Status) {
	raw, _ := json.Marshal(st)
	if err := upsertSetting(gdb, tenantID, StatusKey, string(raw)); err != nil {
		log.Printf("[recommend] save status: %v", err)
	}
}

// LoadStatus returns the last refresh status, zero when none ran.
func LoadStatus(tenantID string) Status {
	var row models.AppSetting
	var st Status
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, StatusKey).First(&row).Error; err == nil {
		_ = json.Unmarshal([]byte(row.ValuePlain), &st)
	}
	return st
}

// Counts are the stored data sizes for the page.
type Counts struct {
	SKUVectors  int64 `json:"sku_vectors"`
	VectorLines int   `json:"vector_lines"`
	Lines       int   `json:"lines"`
	Purchases   int64 `json:"purchases"`
	Customers   int64 `json:"customers"`
	Profiles    int64 `json:"profiles"`
	Cycles      int64 `json:"cycles"`
	CobuyRules  int64 `json:"cobuy_rules"`
}

// LoadCounts reads how much data the recommender has.
func LoadCounts(ctx context.Context, tenantID string) Counts {
	var c Counts
	db.DB.WithContext(ctx).Model(&models.RecSKUVector{}).Where("tenant_id = ?", tenantID).Count(&c.SKUVectors)
	active, _ := LoadActiveRun(ctx, db.DB, tenantID)
	run := active.RunID
	if run == "" {
		run = "-" // matches no row
	}
	db.DB.WithContext(ctx).Model(&models.CustomerPurchase{}).Where("tenant_id = ? AND run_id = ?", tenantID, run).Count(&c.Purchases)
	db.DB.WithContext(ctx).Model(&models.CustomerPurchase{}).Where("tenant_id = ? AND run_id = ?", tenantID, run).Distinct("customer_code").Count(&c.Customers)
	db.DB.WithContext(ctx).Model(&models.CustomerTasteProfile{}).Where("tenant_id = ? AND dims > 0", tenantID).Count(&c.Profiles)
	db.DB.WithContext(ctx).Model(&models.CustomerRepurchase{}).Where("tenant_id = ? AND run_id = ?", tenantID, run).Count(&c.Cycles)
	db.DB.WithContext(ctx).Model(&models.RecCobuy{}).Where("tenant_id = ? AND run_id = ?", tenantID, run).Count(&c.CobuyRules)
	if cat, err := LoadCatalog(ctx, tenantID, LoadSettings(tenantID).ExcludedGroups); err == nil {
		c.Lines, c.VectorLines = len(cat.Lines), cat.VectorLines()
	}
	return c
}

// NormalizeCustomerCode reduces "CODE - Name" labels to the code.
func NormalizeCustomerCode(code string) string {
	code = strings.TrimSpace(code)
	if i := strings.Index(code, " - "); i > 0 {
		code = code[:i]
	}
	return strings.ToUpper(strings.TrimSpace(code))
}
