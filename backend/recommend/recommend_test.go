package recommend

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

var now = time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

func row(ma, maCha, web, groups, brand string, price float64) models.CachedProduct {
	return models.CachedProduct{MA: ma, MA_CHA: maCha, TEN_DONG_BO_WEB: web, LIST_TEN_NHOM_VTHH: groups, NHAN_HIEU_NAME: brand, DON_GIA_BAN: price}
}

func buy(code, sku string, daysAgo int, qty float64) models.CustomerPurchase {
	return models.CustomerPurchase{CustomerCode: code, SKU: sku, OrderDate: now.AddDate(0, 0, -daysAgo), Quantity: qty, Amount: qty * 100, OrderRef: "SO" + sku}
}

// fixture: a small helmet catalog in a 3-d "embedding" space.
func fixture() *Catalog {
	rows := []models.CachedProduct{
		row("A1", "PA", "Fullface A", "Fullface", "LS2", 1_000_000),
		row("A2", "PA", "Fullface A", "Fullface", "LS2", 1_000_000),
		row("B1", "PB", "Fullface B Pro", "Fullface", "LS2", 1_500_000),
		row("C1", "PC", "Fullface C Lite", "Fullface", "LS2", 800_000),
		row("D1", "PD", "Touring D", "Touring", "LS2", 2_000_000),
		row("E1", "PE", "Half E", "Half", "EGO", 400_000),
		row("F1", "PF", "Half F", "Half", "EGO", 380_000),
		row("G1", "PG", "Half G Lux", "Half", "EGO", 3_000_000),
		row("H1", "PH", "Fullface H", "Fullface", "LS2", 0),
		row("K1", "PK", "Promo K", "KM2603", "LS2", 10),
		row("A1_DK", "PA_DK", "Fullface A", "", "", 0),
	}
	vec := map[string][]float32{
		"A1": {1, 0, 0}, "A2": {1, 0.02, 0},
		"B1": {0.97, 0.1, 0},
		"C1": {0.95, 0.15, 0},
		"D1": {0.96, 0.12, 0.05},
		"E1": {0, 1, 0},
		"F1": {0.1, 0.95, 0},
		"G1": {0.05, 0.98, 0.1},
		"H1": {0.99, 0.05, 0},
		"K1": {1, 0, 0},
	}
	return BuildCatalog(rows, vec, map[string]string{"C1": "Mới (1-6 tháng)"}, DefaultSettings().ExcludedGroups)
}

func keys(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Line
	}
	return out
}

func has(items []Item, line string) bool {
	for _, it := range items {
		if it.Line == line {
			return true
		}
	}
	return false
}

func TestBuildCatalogGroupsVariantsAndMapsDKCopies(t *testing.T) {
	c := fixture()
	if c.Line("Fullface A") == nil || len(c.Line("Fullface A").Variants) != 2 {
		t.Fatalf("Fullface A should hold its 2 real variants, got %+v", c.Line("Fullface A"))
	}
	if got := c.LineOfSKU("A1_DK"); got != "Fullface A" {
		t.Errorf("DK copy maps to %q, want Fullface A", got)
	}
	if c.Line("Promo K") != nil {
		t.Error("excluded group KM2603 must not become a line")
	}
	if !c.Line("Fullface C Lite").New {
		t.Error("C1 is in the Mới bucket")
	}
	if got := c.Resolve("fullface b"); got != "Fullface B Pro" {
		t.Errorf("Resolve partial name = %q", got)
	}
	if got := c.Resolve("PB"); got != "Fullface B Pro" {
		t.Errorf("Resolve parent = %q", got)
	}
	if got := c.Resolve("ff"); got != "" {
		t.Errorf("two-letter text must not match by substring, got %q", got)
	}
}

func TestUpsellFromBasket(t *testing.T) {
	res, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Basket: []string{"Fullface A"}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if res.Query != "basket" {
		t.Errorf("query = %s", res.Query)
	}
	if !has(res.Upsell, "Fullface B Pro") {
		t.Errorf("B is the same kind and 50%% dearer: upsell %v", keys(res.Upsell))
	}
	if has(res.Upsell, "Touring D") {
		t.Error("D is another group: no upsell while same group is required")
	}
	// C is cheaper but a new model: still not an upsell (price must not drop).
	if has(res.Upsell, "Fullface C Lite") {
		t.Error("cheaper line must not be an upsell")
	}
	if has(res.Similar, "Fullface A") || has(res.Upsell, "Fullface A") {
		t.Error("line in the order must be dropped")
	}
	if has(res.Similar, "Fullface H") {
		t.Error("unpriced line must be dropped")
	}
	if res.Dropped[DropInOrder] != 1 || res.Dropped[DropUnpriced] != 1 {
		t.Errorf("dropped = %v", res.Dropped)
	}
	up := res.Upsell[0]
	if up.Anchor != "Fullface A" || up.PriceUpliftPct != 50 {
		t.Errorf("upsell item = %+v", up)
	}
	for _, it := range res.Similar {
		if has(res.Upsell, it.Line) {
			t.Errorf("%s listed twice", it.Line)
		}
	}
}

func TestUpsellAllowsOtherGroupWhenSwitchedOff(t *testing.T) {
	s := DefaultSettings()
	s.UpsellRequireSameGroup = false
	res, _ := Recommend(Request{Catalog: fixture(), Settings: s, Basket: []string{"Fullface A"}, Now: now})
	if !has(res.Upsell, "Touring D") {
		t.Errorf("upsell %v should include D", keys(res.Upsell))
	}
}

func TestNewModelCountsAsUpsellAtSamePrice(t *testing.T) {
	rows := []models.CachedProduct{
		row("X1", "PX", "Line X", "G", "B", 1_000_000),
		row("Y1", "PY", "Line Y", "G", "B", 1_000_000),
	}
	c := BuildCatalog(rows, map[string][]float32{"X1": {1, 0}, "Y1": {0.99, 0.1}}, map[string]string{"Y1": "Mới (1-6 tháng)"}, nil)
	res, _ := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Basket: []string{"Line X"}, Now: now})
	if !has(res.Upsell, "Line Y") {
		t.Fatalf("new model at the same price is an upsell, got %v", keys(res.Upsell))
	}
}

func TestHardRules(t *testing.T) {
	c := fixture()
	purchases := []models.CustomerPurchase{buy("KH1", "B1", 1, 2), buy("KH1", "A1_DK", 200, 5)}
	stock := map[string]float64{"C1": 0, "D1": 3, "B1": 9, "E1": 4, "F1": 1, "G1": 2, "A1": 5}
	res, err := Recommend(Request{
		Catalog: c, Settings: DefaultSettings(), Purchases: purchases, Basket: []string{"Fullface A"}, Stock: stock, Now: now,
		Allowed: func(v Variant) bool { return v.Brand != "EGO" },
	})
	if err != nil {
		t.Fatal(err)
	}
	all := append(append(append([]Item{}, res.Upsell...), res.Expand...), res.Similar...)
	for _, it := range all {
		switch it.Line {
		case "Fullface B Pro":
			t.Error("bought 1 day ago: must be dropped")
		case "Fullface C Lite":
			t.Error("out of stock: must be dropped")
		case "Half E", "Half F", "Half G Lux":
			t.Error("outside the caller's brands: must be dropped")
		}
		if it.InStock == nil || !*it.InStock {
			t.Errorf("%s: stock was checked, in_stock must be true", it.Line)
		}
	}
	if res.Dropped[DropRecent] != 1 || res.Dropped[DropOutOfStock] != 1 || res.Dropped[DropOutOfScope] != 3 {
		t.Errorf("dropped = %v", res.Dropped)
	}
	if !res.HasHistory {
		t.Error("history expected")
	}
}

func TestUnknownStockKeepsLines(t *testing.T) {
	res, _ := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Basket: []string{"Fullface A"}, Now: now})
	if res.StockChecked {
		t.Error("no stock map: not checked")
	}
	for _, it := range res.Similar {
		if it.InStock != nil {
			t.Errorf("%s: in_stock must be unset when stock is unknown", it.Line)
		}
	}
}

func TestExpandRangeFromHistory(t *testing.T) {
	c := fixture()
	purchases := []models.CustomerPurchase{
		buy("KH1", "E1", 30, 20), buy("KH1", "E1", 90, 20), buy("KH1", "A1", 60, 2),
	}
	src := tasteSources{catalog: c, stored: map[string]models.RecSKUVector{}, vectors: map[string][]float32{}, excluded: map[string]bool{}}
	row, ok := BuildTaste("KH1", purchases, src, DefaultSettings().Lambda(), now)
	if !ok {
		t.Fatal("taste not built")
	}
	vec, _ := DecodeVector(row.Vector, row.Dims)
	profile := &Profile{CustomerCode: "KH1", Vector: vec}
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Profile: profile, Purchases: purchases, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if res.Query != "customer" {
		t.Errorf("query = %s", res.Query)
	}
	if !has(res.Expand, "Half F") {
		t.Errorf("Half F: top group, never bought, in price band: expand %v", keys(res.Expand))
	}
	if has(res.Expand, "Half G Lux") {
		t.Error("Half G at 3M is far outside the customer's Half price band (400k ±30%)")
	}
	if has(res.Expand, "Half E") || has(res.Expand, "Fullface A") {
		t.Error("lines already bought are not range expansion")
	}
	if len(res.TopGroups) == 0 || res.TopGroups[0].Group != "Half" {
		t.Errorf("top groups = %v", res.TopGroups)
	}
	// Without a basket the anchors are the most bought lines: E is the top.
	if len(res.Anchors) == 0 || res.Anchors[0] != "Half E" {
		t.Errorf("anchors = %v", res.Anchors)
	}
	if !has(res.Upsell, "Half G Lux") {
		t.Errorf("G is an upgrade of the customer's usual E: upsell %v", keys(res.Upsell))
	}
}

func TestNoSignal(t *testing.T) {
	_, err := Recommend(Request{Catalog: fixture(), Settings: DefaultSettings(), Now: now})
	if !errors.Is(err, ErrNoSignal) {
		t.Fatalf("err = %v", err)
	}
}

func TestTasteWeightsRecentOrdersMore(t *testing.T) {
	c := fixture()
	src := tasteSources{catalog: c, stored: map[string]models.RecSKUVector{}, vectors: map[string][]float32{}, excluded: map[string]bool{}}
	// Same quantity: Fullface A today, Half E two years ago.
	purchases := []models.CustomerPurchase{buy("KH", "A1", 0, 10), buy("KH", "E1", 730, 10)}
	row, ok := BuildTaste("KH", purchases, src, DefaultSettings().Lambda(), now)
	if !ok {
		t.Fatal("no taste")
	}
	v, _ := DecodeVector(row.Vector, row.Dims)
	if dot(v, c.Line("Fullface A").Vector) <= dot(v, c.Line("Half E").Vector) {
		t.Errorf("recent purchase must dominate: %v", v)
	}
	// e^(-ln2/90*730) ≈ 0.0036: the old order nearly vanishes.
	if w := decayWeight(DefaultSettings().Lambda(), now, now.AddDate(0, 0, -90), math.E-1); math.Abs(w-0.5) > 1e-9 {
		t.Errorf("half-life weight = %v, want 0.5", w)
	}
}

func TestTasteUsesStoredVectorsOfDiscontinuedSKUs(t *testing.T) {
	c := fixture()
	src := tasteSources{
		catalog: c,
		stored: map[string]models.RecSKUVector{
			"OLD1": {MA: "OLD1", Groups: "Half"}, "PROMO": {MA: "PROMO", Groups: "KM2603"},
			"K9_DK": {MA: "K9_DK", MaCha: "PK9_DK"}, "LIVE": {MA: "LIVE", Groups: "Half"},
		},
		vectors:  map[string][]float32{"OLD1": {0, 1, 0}, "PROMO": {0, 0, 1}, "K9_DK": {0, 0, 1}, "LIVE": {0, 0, 1}},
		excluded: map[string]bool{"km2603": true},
		active:   map[string]bool{"LIVE": true},
	}
	// old1 in lower case still finds its stored vector; an unmapped _DK copy
	// and an active SKU left off the catalog never count.
	row, ok := BuildTaste("KH", []models.CustomerPurchase{buy("KH", "old1", 10, 3), buy("KH", "PROMO", 10, 100), buy("KH", "K9_DK", 10, 50), buy("KH", "LIVE", 10, 50)}, src, DefaultSettings().Lambda(), now)
	if !ok {
		t.Fatal("no taste")
	}
	v, _ := DecodeVector(row.Vector, row.Dims)
	if v[2] > 1e-6 {
		t.Errorf("excluded-group purchases must not shape taste: %v", v)
	}
	if v[1] < 0.99 {
		t.Errorf("discontinued SKU vector should count: %v", v)
	}
}

func TestSettingsAndVectors(t *testing.T) {
	if err := DefaultSettings().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := DefaultSettings()
	bad.UserWeight = 1.5
	if bad.Validate() == nil {
		t.Error("user_weight 1.5 must fail")
	}
	v := []float32{0.1, -2, 3.5}
	got, err := DecodeVector(EncodeVector(v), 3)
	if err != nil || got[1] != -2 || got[2] != 3.5 {
		t.Errorf("roundtrip = %v %v", got, err)
	}
	if _, err := DecodeVector(EncodeVector(v), 4); err == nil {
		t.Error("wrong dims must fail")
	}
	if m := mix([]float32{1, 0}, 0.4, []float32{0, 1}); m[1] <= m[0] {
		t.Errorf("basket gets 60%%: %v", m)
	}
}

func TestMergeProfiles(t *testing.T) {
	if MergeProfiles(nil, 0) != nil {
		t.Error("nil for none")
	}
	last := now
	p := MergeProfiles([]Profile{
		{CustomerCode: "A", Vector: []float32{1, 0}, Orders: 3, Segments: []Segment{{"G1", 1}}},
		{CustomerCode: "B", Vector: []float32{0, 1}, Orders: 1, Segments: []Segment{{"G2", 1}}, LastOrderAt: &last},
	}, 2)
	if p.Orders != 4 || p.Segments[0].Group != "G1" || p.LastOrderAt == nil || p.Vector[0] <= p.Vector[1] {
		t.Errorf("merged = %+v", p)
	}
	// A profile from another embedding size is left out, whatever its order.
	p = MergeProfiles([]Profile{
		{CustomerCode: "OLD", Vector: []float32{1, 0, 0}, Orders: 9},
		{CustomerCode: "NEW", Vector: []float32{0, 1}, Orders: 1},
	}, 2)
	if len(p.Vector) != 2 || p.Vector[1] < 0.99 {
		t.Errorf("merged across sizes = %+v", p)
	}
}

func TestSummarize(t *testing.T) {
	c := fixture()
	purchases := []models.CustomerPurchase{
		buy("KH", "A1", 10, 2), buy("KH", "A2", 40, 3), buy("KH", "E1", 5, 1),
		{CustomerCode: "KH", SKU: "GONE9", ProductName: "Mũ Cũ X - Đen - L", OrderDate: now.AddDate(0, 0, -20), Quantity: 4},
		buy("KH", "B1", 500, 9), // outside 12 months
	}
	s := Summarize([]string{"KH"}, purchases, c, 12, 10, 2, false, nil, now)
	if s.Orders != 4 || s.Quantity != 10 {
		t.Errorf("orders=%d qty=%v", s.Orders, s.Quantity)
	}
	if s.TopLines[0].Line != "Fullface A" || s.TopLines[0].Orders != 2 || s.TopLines[0].Quantity != 5 {
		t.Errorf("top line = %+v", s.TopLines[0])
	}
	var gone *LineSummary
	for i := range s.TopLines {
		if s.TopLines[i].Line == "Mũ Cũ X" {
			gone = &s.TopLines[i]
		}
	}
	if gone == nil || gone.OnSale {
		t.Errorf("discontinued line = %+v", gone)
	}
	if s.Amount != 0 || s.TopLines[0].Amount != 0 || s.RecentOrders[0].Amount != nil || s.RecentOrders[0].Items[0].Amount != nil {
		t.Error("amounts hidden for customers")
	}
	if len(s.RecentOrders) != 2 || s.RecentOrders[0].Date != now.AddDate(0, 0, -5).Format(dateLayout) {
		t.Errorf("recent = %+v", s.RecentOrders)
	}
}

func TestSummarizeRecentOrdersAmountAndImages(t *testing.T) {
	rows := []models.CachedProduct{
		{MA: "A1", MA_CHA: "PA", TEN_DONG_BO_WEB: "Fullface A", LIST_TEN_NHOM_VTHH: "Fullface", NHAN_HIEU_NAME: "LS2", DON_GIA_BAN: 1_000_000, LINK_ANH: "https://cdn.example/a1.jpg"},
		{MA: "A2", MA_CHA: "PA", TEN_DONG_BO_WEB: "Fullface A", LIST_TEN_NHOM_VTHH: "Fullface", NHAN_HIEU_NAME: "LS2", DON_GIA_BAN: 1_000_000, LINK_ANH: ""},
		{MA: "A1_DK", MA_CHA: "PA_DK", TEN_DONG_BO_WEB: "Fullface A", LIST_TEN_NHOM_VTHH: "", NHAN_HIEU_NAME: "", DON_GIA_BAN: 0, LINK_ANH: ""},
	}
	c := BuildCatalog(rows, map[string][]float32{"A1": {1, 0, 0}}, nil, nil)
	if got := c.ImageOfSKU("a1_dk"); got != "https://cdn.example/a1.jpg" {
		t.Errorf("DK image fallback = %q, want A1 url", got)
	}
	purchases := []models.CustomerPurchase{
		{CustomerCode: "KH", OrderRef: "SO-1", SKU: "A1", ProductName: "Fullface A - M", OrderDate: now.AddDate(0, 0, -1), Quantity: 2, Amount: 2000},
		{CustomerCode: "KH", OrderRef: "SO-2", SKU: "a1", ProductName: "Fullface A - M", OrderDate: now.AddDate(0, 0, -1), Quantity: 1, Amount: 1000},
		{CustomerCode: "KH", OrderRef: "SO-2", SKU: "A2", ProductName: "Fullface A - L", OrderDate: now.AddDate(0, 0, -1), Quantity: 3, Amount: 2700},
	}
	s := Summarize([]string{"KH"}, purchases, c, 12, 10, 5, true, nil, now)
	if len(s.RecentOrders) != 1 {
		t.Fatalf("recent orders = %+v", s.RecentOrders)
	}
	ord := s.RecentOrders[0]
	if ord.Amount == nil || *ord.Amount != 5700 || ord.Quantity != 6 || len(ord.Refs) != 2 {
		t.Fatalf("order summary = %+v", ord)
	}
	if len(ord.Items) != 2 {
		t.Fatalf("expected deduplicated SKU items = 2, got %+v", ord.Items)
	}
	if ord.Items[0].SKU != "A1" || ord.Items[0].Quantity != 3 || ord.Items[0].Amount == nil || *ord.Items[0].Amount != 3000 || ord.Items[0].ImageURL != "https://cdn.example/a1.jpg" {
		t.Errorf("item 0 = %+v", ord.Items[0])
	}
	if ord.Items[1].SKU != "A2" || ord.Items[1].Quantity != 3 || ord.Items[1].Amount == nil || *ord.Items[1].Amount != 2700 || ord.Items[1].ImageURL != "" {
		t.Errorf("item 1 = %+v", ord.Items[1])
	}

	purchases[2].Amount = -3000
	zero := Summarize([]string{"KH"}, purchases, c, 12, 10, 5, true, nil, now).RecentOrders[0]
	if zero.Amount == nil || *zero.Amount != 0 || zero.Items[1].Amount == nil || *zero.Items[1].Amount != -3000 {
		t.Errorf("expected a known zero total with a negative item amount, got %+v", zero)
	}
	public := Summarize([]string{"KH"}, purchases, c, 12, 10, 5, false, nil, now).RecentOrders[0]
	if public.Amount != nil || public.Items[0].Amount != nil || public.Items[0].ImageURL != "" {
		t.Errorf("public history exposed staff order details: %+v", public)
	}
}

// Items of excluded groups (promotions, supplies...) are not products the
// customer buys: thousands of them must not swell the total or the lists.
func TestSummarizeSkipsExcludedGroups(t *testing.T) {
	c := fixture()
	purchases := []models.CustomerPurchase{
		buy("KH", "A1", 10, 2),
		{CustomerCode: "KH", SKU: "K1", ProductName: "Promo K", OrderDate: now.AddDate(0, 0, -3), Quantity: 5000},
	}
	s := Summarize([]string{"KH"}, purchases, c, 12, 10, 5, false, nil, now)
	if s.Quantity != 2 || s.Orders != 1 {
		t.Errorf("qty=%v orders=%d, excluded items counted", s.Quantity, s.Orders)
	}
	for _, l := range s.TopLines {
		if l.Line == "Promo K" {
			t.Errorf("excluded line listed: %+v", l)
		}
	}
	if len(s.RecentOrders) != 1 || len(s.RecentOrders[0].Items) != 1 {
		t.Errorf("recent = %+v", s.RecentOrders)
	}
}

func TestDKCopyStockCountsForLine(t *testing.T) {
	c := fixture()
	// Real variants empty, the _DK copy holds the goods.
	stock := map[string]float64{"A1_DK": 4, "B1": 1, "C1": 1, "D1": 1, "E1": 1, "F1": 1, "G1": 1}
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Basket: []string{"Half E"}, Stock: stock, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]Item{res.Upsell, res.Expand, res.Similar} {
		for _, it := range list {
			if it.Line == "Fullface A" && (it.Stock == nil || *it.Stock != 4) {
				t.Errorf("Fullface A stock = %v, want the copy's 4", it.Stock)
			}
		}
	}
	if res.Dropped[DropOutOfStock] != 0 {
		t.Errorf("dropped out of stock = %d (the copy's stock was ignored)", res.Dropped[DropOutOfStock])
	}
}

func TestDKCopyRequiresProductScopeWithInventoryScope(t *testing.T) {
	c := fixture()
	allowed := func(v Variant) bool { return v.SKU != "A1_DK" }
	if got := c.LineOfSKUFor("A1_DK", allowed); got != "" {
		t.Fatalf("product-hidden copy resolved to %q", got)
	}
	stock := map[string]float64{"A1": 2, "A1_DK": 4, "B1": 1, "C1": 1, "D1": 1, "E1": 1, "F1": 1, "G1": 1}
	settings := DefaultSettings()
	settings.MaxPerStream = 10
	res, err := Recommend(Request{
		Catalog: c, Settings: settings, Basket: []string{"Half E"}, Stock: stock, Allowed: allowed,
		StockVisible: func(Variant) bool { return true }, Goal: GoalSimilar, Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Similar {
		if it.Line == "Fullface A" {
			if it.Stock == nil || *it.Stock != 2 {
				t.Fatalf("Fullface A stock = %v; expected stock of visible variants only", it.Stock)
			}
			return
		}
	}
	t.Fatalf("Fullface A missing from similar lines: %v", keys(res.Similar))
}

func TestScopedLineShowsOnlyAllowedVariants(t *testing.T) {
	rows := []models.CachedProduct{
		row("X1", "PX1", "Line X", "Fullface", "LS2", 1_000_000),
		row("X2", "PX2", "Line X", "Fullface|Premium", "LS2", 2_500_000),
		row("Y1", "PY", "Line Y", "Fullface", "LS2", 900_000),
	}
	c := BuildCatalog(rows, map[string][]float32{"X1": {1, 0, 0}, "X2": {1, 0, 0}, "Y1": {0.99, 0.1, 0}}, nil, nil)
	allowed := func(v Variant) bool { return v.SKU != "X2" }
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Basket: []string{"Line Y"}, Allowed: allowed, Goal: GoalSimilar, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Similar) != 1 || res.Similar[0].Line != "Line X" {
		t.Fatalf("similar = %v", keys(res.Similar))
	}
	it := res.Similar[0]
	if it.PriceTo != 1_000_000 || it.ParentCode != "PX1" || containsFold(it.Groups, "Premium") {
		t.Errorf("out-of-scope variant leaked into %+v", it)
	}
	// A basket line outside the scope is not an anchor and not named.
	res, err = Recommend(Request{Catalog: c, Settings: DefaultSettings(), Basket: []string{"Line Y"}, Allowed: func(v Variant) bool { return v.SKU != "Y1" }, Now: now})
	if !errors.Is(err, ErrNoSignal) {
		t.Errorf("out-of-scope basket should give no signal, got %v %+v", err, res)
	}
}

func TestTasteFromHistoryWithoutProfile(t *testing.T) {
	c := fixture()
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Purchases: []models.CustomerPurchase{buy("KH1", "E1", 20, 10)}, Now: now})
	if err != nil {
		t.Fatalf("history without a stored profile should still work: %v", err)
	}
	if res.Query != "customer" {
		t.Errorf("query = %q", res.Query)
	}
}

func TestRecentWindowCountsVietnamDays(t *testing.T) {
	c := fixture()
	s := DefaultSettings()
	s.RecentDays = 1
	// 2026-11-28 17:30 UTC is 00:30 on 11-29 in Vietnam; the order was on
	// 11-27, two Vietnamese days earlier, so it is not "recent".
	at := time.Date(2026, 11, 28, 17, 30, 0, 0, time.UTC)
	p := models.CustomerPurchase{CustomerCode: "KH1", SKU: "F1", OrderDate: time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC), Quantity: 1}
	res, err := Recommend(Request{Catalog: c, Settings: s, Purchases: []models.CustomerPurchase{p}, Basket: []string{"Half E"}, Now: at})
	if err != nil {
		t.Fatal(err)
	}
	if res.Dropped[DropRecent] != 0 {
		t.Error("an order two Vietnamese days ago is outside a 1-day window")
	}
	p.OrderDate = time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	res, _ = Recommend(Request{Catalog: c, Settings: s, Purchases: []models.CustomerPurchase{p}, Basket: []string{"Half E"}, Now: at})
	if res.Dropped[DropRecent] != 1 {
		t.Error("yesterday (Vietnam) is inside a 1-day window")
	}
}

func TestCatalogDominantDimsAndExcludedCopies(t *testing.T) {
	rows := []models.CachedProduct{
		row("A1", "PA", "Line A", "Fullface", "LS2", 1),
		row("B1", "PB", "Line B", "Fullface", "LS2", 1),
		row("C1", "PC", "Line C", "Fullface", "LS2", 1),
		row("A1_DK", "PA_DK", "Line A", "KM2603", "", 0),
	}
	vec := map[string][]float32{"A1": {1, 0}, "B1": {1, 0, 0}, "C1": {0, 1, 0}}
	c := BuildCatalog(rows, vec, nil, []string{"KM2603"})
	if c.Dims != 3 {
		t.Errorf("dims = %d, want the majority 3", c.Dims)
	}
	if c.Line("Line A").Vector != nil {
		t.Error("a vector of the minority length must not be used")
	}
	if c.LineOfSKU("A1_DK") != "" || len(c.Line("Line A").Copies) != 0 {
		t.Error("a copy filed under an excluded group must be skipped")
	}
}

func TestScopedViewUsesOnlyAllowedParents(t *testing.T) {
	rows := []models.CachedProduct{
		row("X1", "PX1", "Line X", "Fullface", "LS2", 1_000_000),
		row("X2", "PX2", "Line X", "Fullface", "LS2", 1_000_000),
		row("X2_DK", "PX2_DK", "Line X", "", "", 0),
	}
	vec := map[string][]float32{"X1": {1, 0, 0}, "X2": {0, 1, 0}}
	c := BuildCatalog(rows, vec, map[string]string{"X2": "Mới (1-6 tháng)"}, nil)
	full := c.Line("Line X")
	if !full.New || len(full.Copies) != 1 {
		t.Fatalf("full line = %+v", full)
	}
	v := full.scoped(func(v Variant) bool { return v.Parent == "PX1" })
	if v.New {
		t.Error("the new-model flag of a restricted variant leaked")
	}
	if len(v.Copies) != 0 {
		t.Error("the _DK stock of a restricted parent leaked")
	}
	if v.Vector[0] < 0.99 {
		t.Errorf("scoped vector = %v, want PX1's", v.Vector)
	}
}

func TestScopeHidesRestrictedProductsEverywhere(t *testing.T) {
	rows := []models.CachedProduct{
		row("X1", "PX1", "Line X", "Fullface", "EGO", 1_000_000), // no vector
		row("X2", "PX2", "Line X", "Fullface", "LS2", 1_100_000),
		row("Y1", "PY", "Mu A", "Fullface", "LS2", 900_000),
		row("Z1", "PZ", "Mu A Pro", "Fullface", "EGO", 950_000),
	}
	vec := map[string][]float32{"X2": {1, 0, 0}, "Y1": {0.9, 0.1, 0}, "Z1": {0.95, 0.05, 0}}
	c := BuildCatalog(rows, vec, nil, nil)
	ego := func(v Variant) bool { return v.Brand == "EGO" }

	// Unknown and restricted input look the same.
	if c.ResolveFor("Y1", ego) != "" || c.ResolveFor("PY", ego) != "" || c.ResolveFor("X2", ego) != "" {
		t.Error("a restricted SKU or parent resolved")
	}
	if got := c.ResolveFor("Mu A", ego); got != "Mu A Pro" {
		t.Errorf("name match = %q, want the visible Mu A Pro", got)
	}
	if c.ResolveFor("Mu A", nil) != "Mu A" {
		t.Error("unscoped exact name should still win")
	}

	// The EGO view of Line X has no vector: dropped, never scored 0.
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Basket: []string{"Mu A Pro"}, Allowed: ego, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if has(res.Similar, "Line X") || has(res.Expand, "Line X") || res.Dropped[DropNoVector] != 1 {
		t.Errorf("line without a visible vector: similar=%v dropped=%v", keys(res.Similar), res.Dropped)
	}
	if len(res.InFocus) != 1 || res.InFocus[0] != "Mu A Pro" {
		t.Errorf("in focus = %v", res.InFocus)
	}
}

func TestScopedSegmentsIgnoreHiddenGroups(t *testing.T) {
	c := fixture()
	p := &Profile{Vector: []float32{0, 1, 0}, Segments: []Segment{{"Half", 0.8}, {"Fullface", 0.2}}}
	s := DefaultSettings()
	s.ExpandTopGroups = 1
	noHalf := func(v Variant) bool { return v.Groups != "Half" }
	res, err := Recommend(Request{Catalog: c, Settings: s, Profile: p, Purchases: []models.CustomerPurchase{buy("KH", "A1", 30, 2), buy("KH", "E1", 30, 9)}, Allowed: noHalf, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range res.TopGroups {
		if g.Group == "Half" {
			t.Error("a hidden group was named in top groups")
		}
	}
}

func TestScopedTasteIgnoresHiddenPurchasesAndStoredProfile(t *testing.T) {
	c := BuildCatalog([]models.CachedProduct{
		row("A", "P", "Shared", "Allowed", "Brand", 100),
		row("B", "P", "Shared", "Hidden", "Brand", 100),
		row("C", "PC", "Visible", "Allowed", "Brand", 100),
	}, map[string][]float32{"A": {1, 0}, "B": {0, 1}, "C": {1, 0}}, nil, nil)
	req := Request{
		Catalog: c, Settings: DefaultSettings(), Goal: GoalSimilar, Now: now,
		Allowed:   func(v Variant) bool { return v.Groups == "Allowed" },
		Profile:   &Profile{Vector: []float32{0, 1}},
		Purchases: []models.CustomerPurchase{buy("KH", "B", 1, 100)},
	}
	if _, err := Recommend(req); !errors.Is(err, ErrNoSignal) {
		t.Fatalf("only hidden purchases should give no signal, got %v", err)
	}
	req.Purchases = append(req.Purchases, buy("KH", "A", 30, 1))
	res, err := Recommend(req)
	if err != nil || res.Query != "customer" || len(res.Similar) != 2 {
		t.Fatalf("visible purchase should produce two suggestions, got %+v, %v", res, err)
	}
	for _, item := range res.Similar {
		if item.Similarity != 1 {
			t.Errorf("similarity for %s = %f, want 1 from the visible variant", item.Line, item.Similarity)
		}
	}
}

func TestUpsellReasonFollowsTheRule(t *testing.T) {
	rows := []models.CachedProduct{
		row("A1", "PA", "Base", "Fullface", "LS2", 1_000_000),
		row("N1", "PN", "Newer", "Fullface", "LS2", 1_046_000),
	}
	vec := map[string][]float32{"A1": {1, 0, 0}, "N1": {0.99, 0.1, 0}}
	c := BuildCatalog(rows, vec, map[string]string{"N1": "Mới (1-6 tháng)"}, nil)
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Basket: []string{"Base"}, Goal: GoalUpsell, Now: now})
	if err != nil || len(res.Upsell) != 1 {
		t.Fatalf("upsell = %+v %v", res.Upsell, err)
	}
	if got := res.Upsell[0].Reason; got[:len("Mẫu mới")] != "Mẫu mới" {
		t.Errorf("a new model 4.6%% pricier (under the 5%% rule) should read as new model, got %q", got)
	}
}

func TestAllowedSalesTenants(t *testing.T) {
	got := allowedSalesTenants("t1", "bbi, t2:other, t1:mine,,bbi", true)
	if len(got) != 2 || got[0] != "bbi" || got[1] != "mine" {
		t.Errorf("allowed = %v", got)
	}
	// On a shared server a bare code is nobody's.
	if got := allowedSalesTenants("t1", "bbi, t1:mine", false); len(got) != 1 || got[0] != "mine" {
		t.Errorf("shared server allowed = %v", got)
	}
}

func TestCopyOfExcludedParentDoesNotJoinByWebName(t *testing.T) {
	rows := []models.CachedProduct{
		row("A1", "PA", "Shared Name", "Fullface", "LS2", 1_000_000),
		row("K1", "PK", "Shared Name", "KM2603", "LS2", 10),
		row("K1_DK", "PK_DK", "Shared Name", "", "", 0),
		row("Z1_DK", "", "Shared Name", "", "", 0), // no parent: web name is all it has
	}
	c := BuildCatalog(rows, map[string][]float32{"A1": {1, 0, 0}}, nil, []string{"KM2603"})
	if c.LineOfSKU("K1_DK") != "" {
		t.Error("the copy of an excluded parent joined a line by web name")
	}
	if c.LineOfSKU("Z1_DK") != "Shared Name" {
		t.Error("a parentless copy should still map by web name")
	}
}

func TestMixedLineScopedVectorAndStock(t *testing.T) {
	rows := []models.CachedProduct{
		row("R1", "PR1", "Mixed", "Fullface", "LS2", 1_000_000),
		row("R2", "PR2", "Mixed", "Fullface", "LS2", 1_000_000),
		row("OK1", "", "Mixed", "Half", "EGO", 900_000), // allowed, blank parent
		row("B1", "PB", "Base", "Half", "EGO", 800_000),
	}
	vec := map[string][]float32{"R1": {1, 0, 0}, "R2": {1, 0, 0}, "OK1": {0, 1, 0}, "B1": {0.1, 0.99, 0}}
	c := BuildCatalog(rows, vec, nil, nil)
	ego := func(v Variant) bool { return v.Brand == "EGO" }
	v := c.Line("Mixed").scoped(ego)
	if v == nil || len(v.Vector) == 0 || v.Vector[1] < 0.99 {
		t.Fatalf("scoped vector = %+v, want OK1's", v)
	}
	// Stock outside the caller's inventory scope neither shows nor drops.
	stock := map[string]float64{"R1": 5, "OK1": 0, "B1": 3}
	helmetsOnly := func(v Variant) bool { return v.Groups == "Fullface" }
	res, err := Recommend(Request{Catalog: c, Settings: DefaultSettings(), Basket: []string{"Base"}, Stock: stock, Allowed: ego, StockVisible: helmetsOnly, Goal: GoalSimilar, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if !has(res.Similar, "Mixed") {
		t.Fatalf("line dropped by stock the caller cannot see: %v %v", keys(res.Similar), res.Dropped)
	}
	for _, it := range res.Similar {
		if it.Stock != nil || it.InStock != nil {
			t.Errorf("stock shown outside the inventory scope: %+v", it)
		}
	}
}
