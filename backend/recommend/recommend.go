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
	GoalAll      = "all"
	GoalUpsell   = "upsell"
	GoalExpand   = "expand"
	GoalSimilar  = "similar"
	GoalReminder = "reminder"
	GoalCobuy    = "cobuy"
	GoalTop      = "top"
)

// Goals lists every goal, for validation and tool schemas.
var Goals = []string{GoalAll, GoalTop, GoalReminder, GoalCobuy, GoalUpsell, GoalExpand, GoalSimilar}

// Drop reasons counted by layer 3.
const (
	DropInOrder    = "in_order"
	DropRecent     = "recent_purchase"
	DropUnpriced   = "unpriced"
	DropOutOfScope = "out_of_scope"
	DropOutOfStock = "out_of_stock"
	DropNoVector   = "no_vector"
)

// Reason labels (layer 4.2): short tags on every item saying why it is
// suggested.
const (
	LabelDue     = "Đến hạn nhập lại"
	LabelOverdue = "Quá hạn nhập lại"
	LabelLapsed  = "Đã ngừng nhập"
	LabelCobuy   = "Hay mua kèm"
	LabelUpsell  = "Cao cấp hơn"
	LabelNew     = "Mẫu mới"
	LabelExpand  = "Mở rộng nhóm hàng"
	LabelTaste   = "Hợp khẩu vị"
	LabelRegular = "Nhập định kỳ"
)

// Where a suggested quantity comes from.
const (
	QtyCustomer     = "customer_recent_orders"
	QtyBoughtWith   = "bought_with_order_lines"
	QtyAllCustomers = "all_customers_median"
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
	// Assoc is the nightly co-occurrence rules and line sales (nil = none).
	Assoc *Assoc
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

// ScoreParts are an item's signals in the combined list, each in [0, 1].
type ScoreParts struct {
	Basket  float64 `json:"basket"`
	Vector  float64 `json:"vector"`
	Urgency float64 `json:"urgency"`
	Price   float64 `json:"price"`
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
	// Similarity is the cosine with the query vector (layer 2.1); 0 when
	// the line was not ranked by it.
	Similarity float64 `json:"similarity"`
	// Anchor is the product this suggestion upgrades or resembles.
	Anchor           string  `json:"anchor,omitempty"`
	AnchorSimilarity float64 `json:"anchor_similarity,omitempty"`
	PriceUpliftPct   float64 `json:"price_uplift_pct,omitempty"`
	GroupShare       float64 `json:"group_share,omitempty"`
	// Cycle is the customer's repurchase cycle for the line (reminders).
	Cycle *Cycle `json:"cycle,omitempty"`
	// BoughtWith is the order line customers often buy this with, and
	// CobuyConfidence the share of its orders that include this line.
	BoughtWith      string  `json:"bought_with,omitempty"`
	CobuyConfidence float64 `json:"cobuy_confidence,omitempty"`
	CobuyLift       float64 `json:"cobuy_lift,omitempty"`
	// SuggestedQty pre-fills the quantity (layer 4.2); QtyBasis says from
	// what.
	SuggestedQty float64 `json:"suggested_qty,omitempty"`
	QtyBasis     string  `json:"qty_basis,omitempty"`
	// Score and ScoreParts rank the combined list (layer 4.1).
	Score      float64     `json:"score,omitempty"`
	ScoreParts *ScoreParts `json:"score_parts,omitempty"`
	Labels     []string    `json:"labels,omitempty"`
	Reason     string      `json:"reason"`
}

// Result holds the streams and how they were made.
type Result struct {
	// Top is the combined, scored list (layer 4.1).
	Top      []Item `json:"top"`
	Reminder []Item `json:"reminder"`
	Cobuy    []Item `json:"cobuy"`
	Upsell   []Item `json:"upsell"`
	Expand   []Item `json:"expand"`
	Similar  []Item `json:"similar"`
	// Query says what the query vector was built from.
	Query string `json:"query"`
	// InFocus are the basket lines the caller may see.
	InFocus      []string `json:"in_focus,omitempty"`
	Anchors      []string `json:"anchors,omitempty"`
	CobuyAnchors []string `json:"cobuy_anchors,omitempty"`
	// Cycles are the customer's repurchase cycles in the caller's scope.
	Cycles       []Cycle        `json:"cycles,omitempty"`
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

// cobuyHit is a line customers buy with the anchors: the noisy-or of the
// rules' confidences and the most confident rule.
type cobuyHit struct {
	score  float64
	anchor string
	pair   CobuyPair
}

// Recommend runs layers 2.1 to 4.2 for one request.
func Recommend(r Request) (Result, error) {
	s := r.Settings
	c := r.Catalog
	now := r.Now
	if now.IsZero() {
		now = time.Now()
	}
	res := Result{Dropped: map[string]int{}, StockChecked: r.Stock != nil, Top: []Item{}, Reminder: []Item{}, Cobuy: []Item{}, Upsell: []Item{}, Expand: []Item{}, Similar: []Item{}}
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
	case len(basketLines) > 0:
		// Products without vectors: only bought-together rules apply.
		res.Query = "basket_rules"
	case len(stats) > 0:
		// History without vectors: only repurchase cycles apply.
		res.Query = "history"
	default:
		return res, ErrNoSignal
	}

	// Layer 3.1: hard rules. base holds every line the caller may be
	// offered (in scope, priced, in stock, not in the order); the vector
	// streams also need a vector and no purchase in the last N days (Vietnam
	// calendar days). Reminders ignore that rule: their cycle decides.
	recentCut := now.In(vnZone).AddDate(0, 0, -s.RecentDays).Format(dateLayout)
	recent := func(key string) bool {
		st := stats[key]
		return st != nil && s.RecentDays > 0 && st.Last.In(vnZone).Format(dateLayout) >= recentCut
	}
	base := map[string]scored{}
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
				// A copy outside the caller's product scope is not theirs
				// to count, even on a line they may see.
				if r.Allowed != nil && !r.Allowed(Variant{SKU: cp.SKU, Parent: cp.Parent, Groups: cp.Groups, Brand: cp.Brand}) {
					continue
				}
				if qty := r.Stock[cp.SKU]; qty > 0 {
					sum += qty
				}
			}
			stock = &sum
			if r.StockVisible != nil {
				// Outside the caller's inventory scope stock is unknown to
				// them: neither shown nor used to drop the line.
				stock = visibleStock(l, r.Stock, func(v Variant) bool {
					return (r.Allowed == nil || r.Allowed(v)) && r.StockVisible(v)
				})
			}
			if s.RequireStock && stock != nil && *stock <= 0 {
				res.Dropped[DropOutOfStock]++
				continue
			}
		}
		sc := scored{line: l, stock: stock}
		base[l.Key] = sc
		// The caller's view may lack a vector the full line has.
		if l.Vector == nil {
			res.Dropped[DropNoVector]++
			continue
		}
		if q != nil {
			// Kept for lines bought lately too: the combined list may still
			// score them when their cycle is due.
			sc.sim = dot(q, l.Vector)
			base[l.Key] = sc
		}
		if recent(l.Key) {
			res.Dropped[DropRecent]++
			continue
		}
		if q != nil {
			valid = append(valid, sc)
		}
	}
	sort.SliceStable(valid, func(i, j int) bool { return valid[i].sim > valid[j].sim })
	top := valid
	if len(top) > s.Candidates {
		top = top[:s.Candidates]
	}
	res.Candidates = len(top)
	picked := map[string]bool{}

	// Rules count sales of whole lines; a caller who sees only part of a
	// line would get figures from variants hidden from them, so such lines
	// take no part (neither as anchor nor as suggestion, nor for the
	// quantity customers usually take).
	whole := func(key string) bool {
		full := c.Line(key)
		if full == nil || view(full) != full {
			return false
		}
		for _, cp := range full.Copies {
			if r.Allowed != nil && !r.Allowed(Variant{SKU: cp.SKU, Parent: cp.Parent, Groups: cp.Groups, Brand: cp.Brand}) {
				return false
			}
		}
		return true
	}

	// 4.2: the quantity to pre-fill. The customer's recent orders of the
	// line, else what customers take with the order's lines, else the
	// line's usual order across customers.
	suggest := func(it *Item, pair *CobuyPair) {
		switch {
		case stats[it.Line] != nil:
			it.SuggestedQty, it.QtyBasis = roundQty(recentQty(stats[it.Line])), QtyCustomer
		case pair != nil && pair.AvgQty > 0:
			it.SuggestedQty, it.QtyBasis = roundQty(pair.AvgQty), QtyBoughtWith
		case r.Assoc != nil && r.Assoc.Lines[it.Line].MedianQty > 0 && whole(it.Line):
			it.SuggestedQty, it.QtyBasis = roundQty(r.Assoc.Lines[it.Line].MedianQty), QtyAllCustomers
		}
		if it.SuggestedQty == 0 {
			it.QtyBasis = ""
		}
	}

	// Layer 1.2 at query time: the customer's cycles in the caller's view.
	cycles := map[string]*Cycle{}
	for _, cy := range cyclesOf(stats, s, now) {
		if view(c.Line(cy.Line)) == nil {
			continue
		}
		res.Cycles = append(res.Cycles, cy)
	}
	for i := range res.Cycles {
		cycles[res.Cycles[i].Line] = &res.Cycles[i]
	}

	// Layer 2.2a: Reminder. Lines due by the customer's own cycle.
	if wants(r.Goal, GoalReminder) {
		for i := range res.Cycles {
			cy := res.Cycles[i]
			if len(res.Reminder) >= s.MaxPerStream {
				break
			}
			sc, ok := base[cy.Line]
			if !ok || !cy.due(s) {
				continue
			}
			it := item(sc, r.Stock != nil)
			it.Cycle = &cy
			it.Labels = []string{cycleLabel(cy.Status)}
			it.Reason = cycleReason(cy)
			suggest(&it, nil)
			res.Reminder = append(res.Reminder, it)
			picked[cy.Line] = true
		}
	}

	// Layer 2.2b: Bought together. Rules from the order's lines, else from
	// the lines the customer buys most (then only lines new to them).
	cobuyAnchors := basketLines
	fromHistory := false
	if len(cobuyAnchors) == 0 {
		cobuyAnchors = topBoughtLines(c, stats, 3, view, false)
		fromHistory = true
	}
	cobuy := map[string]*cobuyHit{}
	if r.Assoc != nil {
		for _, a := range cobuyAnchors {
			if !whole(a.Key) {
				continue
			}
			rules := r.Assoc.Pairs[a.Key]
			if len(rules) > 0 {
				res.CobuyAnchors = append(res.CobuyAnchors, a.Key)
			}
			for _, p := range rules {
				if inBasket[p.Line] || (fromHistory && stats[p.Line] != nil) || !whole(p.Line) {
					continue
				}
				h := cobuy[p.Line]
				if h == nil {
					h = &cobuyHit{}
					cobuy[p.Line] = h
				}
				h.score = 1 - (1-h.score)*(1-p.Confidence)
				if p.Confidence > h.pair.Confidence || (p.Confidence == h.pair.Confidence && a.Key < h.anchor) {
					h.pair, h.anchor = p, a.Key
				}
			}
		}
	}
	cobuyKeys := make([]string, 0, len(cobuy))
	for k := range cobuy {
		cobuyKeys = append(cobuyKeys, k)
	}
	sort.Slice(cobuyKeys, func(i, j int) bool {
		a, b := cobuy[cobuyKeys[i]], cobuy[cobuyKeys[j]]
		if a.score != b.score {
			return a.score > b.score
		}
		return cobuyKeys[i] < cobuyKeys[j]
	})
	cobuyItem := func(sc scored, h *cobuyHit) Item {
		it := item(sc, r.Stock != nil)
		it.BoughtWith, it.CobuyConfidence, it.CobuyLift = h.anchor, round3(h.pair.Confidence), round3(h.pair.Lift)
		it.Reason = cobuyReason(h, fromHistory)
		pair := h.pair
		suggest(&it, &pair)
		return it
	}
	if wants(r.Goal, GoalCobuy) {
		for _, k := range cobuyKeys {
			if len(res.Cobuy) >= s.MaxPerStream {
				break
			}
			sc, ok := base[k]
			if !ok || picked[k] || recent(k) {
				continue
			}
			it := cobuyItem(sc, cobuy[k])
			it.Labels = []string{LabelCobuy}
			res.Cobuy = append(res.Cobuy, it)
			picked[k] = true
		}
	}

	// Layer 3.2a: Upsell. Anchors are the order's products, else the lines
	// the customer buys most. Every valid line is checked against them (an
	// upgrade of one product need not rank high for the whole query), then
	// ranked by the query.
	anchors := basketLines
	if len(anchors) == 0 {
		anchors = topBoughtLines(c, stats, 3, view, true)
	}
	for _, a := range anchors {
		res.Anchors = append(res.Anchors, a.Key)
	}
	upsells := map[string]Item{}
	for _, cand := range valid {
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
			it.Labels = []string{LabelUpsell}
			it.Reason = fmt.Sprintf("Cùng loại với %s, dòng cao cấp hơn (giá từ %s, cao hơn khoảng %.0f%%).", best.Key, money(cand.line.PriceMin), it.PriceUpliftPct)
		} else {
			it.Labels = []string{LabelNew}
			it.Reason = fmt.Sprintf("Mẫu mới cùng loại với %s (giá từ %s).", best.Key, money(cand.line.PriceMin))
		}
		suggest(&it, nil)
		upsells[cand.line.Key] = it
		if wants(r.Goal, GoalUpsell) && len(res.Upsell) < s.MaxPerStream && !picked[cand.line.Key] {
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
			it.Labels = []string{LabelExpand}
			it.Reason = fmt.Sprintf("Thuộc nhóm %s (khoảng %.0f%% lượng nhập của khách), khách chưa nhập dòng này.", seg.Group, seg.Share*100)
			suggest(&it, nil)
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
			it := similarItem(cand, basketLines, r.Stock != nil)
			suggest(&it, nil)
			res.Similar = append(res.Similar, it)
			picked[cand.line.Key] = true
		}
	}

	// Layer 4.1: one list scored on all signals.
	if wants(r.Goal, GoalTop) {
		res.Top = combined(r, base, top, cycles, cobuy, upsells, basketLines, recent, func(it *Item, h *cobuyHit) {
			if h != nil {
				pair := h.pair
				suggest(it, &pair)
				return
			}
			suggest(it, nil)
		}, fromHistory)
	}
	return res, nil
}

// combined scores every line some signal points at (layer 4.1):
// Score = Σ wᵢ·signalᵢ / Σ wᵢ with Basket = the bought-together score,
// Vector = similarity scaled over the candidate list (best = 1, the last
// candidate = 0), Urgency = the cycle's urgency and Price = log selling
// price scaled over the scored lines.
func combined(r Request, base map[string]scored, top []scored, cycles map[string]*Cycle, cobuy map[string]*cobuyHit,
	upsells map[string]Item, basketLines []*Line, recent func(string) bool, suggest func(*Item, *cobuyHit), fromHistory bool) []Item {
	s := r.Settings
	w := s.Weights
	if w.sum() <= 0 {
		w = DefaultSettings().Weights
	}
	// Similarity scaled over the candidate list; lines outside it (or
	// bought lately, so never ranked) score by the same scale, floored at 0.
	var hi, lo float64
	if len(top) > 0 {
		hi, lo = top[0].sim, top[len(top)-1].sim
	}
	vecPart := func(sc scored) float64 {
		switch {
		case len(top) == 0 || sc.line.Vector == nil:
			return 0
		case hi <= lo:
			if sc.sim >= hi {
				return 1
			}
			return 0
		}
		return math.Max(0, math.Min(1, (sc.sim-lo)/(hi-lo)))
	}
	keys := map[string]bool{}
	for _, sc := range top {
		keys[sc.line.Key] = true
	}
	for k, cy := range cycles {
		if cy.Urgency > 0 {
			keys[k] = true
		}
	}
	for k := range cobuy {
		keys[k] = true
	}
	for k := range upsells {
		keys[k] = true
	}
	type entry struct {
		sc    scored
		parts ScoreParts
	}
	var list []entry
	minP, maxP := math.Inf(1), math.Inf(-1)
	for k := range keys {
		sc, ok := base[k]
		if !ok {
			continue
		}
		cy := cycles[k]
		urgency := 0.0
		if cy != nil {
			urgency = cy.Urgency
		}
		// Bought in the last days: only worth suggesting again once its
		// cycle says it is due (as the reminder stream does).
		if recent(k) && (cy == nil || !cy.due(s)) {
			continue
		}
		e := entry{sc: sc, parts: ScoreParts{Vector: vecPart(sc), Urgency: urgency}}
		if h := cobuy[k]; h != nil {
			e.parts.Basket = h.score
		}
		lp := math.Log(sc.line.PriceMin)
		minP, maxP = math.Min(minP, lp), math.Max(maxP, lp)
		list = append(list, e)
	}
	for i := range list {
		lp := math.Log(list[i].sc.line.PriceMin)
		list[i].parts.Price = 0.5
		if maxP > minP {
			list[i].parts.Price = (lp - minP) / (maxP - minP)
		}
	}
	score := func(p ScoreParts) float64 {
		return (w.Basket*p.Basket + w.Vector*p.Vector + w.Urgency*p.Urgency + w.Price*p.Price) / w.sum()
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := score(list[i].parts), score(list[j].parts)
		if a != b {
			return a > b
		}
		return list[i].sc.line.Key < list[j].sc.line.Key
	})
	out := []Item{}
	for _, e := range list {
		if len(out) >= s.TopN {
			break
		}
		k := e.sc.line.Key
		it := item(e.sc, r.Stock != nil)
		p := e.parts
		p.Basket, p.Vector, p.Urgency, p.Price = round3(p.Basket), round3(p.Vector), round3(p.Urgency), round3(p.Price)
		it.Score, it.ScoreParts = round3(score(e.parts)), &p
		var reasons []string
		if cy := cycles[k]; cy != nil && cy.Urgency > 0 {
			c := *cy
			it.Cycle = &c
			if c.Status == CycleNotDue {
				it.Labels = append(it.Labels, LabelRegular)
			} else {
				it.Labels = append(it.Labels, cycleLabel(c.Status))
			}
			reasons = append(reasons, cycleReason(c))
		}
		h := cobuy[k]
		if h != nil {
			it.BoughtWith, it.CobuyConfidence, it.CobuyLift = h.anchor, round3(h.pair.Confidence), round3(h.pair.Lift)
			it.Labels = append(it.Labels, LabelCobuy)
			reasons = append(reasons, cobuyReason(h, fromHistory))
		}
		if u, ok := upsells[k]; ok {
			it.Anchor, it.AnchorSimilarity, it.PriceUpliftPct = u.Anchor, u.AnchorSimilarity, u.PriceUpliftPct
			it.Labels = append(it.Labels, u.Labels...)
			reasons = append(reasons, u.Reason)
		}
		if len(reasons) == 0 {
			sim := similarItem(e.sc, basketLines, r.Stock != nil)
			it.Anchor, it.AnchorSimilarity = sim.Anchor, sim.AnchorSimilarity
			it.Labels = append(it.Labels, LabelTaste)
			reasons = append(reasons, sim.Reason)
		}
		it.Reason = strings.Join(reasons, " ")
		suggest(&it, h)
		out = append(out, it)
	}
	return out
}

func similarItem(cand scored, basketLines []*Line, stockChecked bool) Item {
	it := item(cand, stockChecked)
	it.Labels = []string{LabelTaste}
	if a, sim := closest(cand.line, basketLines); a != nil {
		it.Anchor, it.AnchorSimilarity = a.Key, round3(sim)
		it.Reason = fmt.Sprintf("Gần giống %s.", a.Key)
	} else {
		it.Reason = "Hợp với các dòng khách hay nhập."
	}
	return it
}

func cycleLabel(status string) string {
	switch status {
	case CycleOverdue:
		return LabelOverdue
	case CycleLapsed:
		return LabelLapsed
	}
	return LabelDue
}

func cycleReason(c Cycle) string {
	every := fmt.Sprintf("khách nhập khoảng %s ngày một lần (%d lần), lần cuối %d ngày trước", trimFloat(c.IntervalDays), c.Orders, c.DaysSince)
	switch c.Status {
	case CycleOverdue:
		return "Quá hạn nhập lại: " + every + "."
	case CycleLapsed:
		return "Có vẻ đã ngừng nhập: " + every + "."
	case CycleDueSoon:
		return "Sắp đến hạn nhập lại: " + every + "."
	}
	return "Khách nhập đều dòng này, sắp tới kỳ: " + every + "."
}

func cobuyReason(h *cobuyHit, fromHistory bool) string {
	if fromHistory {
		return fmt.Sprintf("Khách hay nhập %s; các đại lý nhập %s thường lấy kèm dòng này (%.0f%% lần nhập), khách chưa nhập.", h.anchor, h.anchor, h.pair.Confidence*100)
	}
	return fmt.Sprintf("Thường được nhập kèm %s (%.0f%% lần nhập %s có dòng này).", h.anchor, h.pair.Confidence*100, h.anchor)
}

// trimFloat prints 14 or 14.5.
func trimFloat(f float64) string {
	if f == math.Trunc(f) {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprintf("%.1f", f)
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
// catalog with a price (and a vector when needVector), as the caller sees
// them.
func topBoughtLines(c *Catalog, stats map[string]*LineStat, n int, view func(*Line) *Line, needVector bool) []*Line {
	list := make([]*LineStat, 0, len(stats))
	for _, st := range stats {
		if l := view(c.Line(st.Key)); l != nil && (l.Vector != nil || !needVector) && l.PriceMin > 0 {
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
