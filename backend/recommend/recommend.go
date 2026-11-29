package recommend

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Goals the caller may ask for.
const (
	GoalAll     = "all"
	GoalUpsell  = "upsell"
	GoalExpand  = "expand"
	GoalSimilar = "similar"
)

// Drop reasons counted by layer 3.
const (
	DropInOrder    = "in_order"
	DropRecent     = "recent_purchase"
	DropUnpriced   = "unpriced"
	DropOutOfScope = "out_of_scope"
	DropOutOfStock = "out_of_stock"
	DropNoVector   = "no_vector"
)

// ErrNoSignal: neither the customer's history nor the chat gives a product
// to start from.
var ErrNoSignal = errors.New("no customer history and no product to start from")

// Request is everything one recommendation needs.
type Request struct {
	Catalog  *Catalog
	Settings Settings
	// Profile is the customer's taste (nil for a guest or a customer
	// without history).
	Profile *Profile
	// Purchases is the customer's stored sales history.
	Purchases []models.CustomerPurchase
	// Basket are line keys of the current order or the products the chat
	// is about.
	Basket []string
	// Stock is orderable stock by SKU at the main warehouse; nil when it
	// could not be read (lines are then kept, marked unchecked).
	Stock map[string]float64
	// Allowed limits variants to the caller's product scope (nil = all).
	Allowed func(Variant) bool
	// StockVisible limits the stock shown on items to variants in the
	// caller's inventory scope (nil = all); filtering uses visible stock.
	StockVisible func(Variant) bool
	Goal         string
	Now          time.Time
}

// Item is one suggested line.
type Item struct {
	Line       string   `json:"line"`
	ParentCode string   `json:"parent_code,omitempty"`
	Brand      string   `json:"brand,omitempty"`
	Groups     []string `json:"groups,omitempty"`
	PriceFrom  float64  `json:"price_from"`
	PriceTo    float64  `json:"price_to"`
	New        bool     `json:"new_model,omitempty"`
	InStock    *bool    `json:"in_stock,omitempty"`
	Stock      *float64 `json:"stock,omitempty"`
	// Similarity is the cosine with the query vector (layer 2.1).
	Similarity float64 `json:"similarity"`
	// Anchor is the product this suggestion upgrades or resembles.
	Anchor           string  `json:"anchor,omitempty"`
	AnchorSimilarity float64 `json:"anchor_similarity,omitempty"`
	PriceUpliftPct   float64 `json:"price_uplift_pct,omitempty"`
	GroupShare       float64 `json:"group_share,omitempty"`
	Reason           string  `json:"reason"`
}

// Result holds the streams and how they were made.
type Result struct {
	Upsell  []Item `json:"upsell"`
	Expand  []Item `json:"expand"`
	Similar []Item `json:"similar"`
	// Query says what the query vector was built from.
	Query string `json:"query"`
	// InFocus are the basket lines the caller may see.
	InFocus      []string       `json:"in_focus,omitempty"`
	Anchors      []string       `json:"anchors,omitempty"`
	TopGroups    []Segment      `json:"top_groups,omitempty"`
	Candidates   int            `json:"candidates"`
	Dropped      map[string]int `json:"dropped"`
	StockChecked bool           `json:"stock_checked"`
	HasHistory   bool           `json:"has_history"`
}

type scored struct {
	line  *Line
	sim   float64
	stock *float64 // shown on the item; nil when not visible
}

func wants(goal, stream string) bool {
	return goal == "" || goal == GoalAll || goal == stream
}

// Recommend runs layers 2.1 and 3 for one request.
func Recommend(r Request) (Result, error) {
	s := r.Settings
	c := r.Catalog
	now := r.Now
	if now.IsZero() {
		now = time.Now()
	}
	res := Result{Dropped: map[string]int{}, StockChecked: r.Stock != nil, Upsell: []Item{}, Expand: []Item{}, Similar: []Item{}}
	lineOf := c.LineOfSKU
	profile := r.Profile
	if r.Allowed != nil {
		// Rebuild taste and segments from purchases visible in this scope.
		profile = nil
		lineOf = func(sku string) string { return c.LineOfSKUFor(sku, r.Allowed) }
	}
	stats := lineStats(r.Purchases, lineOf, s.Lambda(), now)
	res.HasHistory = len(stats) > 0 || len(r.Purchases) > 0

	// Every line as the caller sees it: only variants in their product
	// scope, prices and codes from those. nil = out of scope.
	views := map[string]*Line{}
	view := func(l *Line) *Line {
		if l == nil {
			return nil
		}
		v, ok := views[l.Key]
		if !ok {
			v = l.scoped(r.Allowed)
			views[l.Key] = v
		}
		return v
	}

	// Layer 2.1: query vector.
	inBasket := map[string]bool{}
	var basketAcc accumulator
	var basketLines []*Line
	for _, k := range r.Basket {
		l := c.Line(k)
		if l == nil || inBasket[l.Key] {
			continue
		}
		inBasket[l.Key] = true
		if v := view(l); v != nil {
			res.InFocus = append(res.InFocus, v.Key)
			basketLines = append(basketLines, v)
			basketAcc.add(v.Vector, 1)
		}
	}
	basketVec := basketAcc.mean()
	var taste []float32
	if profile != nil {
		taste = profile.Vector
	}
	if len(taste) != 0 && len(taste) != c.Dims {
		taste = nil // vectors from another embedding model: rebuild pending
	}
	if taste == nil && len(stats) > 0 {
		// History newer than the nightly profile: decay it on the fly.
		taste = tasteFromStats(c, stats, view)
	}
	q := mix(taste, s.UserWeight, basketVec)
	switch {
	case taste != nil && basketVec != nil:
		res.Query = "customer+basket"
	case basketVec != nil:
		res.Query = "basket"
	case taste != nil:
		res.Query = "customer"
	default:
		return res, ErrNoSignal
	}

	// Layer 3.1: hard rules, then rank what is left by similarity. "Bought
	// in the last N days" counts calendar days in Vietnam.
	recentCut := now.In(vnZone).AddDate(0, 0, -s.RecentDays).Format(dateLayout)
	var valid []scored
	for _, full := range c.Lines {
		l := full
		if inBasket[l.Key] {
			res.Dropped[DropInOrder]++
			continue
		}
		if l = view(full); l == nil {
			res.Dropped[DropOutOfScope]++
			continue
		}
		// The caller's view may lack a vector the full line has.
		if l.Vector == nil {
			res.Dropped[DropNoVector]++
			continue
		}
		if st := stats[l.Key]; st != nil && s.RecentDays > 0 && st.Last.In(vnZone).Format(dateLayout) >= recentCut {
			res.Dropped[DropRecent]++
			continue
		}
		if l.PriceMin <= 0 {
			res.Dropped[DropUnpriced]++
			continue
		}
		var stock *float64
		if r.Stock != nil {
			// The line's "_DK" copies hold stock of the same goods.
			var sum float64
			for _, v := range l.Variants {
				if qty := r.Stock[v.SKU]; qty > 0 {
					sum += qty
				}
			}
			for _, cp := range l.Copies {
				if qty := r.Stock[cp.SKU]; qty > 0 {
					sum += qty
				}
			}
			stock = &sum
			if r.StockVisible != nil {
				// Outside the caller's inventory scope stock is unknown to
				// them: neither shown nor used to drop the line.
				stock = visibleStock(l, r.Stock, r.StockVisible)
			}
			if s.RequireStock && stock != nil && *stock <= 0 {
				res.Dropped[DropOutOfStock]++
				continue
			}
		}
		valid = append(valid, scored{line: l, sim: dot(q, l.Vector), stock: stock})
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].sim > valid[j].sim })
	top := valid
	if len(top) > s.Candidates {
		top = top[:s.Candidates]
	}
	res.Candidates = len(top)
	picked := map[string]bool{}

	// Layer 3.2a: Upsell. Anchors are the order's products, else the lines
	// the customer buys most. Every valid line is checked against them (an
	// upgrade of one product need not rank high for the whole query), then
	// ranked by the query.
	anchors := basketLines
	if len(anchors) == 0 {
		anchors = topBoughtLines(c, stats, 3, view)
	}
	for _, a := range anchors {
		res.Anchors = append(res.Anchors, a.Key)
	}
	if wants(r.Goal, GoalUpsell) {
		for _, cand := range valid {
			if len(res.Upsell) >= s.MaxPerStream {
				break
			}
			var best *Line
			var bestSim float64
			var bestPricier bool
			for _, a := range anchors {
				if a.Vector == nil || a.PriceMin <= 0 || a.Key == cand.line.Key {
					continue
				}
				sim := dot(cand.line.Vector, a.Vector)
				if sim < s.UpsellMinSimilarity || sim <= bestSim {
					continue
				}
				if s.UpsellRequireSameGroup && !overlapFold(cand.line.Groups, a.Groups) {
					continue
				}
				// A relative 1e-12 absorbs float error (1.14 × 100.000).
				pricier := cand.line.PriceMin*(1+1e-12) >= a.PriceMin*(1+s.UpsellMinPriceUplift) && cand.line.PriceMin > a.PriceMin
				newer := cand.line.New && !a.New && cand.line.PriceMin >= a.PriceMin
				if !pricier && !newer {
					continue
				}
				best, bestSim, bestPricier = a, sim, pricier
			}
			if best == nil {
				continue
			}
			it := item(cand, r.Stock != nil)
			it.Anchor, it.AnchorSimilarity = best.Key, round3(bestSim)
			it.PriceUpliftPct = math.Round((cand.line.PriceMin/best.PriceMin - 1) * 100)
			if bestPricier {
				it.Reason = fmt.Sprintf("Cùng loại với %s, dòng cao cấp hơn (giá từ %s, cao hơn khoảng %.0f%%).", best.Key, money(cand.line.PriceMin), it.PriceUpliftPct)
			} else {
				it.Reason = fmt.Sprintf("Mẫu mới cùng loại với %s (giá từ %s).", best.Key, money(cand.line.PriceMin))
			}
			res.Upsell = append(res.Upsell, it)
			picked[cand.line.Key] = true
		}
	}

	// Layer 3.2b: Expand range. Lines of the customer's top groups, inside
	// their usual price range there, that they never bought.
	segments := topGroupsFor(profile, c, stats, s.ExpandTopGroups, view)
	res.TopGroups = segments
	if wants(r.Goal, GoalExpand) && len(stats) > 0 && len(segments) > 0 {
		bands := groupPriceBands(c, stats, view)
		for _, cand := range top {
			if len(res.Expand) >= s.MaxPerStream {
				break
			}
			if picked[cand.line.Key] || stats[cand.line.Key] != nil {
				continue
			}
			seg, ok := matchSegment(cand.line, segments, bands, s.ExpandPriceTolerance)
			if !ok {
				continue
			}
			it := item(cand, r.Stock != nil)
			it.GroupShare = round3(seg.Share)
			it.Reason = fmt.Sprintf("Thuộc nhóm %s (khoảng %.0f%% lượng nhập của khách), khách chưa nhập dòng này.", seg.Group, seg.Share*100)
			res.Expand = append(res.Expand, it)
			picked[cand.line.Key] = true
		}
	}

	// Similar: the best of the query not already suggested above.
	if wants(r.Goal, GoalSimilar) {
		for _, cand := range top {
			if len(res.Similar) >= s.MaxPerStream {
				break
			}
			if picked[cand.line.Key] {
				continue
			}
			it := item(cand, r.Stock != nil)
			if a, sim := closest(cand.line, basketLines); a != nil {
				it.Anchor, it.AnchorSimilarity = a.Key, round3(sim)
				it.Reason = fmt.Sprintf("Gần giống %s.", a.Key)
			} else {
				it.Reason = "Hợp với các dòng khách hay nhập."
			}
			res.Similar = append(res.Similar, it)
			picked[cand.line.Key] = true
		}
	}
	return res, nil
}

func item(sc scored, stockChecked bool) Item {
	l := sc.line
	it := Item{Line: l.Key, Brand: l.Brand, Groups: l.Groups, PriceFrom: l.PriceMin, PriceTo: l.PriceMax, New: l.New, Similarity: round3(sc.sim)}
	if len(l.Parents) > 0 {
		it.ParentCode = l.Parents[0]
	}
	if stockChecked && sc.stock != nil {
		in := *sc.stock > 0
		it.InStock = &in
		v := *sc.stock
		it.Stock = &v
	}
	return it
}

// visibleStock sums stock of the variants (and their parents' _DK copies)
// the caller may see; nil when none.
func visibleStock(l *Line, stock map[string]float64, visible func(Variant) bool) *float64 {
	var sum float64
	var parents []string
	seen := false
	for _, v := range l.Variants {
		if !visible(v) {
			continue
		}
		seen = true
		parents = append(parents, v.Parent)
		if q := stock[v.SKU]; q > 0 {
			sum += q
		}
	}
	if !seen {
		return nil
	}
	for _, cp := range l.Copies {
		if containsFold(parents, cp.Parent) && visible(Variant{SKU: cp.SKU, Parent: cp.Parent, Groups: cp.Groups, Brand: cp.Brand}) {
			if q := stock[cp.SKU]; q > 0 {
				sum += q
			}
		}
	}
	return &sum
}

func closest(l *Line, among []*Line) (*Line, float64) {
	var best *Line
	var bestSim float64
	for _, a := range among {
		if len(a.Vector) == 0 {
			continue
		}
		if sim := dot(l.Vector, a.Vector); best == nil || sim > bestSim {
			best, bestSim = a, sim
		}
	}
	return best, bestSim
}

// vnZone is where order days and "recent" are counted.
var vnZone = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		return loc
	}
	return time.FixedZone("ICT", 7*3600)
}()

// tasteFromStats is the taste vector of history that has no stored profile
// yet: the decayed weight of each bought line on its line vector.
func tasteFromStats(c *Catalog, stats map[string]*LineStat, view func(*Line) *Line) []float32 {
	var acc accumulator
	for key, st := range stats {
		if l := view(c.Line(key)); l != nil && len(l.Vector) == c.Dims && st.Weight > 0 {
			acc.add(l.Vector, st.Weight)
		}
	}
	return acc.mean()
}

// topBoughtLines are the customer's most weighted lines still in the
// catalog with a vector and a price, as the caller sees them.
func topBoughtLines(c *Catalog, stats map[string]*LineStat, n int, view func(*Line) *Line) []*Line {
	list := make([]*LineStat, 0, len(stats))
	for _, st := range stats {
		if l := view(c.Line(st.Key)); l != nil && l.Vector != nil && l.PriceMin > 0 {
			list = append(list, st)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Weight != list[j].Weight {
			return list[i].Weight > list[j].Weight
		}
		return list[i].Key < list[j].Key
	})
	var out []*Line
	for _, st := range list {
		if len(out) >= n {
			break
		}
		out = append(out, view(c.Line(st.Key)))
	}
	return out
}

// topGroupsFor takes the stored segments, or computes them from the history
// when the profile is missing (built before the nightly run).
func topGroupsFor(p *Profile, c *Catalog, stats map[string]*LineStat, n int, view func(*Line) *Line) []Segment {
	segs := []Segment(nil)
	if p != nil {
		// Stored segments may name a group now excluded or without lines.
		live := map[string]bool{}
		for _, l := range c.Lines {
			for _, g := range l.Groups {
				live[strings.ToLower(g)] = true
			}
		}
		for _, sg := range p.Segments {
			if live[strings.ToLower(sg.Group)] {
				segs = append(segs, sg)
			}
		}
	}
	if len(segs) == 0 {
		weights := map[string]float64{}
		for key, st := range stats {
			if l := view(c.Line(key)); l != nil {
				for _, g := range l.Groups {
					weights[g] += st.Weight / float64(len(l.Groups))
				}
			}
		}
		segs = topSegments(weights, maxSegments)
	}
	if len(segs) > n {
		segs = segs[:n]
	}
	return segs
}

type priceBand struct{ min, max float64 }

func groupPriceBands(c *Catalog, stats map[string]*LineStat, view func(*Line) *Line) map[string]priceBand {
	out := map[string]priceBand{}
	for key := range stats {
		l := view(c.Line(key))
		if l == nil || l.PriceMin <= 0 {
			continue
		}
		for _, g := range l.Groups {
			k := strings.ToLower(g)
			b, ok := out[k]
			if !ok || l.PriceMin < b.min {
				b.min = l.PriceMin
			}
			if hi := math.Max(l.PriceMax, l.PriceMin); hi > b.max {
				b.max = hi
			}
			out[k] = b
		}
	}
	return out
}

func matchSegment(l *Line, segments []Segment, bands map[string]priceBand, tol float64) (Segment, bool) {
	for _, seg := range segments {
		if !containsFold(l.Groups, seg.Group) {
			continue
		}
		if tol > 0 {
			if b, ok := bands[strings.ToLower(seg.Group)]; ok && b.max > 0 {
				if l.PriceMin < b.min*(1-tol) || l.PriceMin > b.max*(1+tol) {
					continue
				}
			}
		}
		return seg, true
	}
	return Segment{}, false
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

// money formats VND like 1.250.000đ.
func money(v float64) string {
	n := int64(math.Round(v))
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(ch)
	}
	return b.String() + "đ"
}
