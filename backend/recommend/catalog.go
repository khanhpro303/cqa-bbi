package recommend

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

// Variant is one orderable SKU of a line.
type Variant struct {
	SKU    string
	Parent string
	Groups string // raw LIST_TEN_NHOM_VTHH, for the caller's product scope
	Brand  string
	Price  float64
	// New: the SKU is in the "Mới" (first 1-6 months) lifecycle bucket.
	New bool
	// vector is the SKU's unit vector, kept only on lines whose variants
	// differ in group or brand (where a product scope can split the line).
	vector []float32
}

// LineCopy is an ERP "_DK" copy of a line's SKU: never offered, but its stock
// is the line's stock too. Parent is the real parent code it copies.
type LineCopy struct {
	SKU    string
	Parent string
	Groups string // the copy's own raw groups and brand, for scope checks
	Brand  string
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
	// Copies are the line's "_DK" copy SKUs.
	Copies []LineCopy
	// mixed: variants differ in group or brand, so they carry their own
	// vectors for scoped views.
	mixed bool
}

// scoped returns the line as a caller limited to allowed variants sees it:
// parents, groups, brand and prices come from those variants only. nil when
// none is allowed. allowed nil keeps the line as is.
func (l *Line) scoped(allowed func(Variant) bool) *Line {
	if allowed == nil {
		return l
	}
	var kept []Variant
	for _, v := range l.Variants {
		if allowed(v) {
			kept = append(kept, v)
		}
	}
	switch {
	case len(kept) == 0:
		return nil
	case len(kept) == len(l.Variants):
		return l
	}
	out := &Line{Key: l.Key, Variants: kept}
	for _, v := range kept {
		if v.New {
			out.New = true
		}
		if p := strings.TrimSpace(v.Parent); p != "" && !containsFold(out.Parents, p) {
			out.Parents = append(out.Parents, p)
		}
		for _, g := range SplitGroups(v.Groups) {
			if !containsFold(out.Groups, g) {
				out.Groups = append(out.Groups, g)
			}
		}
		if out.Brand == "" {
			out.Brand = strings.TrimSpace(v.Brand)
		}
		if v.Price > 0 {
			if out.PriceMin == 0 || v.Price < out.PriceMin {
				out.PriceMin = v.Price
			}
			if v.Price > out.PriceMax {
				out.PriceMax = v.Price
			}
		}
	}
	sort.Strings(out.Parents)
	// Vector and stock come from the kept variants only.
	if !l.mixed {
		out.Vector = l.Vector
	} else {
		var acc accumulator
		for _, v := range kept {
			acc.add(v.vector, 1)
		}
		out.Vector = acc.mean()
	}
	for _, cp := range l.Copies {
		if cp.Parent != "" && containsFold(out.Parents, cp.Parent) {
			out.Copies = append(out.Copies, cp)
		}
	}
	return out
}

// Catalog is the recommender's view of the product cache.
type Catalog struct {
	Lines []*Line
	byKey map[string]*Line
	// skuLine maps every cached SKU, "_DK" copies included, to its line.
	skuLine map[string]string
	// skuImage maps every cached SKU (uppercased) to its LINK_ANH URL.
	skuImage map[string]string
	// parentLine maps parent codes (real and "_DK") to the line.
	parentLine map[string]string
	// excludedSKU holds SKUs of excluded groups (promotions, samples,
	// supplies...), "_DK" copies included: they are not products.
	excludedSKU map[string]bool
	Dims        int
	BuiltAt     time.Time
}

// Line returns the line with key k.
func (c *Catalog) Line(k string) *Line { return c.byKey[k] }

// LineOfSKU returns the line key of a cached SKU, "" when unknown.
func (c *Catalog) LineOfSKU(sku string) string {
	return c.skuLine[strings.ToUpper(strings.TrimSpace(sku))]
}

// ImageOfSKU returns the cached image URL for a SKU (falling back to the
// base SKU for "_DK" copies), or "" when missing.
func (c *Catalog) ImageOfSKU(sku string) string {
	if c == nil {
		return ""
	}
	key := strings.ToUpper(strings.TrimSpace(sku))
	if key == "" {
		return ""
	}
	if img := c.skuImage[key]; img != "" {
		return img
	}
	if base, ok := strings.CutSuffix(key, "_DK"); ok && base != "" {
		return c.skuImage[base]
	}
	return ""
}

// IsExcludedSKU reports whether sku belongs to an excluded product group.
func (c *Catalog) IsExcludedSKU(sku string) bool {
	return c.excludedSKU[strings.ToUpper(strings.TrimSpace(sku))]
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
	c := &Catalog{byKey: map[string]*Line{}, skuLine: map[string]string{}, skuImage: map[string]string{}, parentLine: map[string]string{}, excludedSKU: map[string]bool{}, BuiltAt: time.Now()}
	recordSKUImage := func(sku, link string) {
		key := strings.ToUpper(strings.TrimSpace(sku))
		img := strings.TrimSpace(link)
		if key != "" && img != "" && c.skuImage[key] == "" {
			c.skuImage[key] = img
		}
	}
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
	c.Dims = dominantDims(rows, vectors)
	var copies []models.CachedProduct
	acc := map[string]*accumulator{}
	excludedParents := map[string]bool{}
	for _, r := range rows {
		if strings.TrimSpace(r.MA) == "" {
			continue
		}
		if engine.IsDKCopy(r.MA, r.MA_CHA) {
			copies = append(copies, r)
			continue
		}
		if isExcluded(r.LIST_TEN_NHOM_VTHH) {
			if p := strings.TrimSpace(r.MA_CHA); p != "" {
				excludedParents[strings.ToUpper(p)] = true
			}
			c.excludedSKU[strings.ToUpper(strings.TrimSpace(r.MA))] = true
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
		if parent != "" && !containsFold(line.Parents, parent) {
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
		isNew := IsNewLifecycle(lifecycle[strings.TrimSpace(r.MA)])
		line.Variants = append(line.Variants, Variant{SKU: strings.TrimSpace(r.MA), Parent: parent, Groups: r.LIST_TEN_NHOM_VTHH, Brand: r.NHAN_HIEU_NAME, Price: r.DON_GIA_BAN, New: isNew})
		c.skuLine[strings.ToUpper(strings.TrimSpace(r.MA))] = key
		recordSKUImage(r.MA, r.LINK_ANH)
		if parent != "" {
			c.parentLine[strings.ToUpper(parent)] = key
		}
		if isNew {
			line.New = true
		}
		if v := vectors[strings.TrimSpace(r.MA)]; len(v) > 0 && len(v) == c.Dims {
			unit := normalize(v)
			acc[key].add(unit, 1)
			line.Variants[len(line.Variants)-1].vector = unit
		}
	}
	// "_DK" copies hold stock of the real line and appear in sales history.
	for _, r := range copies {
		// A copy filed under an excluded group (a promotion copy...) says
		// nothing about the real line.
		if isExcluded(r.LIST_TEN_NHOM_VTHH) {
			c.excludedSKU[strings.ToUpper(strings.TrimSpace(r.MA))] = true
			continue
		}
		real := engine.RealParentOf(r.MA_CHA)
		var key string
		if real != "" {
			// Only through its real parent: a copy of an excluded or unknown
			// parent must not join another line by sharing its web name.
			if excludedParents[strings.ToUpper(real)] {
				c.excludedSKU[strings.ToUpper(strings.TrimSpace(r.MA))] = true
				continue
			}
			key = c.parentLine[strings.ToUpper(real)]
		} else if k := strings.TrimSpace(r.TEN_DONG_BO_WEB); k != "" && c.byKey[k] != nil {
			key = k
		}
		if key == "" {
			continue
		}
		c.skuLine[strings.ToUpper(strings.TrimSpace(r.MA))] = key
		recordSKUImage(r.MA, r.LINK_ANH)
		c.byKey[key].Copies = append(c.byKey[key].Copies, LineCopy{SKU: strings.TrimSpace(r.MA), Parent: real, Groups: r.LIST_TEN_NHOM_VTHH, Brand: r.NHAN_HIEU_NAME})
		if p := strings.TrimSpace(r.MA_CHA); p != "" {
			c.parentLine[strings.ToUpper(p)] = key
		}
	}
	for _, l := range c.Lines {
		l.Vector = acc[l.Key].mean()
		if c.Dims > 0 && len(l.Vector) != c.Dims {
			l.Vector = nil
		}
		l.mixed = mixedScope(l.Variants)
		if !l.mixed || l.Vector == nil {
			for i := range l.Variants {
				l.Variants[i].vector = nil // not needed: every scope keeps all or none
			}
		}
		sort.Strings(l.Parents)
	}
	sort.Slice(c.Lines, func(i, j int) bool { return c.Lines[i].Key < c.Lines[j].Key })
	return c
}

// mixedScope reports whether a product scope (groups, brand, parent) could
// keep some variants of the line and drop others.
func mixedScope(vs []Variant) bool {
	same := func(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
	for _, v := range vs[1:] {
		if !same(v.Groups, vs[0].Groups) || !same(v.Brand, vs[0].Brand) || !same(v.Parent, vs[0].Parent) {
			return true
		}
	}
	return false
}

// dominantDims is the vector length most of the catalog's SKUs have: after a
// change of embedding model the store briefly holds two lengths, and the
// majority wins instead of whichever map entry came first.
func dominantDims(rows []models.CachedProduct, vectors map[string][]float32) int {
	count := map[int]int{}
	for _, r := range rows {
		if v := vectors[strings.TrimSpace(r.MA)]; len(v) > 0 {
			count[len(v)]++
		}
	}
	best, bestN := 0, 0
	for d, n := range count {
		if n > bestN || (n == bestN && d > best) {
			best, bestN = d, n
		}
	}
	return best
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
	groups  string // the excluded groups it was built with
}

var (
	catalogMu    sync.Mutex
	catalogCache = map[string]catalogEntry{}
	// catalogGen counts invalidations per tenant: a build that started
	// before one is not stored.
	catalogGen    = map[string]uint64{}
	catalogFlight singleflight.Group
)

// LoadCatalog returns the tenant's catalog, rebuilt from MySQL at most every
// catalogTTL or after InvalidateCatalog. Concurrent callers share one build.
func LoadCatalog(ctx context.Context, tenantID string, excludedGroups []string) (*Catalog, error) {
	groups := strings.Join(excludedGroups, "\x00")
	catalogMu.Lock()
	entry, ok := catalogCache[tenantID]
	gen := catalogGen[tenantID]
	catalogMu.Unlock()
	if ok && entry.groups == groups && time.Since(entry.loaded) < catalogTTL {
		return entry.catalog, nil
	}
	key := fmt.Sprintf("%s/%d/%s", tenantID, gen, groups)
	ch := catalogFlight.DoChan(key, func() (any, error) {
		// Detached from one caller's cancellation: others wait on it too.
		buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		c, err := buildCatalogFromDB(buildCtx, db.DB, tenantID, excludedGroups)
		if err != nil {
			return nil, err
		}
		catalogMu.Lock()
		if catalogGen[tenantID] == gen {
			catalogCache[tenantID] = catalogEntry{catalog: c, loaded: time.Now(), groups: groups}
		}
		catalogMu.Unlock()
		return c, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.(*Catalog), nil
	}
}

// InvalidateCatalog drops the cached catalog of a tenant.
func InvalidateCatalog(tenantID string) {
	catalogMu.Lock()
	delete(catalogCache, tenantID)
	catalogGen[tenantID]++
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

// loadSKUVectors reads the tenant's stored SKU vectors and lifecycle buckets,
// paging on the primary key (FindInBatches needs a single-column key).
func loadSKUVectors(ctx context.Context, gdb *gorm.DB, tenantID string) (map[string][]float32, map[string]string, error) {
	out := map[string][]float32{}
	lifecycle := map[string]string{}
	after := ""
	for {
		var batch []models.RecSKUVector
		if err := gdb.WithContext(ctx).Where("tenant_id = ? AND ma > ?", tenantID, after).
			Order("ma").Limit(vectorPageSize).Find(&batch).Error; err != nil {
			return nil, nil, err
		}
		for _, r := range batch {
			if v, err := DecodeVector(r.Vector, r.Dims); err == nil {
				out[r.MA] = v
			}
			if r.Lifecycle != "" {
				lifecycle[r.MA] = r.Lifecycle
			}
		}
		if len(batch) < vectorPageSize {
			return out, lifecycle, nil
		}
		after = batch[len(batch)-1].MA
	}
}

const vectorPageSize = 500

// Resolve finds the line a user's product text names: an exact SKU, parent
// code or line name, else the shortest line name containing the text. ""
// when nothing matches (callers may then try the fuzzy product matcher).
func (c *Catalog) Resolve(text string) string {
	return c.ResolveFor(text, nil)
}

// ResolveFor is Resolve for a caller limited to allowed variants (nil =
// all): a SKU, parent or name outside the scope resolves to "" exactly like
// an unknown one, and names only match lines the caller can see.
func (c *Catalog) ResolveFor(text string, allowed func(Variant) bool) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	if k := c.LineOfSKUFor(t, allowed); k != "" {
		return k
	}
	if k := c.lineOfParentFor(t, allowed); k != "" {
		return k
	}
	needle := foldText(t)
	best := ""
	for _, l := range c.Lines {
		if l.scoped(allowed) == nil {
			continue
		}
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

// LineOfSKUFor returns the line of a SKU (or of a "_DK" copy) when the
// caller may see that SKU and, for a copy, its real parent, else "".
func (c *Catalog) LineOfSKUFor(sku string, allowed func(Variant) bool) string {
	key := c.LineOfSKU(sku)
	if key == "" || allowed == nil {
		return key
	}
	l := c.byKey[key]
	if l == nil {
		return ""
	}
	sku = strings.TrimSpace(sku)
	for _, v := range l.Variants {
		if strings.EqualFold(v.SKU, sku) {
			if allowed(v) {
				return key
			}
			return ""
		}
	}
	for _, cp := range l.Copies {
		if strings.EqualFold(cp.SKU, sku) {
			if v := l.scoped(allowed); v != nil && containsFold(v.Parents, cp.Parent) &&
				allowed(Variant{SKU: cp.SKU, Parent: cp.Parent, Groups: cp.Groups, Brand: cp.Brand}) {
				return key
			}
			return ""
		}
	}
	return ""
}

// lineOfParentFor returns the line of a parent code (real or "_DK") when
// the caller may see a variant of that real parent, else "".
func (c *Catalog) lineOfParentFor(code string, allowed func(Variant) bool) string {
	key := c.LineOfParent(code)
	if key == "" || allowed == nil {
		return key
	}
	l := c.byKey[key]
	if l == nil {
		return ""
	}
	real := engine.RealParentOf(strings.TrimSpace(code))
	for _, v := range l.Variants {
		if strings.EqualFold(v.Parent, real) && allowed(v) {
			return key
		}
	}
	return ""
}

func foldText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}
