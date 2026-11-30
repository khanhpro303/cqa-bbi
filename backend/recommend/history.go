package recommend

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Purchase is one sales line read from the company sales database. Returns
// come with a negative Quantity and Amount.
type Purchase struct {
	CustomerCode string
	OrderRef     string
	OrderDate    time.Time
	SKU          string
	ProductName  string
	Quantity     float64
	Amount       float64
}

// HistorySource streams every sales line of one sales-warehouse tenant on or
// after since.
type HistorySource interface {
	Purchases(ctx context.Context, salesTenant string, since time.Time, fn func(Purchase) error) error
}

// SalesSourceKey is the app_settings key naming the tenant's tenant_code in
// the sales warehouse. Only an owner sets it: it decides whose sales a
// tenant's bot reads. A tenant without it gets no sales history.
const SalesSourceKey = "recommend_sales_tenant"

var salesTenantPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,50}$`)

// LoadSalesTenant returns the tenant's sales-warehouse tenant_code, "" when
// not linked or unreadable.
func LoadSalesTenant(tenantID string) string {
	code, _ := loadSalesTenant(db.DB, tenantID)
	return code
}

func loadSalesTenant(gdb *gorm.DB, tenantID string) (string, error) {
	var rows []models.AppSetting
	if err := gdb.Where("tenant_id = ? AND setting_key = ?", tenantID, SalesSourceKey).Limit(1).Find(&rows).Error; err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	return strings.TrimSpace(rows[0].ValuePlain), nil
}

// SaveSalesTenant links (or with "" unlinks) the tenant to a sales-warehouse
// tenant_code. allowed is the server's allow-list (RECOMMEND_SALES_TENANTS)
// as AllowedSalesTenants returns it for this tenant: an owner can only pick
// one of those. Changing the link hides the history
// and profiles of the old source at once; the next refresh deletes them.
func SaveSalesTenant(tenantID, code string, allowed []string) error {
	code = strings.TrimSpace(code)
	if code != "" {
		if !salesTenantPattern.MatchString(code) {
			return fmt.Errorf("mã tenant bán hàng chỉ gồm chữ, số, dấu chấm, gạch ngang, gạch dưới (tối đa 50 ký tự)")
		}
		ok := false
		for _, a := range allowed {
			if strings.TrimSpace(a) == code {
				ok = true
			}
		}
		if !ok {
			return fmt.Errorf("mã %q không nằm trong danh sách máy chủ cho phép (RECOMMEND_SALES_TENANTS)", code)
		}
	}
	if current, err := loadSalesTenant(db.DB, tenantID); err != nil {
		return err
	} else if code == current {
		return nil
	}
	return db.DB.Transaction(func(tx *gorm.DB) error {
		if err := upsertSetting(tx, tenantID, SalesSourceKey, code); err != nil {
			return err
		}
		if err := setActiveRun(tx, tenantID, ActiveRun{}); err != nil {
			return err
		}
		return tx.Where("tenant_id = ?", tenantID).Delete(&models.CustomerTasteProfile{}).Error
	})
}

// AllowedSalesTenants reads the server allow-list RECOMMEND_SALES_TENANTS
// for one tenant. Entries are "<tenant id>:code" (only that tenant) or a bare
// "code", which counts only while the server hosts a single tenant.
func AllowedSalesTenants(tenantID, raw string) ([]string, error) {
	single, err := singleTenantServer()
	if err != nil {
		return nil, err
	}
	return allowedSalesTenants(tenantID, raw, single), nil
}

// singleTenantServer: bare codes in the allow-list only apply when the
// server hosts one tenant; on a shared server each entry must name its
// tenant.
func singleTenantServer() (bool, error) {
	var n int64
	if err := db.DB.Model(&models.Tenant{}).Count(&n).Error; err != nil {
		return false, err
	}
	return n <= 1, nil
}

func allowedSalesTenants(tenantID, raw string, bareOK bool) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if i := strings.Index(p, ":"); i >= 0 {
			if strings.TrimSpace(p[:i]) != tenantID {
				continue
			}
			p = strings.TrimSpace(p[i+1:])
		} else if !bareOK {
			continue
		}
		if p != "" && !contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func upsertSetting(gdb *gorm.DB, tenantID, key, value string) error {
	now := time.Now()
	row := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value, CreatedAt: now, UpdatedAt: now}
	return gdb.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&row).Error
}

// salesHistoryQuery reads the Cloudify sales warehouse (database bbi, schema
// cloudify): one row per sales document line (chi_tiet_id unique). Customer
// labels are "CODE - Name". $1 is the tenant's SalesSourceKey value, so the code is the part before " - ". ma_hang is
// cached_products.ma, "_DK" copies included (the catalog maps them to the
// real line). Returns are left out in phase 1 (about 4% of sales value).
// Read-only.
const salesHistoryQuery = `
SELECT
	TRIM(split_part(s.ma_khach_hang, ' - ', 1)) AS customer_code,
	COALESCE(s.so_chung_tu, '') AS order_ref,
	s.ngay_chung_tu AS order_date,
	TRIM(s.ma_hang) AS sku,
	COALESCE(s.ten_hang, '') AS product_name,
	s.so_luong_ban AS qty,
	COALESCE(s.doanh_so_ban, 0) - COALESCE(s.chiet_khau, 0) AS amount
FROM cloudify.cloudify_sale_details s
WHERE s.tenant_code = $1
	AND s.model_goc = 'sale.document'
	AND s.so_luong_ban > 0 AND s.don_gia > 0
	AND COALESCE(s.ma_khach_hang, '') <> ''
	AND COALESCE(s.ma_hang, '') <> ''
	AND s.ngay_chung_tu >= $2
`

// skuLifecycleQuery reads each SKU's age bucket ("Mới (1-6 tháng)", "Ổn định
// (6 tháng - 1 năm)", "Cũ (1 - 3 năm)"). The recommender treats "Mới" as a
// newer model for upsell. The table has no tenant column: the job reads it
// only for a tenant linked to the warehouse (SalesSourceKey).
const skuLifecycleQuery = `SELECT TRIM(ma_hang), COALESCE(lifecycle_category, '') FROM cloudify.cloudify_sku_lifecycle WHERE COALESCE(ma_hang, '') <> ''`

// PostgresHistory reads sales history from the company Postgres (the app's
// POSTGRES_URL). The session is read-only and each run has a time limit.
type PostgresHistory struct {
	URL string
}

// readOnly runs fn in a read-only transaction with a statement timeout.
func (p PostgresHistory) readOnly(ctx context.Context, fn func(tx *sql.Tx) error) error {
	url := strings.TrimSpace(p.URL)
	if url == "" {
		return fmt.Errorf("sales history: POSTGRES_URL is empty")
	}
	if !strings.Contains(url, "sslmode=") {
		if strings.Contains(url, "?") {
			url += "&sslmode=disable"
		} else {
			url += "?sslmode=disable"
		}
	}
	conn, err := sql.Open("postgres", url)
	if err != nil {
		return fmt.Errorf("open postgres: %w", err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin read-only: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // read-only
	if _, err := tx.ExecContext(ctx, "SET LOCAL statement_timeout = '300s'"); err != nil {
		return fmt.Errorf("statement timeout: %w", err)
	}
	return fn(tx)
}

// Lifecycles returns SKU → lifecycle bucket.
func (p PostgresHistory) Lifecycles(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	err := p.readOnly(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, skuLifecycleQuery)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var sku, bucket string
			if err := rows.Scan(&sku, &bucket); err != nil {
				return err
			}
			out[sku] = bucket
		}
		return rows.Err()
	})
	return out, err
}

func (p PostgresHistory) Purchases(ctx context.Context, salesTenant string, since time.Time, fn func(Purchase) error) error {
	if strings.TrimSpace(salesTenant) == "" {
		return fmt.Errorf("sales history: tenant not linked to the sales warehouse")
	}
	return p.readOnly(ctx, func(tx *sql.Tx) error { return p.purchases(ctx, tx, salesTenant, since, fn) })
}

func (p PostgresHistory) purchases(ctx context.Context, tx *sql.Tx, salesTenant string, since time.Time, fn func(Purchase) error) error {
	rows, err := tx.QueryContext(ctx, salesHistoryQuery, salesTenant, since.Format("2006-01-02"))
	if err != nil {
		return fmt.Errorf("query sales history: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p Purchase
		var qty, amount sql.NullFloat64
		if err := rows.Scan(&p.CustomerCode, &p.OrderRef, &p.OrderDate, &p.SKU, &p.ProductName, &qty, &amount); err != nil {
			return fmt.Errorf("scan sales history: %w", err)
		}
		p.Quantity, p.Amount = qty.Float64, amount.Float64
		if p.CustomerCode == "" || p.SKU == "" {
			continue
		}
		if err := fn(p); err != nil {
			return err
		}
	}
	return rows.Err()
}

// activeRunKey is the app_settings key of the purchases run readers see.
const activeRunKey = "recommend_active_run"

// ActiveRun is the purchases run in use. PrevRunID is kept one more refresh
// so a reader that started before a swap still finds its rows.
type ActiveRun struct {
	RunID       string `json:"run_id"`
	PrevRunID   string `json:"prev_run_id,omitempty"`
	Rows        int    `json:"rows"`
	Since       string `json:"since"`
	Months      int    `json:"months,omitempty"`
	SalesTenant string `json:"sales_tenant,omitempty"`
}

// LoadActiveRun returns the purchases run in use, zero before the first
// successful refresh.
func LoadActiveRun(ctx context.Context, gdb *gorm.DB, tenantID string) (ActiveRun, error) {
	var rows []models.AppSetting
	var a ActiveRun
	if err := gdb.WithContext(ctx).Where("tenant_id = ? AND setting_key = ?", tenantID, activeRunKey).Limit(1).Find(&rows).Error; err != nil {
		return a, err
	}
	if len(rows) == 0 || rows[0].ValuePlain == "" {
		return a, nil
	}
	err := json.Unmarshal([]byte(rows[0].ValuePlain), &a)
	return a, err
}

func setActiveRun(tx *gorm.DB, tenantID string, a ActiveRun) error {
	raw, _ := json.Marshal(a)
	return upsertSetting(tx, tenantID, activeRunKey, string(raw))
}

// StageHistory writes the purchases of [since, now] under a new run id that
// readers do not see yet, in short batches (no transaction is held open while
// the sales warehouse streams). On error the run's rows are removed.
func StageHistory(ctx context.Context, gdb *gorm.DB, tenantID, salesTenant string, since time.Time, src HistorySource) (string, int, error) {
	runID := pkg.NewUUID()
	now := time.Now()
	var batch []models.CustomerPurchase
	total := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := gdb.WithContext(ctx).CreateInBatches(batch, 500).Error; err != nil {
			return err
		}
		total += len(batch)
		batch = batch[:0]
		return nil
	}
	err := src.Purchases(ctx, salesTenant, since, func(p Purchase) error {
		batch = append(batch, models.CustomerPurchase{
			TenantID: tenantID, RunID: runID, CustomerCode: truncate(strings.ToUpper(strings.TrimSpace(p.CustomerCode)), 100),
			OrderRef: truncate(p.OrderRef, 100), OrderDate: p.OrderDate, SKU: truncate(strings.TrimSpace(p.SKU), 100),
			ProductName: truncate(p.ProductName, 255), Quantity: p.Quantity, Amount: p.Amount, SyncedAt: now,
		})
		if len(batch) >= 2000 {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	if err != nil {
		purgeRuns(context.WithoutCancel(ctx), gdb, tenantID, "run_id = ?", runID)
		return "", 0, err
	}
	return runID, total, nil
}

// checkStaged refuses a staged run that looks like a broken pull: no rows at
// all, or under half the rows of the run in use from the same source when
// the history window was not shortened in the settings.
func checkStaged(prev ActiveRun, rows, months int, salesTenant string) error {
	if rows == 0 {
		return fmt.Errorf("DB bán hàng trả 0 dòng; giữ dữ liệu cũ")
	}
	if prev.RunID == "" || prev.Rows == 0 || rows*2 >= prev.Rows {
		return nil
	}
	if prev.SalesTenant != salesTenant || (prev.Months > 0 && months < prev.Months) {
		return nil // another source, or a shorter window
	}
	return fmt.Errorf("DB bán hàng chỉ trả %d dòng, ít hơn một nửa lần trước (%d); giữ dữ liệu cũ", rows, prev.Rows)
}

// activeRunLocked reads the pointer with a shared lock, so it waits for a
// commit that is still finishing instead of reading the old value.
func activeRunLocked(ctx context.Context, gdb *gorm.DB, tenantID string) (ActiveRun, error) {
	var a ActiveRun
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.AppSetting
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id = ? AND setting_key = ?", tenantID, activeRunKey).Limit(1).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) > 0 && rows[0].ValuePlain != "" {
			return json.Unmarshal([]byte(rows[0].ValuePlain), &a)
		}
		return nil
	})
	return a, err
}

// purgeTimeout bounds one cleanup so a stuck MySQL cannot hold the
// tenant's refresh lock forever.
const purgeTimeout = 5 * time.Minute

// purgeRuns deletes purchases rows of the tenant matching cond, in chunks so
// no long lock is held.
func purgeRuns(ctx context.Context, gdb *gorm.DB, tenantID, cond string, args ...any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), purgeTimeout)
	defer cancel()
	purgeTable(ctx, gdb, &models.CustomerPurchase{}, tenantID, cond, args...)
}

// runModels are the per-run tables built from the purchases (their rows
// carry created_at where purchases carry synced_at).
var runModels = []any{&models.CustomerRepurchase{}, &models.RecCobuy{}, &models.RecLineStat{}}

// purgeModels deletes rows of the per-run model tables matching cond.
func purgeModels(ctx context.Context, gdb *gorm.DB, tenantID, cond string, args ...any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), purgeTimeout)
	defer cancel()
	for _, m := range runModels {
		purgeTable(ctx, gdb, m, tenantID, cond, args...)
	}
}

func purgeTable(ctx context.Context, gdb *gorm.DB, model any, tenantID, cond string, args ...any) {
	for {
		res := gdb.WithContext(ctx).Where("tenant_id = ?", tenantID).Where(cond, args...).Limit(5000).Delete(model)
		if res.Error != nil {
			log.Printf("[recommend] purge %T tenant=%s: %v", model, tenantID, res.Error)
			return
		}
		if res.RowsAffected < 5000 {
			return
		}
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// activeRunSQL selects the run id readers see, in the same statement as the
// rows, so a swap between two queries cannot hand out a deleted run.
// An empty run id is NULL, so it matches no row.
const activeRunSQL = ActiveRunSQL

// ActiveRunSQL is activeRunSQL for other packages: bind the tenant id.
const ActiveRunSQL = `(SELECT NULLIF(JSON_UNQUOTE(JSON_EXTRACT(s.value_plain, '$.run_id')), '') FROM app_settings s WHERE s.tenant_id = ? AND s.setting_key = '` + activeRunKey + `')`

// LoadPurchases returns the customers' stored purchases from the run in use,
// oldest first.
func LoadPurchases(ctx context.Context, gdb *gorm.DB, tenantID string, codes []string) ([]models.CustomerPurchase, error) {
	var rows []models.CustomerPurchase
	if len(codes) == 0 {
		return rows, nil
	}
	upper := make([]string, len(codes))
	for i, c := range codes {
		upper[i] = strings.ToUpper(strings.TrimSpace(c))
	}
	err := gdb.WithContext(ctx).Where("tenant_id = ? AND customer_code IN ? AND run_id = "+activeRunSQL, tenantID, upper, tenantID).
		Order("order_date").Find(&rows).Error
	return rows, err
}

// eachCustomerPurchases calls fn with every customer's purchases of a run,
// one customer at a time (oldest first), paging on (customer_code, id) so
// memory holds one page and one customer.
func eachCustomerPurchases(ctx context.Context, gdb *gorm.DB, tenantID, runID string, fn func(code string, purchases []models.CustomerPurchase) error) error {
	if runID == "" {
		return nil
	}
	const page = 5000
	var cur string
	var buf []models.CustomerPurchase
	emit := func() error {
		if len(buf) == 0 {
			return nil
		}
		sort.SliceStable(buf, func(i, j int) bool { return buf[i].OrderDate.Before(buf[j].OrderDate) })
		err := fn(cur, buf)
		buf = nil
		return err
	}
	afterCode, afterID := "", uint64(0)
	for {
		var batch []models.CustomerPurchase
		if err := gdb.WithContext(ctx).Where("tenant_id = ? AND run_id = ? AND (customer_code > ? OR (customer_code = ? AND id > ?))", tenantID, runID, afterCode, afterCode, afterID).
			Order("customer_code, id").Limit(page).Find(&batch).Error; err != nil {
			return err
		}
		for _, p := range batch {
			if p.CustomerCode != cur {
				if err := emit(); err != nil {
					return err
				}
				cur = p.CustomerCode
			}
			buf = append(buf, p)
		}
		if len(batch) < page {
			return emit()
		}
		last := batch[len(batch)-1]
		afterCode, afterID = last.CustomerCode, last.ID
	}
}

// LineStat is what a customer bought of one line.
type LineStat struct {
	Key      string
	Quantity float64
	Amount   float64
	Days     int // distinct order days
	First    time.Time
	Last     time.Time
	// Weight is the decayed weight Σ e^(-λΔt)·ln(1+qty) over order days.
	Weight float64
	// Orders are the order days with a positive net quantity, oldest first.
	Orders []DayQty
}

// DayQty is a line's net quantity on one order day (Vietnam calendar).
type DayQty struct {
	Day string
	// N numbers the day (days since 1970), for gaps without re-parsing.
	N   int
	At  time.Time
	Qty float64
}

// lineStats nets each (line, day) and keeps lines with a positive total.
// Purchases whose SKU is not in the catalog fall back to lookup (may be nil).
func lineStats(purchases []models.CustomerPurchase, lineOf func(sku string) string, lambda float64, now time.Time) map[string]*LineStat {
	type dayKey struct {
		line string
		day  string
	}
	net := map[dayKey]float64{}
	amount := map[string]float64{}
	dates := map[dayKey]time.Time{}
	for _, p := range purchases {
		line := lineOf(p.SKU)
		if line == "" {
			continue
		}
		k := dayKey{line, p.OrderDate.In(vnZone).Format("2006-01-02")}
		net[k] += p.Quantity
		amount[line] += p.Amount
		dates[k] = p.OrderDate
	}
	out := map[string]*LineStat{}
	for k, q := range net {
		if q <= 0 {
			continue
		}
		s := out[k.line]
		if s == nil {
			s = &LineStat{Key: k.line}
			out[k.line] = s
		}
		d := dates[k]
		s.Quantity += q
		s.Days++
		if s.First.IsZero() || d.Before(s.First) {
			s.First = d
		}
		if d.After(s.Last) {
			s.Last = d
		}
		s.Weight += decayWeight(lambda, now, d, q)
		s.Orders = append(s.Orders, DayQty{Day: k.day, N: dayNumber(k.day), At: d, Qty: q})
	}
	for line, s := range out {
		s.Amount = amount[line]
		sort.Slice(s.Orders, func(i, j int) bool { return s.Orders[i].Day < s.Orders[j].Day })
	}
	return out
}

// decayWeight is e^(-λ·Δt days)·ln(1+qty).
func decayWeight(lambda float64, now, at time.Time, qty float64) float64 {
	days := now.Sub(at).Hours() / 24
	if days < 0 {
		days = 0
	}
	return math.Exp(-lambda*days) * math.Log1p(qty)
}
