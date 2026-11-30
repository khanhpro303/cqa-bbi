package recommend

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// every buys sku n times, gap days apart, the last one lastAgo days ago.
func every(code, sku string, n, gap, lastAgo int, qty ...float64) []models.CustomerPurchase {
	var out []models.CustomerPurchase
	for i := n - 1; i >= 0; i-- {
		q := 10.0
		if len(qty) > 0 {
			q = qty[(n-1-i)%len(qty)]
		}
		out = append(out, buy(code, sku, lastAgo+i*gap, q))
	}
	return out
}

func cycleOf(t *testing.T, purchases []models.CustomerPurchase, line string) Cycle {
	t.Helper()
	for _, c := range CustomerCycles(purchases, fixture(), nil, time.Time{}, DefaultSettings(), now) {
		if c.Line == line {
			return c
		}
	}
	t.Fatalf("no cycle for %s", line)
	return Cycle{}
}

func TestCycleStatuses(t *testing.T) {
	cases := []struct {
		lastAgo int
		status  string
	}{{3, CycleNotDue}, {12, CycleDueSoon}, {14, CycleOverdue}, {20, CycleOverdue}, {42, CycleLapsed}}
	for _, tc := range cases {
		c := cycleOf(t, every("KH", "A1", 5, 14, tc.lastAgo), "Fullface A")
		if c.IntervalDays != 14 || c.Orders != 5 || c.Status != tc.status || c.DaysSince != tc.lastAgo {
			t.Errorf("last %d days ago: %+v, want status %s", tc.lastAgo, c, tc.status)
		}
	}
	if c := cycleOf(t, every("KH", "A1", 5, 14, 20), "Fullface A"); c.Urgency != 1 || c.Variation != 0 {
		t.Errorf("overdue regular cycle: %+v", c)
	}
	if c := cycleOf(t, every("KH", "A1", 5, 14, 3), "Fullface A"); c.Urgency != 0 {
		t.Errorf("fresh cycle urgency = %v", c.Urgency)
	}
	if c := cycleOf(t, every("KH", "A1", 5, 14, 42), "Fullface A"); c.Urgency != lapsedUrgency {
		t.Errorf("lapsed urgency = %v", c.Urgency)
	}
	// Two order days are not a cycle (minimum 3).
	if got := CustomerCycles(every("KH", "A1", 2, 14, 3), fixture(), nil, time.Time{}, DefaultSettings(), now); len(got) != 0 {
		t.Errorf("2 orders gave cycles %+v", got)
	}
	// Two SKUs of one line on one day are one order day; a return nets out.
	p := every("KH", "A1", 3, 10, 5)
	p = append(p, buy("KH", "A2", 5, 3), buy("KH", "A1", 15, -10))
	// Days 25 and 5 remain (day 15 nets to 0): two order days, no cycle.
	if got := CustomerCycles(p, fixture(), nil, time.Time{}, DefaultSettings(), now); len(got) != 0 {
		t.Errorf("netted history gave cycles %+v", got)
	}
	p = append(p, buy("KH", "A2", 35, 1))
	if c := cycleOf(t, p, "Fullface A"); c.Orders != 3 || c.IntervalDays != 15 || c.AvgQty != 8 {
		t.Errorf("cycle over netted days = %+v", c)
	}
}

func TestReminderStreamUsesCycleAndSuggestsRecentQty(t *testing.T) {
	p := every("KH", "A1", 6, 14, 16, 8, 10, 10, 12, 12, 14)
	// Half E every 2 days, last 2 days ago: overdue although bought within
	// RecentDays; reminders ignore that rule.
	p = append(p, every("KH", "E1", 4, 2, 2, 5)...)
	res, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Purchases: p, Goal: GoalReminder, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if !has(res.Reminder, "Fullface A") || !has(res.Reminder, "Half E") {
		t.Fatalf("reminder = %v", keys(res.Reminder))
	}
	for _, it := range res.Reminder {
		if it.Line == "Fullface A" {
			// Mean of the last 5 orders 10,10,12,12,14 = 11.6.
			if it.SuggestedQty != 12 || it.QtyBasis != QtyCustomer || it.Cycle == nil || it.Labels[0] != LabelOverdue {
				t.Errorf("reminder item = %+v", it)
			}
		}
	}
	if len(res.Upsell)+len(res.Similar)+len(res.Expand)+len(res.Top) != 0 {
		t.Error("goal reminder must fill only the reminder stream")
	}
}

func cobuyAssoc() *Assoc {
	return &Assoc{RunID: "r", Pairs: map[string][]CobuyPair{
		"Fullface A": {
			{Line: "Half E", PairBaskets: 8, Confidence: 0.4, Lift: 3, AvgQty: 4},
			{Line: "Fullface H", PairBaskets: 5, Confidence: 0.3, Lift: 2}, // unpriced
			{Line: "Touring D", PairBaskets: 3, Confidence: 0.1, Lift: 1.5},
		},
		"Half F": {{Line: "Touring D", PairBaskets: 4, Confidence: 0.2, Lift: 2}},
	}, Lines: map[string]LineAgg{"Touring D": {Baskets: 9, MedianQty: 2}}}
}

func TestCobuyStreamFromBasket(t *testing.T) {
	res, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Basket: []string{"Fullface A", "Half F"}, Assoc: cobuyAssoc(), Goal: GoalCobuy, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(res.Cobuy); len(got) != 2 || got[0] != "Half E" || got[1] != "Touring D" {
		t.Fatalf("cobuy = %v (unpriced H must be dropped)", got)
	}
	e, d := res.Cobuy[0], res.Cobuy[1]
	if e.BoughtWith != "Fullface A" || e.CobuyConfidence != 0.4 || e.SuggestedQty != 4 || e.QtyBasis != QtyBoughtWith {
		t.Errorf("Half E = %+v", e)
	}
	// Touring D: noisy-or of 0.1 and 0.2 = 0.28; best rule from Half F,
	// which has no quantity: the line's median across customers.
	if d.BoughtWith != "Half F" || d.SuggestedQty != 2 || d.QtyBasis != QtyAllCustomers {
		t.Errorf("Touring D = %+v", d)
	}
}

func TestCobuyFromHistorySkipsLinesTheCustomerBuys(t *testing.T) {
	p := append(every("KH", "A1", 4, 30, 40), buy("KH", "E1", 200, 2))
	res, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Purchases: p, Assoc: cobuyAssoc(), Goal: GoalCobuy, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if has(res.Cobuy, "Half E") || !has(res.Cobuy, "Touring D") {
		t.Errorf("cobuy from history = %v (Half E is already bought)", keys(res.Cobuy))
	}
	if d := res.Cobuy[0]; d.SuggestedQty != 2 || d.QtyBasis != QtyAllCustomers {
		t.Errorf("new line qty = %+v", d)
	}
}

func TestTopCombinesSignals(t *testing.T) {
	p := every("KH", "E1", 5, 10, 12, 6)
	s := DefaultSettings()
	res, err := Recommend(Request{Catalog: fixture(), Settings: s, Purchases: p, Basket: []string{"Fullface A"}, Assoc: cobuyAssoc(), Goal: GoalTop, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Top) == 0 || len(res.Top) > s.TopN {
		t.Fatalf("top = %v", keys(res.Top))
	}
	// Half E is overdue and bought with the order's Fullface A.
	if res.Top[0].Line != "Half E" {
		t.Errorf("top = %v", keys(res.Top))
	}
	first := res.Top[0]
	if first.ScoreParts == nil || first.ScoreParts.Urgency != 1 || first.ScoreParts.Basket != 0.4 || len(first.Labels) < 2 || first.SuggestedQty != 6 {
		t.Errorf("first = %+v parts %+v", first, first.ScoreParts)
	}
	for i := 1; i < len(res.Top); i++ {
		if res.Top[i].Score > res.Top[i-1].Score {
			t.Errorf("top not sorted at %d: %v", i, keys(res.Top))
		}
		if res.Top[i].Reason == "" || len(res.Top[i].Labels) == 0 {
			t.Errorf("item without reason: %+v", res.Top[i])
		}
	}
	if has(res.Top, "Fullface A") || has(res.Top, "Fullface H") {
		t.Error("lines in the order or unpriced must not be scored")
	}
	// Only price counts: the dearest scored line comes first.
	s.Weights = ScoreWeights{Price: 1}
	res, _ = Recommend(Request{Catalog: fixture(), Settings: s, Purchases: p, Basket: []string{"Fullface A"}, Assoc: cobuyAssoc(), Goal: GoalTop, Now: now})
	if res.Top[0].Line != "Half G Lux" || res.Top[0].ScoreParts.Price != 1 {
		t.Errorf("price-only top = %v", keys(res.Top))
	}
}

func TestAllGoalsDoNotRepeatLinesAcrossStreams(t *testing.T) {
	p := append(every("KH", "E1", 5, 10, 12, 6), every("KH", "A1", 4, 20, 25)...)
	res, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Purchases: p, Assoc: cobuyAssoc(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for name, list := range map[string][]Item{"reminder": res.Reminder, "cobuy": res.Cobuy, "upsell": res.Upsell, "expand": res.Expand, "similar": res.Similar} {
		for _, it := range list {
			if prev, ok := seen[it.Line]; ok {
				t.Errorf("%s in both %s and %s", it.Line, prev, name)
			}
			seen[it.Line] = name
		}
	}
	if len(res.Reminder) == 0 || len(res.Top) == 0 {
		t.Errorf("reminder %v top %v", keys(res.Reminder), keys(res.Top))
	}
}

func TestHistoryWithoutVectorsStillReminds(t *testing.T) {
	rows := []models.CachedProduct{row("X1", "PX", "Line X", "Fullface", "LS2", 500_000)}
	c := BuildCatalog(rows, nil, nil, nil)
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Purchases: every("KH", "X1", 4, 7, 9), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if res.Query != "history" || !has(res.Reminder, "Line X") || !has(res.Top, "Line X") {
		t.Errorf("query %s reminder %v top %v", res.Query, keys(res.Reminder), keys(res.Top))
	}
}

func TestCobuyCounterRules(t *testing.T) {
	c := newCobuyCounter(3)
	b := func(lines ...string) []basketItem {
		var out []basketItem
		for i, l := range lines {
			out = append(out, basketItem{line: l, qty: float64(i + 1)})
		}
		return out
	}
	for _, items := range [][]basketItem{b("A", "B"), b("A", "B"), b("A", "C"), b("A"), b("B", "C"), b("A", "B", "C", "D")} {
		if err := c.add(items, cobuyMaxPairs); err != nil {
			t.Fatal(err)
		}
	}
	if c.baskets != 5 || c.skipped != 1 {
		t.Fatalf("baskets %d skipped %d", c.baskets, c.skipped)
	}
	s := DefaultSettings()
	s.CobuyMinSupport, s.CobuyMinLift, s.CobuyMinConfidence = 2, 0, 0
	rows := c.rows("t", "r", s)
	if len(rows) != 2 {
		t.Fatalf("rules = %+v", rows)
	}
	for _, r := range rows {
		switch r.LineA {
		case "A": // 2 of A's 4 baskets have B; lift 2·5/(4·3)
			if r.LineB != "B" || r.Confidence != 0.5 || r.Lift != 0.833 || r.AvgQtyB != 2 || r.ABaskets != 4 || r.BBaskets != 3 {
				t.Errorf("A→B = %+v", r)
			}
		case "B":
			if r.LineB != "A" || r.Confidence != 0.6667 || r.AvgQtyB != 1 {
				t.Errorf("B→A = %+v", r)
			}
		default:
			t.Errorf("unexpected rule %+v", r)
		}
	}
	s.CobuyMinLift = 1.2
	if rows := c.rows("t", "r", s); len(rows) != 0 {
		t.Errorf("lift < 1.2 must be filtered: %+v", rows)
	}
}

func TestCobuyCounterCapacity(t *testing.T) {
	c := newCobuyCounter(3)
	a, b, d := basketItem{line: "A"}, basketItem{line: "B"}, basketItem{line: "D"}
	for range 2 {
		if err := c.add([]basketItem{a, b}, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.add([]basketItem{a, d}, 1); !errors.Is(err, errCobuyCapacity) {
		t.Fatalf("expected capacity error, got %v", err)
	}
	if len(c.pairs) != 1 {
		t.Fatalf("pair cap exceeded: %d", len(c.pairs))
	}
}

func TestCobuyCounterKeepsBestRules(t *testing.T) {
	c := newCobuyCounter(2)
	for i := cobuyTopPerLine + 1; i >= 0; i-- {
		items := []basketItem{{line: "A"}, {line: fmt.Sprintf("B%02d", i)}}
		if err := c.add(items, cobuyMaxPairs); err != nil {
			t.Fatal(err)
		}
	}
	s := DefaultSettings()
	s.CobuyMinSupport, s.CobuyMinLift, s.CobuyMinConfidence = 1, 0, 0
	rows := c.rows("tenant", "run", s)
	var n int
	for _, row := range rows {
		if row.LineA != "A" {
			continue
		}
		if want := fmt.Sprintf("B%02d", n); row.LineB != want {
			t.Fatalf("rule %d: got %s, want %s", n, row.LineB, want)
		}
		n++
	}
	if n != cobuyTopPerLine {
		t.Fatalf("got %d rules, want %d", n, cobuyTopPerLine)
	}
}

func TestScoreRFM(t *testing.T) {
	values := map[string]rfmValue{
		"A": {recency: 2, frequency: 40, monetary: 9e8},
		"B": {recency: 10, frequency: 20, monetary: 3e8},
		"C": {recency: 30, frequency: 8, monetary: 1e8},
		"D": {recency: 120, frequency: 12, monetary: 2e8},
		"E": {recency: 400, frequency: 0, monetary: 0},
	}
	profiles := []models.CustomerTasteProfile{{CustomerCode: "A"}, {CustomerCode: "D"}, {CustomerCode: "E"}, {CustomerCode: "Z"}}
	scoreRFM(profiles, values)
	// F and M rank only the 4 customers who bought in the window.
	if profiles[0].RFM != "R5F4M4" || profiles[0].RFMSegment != "Khách VIP" {
		t.Errorf("A = %+v", profiles[0])
	}
	if profiles[1].RFM != "R2F2M2" || profiles[1].RFMSegment != "Lâu không nhập" {
		t.Errorf("D = %+v", profiles[1])
	}
	if profiles[2].RFM != "R1F1M1" || profiles[2].RFMSegment != "Lâu không nhập" {
		t.Errorf("E = %+v", profiles[2])
	}
	if profiles[3].RFM != "" {
		t.Errorf("customer without values got %+v", profiles[3])
	}
}

func TestPhase2SettingsValidate(t *testing.T) {
	s := DefaultSettings()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.Weights = ScoreWeights{}
	if s.Validate() == nil {
		t.Error("all-zero weights accepted")
	}
	s = DefaultSettings()
	s.CycleLapsedRatio = 1
	if s.Validate() == nil {
		t.Error("lapsed ratio 1 accepted")
	}
}

func TestRFMDormantCustomersDoNotLiftOneOrderBuyers(t *testing.T) {
	values := map[string]rfmValue{"new": {recency: 1, frequency: 1, monetary: 5e4}, "big": {recency: 3, frequency: 30, monetary: 9e8}}
	for i := range 8 {
		values[string(rune('a'+i))] = rfmValue{recency: 500}
	}
	profiles := []models.CustomerTasteProfile{{CustomerCode: "new"}}
	scoreRFM(profiles, values)
	if profiles[0].RFM != "R5F1M1" || profiles[0].RFMSegment == "Khách VIP" {
		t.Errorf("one small order = %+v", profiles[0])
	}
}

func TestTopSkipsRecentLineNotYetDue(t *testing.T) {
	// Every 5 days, last 3 days ago: urgency > 0 but not due; RecentDays 3.
	p := every("KH", "E1", 5, 5, 3)
	res, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Purchases: p, Goal: GoalTop, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if has(res.Top, "Half E") {
		t.Errorf("recent, not due line in top: %v", keys(res.Top))
	}
	// Every 2 days, last 2 days ago: due, so it may come back, with its
	// similarity scored.
	p = every("KH", "E1", 5, 2, 2)
	res, _ = Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Purchases: p, Goal: GoalTop, Now: now})
	var found bool
	for _, it := range res.Top {
		if it.Line == "Half E" {
			found = true
			if it.ScoreParts.Vector == 0 {
				t.Errorf("due recent line lost its similarity: %+v", it.ScoreParts)
			}
		}
	}
	if !found {
		t.Errorf("due line missing from top: %v", keys(res.Top))
	}
}

func TestCobuySkipsLinesPartlyOutOfScope(t *testing.T) {
	// The caller sees A2 but not A1: Fullface A is partly hidden, so its
	// rules (counted on the whole line) are not used.
	allowed := func(v Variant) bool { return v.SKU != "A1" }
	res, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Basket: []string{"Fullface A", "Half F"}, Assoc: cobuyAssoc(), Allowed: allowed, Goal: GoalCobuy, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if has(res.Cobuy, "Half E") || !has(res.Cobuy, "Touring D") {
		t.Errorf("scoped cobuy = %v", keys(res.Cobuy))
	}
}

func TestCustomerCyclesHonorScopeAndWindow(t *testing.T) {
	p := append(every("KH", "A1", 4, 30, 10), every("KH", "E1", 4, 7, 2)...)
	got := CustomerCycles(p, fixture(), func(v Variant) bool { return v.SKU != "A1" }, time.Time{}, DefaultSettings(), now)
	if len(got) != 1 || got[0].Line != "Half E" {
		t.Errorf("scoped cycles = %+v", got)
	}
	got = CustomerCycles(p, fixture(), nil, now.AddDate(0, -1, 0), DefaultSettings(), now)
	if len(got) != 1 || got[0].Line != "Half E" {
		t.Errorf("1-month cycles = %+v (A1 has one order in the month)", got)
	}
}

func TestNextDueIsFirstOverdueDay(t *testing.T) {
	// Days 7, 5, 2 ago... gaps 2 and 3: interval 2.5, last 0 days ago.
	p := []models.CustomerPurchase{buy("KH", "E1", 5, 1), buy("KH", "E1", 3, 1), buy("KH", "E1", 0, 1)}
	c := cycleOf(t, p, "Half E")
	if c.NextDue != now.In(vnZone).AddDate(0, 0, 3).Format(dateLayout) {
		t.Errorf("next due = %s for interval %v", c.NextDue, c.IntervalDays)
	}
}
