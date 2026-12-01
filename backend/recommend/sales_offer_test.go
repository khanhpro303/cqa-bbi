package recommend

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestSalesOfferMatchesFrequentSameBrandPurchases(t *testing.T) {
	catalog := fixture()
	settings := DefaultSettings()
	target := resolveSalesOfferProduct(catalog, "PB")
	purchases := []models.CustomerPurchase{
		buy("S1", "A1", 20, 6), buy("S1", "A2", 20, 4),
		buy("S1", "A1_DK", 7, 5), buy("S1", "E1", 4, 4),
		buy("S1", "K1", 1, 90),
	}
	lines, err := loadSalesOfferLines(context.Background(), "", catalog, settings.ExcludedGroups, map[string][]models.CustomerPurchase{"S1": purchases})
	if err != nil {
		t.Fatal(err)
	}
	match := matchSalesOfferCustomer(target, lines, purchases, settings, now)
	if !match.Eligible || match.Reason != "similar_product" || match.Similarity == nil || *match.Similarity < 0.9 {
		t.Fatalf("expected a cosine match for the same-brand Fullface line, got %+v", match)
	}
	if match.MatchedProduct == nil || match.MatchedProduct.Line != "Fullface A" || match.MatchedProduct.PurchaseDays != 2 {
		t.Fatalf("same-day variants and ERP copies should count toward their line, got %+v", match.MatchedProduct)
	}
	if !reflect.DeepEqual(match.Brands, []string{"EGO", "LS2"}) || match.PurchaseDays != 3 || match.LastPurchaseDate != now.AddDate(0, 0, -4).Format(dateLayout) {
		t.Fatalf("expected only qualifying purchases in customer insights, got %+v", match)
	}
	if got := resolveSalesOfferProduct(catalog, "A1_DK"); got.Brand != "" {
		t.Errorf("ERP stock copies should not be advertised, got %+v", got)
	}
}

func TestSalesOfferDoesNotAttributeMixedLineBrands(t *testing.T) {
	settings := DefaultSettings()
	catalog := BuildCatalog([]models.CachedProduct{
		row("A1", "P", "Fullface X", "Fullface", "LS2", 100),
		row("A2", "P", "Fullface X", "Fullface", "EGO", 100),
	}, map[string][]float32{"A1": {1, 0}, "A2": {1, 0}}, nil, nil)
	target := resolveSalesOfferProduct(catalog, "A1")
	if target.Brand != "LS2" || target.SKU != "A1" || target.ParentCode != "P" {
		t.Fatalf("expected exact SKU metadata, got %+v", target)
	}
	if got := resolveSalesOfferProduct(catalog, "P"); got.Brand != "" {
		t.Fatalf("ambiguous multibrand parent should require an exact SKU, got %+v", got)
	}
	crossLine := BuildCatalog([]models.CachedProduct{
		row("B1", "P", "Fullface Y", "Fullface", "LS2", 100),
		row("B2", "P", "Touring Z", "Touring", "LS2", 100),
	}, nil, nil, nil)
	if got := resolveSalesOfferProduct(crossLine, "P"); got.Brand != "" {
		t.Fatalf("a parent shared across lines should require an exact SKU, got %+v", got)
	}
	purchases := []models.CustomerPurchase{buy("S1", "A2", 1, 10)}
	lines := map[string]salesOfferLine{"A2": resolveSalesOfferProduct(catalog, "A2")}
	match := matchSalesOfferCustomer(target, lines, purchases, settings, now)
	if match.Eligible || match.Reason != "brand_not_purchased" || !reflect.DeepEqual(match.Brands, []string{"EGO"}) {
		t.Fatalf("same line and vector do not prove a purchase of a different brand, got %+v", match)
	}
}

func TestSalesOfferSimilarityFallbackAndCategoryGuard(t *testing.T) {
	settings := DefaultSettings()
	target := salesOfferLine{SalesOfferProduct: SalesOfferProduct{Line: "New", Brand: "EGO", Groups: []string{"Fullface"}}, vector: []float32{1, 0}}
	withoutVector := salesOfferLine{SalesOfferProduct: SalesOfferProduct{Line: "Existing", Brand: "ego", Groups: []string{"fullface"}}}
	dissimilar := withoutVector
	dissimilar.vector = []float32{0, 1}
	crossCategory := withoutVector
	crossCategory.Groups = []string{"Half"}
	crossCategory.vector = []float32{1, 0}
	for _, tc := range []struct {
		name string
		line salesOfferLine
		want string
	}{
		{"same category with one missing vector", withoutVector, "same_category"},
		{"same category with low cosine", dissimilar, "products_not_similar"},
		{"different category with high cosine", crossCategory, "products_not_similar"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			match := matchSalesOfferCustomer(target, map[string]salesOfferLine{"A": tc.line}, []models.CustomerPurchase{buy("S1", "A", 2, 1)}, settings, now)
			if match.Reason != tc.want || match.Eligible != (tc.want == "same_category") || match.Similarity != nil {
				t.Fatalf("expected %s, got %+v", tc.want, match)
			}
		})
	}
	settings.UpsellRequireSameGroup = false
	if got, _, _ := salesOfferSimilarity(target, crossCategory, settings); got != "similar_product" {
		t.Errorf("expected settings to allow strong semantic similarity across categories, got %q", got)
	}
}

func TestSalesOfferMatchesRecentFrequentAnchorsAndClassifiesMissingHistory(t *testing.T) {
	settings := DefaultSettings()
	product := func(line string, vector []float32) salesOfferLine {
		return salesOfferLine{SalesOfferProduct: SalesOfferProduct{Line: line, Brand: "LS2", Groups: []string{"Fullface"}}, vector: vector}
	}
	target := product("New", []float32{1, 0})
	lines := map[string]salesOfferLine{
		"A": product("Recent one", []float32{0, 1}), "B": product("Recent two", []float32{0, 1}),
		"C": product("Recent three", []float32{0, 1}), "D": product("Old close match", []float32{1, 0}),
	}
	if got := matchSalesOfferCustomer(target, lines, nil, settings, now); got.Reason != "no_history_in_window" {
		t.Errorf("expected missing history, got %+v", got)
	}
	if got := matchSalesOfferCustomer(target, lines, []models.CustomerPurchase{buy("S1", "UNKNOWN", 20, 1)}, settings, now); got.Reason != "history_products_unidentified" {
		t.Errorf("expected an identifiable customer purchase with unknown SKU metadata, got %+v", got)
	}
	purchases := []models.CustomerPurchase{buy("S1", "A", 2, 5), buy("S1", "B", 3, 5), buy("S1", "C", 4, 5), buy("S1", "D", 250, 5)}
	match := matchSalesOfferCustomer(target, lines, purchases, settings, now)
	if match.Eligible || match.Reason != "products_not_similar" {
		t.Errorf("the isolated old order should not outrank the frequent recent lines, got %+v", match)
	}
	purchases = append(purchases, buy("S1", "D", 1, 10))
	match = matchSalesOfferCustomer(target, lines, purchases, settings, now)
	if !match.Eligible || match.MatchedProduct == nil || match.MatchedProduct.Line != "Old close match" {
		t.Errorf("the recent order should move the close product into the comparison set, got %+v", match)
	}
}

func TestSalesOfferMatchesExactPurchaseBelowTopAnchors(t *testing.T) {
	settings := DefaultSettings()
	settings.UpsellRequireSameGroup = false
	product := func(line, brand, group string, vector []float32) salesOfferLine {
		return salesOfferLine{SalesOfferProduct: SalesOfferProduct{Line: line, Brand: brand, Groups: []string{group}}, vector: vector}
	}
	target := product("Target", "LS2", "3/4", []float32{1, 0})
	lines := map[string]salesOfferLine{
		"A": product("Fullface", "LS2", "Fullface", []float32{0, 1}),
		"B": product("Gloves", "LS2", "Gloves", []float32{0, 1}),
		"C": product("Accessories", "LS2", "Accessories", []float32{0, 1}),
	}
	purchases := []models.CustomerPurchase{
		buy("S1", "A", 2, 5), buy("S1", "B", 3, 5), buy("S1", "C", 4, 5), buy("S1", "D", 90, 1),
	}
	for _, tc := range []struct {
		name string
		line salesOfferLine
		want string
	}{
		{"exact line in same group", target, "same_product_line"},
		{"same name in different group", product("Target", "LS2", "Fullface", []float32{1, 0}), "products_not_similar"},
		{"similar line in same group", product("Similar", "LS2", "3/4", []float32{1, 0}), "products_not_similar"},
		{"same name from different brand", product("Target", "EGO", "3/4", []float32{1, 0}), "products_not_similar"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines["D"] = tc.line
			match := matchSalesOfferCustomer(target, lines, purchases, settings, now)
			wantEligible := tc.want == "same_product_line"
			if match.Eligible != wantEligible || match.Reason != tc.want || match.Similarity != nil {
				t.Fatalf("expected %s, got %+v", tc.want, match)
			}
			if wantEligible && (match.MatchedProduct == nil || match.MatchedProduct.Line != target.Line || match.MatchedProduct.PurchaseDays != 1) {
				t.Fatalf("expected the exact historical purchase as evidence, got %+v", match.MatchedProduct)
			}
		})
	}
}

func TestSalesOfferCutoffUsesVietnamCalendar(t *testing.T) {
	now := time.Date(2024, 3, 30, 18, 30, 0, 0, time.UTC) // March 31 in Vietnam.
	if got := salesOfferCutoff(now, 1).Format(time.RFC3339); got != "2024-02-29T00:00:00+07:00" {
		t.Errorf("one-month cutoff = %s", got)
	}
	if got := salesOfferCutoff(now, 24).Format(time.RFC3339); got != "2022-03-31T00:00:00+07:00" {
		t.Errorf("24-month cutoff = %s", got)
	}
}

func TestSalesOfferFreshProductUsesExactCodeAndAvailableVector(t *testing.T) {
	rows := []freshSalesOfferProductRow{
		{CachedProduct: row("NEW-1", "P1", "New Fullface", "Fullface", "LS2", 100), Dims: 2, Vector: EncodeVector([]float32{1, 0})},
		{CachedProduct: row("OTHER-1", "NEW-1", "Other Line", "Half", "EGO", 100)},
		{CachedProduct: row("PROMO-1", "P2", "Promo", "KM2603", "LS2", 100)},
		{CachedProduct: row("NO-BRAND", "P3", "Unknown", "Fullface", "", 100)},
		{CachedProduct: row("MIXED-1", "P4", "Shared", "Fullface", "LS2", 100)},
		{CachedProduct: row("MIXED-2", "P4", "Shared", "Fullface", "EGO", 100)},
	}
	groups := DefaultSettings().ExcludedGroups
	if got := resolveFreshSalesOfferProduct(rows, "new-1", groups); got.Brand != "LS2" || got.SKU != "NEW-1" || len(got.vector) != 2 {
		t.Fatalf("expected the exact SKU and its compatible vector, got %+v", got)
	}
	if got := resolveFreshSalesOfferProduct(rows, "P1", groups); got.Brand != "LS2" || got.ParentCode != "P1" {
		t.Fatalf("expected the exact parent product, got %+v", got)
	}
	for _, invalid := range []string{"PROMO-1", "P2", "NO-BRAND", "P4", "NEW"} {
		if got := resolveFreshSalesOfferProduct(rows, invalid, groups); got.Brand != "" {
			t.Errorf("invalid fresh offer code %q resolved to %+v", invalid, got)
		}
	}
}

func TestSalesOfferFreshProductResolvesAgainstWarmCatalogMySQL(t *testing.T) {
	connectTestMySQL(t)
	tenant, otherTenant := createRecommendTestTenant(t), createRecommendTestTenant(t)
	t.Cleanup(func() {
		InvalidateCatalog(tenant)
		db.DB.Where("tenant_id IN ?", []string{tenant, otherTenant}).Delete(&models.CachedProduct{})
	})
	ctx := context.Background()
	settings := DefaultSettings()
	catalog, err := LoadCatalog(ctx, tenant, settings.ExcludedGroups)
	if err != nil {
		t.Fatal(err)
	}
	product := row("JUST-ARRIVED", "P-JUST-ARRIVED", "New Fullface", "Fullface", "LS2", 100)
	product.ID, product.TenantID = pkg.NewUUID(), tenant
	foreign := row("OTHER-TENANT", "P-OTHER-TENANT", "Foreign Fullface", "Fullface", "LS2", 100)
	foreign.ID, foreign.TenantID = pkg.NewUUID(), otherTenant
	if err := db.DB.Create(&[]models.CachedProduct{product, foreign}).Error; err != nil {
		t.Fatal(err)
	}
	result, err := MatchSalesOffer(ctx, nil, tenant, "JUST-ARRIVED", 12, nil)
	if err != nil || result.Product.SKU != "JUST-ARRIVED" || result.Product.Brand != "LS2" {
		t.Fatalf("expected the new SKU from the tenant ERP cache, got %+v, %v", result, err)
	}
	if _, err := MatchSalesOffer(ctx, nil, tenant, "OTHER-TENANT", 12, nil); !errors.Is(err, ErrSalesOfferProduct) {
		t.Fatalf("tenant scope failed for direct ERP cache lookup: %v", err)
	}
	if after, err := LoadCatalog(ctx, tenant, settings.ExcludedGroups); err != nil || after != catalog || after.LineOfSKU("JUST-ARRIVED") != "" {
		t.Fatalf("a targeted lookup should leave the warm catalog alone, got %p, %v", after, err)
	}
}
