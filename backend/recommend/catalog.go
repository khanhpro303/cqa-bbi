package recommend

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// Variant is one orderable SKU of a line.
type Variant struct {
	SKU    string
	Parent string
	Groups string // raw LIST_TEN_NHOM_VTHH, for the caller's product scope
	Brand  string
	Price  float64
}

// Line is a product line (web name, or parent code when the SKU has none):
// the unit the recommender suggests. Colour and size variants share it.
type Line struct {
	Key      string
	Parents  []string
	Groups   []string
	Brand    string
	PriceMin float64 // lowest non-zero variant price, 0 when unpriced
	PriceMax float64
	Variants []Variant
	// Vector is the normalized mean of the variants' product vectors, nil
	// when none of them has one yet.
	Vector []float32
	// New: a variant is in the "Mới" (first 1-6 months) lifecycle bucket.
	New bool
}

// Catalog is the recommender's view of the product cache.
type Catalog struct {
	Lines []*Line
	byKey map[string]*Line
	// skuLine maps every cached SKU, "_DK" copies included, to its line.
	skuLine map[string]string
	// parentLine maps parent codes (real and "_DK") to the line.
	parentLine map[string]string
	Dims       int
	BuiltAt    time.Time
}

// Line returns the line with key k.
func (c *Catalog) Line(k string) *Line { return c.byKey[k] }

// LineOfSKU returns the line key of a cached SKU, "" when unknown.
func (c *Catalog) LineOfSKU(sku string) string {
	return c.skuLine[strings.ToUpper(strings.TrimSpace(sku))]
}

// LineOfParent returns the line key of a parent code, "" when unknown.
func (c *Catalog) LineOfParent(code string) string {
	return c.parentLine[strings.ToUpper(strings.TrimSpace(code))]
}

// VectorLines counts lines that have a vector.
func (c *Catalog) VectorLines() int {
	n := 0
	for _, l := range c.Lines {
		if l.Vector != nil {
			n++
		}
	}
	return n
}

// SplitGroups splits a LIST_TEN_NHOM_VTHH value the way the product scope
// check does.
func SplitGroups(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '|' || r == '\n' })
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// lineKeyOf names a cache row's line: web name, else the real parent code,
// else the SKU. Same buckets as the cart's product lines.
func lineKeyOf(webName, maCha, ma string) string {
	if s := strings.TrimSpace(webName); s != "" {
		return s
	}
	if s := engine.RealParentOf(maCha); s != "" {
		return s
	}
	return strings.TrimSpace(ma)
}

// BuildCatalog groups product rows into lines and attaches vectors. Rows of
// excluded groups are left out; "_DK" copies are mapped to their real line
// but never become variants.
func BuildCatalog(rows []models.CachedProduct, vectors map[string][]float32, lifecycle map[string]string, excludedGroups []string) *Catalog {
	c := &Catalog{byKey: map[string]*Line{}, skuLine: map[string]string{}, parentLine: map[string]string{}, BuiltAt: time.Now()}
	excluded := map[string]bool{}
	for _, g := range excludedGroups {
		excluded[strings.ToLower(strings.TrimSpace(g))] = true
	}
	isExcluded := func(raw string) bool {
		for _, g := range SplitGroups(raw) {
			if excluded[strings.ToLower(g)] {
				return true
			}
		}
		return false
	}
	var copies []models.CachedProduct
	acc := map[string]*accumulator{}
	for _, r := range rows {
		if strings.TrimSpace(r.MA) == "" {
			continue
		}
		if engine.IsDKCopy(r.MA, r.MA_CHA) {
			copies = append(copies, r)
			continue
		}
		if isExcluded(r.LIST_TEN_NHOM_VTHH) {
			continue
		}
		key := lineKeyOf(r.TEN_DONG_BO_WEB, r.MA_CHA, r.MA)
		line := c.byKey[key]
		if line == nil {
			line = &Line{Key: key}
			c.byKey[key] = line
			c.Lines = append(c.Lines, line)
			acc[key] = &accumulator{}
		}
		parent := strings.TrimSpace(r.MA_CHA)
		if parent != "" && !contains(line.Parents, parent) {
			line.Parents = append(line.Parents, parent)
		}
		for _, g := range SplitGroups(r.LIST_TEN_NHOM_VTHH) {
			if !containsFold(line.Groups, g) {
				line.Groups = append(line.Groups, g)
			}
		}
		if line.Brand == "" {
			line.Brand = strings.TrimSpace(r.NHAN_HIEU_NAME)
		}
		if p := r.DON_GIA_BAN; p > 0 {
			if line.PriceMin == 0 || p < line.PriceMin {
				line.PriceMin = p
			}
			if p > line.PriceMax {
				line.PriceMax = p
			}
		}
		line.Variants = append(line.Variants, Variant{SKU: strings.TrimSpace(r.MA), Parent: parent, Groups: r.LIST_TEN_NHOM_VTHH, Brand: r.NHAN_HIEU_NAME, Price: r.DON_GIA_BAN})
		c.skuLine[strings.ToUpper(strings.TrimSpace(r.MA))] = key
		if parent != "" {
			c.parentLine[strings.ToUpper(parent)] = key
		}
		if IsNewLifecycle(lifecycle[strings.TrimSpace(r.MA)]) {
			line.New = true
		}
		if v := vectors[strings.TrimSpace(r.MA)]; len(v) > 0 {
			if c.Dims == 0 {
				c.Dims = len(v)
			}
			acc[key].add(normalize(v), 1)
		}
	}
	// "_DK" copies hold stock of the real line and appear in sales history.
	for _, r := range copies {
		real := engine.RealParentOf(r.MA_CHA)
		key := c.parentLine[strings.ToUpper(real)]
		if key == "" {
			if k := strings.TrimSpace(r.TEN_DONG_BO_WEB); k != "" && c.byKey[k] != nil {
				key = k
			}
		}
		if key == "" {
			continue
		}
		c.skuLine[strings.ToUpper(strings.TrimSpace(r.MA))] = key
		if p := strings.TrimSpace(r.MA_CHA); p != "" {
			c.parentLine[strings.ToUpper(p)] = key
		}
	}
	for _, l := range c.Lines {
		l.Vector = acc[l.Key].mean()
		if c.Dims > 0 && len(l.Vector) != c.Dims {
			l.Vector = nil
		}
		sort.Strings(l.Parents)
	}
	sort.Slice(c.Lines, func(i, j int) bool { return c.Lines[i].Key < c.Lines[j].Key })
	return c
}

// IsNewLifecycle reports whether a lifecycle bucket is the newest one.
func IsNewLifecycle(bucket string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(bucket)), "mới")
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

func overlapFold(a, b []string) bool {
	for _, x := range a {
		if containsFold(b, x) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Per-tenant catalog cache.

const catalogTTL = 30 * time.Minute

type catalogEntry struct {
	catalog *Catalog
	loaded  time.Time
}

var (
	catalogMu    sync.Mutex
	catalogCache = map[string]catalogEntry{}
)

// LoadCatalog returns the tenant's catalog, rebuilt from MySQL at most every
// catalogTTL or after InvalidateCatalog.
func LoadCatalog(ctx context.Context, tenantID string, excludedGroups []string) (*Catalog, error) {
	catalogMu.Lock()
	entry, ok := catalogCache[tenantID]
	catalogMu.Unlock()
	if ok && time.Since(entry.loaded) < catalogTTL {
		return entry.catalog, nil
	}
	c, err := buildCatalogFromDB(ctx, db.DB, tenantID, excludedGroups)
	if err != nil {
		return nil, err
	}
	catalogMu.Lock()
	catalogCache[tenantID] = catalogEntry{catalog: c, loaded: time.Now()}
	catalogMu.Unlock()
	return c, nil
}

// InvalidateCatalog drops the cached catalog of a tenant.
func InvalidateCatalog(tenantID string) {
	catalogMu.Lock()
	delete(catalogCache, tenantID)
	catalogMu.Unlock()
}

func buildCatalogFromDB(ctx context.Context, gdb *gorm.DB, tenantID string, excludedGroups []string) (*Catalog, error) {
	var rows []models.CachedProduct
	if err := gdb.WithContext(ctx).Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return nil, err
	}
	vectors, lifecycle, err := loadSKUVectors(ctx, gdb, tenantID)
	if err != nil {
		return nil, err
	}
	return BuildCatalog(rows, vectors, lifecycle, excludedGroups), nil
}

// loadSKUVectors reads the tenant's stored SKU vectors and lifecycle buckets.
func loadSKUVectors(ctx context.Context, gdb *gorm.DB, tenantID string) (map[string][]float32, map[string]string, error) {
	out := map[string][]float32{}
	lifecycle := map[string]string{}
	var batch []models.RecSKUVector
	err := gdb.WithContext(ctx).Model(&models.RecSKUVector{}).Where("tenant_id = ?", tenantID).
		FindInBatches(&batch, 500, func(tx *gorm.DB, _ int) error {
			for _, r := range batch {
				if v, err := DecodeVector(r.Vector, r.Dims); err == nil {
					out[r.MA] = v
				}
				if r.Lifecycle != "" {
					lifecycle[r.MA] = r.Lifecycle
				}
			}
			return nil
		}).Error
	return out, lifecycle, err
}

// Resolve finds the line a user's product text names: an exact SKU, parent
// code or line name, else the shortest line name containing the text. ""
// when nothing matches (callers may then try the fuzzy product matcher).
func (c *Catalog) Resolve(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	if k := c.LineOfSKU(t); k != "" {
		return k
	}
	if k := c.LineOfParent(t); k != "" {
		return k
	}
	needle := foldText(t)
	best := ""
	for _, l := range c.Lines {
		name := foldText(l.Key)
		if name == needle {
			return l.Key
		}
		if len([]rune(needle)) >= 3 && strings.Contains(name, needle) && (best == "" || len(l.Key) < len(best)) {
			best = l.Key
		}
	}
	return best
}

func foldText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}
