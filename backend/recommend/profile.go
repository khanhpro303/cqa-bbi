package recommend

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// maxSegments is how many top product groups a profile keeps.
const maxSegments = 10

// skuVectorRetention keeps vectors of SKUs that left the catalog this long,
// so old purchases still shape a customer's taste.
const skuVectorRetention = 3 * 365 * 24 * time.Hour

// VectorFetcher streams the tenant's SKU vectors (engine.EachProductVector).
type VectorFetcher func(ctx context.Context, fn func(engine.ProductVector) error) error

// SyncSKUVectors copies every SKU vector from the product embedding store into
// rec_sku_vectors with the SKU's current line, groups and brand. SKUs no
// longer in the store keep their row until skuVectorRetention passes.
func SyncSKUVectors(ctx context.Context, gdb *gorm.DB, tenantID string, fetch VectorFetcher, lifecycle map[string]string) (int, error) {
	var rows []models.CachedProduct
	if err := gdb.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return 0, err
	}
	catalog := BuildCatalog(rows, nil, nil, nil)
	meta := map[string]models.CachedProduct{}
	for _, r := range rows {
		meta[strings.TrimSpace(r.MA)] = r
	}
	now := time.Now()
	var batch []models.RecSKUVector
	total := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := gdb.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "ma"}},
			DoUpdates: clause.AssignmentColumns([]string{"ma_cha", "line_key", "product_groups", "brand", "lifecycle", "dims", "vector", "label_hash", "last_seen_at", "updated_at"}),
		}).Create(&batch).Error
		total += len(batch)
		batch = batch[:0]
		return err
	}
	err := fetch(ctx, func(v engine.ProductVector) error {
		ma := strings.TrimSpace(v.MA)
		unit := normalize(v.Vector)
		if ma == "" || unit == nil {
			return nil
		}
		row := models.RecSKUVector{TenantID: tenantID, MA: truncate(ma, 100), MaCha: truncate(strings.TrimSpace(v.MaCha), 100),
			Dims: len(unit), Vector: EncodeVector(unit), LabelHash: truncate(v.LabelHash, 32), LastSeenAt: now, UpdatedAt: now,
			Lifecycle: truncate(lifecycle[ma], 60)}
		if m, ok := meta[ma]; ok {
			row.LineKey = truncate(catalog.LineOfSKU(ma), 255)
			if row.LineKey == "" {
				row.LineKey = truncate(lineKeyOf(m.TEN_DONG_BO_WEB, m.MA_CHA, m.MA), 255)
			}
			row.Groups = truncate(m.LIST_TEN_NHOM_VTHH, 500)
			row.Brand = truncate(strings.TrimSpace(m.NHAN_HIEU_NAME), 255)
		}
		batch = append(batch, row)
		if len(batch) >= 200 {
			return flush()
		}
		return nil
	})
	if err != nil {
		return total, err
	}
	if err := flush(); err != nil {
		return total, err
	}
	if err := gdb.WithContext(ctx).Where("tenant_id = ? AND last_seen_at < ?", tenantID, now.Add(-skuVectorRetention)).Delete(&models.RecSKUVector{}).Error; err != nil {
		log.Printf("[recommend] prune old SKU vectors tenant=%s: %v", tenantID, err)
	}
	return total, nil
}

// Segment is one product group's share of a customer's decayed purchases.
type Segment struct {
	Group string  `json:"group"`
	Share float64 `json:"share"`
}

// Profile is a customer's stored taste.
type Profile struct {
	CustomerCode string
	Vector       []float32
	Segments     []Segment
	Orders       int
	LastOrderAt  *time.Time
	// RFM scores ("R4F5M3") and segment name; Monetary is net sales of
	// the last 12 months.
	RFM         string
	RFMSegment  string
	RecencyDays int
	Frequency   int
	Monetary    float64
}

// LoadCustomerData reads the customers' profiles and purchases from one
// snapshot (a read-only REPEATABLE READ transaction), so a refresh or an
// unlink between the two reads cannot mix two runs or two sources.
func LoadCustomerData(ctx context.Context, gdb *gorm.DB, tenantID string, codes []string) ([]Profile, []models.CustomerPurchase, error) {
	snap, err := LoadCustomerSnapshot(ctx, gdb, tenantID, codes)
	return snap.Profiles, snap.Purchases, err
}

// CustomerSnapshot is what one read of a customer's data saw, with the run
// it came from (the run whose basket rules go with it).
type CustomerSnapshot struct {
	Profiles  []Profile
	Purchases []models.CustomerPurchase
	RunID     string
}

// LoadCustomerSnapshot reads the active run id, the customers' profiles and
// purchases in one read-only REPEATABLE READ transaction.
func LoadCustomerSnapshot(ctx context.Context, gdb *gorm.DB, tenantID string, codes []string) (CustomerSnapshot, error) {
	var snap CustomerSnapshot
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		run, err := LoadActiveRun(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		snap.RunID = run.RunID
		if len(codes) == 0 {
			return nil
		}
		if snap.Profiles, err = LoadProfiles(ctx, tx, tenantID, codes); err != nil {
			return err
		}
		snap.Purchases, err = LoadPurchases(ctx, tx, tenantID, codes)
		return err
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	return snap, err
}

// LoadProfiles reads the stored profiles of the codes; missing ones are left
// out.
func LoadProfiles(ctx context.Context, gdb *gorm.DB, tenantID string, codes []string) ([]Profile, error) {
	if len(codes) == 0 {
		return nil, nil
	}
	upper := make([]string, len(codes))
	for i, c := range codes {
		upper[i] = strings.ToUpper(strings.TrimSpace(c))
	}
	var rows []models.CustomerTasteProfile
	// Only profiles of the run readers see (an unlink or a swap moves it).
	if err := gdb.WithContext(ctx).Where("tenant_id = ? AND customer_code IN ? AND run_id = "+activeRunSQL, tenantID, upper, tenantID).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Profile, 0, len(rows))
	for _, r := range rows {
		p := Profile{CustomerCode: r.CustomerCode, Orders: r.Orders, LastOrderAt: r.LastOrderAt,
			RFM: r.RFM, RFMSegment: r.RFMSegment, RecencyDays: r.RecencyDays, Frequency: r.Frequency, Monetary: r.Monetary}
		if v, err := DecodeVector(r.Vector, r.Dims); err == nil {
			p.Vector = v
		}
		_ = json.Unmarshal([]byte(r.Segments), &p.Segments)
		out = append(out, p)
	}
	return out, nil
}

// MergeProfiles combines a customer's several codes (shops) into one
// taste; nil when there is none.
func MergeProfiles(profiles []Profile, dims int) *Profile {
	if len(profiles) == 0 {
		return nil
	}
	if len(profiles) == 1 && (dims == 0 || len(profiles[0].Vector) == dims) {
		return &profiles[0]
	}
	var acc accumulator
	shares := map[string]float64{}
	var merged Profile
	for _, p := range profiles {
		w := float64(p.Orders)
		if w <= 0 {
			w = 1
		}
		if dims == 0 || len(p.Vector) == dims {
			acc.add(p.Vector, w)
		}
		for _, s := range p.Segments {
			shares[s.Group] += s.Share * w
		}
		merged.Orders += p.Orders
		merged.Frequency += p.Frequency
		merged.Monetary += p.Monetary
		if merged.RFM == "" || p.RecencyDays < merged.RecencyDays {
			// The shop that ordered last speaks for the customer.
			merged.RFM, merged.RFMSegment, merged.RecencyDays = p.RFM, p.RFMSegment, p.RecencyDays
		}
		if p.LastOrderAt != nil && (merged.LastOrderAt == nil || p.LastOrderAt.After(*merged.LastOrderAt)) {
			merged.LastOrderAt = p.LastOrderAt
		}
	}
	merged.Vector = acc.mean()
	merged.Segments = topSegments(shares, maxSegments)
	return &merged
}

func topSegments(weights map[string]float64, n int) []Segment {
	var total float64
	for _, w := range weights {
		total += w
	}
	if total <= 0 {
		return nil
	}
	out := make([]Segment, 0, len(weights))
	for g, w := range weights {
		out = append(out, Segment{Group: g, Share: w / total})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Share != out[j].Share {
			return out[i].Share > out[j].Share
		}
		return out[i].Group < out[j].Group
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// tasteSources resolves a purchased SKU to a vector key, its vector and its
// groups: the catalog line when the SKU is still sold, else the SKU's own
// stored vector (discontinued products still say something about taste).
// tasteSources maps a sold SKU to what it says about taste: its catalog
// line, or for a SKU that left the catalog its stored vector ("~SKU").
// stored and vectors are keyed by upper-case SKU.
type tasteSources struct {
	catalog  *Catalog
	stored   map[string]models.RecSKUVector
	vectors  map[string][]float32
	excluded map[string]bool
	// active are the upper-case SKUs still in cached_products: one that is
	// not on a catalog line was left out on purpose (excluded group,
	// unmapped "_DK" copy) and must not come back through its old vector.
	active map[string]bool
}

func (t tasteSources) key(sku string) string {
	if k := t.catalog.LineOfSKU(sku); k != "" {
		return k
	}
	sku = strings.ToUpper(strings.TrimSpace(sku))
	if t.active[sku] {
		return ""
	}
	row, ok := t.stored[sku]
	if !ok || len(t.vectors[sku]) == 0 || engine.IsDKCopy(row.MA, row.MaCha) {
		return ""
	}
	for _, g := range SplitGroups(row.Groups) {
		if t.excluded[strings.ToLower(g)] {
			return ""
		}
	}
	return "~" + sku
}

func (t tasteSources) vector(key string) []float32 {
	if strings.HasPrefix(key, "~") {
		return t.vectors[key[1:]]
	}
	if l := t.catalog.Line(key); l != nil {
		return l.Vector
	}
	return nil
}

func (t tasteSources) groups(key string) []string {
	if strings.HasPrefix(key, "~") {
		return SplitGroups(t.stored[key[1:]].Groups)
	}
	if l := t.catalog.Line(key); l != nil {
		return l.Groups
	}
	return nil
}

// BuildTaste computes one customer's profile from their purchases.
func BuildTaste(code string, purchases []models.CustomerPurchase, src tasteSources, lambda float64, now time.Time) (models.CustomerTasteProfile, bool) {
	stats := lineStats(purchases, src.key, lambda, now)
	var acc accumulator
	weights := map[string]float64{}
	vectorKeys := 0
	for key, s := range stats {
		if acc.add(src.vector(key), s.Weight) {
			vectorKeys++
		}
		groups := src.groups(key)
		for _, g := range groups {
			weights[g] += s.Weight / float64(len(groups))
		}
	}
	// A customer with no product vector still gets a row (Dims 0): it
	// carries their RFM scores and groups.
	vec := acc.mean()
	orders := map[string]bool{}
	var last time.Time
	for _, p := range purchases {
		if p.Quantity <= 0 {
			continue
		}
		orders[p.OrderDate.In(vnZone).Format("2006-01-02")] = true
		if p.OrderDate.After(last) {
			last = p.OrderDate
		}
	}
	if len(orders) == 0 {
		return models.CustomerTasteProfile{}, false
	}
	segments, _ := json.Marshal(topSegments(weights, maxSegments))
	row := models.CustomerTasteProfile{
		CustomerCode: code, Orders: len(orders), Lines: len(stats),
		VectorSKUs: vectorKeys, Segments: string(segments), UpdatedAt: now,
	}
	if vec != nil {
		row.Dims, row.Vector = len(vec), EncodeVector(vec)
	}
	if !last.IsZero() {
		row.LastOrderAt = &last
	}
	return row, true
}

// Built is what a refresh computes from one purchases run.
type Built struct {
	Profiles []models.CustomerTasteProfile
	// Cycles are the customers' repurchase cycles (layer 1.2).
	Cycles []models.CustomerRepurchase
	// Cobuy are the basket co-occurrence rules (layer 1.3) and Lines the
	// per-line sales across customers.
	Cobuy []models.RecCobuy
	Lines []models.RecLineStat
	// Baskets counted for co-occurrence, and those skipped as too large.
	Baskets        int
	SkippedBaskets int
	// ApproximatePairs: too many distinct pairs, rare ones were dropped.
	ApproximatePairs bool
}

// BuildModels computes, in memory, every customer's taste profile with RFM
// scores and repurchase cycles, and the tenant's co-occurrence rules and
// line sales, from a purchases run. Nothing is written: StageModels and
// CommitRefresh do that.
func BuildModels(ctx context.Context, gdb *gorm.DB, tenantID, runID string, s Settings, now time.Time) (*Built, error) {
	var products []models.CachedProduct
	if err := gdb.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&products).Error; err != nil {
		return nil, err
	}
	vectors, lifecycle, err := loadSKUVectors(ctx, gdb, tenantID)
	if err != nil {
		return nil, err
	}
	var storedRows []models.RecSKUVector
	if err := gdb.WithContext(ctx).Select("tenant_id, ma, ma_cha, line_key, product_groups, brand").Where("tenant_id = ?", tenantID).Find(&storedRows).Error; err != nil {
		return nil, err
	}
	catalog := BuildCatalog(products, vectors, lifecycle, s.ExcludedGroups)
	src := tasteSources{catalog: catalog, stored: map[string]models.RecSKUVector{}, vectors: map[string][]float32{}, excluded: map[string]bool{}, active: map[string]bool{}}
	for _, p := range products {
		src.active[strings.ToUpper(strings.TrimSpace(p.MA))] = true
	}
	for ma, v := range vectors {
		// A taste vector must live in the catalog's space to be compared.
		if len(v) == catalog.Dims {
			src.vectors[strings.ToUpper(ma)] = v
		}
	}
	for _, r := range storedRows {
		src.stored[strings.ToUpper(r.MA)] = r
	}
	for _, g := range s.ExcludedGroups {
		src.excluded[strings.ToLower(strings.TrimSpace(g))] = true
	}
	out := &Built{}
	counter := newCobuyCounter(s.CobuyMaxBasketLines)
	lines := newLineAggregator()
	rfm := map[string]rfmValue{}
	// The window cannot reach past the history the run read.
	cobuyCut := now.In(vnZone).AddDate(0, -min(s.CobuyMonths, s.HistoryMonths), 0).Format(dateLayout)
	err = eachCustomerPurchases(ctx, gdb, tenantID, runID, func(code string, purchases []models.CustomerPurchase) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, ok := BuildTaste(code, purchases, src, s.Lambda(), now)
		if ok {
			row.TenantID, row.RunID = tenantID, runID
			out.Profiles = append(out.Profiles, row)
		}
		if v, ok := rfmOf(purchases, now, rfmWindow(s)); ok {
			rfm[code] = v
		}
		// Cycles and baskets count lines still sold (the catalog's lines).
		stats := lineStats(purchases, catalog.LineOfSKU, s.Lambda(), now)
		for _, c := range cyclesOf(stats, s, now) {
			out.Cycles = append(out.Cycles, cycleRow(tenantID, runID, code, c))
		}
		baskets := map[string][]basketItem{}
		for key, st := range stats {
			lines.add(st)
			for _, o := range st.Orders {
				if o.Day >= cobuyCut {
					baskets[o.Day] = append(baskets[o.Day], basketItem{line: key, qty: o.Qty})
				}
			}
		}
		for _, b := range baskets {
			counter.add(b)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	scoreRFM(out.Profiles, rfm)
	out.Cobuy = counter.rows(tenantID, runID, s)
	out.Lines = lines.rows(tenantID, runID)
	out.Baskets, out.SkippedBaskets, out.ApproximatePairs = len(counter.baskets), counter.skipped, counter.approximate
	return out, nil
}

// StageModels writes a run's cycles, co-occurrence rules and line sales
// under its run id; readers see them once CommitRefresh points at the run.
func StageModels(ctx context.Context, gdb *gorm.DB, b *Built) error {
	now := time.Now()
	for i := range b.Cycles {
		b.Cycles[i].CreatedAt = now
	}
	for i := range b.Cobuy {
		b.Cobuy[i].CreatedAt = now
	}
	for i := range b.Lines {
		b.Lines[i].CreatedAt = now
	}
	if err := createBatches(ctx, gdb, b.Cycles); err != nil {
		return err
	}
	if err := createBatches(ctx, gdb, b.Cobuy); err != nil {
		return err
	}
	return createBatches(ctx, gdb, b.Lines)
}

func createBatches[T any](ctx context.Context, gdb *gorm.DB, rows []T) error {
	for start := 0; start < len(rows); start += 500 {
		end := min(start+500, len(rows))
		if err := gdb.WithContext(ctx).Create(rows[start:end]).Error; err != nil {
			return err
		}
	}
	return nil
}

// ErrSourceChanged: the tenant's sales source was changed while the refresh
// ran; its data is not published.
var ErrSourceChanged = errors.New("mã tenant DB bán hàng vừa đổi trong lúc làm mới; bỏ kết quả lần này")

// ErrRunMoved: another refresh published since this one started.
var ErrRunMoved = errors.New("một lần làm mới khác đã công bố dữ liệu trong lúc chạy; bỏ kết quả lần này")

// CommitRefresh writes the new profiles, deletes the profiles of other runs
// and points readers at the new purchases run (and the cycles and basket
// rules StageModels wrote under it), in one transaction, after
// checking the sales source is still the one the run read. PurgeOldRuns
// deletes older runs' rows afterwards.
//
// link is the stored sales source the refresh saw (it differs from
// run.SalesTenant when the operator revoked it). started is when the refresh
// began: only rows synced before it are purged, so a later refresh's staged
// rows survive even if this one lost its lock.
func CommitRefresh(ctx context.Context, gdb *gorm.DB, tenantID string, profiles []models.CustomerTasteProfile, run, prev ActiveRun, link string, started time.Time) error {
	now := time.Now()
	for i := range profiles {
		profiles[i].RunID, profiles[i].UpdatedAt = run.RunID, now
	}
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var src []models.AppSetting
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND setting_key = ?", tenantID, SalesSourceKey).Limit(1).Find(&src).Error; err != nil {
			return err
		}
		current := ""
		if len(src) > 0 {
			current = strings.TrimSpace(src[0].ValuePlain)
		}
		if current != link {
			return ErrSourceChanged
		}
		// Fence: the run in use must still be the one this refresh started
		// from (another server cannot have published meanwhile).
		var ptr []models.AppSetting
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND setting_key = ?", tenantID, activeRunKey).Limit(1).Find(&ptr).Error; err != nil {
			return err
		}
		var cur ActiveRun
		if len(ptr) > 0 && ptr[0].ValuePlain != "" {
			if err := json.Unmarshal([]byte(ptr[0].ValuePlain), &cur); err != nil {
				return err
			}
		}
		if cur.RunID != prev.RunID {
			return ErrRunMoved
		}
		for start := 0; start < len(profiles); start += 200 {
			end := min(start+200, len(profiles))
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(profiles[start:end]).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("tenant_id = ? AND run_id <> ?", tenantID, run.RunID).Delete(&models.CustomerTasteProfile{}).Error; err != nil {
			return err
		}
		return setActiveRun(tx, tenantID, run)
	})
	return err
}

// PurgeOldRuns deletes purchases, cycles and basket rules of runs other than
// the published one and its predecessor, written before started. The caller
// checks it still holds the tenant's refresh lock first, so no later
// refresh is staging rows.
func PurgeOldRuns(ctx context.Context, gdb *gorm.DB, tenantID string, run ActiveRun, started time.Time) {
	keep := []string{"-"} // never empty: NOT IN () is invalid
	for _, id := range []string{run.RunID, run.PrevRunID} {
		if id != "" {
			keep = append(keep, id)
		}
	}
	purgeRuns(context.WithoutCancel(ctx), gdb, tenantID, "run_id NOT IN ? AND synced_at < ?", keep, started)
	purgeModels(context.WithoutCancel(ctx), gdb, tenantID, "run_id NOT IN ? AND created_at < ?", keep, started)
}
