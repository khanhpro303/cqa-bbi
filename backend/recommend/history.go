package recommend

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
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

// HistorySource streams every sales line on or after since.
type HistorySource interface {
	Purchases(ctx context.Context, since time.Time, fn func(Purchase) error) error
}

// salesHistoryQuery reads the Cloudify sales warehouse (database bbi, schema
// cloudify): one row per sales document line (chi_tiet_id unique). Customer
// labels are "CODE - Name", so the code is the part before " - ". ma_hang is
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
WHERE s.tenant_code = 'bbi'
	AND s.model_goc = 'sale.document'
	AND s.so_luong_ban > 0 AND s.don_gia > 0
	AND COALESCE(s.ma_khach_hang, '') <> ''
	AND COALESCE(s.ma_hang, '') <> ''
	AND s.ngay_chung_tu >= $1
`

// skuLifecycleQuery reads each SKU's age bucket ("Mới (1-6 tháng)", "Ổn định
// (6 tháng - 1 năm)", "Cũ (1 - 3 năm)"). The recommender treats "Mới" as a
// newer model for upsell.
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

func (p PostgresHistory) Purchases(ctx context.Context, since time.Time, fn func(Purchase) error) error {
	return p.readOnly(ctx, func(tx *sql.Tx) error { return p.purchases(ctx, tx, since, fn) })
}

func (p PostgresHistory) purchases(ctx context.Context, tx *sql.Tx, since time.Time, fn func(Purchase) error) error {
	rows, err := tx.QueryContext(ctx, salesHistoryQuery, since.Format("2006-01-02"))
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

// ReplaceHistory stores the purchases of the window [since, now] for the
// tenant, replacing what the window held, and drops rows older than since.
func ReplaceHistory(ctx context.Context, gdb *gorm.DB, tenantID string, since time.Time, src HistorySource) (int, error) {
	now := time.Now()
	var batch []models.CustomerPurchase
	total := 0
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ?", tenantID).Delete(&models.CustomerPurchase{}).Error; err != nil {
			return err
		}
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			if err := tx.CreateInBatches(batch, 500).Error; err != nil {
				return err
			}
			total += len(batch)
			batch = batch[:0]
			return nil
		}
		if err := src.Purchases(ctx, since, func(p Purchase) error {
			batch = append(batch, models.CustomerPurchase{
				TenantID: tenantID, CustomerCode: truncate(strings.ToUpper(strings.TrimSpace(p.CustomerCode)), 100),
				OrderRef: truncate(p.OrderRef, 100), OrderDate: p.OrderDate, SKU: truncate(strings.TrimSpace(p.SKU), 100),
				ProductName: truncate(p.ProductName, 255), Quantity: p.Quantity, Amount: p.Amount, SyncedAt: now,
			})
			if len(batch) >= 2000 {
				return flush()
			}
			return nil
		}); err != nil {
			return err
		}
		return flush()
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// LoadPurchases returns a customer's stored purchases, oldest first.
func LoadPurchases(ctx context.Context, gdb *gorm.DB, tenantID string, codes []string) ([]models.CustomerPurchase, error) {
	var rows []models.CustomerPurchase
	if len(codes) == 0 {
		return rows, nil
	}
	upper := make([]string, len(codes))
	for i, c := range codes {
		upper[i] = strings.ToUpper(strings.TrimSpace(c))
	}
	err := gdb.WithContext(ctx).Where("tenant_id = ? AND customer_code IN ?", tenantID, upper).Order("order_date").Find(&rows).Error
	return rows, err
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
		k := dayKey{line, p.OrderDate.Format("2006-01-02")}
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
	}
	for line, s := range out {
		s.Amount = amount[line]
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
