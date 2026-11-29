package recommend

import (
	"context"
	"encoding/json"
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
	"gorm.io/gorm/clause"
)

// JobType is the Jobs page type of the nightly refresh (layer 1).
const JobType = "product_recommendations"

// StatusKey is the app_settings key holding the last refresh's Status.
const StatusKey = "recommend_status"

const runTimeout = 40 * time.Minute

// Status is the outcome of the last refresh, shown on the page.
type Status struct {
	StartedAt   time.Time `json:"started_at"`
	FinishedAt  time.Time `json:"finished_at"`
	OK          bool      `json:"ok"`
	Error       string    `json:"error,omitempty"`
	Warnings    []string  `json:"warnings,omitempty"`
	SKUVectors  int       `json:"sku_vectors"`
	Purchases   int       `json:"purchases"`
	Profiles    int       `json:"profiles"`
	Lifecycles  int       `json:"lifecycles"`
	HistorySice string    `json:"history_since"`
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
}

// NewRunner builds the production runner from the app config.
func NewRunner(cfg *config.Config) *Runner {
	pg := PostgresHistory{URL: cfg.PostgresURL}
	return &Runner{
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

// Refresh runs layer 1 for a tenant: copy product vectors, pull the sales
// history window, rebuild every taste profile. It stores and returns the
// status; err is set when the refresh could not finish.
func (rn *Runner) Refresh(ctx context.Context, tenantID string) (Status, error) {
	lockAny, _ := refreshLocks.LoadOrStore(tenantID, &sync.Mutex{})
	lock := lockAny.(*sync.Mutex)
	if !lock.TryLock() {
		return Status{}, fmt.Errorf("đang có một lần làm mới khác chạy")
	}
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	s := LoadSettings(tenantID)
	now := rn.Now()
	st := Status{StartedAt: now}
	since := now.AddDate(0, -s.HistoryMonths, 0)
	st.HistorySice = since.Format(dateLayout)
	fail := func(step string, err error) (Status, error) {
		st.Error = step + ": " + err.Error()
		st.FinishedAt = rn.Now()
		saveStatus(db.DB, tenantID, st)
		log.Printf("[recommend] refresh tenant=%s failed at %s: %v", tenantID, step, err)
		return st, fmt.Errorf("%s", st.Error)
	}

	lifecycle := map[string]string{}
	if rn.Lifecycle != nil {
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
	n, err := ReplaceHistory(ctx, db.DB, tenantID, since, rn.History)
	if err != nil {
		return fail("đọc lịch sử bán hàng", err)
	}
	st.Purchases = n
	profiles, err := BuildProfiles(ctx, db.DB, tenantID, s, now)
	if err != nil {
		return fail("tính vector khẩu vị", err)
	}
	st.Profiles = profiles
	InvalidateCatalog(tenantID)
	st.OK = true
	st.FinishedAt = rn.Now()
	saveStatus(db.DB, tenantID, st)
	log.Printf("[recommend] refresh tenant=%s vectors=%d purchases=%d profiles=%d", tenantID, st.SKUVectors, st.Purchases, st.Profiles)
	return st, nil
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
	msg := fmt.Sprintf("Gợi ý sản phẩm: %d vector SKU, %d dòng lịch sử, %d khách có vector khẩu vị", st.SKUVectors, st.Purchases, st.Profiles)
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
	now := time.Now()
	row := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: StatusKey, ValuePlain: string(raw), CreatedAt: now, UpdatedAt: now}
	if err := gdb.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&row).Error; err != nil {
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
}

// LoadCounts reads how much data the recommender has.
func LoadCounts(ctx context.Context, tenantID string) Counts {
	var c Counts
	db.DB.WithContext(ctx).Model(&models.RecSKUVector{}).Where("tenant_id = ?", tenantID).Count(&c.SKUVectors)
	db.DB.WithContext(ctx).Model(&models.CustomerPurchase{}).Where("tenant_id = ?", tenantID).Count(&c.Purchases)
	db.DB.WithContext(ctx).Model(&models.CustomerPurchase{}).Where("tenant_id = ?", tenantID).Distinct("customer_code").Count(&c.Customers)
	db.DB.WithContext(ctx).Model(&models.CustomerTasteProfile{}).Where("tenant_id = ?", tenantID).Count(&c.Profiles)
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
