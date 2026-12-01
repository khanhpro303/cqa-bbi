package recommend

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

const (
	defaultSalesOfferMonths = 12
	maxSalesOfferMonths     = 24
	salesOfferAnchors       = 3
	salesOfferTopProducts   = 5
	salesOfferVariantLimit  = 500
)

var (
	ErrSalesOfferProduct = errors.New("không xác định được sản phẩm hoặc thương hiệu trong danh mục ERP")
	ErrSalesOfferHistory = errors.New("không đọc được lịch sử bán hàng")
)

type SalesOfferMatches = offerdata.SalesOfferMatches
type SalesOfferProduct = offerdata.SalesOfferProduct
type SalesOfferCustomer = offerdata.SalesOfferCustomer
type SalesOfferPurchase = offerdata.SalesOfferPurchase

type salesOfferLine struct {
	SalesOfferProduct
	vector   []float32
	excluded bool
}

// MatchSalesOffer evaluates a known ERP SKU or parent against only the linked
// customers' sales. Empty customerCodes validates the ERP product alone.
// Live history lets a campaign use its own lookback, independent of the
// recommendation refresh's history window and schedule.
func MatchSalesOffer(ctx context.Context, cfg *config.Config, tenantID, product string, months int, customerCodes []string) (SalesOfferMatches, error) {
	if months == 0 {
		months = defaultSalesOfferMonths
	}
	if months < 1 || months > maxSalesOfferMonths {
		return SalesOfferMatches{}, fmt.Errorf("lịch sử chào hàng phải từ 1 đến %d tháng", maxSalesOfferMonths)
	}
	settings := LoadSettings(tenantID)
	catalog, err := LoadCatalog(ctx, tenantID, settings.ExcludedGroups)
	if err != nil {
		return SalesOfferMatches{}, fmt.Errorf("đọc danh mục ERP: %w", err)
	}
	product = strings.TrimSpace(product)
	target := resolveSalesOfferProduct(catalog, product)
	if product != "" && catalog.LineOfSKU(product) == "" && catalog.LineOfParent(product) == "" && !catalog.IsExcludedSKU(product) {
		target, err = loadFreshSalesOfferProduct(ctx, tenantID, product, catalog.Dims, settings.ExcludedGroups)
		if err != nil {
			return SalesOfferMatches{}, fmt.Errorf("đọc mã sản phẩm trong cache ERP: %w", err)
		}
	}
	if target.Brand == "" {
		return SalesOfferMatches{}, ErrSalesOfferProduct
	}
	result := SalesOfferMatches{Product: target.SalesOfferProduct, Customers: make(map[string]SalesOfferCustomer)}
	var codes []string
	seen := make(map[string]bool, len(customerCodes))
	for _, raw := range customerCodes {
		if code := offerdata.NormalizeCustomerCode(raw); code != "" && !seen[code] {
			seen[code] = true
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return result, nil
	}
	if cfg == nil || strings.TrimSpace(cfg.PostgresURL) == "" {
		return SalesOfferMatches{}, fmt.Errorf("%w: chưa cấu hình kết nối kho bán hàng", ErrSalesOfferHistory)
	}
	link, err := loadSalesTenant(db.DB.WithContext(ctx), tenantID)
	if err != nil {
		return SalesOfferMatches{}, fmt.Errorf("%w: %w", ErrSalesOfferHistory, err)
	}
	allowed, err := AllowedSalesTenants(tenantID, cfg.RecommendSalesTenants)
	if err != nil {
		return SalesOfferMatches{}, fmt.Errorf("%w: %w", ErrSalesOfferHistory, err)
	}
	if link == "" || !contains(allowed, link) {
		return SalesOfferMatches{}, fmt.Errorf("%w: tenant chưa được liên kết với kho bán hàng được phép ở mục Gợi ý sản phẩm", ErrSalesOfferHistory)
	}
	now := time.Now().In(vnZone)
	purchases, err := (PostgresHistory{URL: cfg.PostgresURL}).salesOfferPurchases(ctx, link, codes, salesOfferCutoff(now, months), now.AddDate(0, 0, 1))
	if err != nil {
		return SalesOfferMatches{}, fmt.Errorf("%w: %w", ErrSalesOfferHistory, err)
	}
	lines, err := loadSalesOfferLines(ctx, tenantID, catalog, settings.ExcludedGroups, purchases)
	if err != nil {
		return SalesOfferMatches{}, fmt.Errorf("đọc thông tin sản phẩm đã nhập: %w", err)
	}
	for _, code := range codes {
		result.Customers[code] = matchSalesOfferCustomer(target, lines, purchases[code], settings, now)
	}
	return result, nil
}

// Keep the corresponding calendar day, clamped for shorter months.
func salesOfferCutoff(now time.Time, months int) time.Time {
	local := now.In(vnZone)
	month := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, vnZone).AddDate(0, -months, 0)
	lastDay := month.AddDate(0, 1, -1).Day()
	return month.AddDate(0, 0, min(local.Day(), lastDay)-1)
}

// Use the same qualifying sales as the nightly recommendation refresh.
// Aggregate by SKU and sales day in the warehouse so only quantities needed
// by the recommender's decay and no order references or sales values leave it.
const salesOfferHistoryQuery = `
SELECT UPPER(customer_code), order_date::date, UPPER(sku), SUM(qty)
FROM (` + salesHistoryQuery + `
	AND UPPER(TRIM(split_part(s.ma_khach_hang, ' - ', 1))) = ANY($3::text[])
	AND s.ngay_chung_tu < $4
) history
GROUP BY UPPER(customer_code), order_date::date, UPPER(sku)`

func (p PostgresHistory) salesOfferPurchases(ctx context.Context, salesTenant string, codes []string, since, until time.Time) (map[string][]models.CustomerPurchase, error) {
	result := make(map[string][]models.CustomerPurchase, len(codes))
	err := p.readOnly(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SET LOCAL TIME ZONE 'Asia/Ho_Chi_Minh'"); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, salesOfferHistoryQuery, salesTenant, since.Format(dateLayout), pq.Array(codes), until.Format(dateLayout))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row models.CustomerPurchase
			if err := rows.Scan(&row.CustomerCode, &row.OrderDate, &row.SKU, &row.Quantity); err != nil {
				return err
			}
			if row.SKU != "" {
				result[row.CustomerCode] = append(result[row.CustomerCode], row)
			}
		}
		return rows.Err()
	})
	return result, err
}

func resolveSalesOfferProduct(c *Catalog, code string) salesOfferLine {
	if c.IsExcludedSKU(code) {
		return salesOfferLine{}
	}
	if line := c.Line(c.LineOfSKU(code)); line != nil {
		return salesOfferVariant(line, code, true)
	}
	line := c.Line(c.LineOfParent(code))
	if line == nil {
		return salesOfferLine{}
	}
	for _, other := range c.Lines {
		if other != line && containsFold(other.Parents, code) {
			return salesOfferLine{} // require a SKU if the parent names several product lines
		}
	}
	return salesOfferVariant(line, code, false)
}

type freshSalesOfferProductRow struct {
	models.CachedProduct
	Dims   int
	Vector []byte
}

// An ERP cache sync can add a SKU before the recommendation catalog expires.
// Resolve only the requested SKU or parent's variants from that tenant rather
// than refreshing the catalog for every unrecognized code.
func loadFreshSalesOfferProduct(ctx context.Context, tenantID, code string, dims int, excludedGroups []string) (salesOfferLine, error) {
	var rows []freshSalesOfferProductRow
	err := db.DB.WithContext(ctx).Table("cached_products AS p").
		Select("p.ma, p.ma_cha, p.ten_dong_bo_web, p.nhan_hieu_name, p.list_ten_nhom_vthh, COALESCE(v.dims, 0) AS dims, v.vector").
		Joins("LEFT JOIN rec_sku_vectors AS v ON v.tenant_id = p.tenant_id AND v.ma = p.ma AND v.dims = ?", dims).
		Where("p.tenant_id = ? AND (p.ma = ? OR p.ma_cha = ?)", tenantID, code, code).
		Limit(salesOfferVariantLimit + 1).Scan(&rows).Error
	if err != nil {
		return salesOfferLine{}, err
	}
	return resolveFreshSalesOfferProduct(rows, code, excludedGroups), nil
}

func resolveFreshSalesOfferProduct(rows []freshSalesOfferProductRow, code string, excludedGroups []string) salesOfferLine {
	if len(rows) == 0 || len(rows) > salesOfferVariantLimit {
		return salesOfferLine{}
	}
	isSKU := func(row freshSalesOfferProductRow) bool { return strings.EqualFold(strings.TrimSpace(row.MA), code) }
	bySKU := slices.ContainsFunc(rows, isSKU)
	products := make([]models.CachedProduct, 0, len(rows))
	vectors := make(map[string][]float32)
	for _, row := range rows {
		if (bySKU && !isSKU(row)) || (!bySKU && !strings.EqualFold(strings.TrimSpace(row.MA_CHA), code)) {
			continue
		}
		products = append(products, row.CachedProduct)
		if vector, err := DecodeVector(row.Vector, row.Dims); err == nil {
			vectors[strings.TrimSpace(row.MA)] = vector
		}
	}
	c := BuildCatalog(products, vectors, nil, excludedGroups)
	if bySKU && len(c.Lines) > 1 {
		return salesOfferLine{} // conflicting catalog rows for the same SKU
	}
	return resolveSalesOfferProduct(c, code)
}

func salesOfferVariant(line *Line, code string, bySKU bool) salesOfferLine {
	view := line.scoped(func(v Variant) bool {
		if bySKU {
			return strings.EqualFold(v.SKU, code)
		}
		return strings.EqualFold(v.Parent, code)
	})
	if view == nil {
		return salesOfferLine{}
	}
	var brand string
	for _, v := range view.Variants {
		if value := strings.TrimSpace(v.Brand); value != "" {
			if brand != "" && foldText(brand) != foldText(value) {
				return salesOfferLine{}
			}
			brand = value
		}
	}
	result := salesOfferLine{SalesOfferProduct: SalesOfferProduct{Line: view.Key, Brand: brand, Groups: view.Groups}, vector: view.Vector}
	if bySKU {
		result.SKU = view.Variants[0].SKU
		result.ParentCode = view.Variants[0].Parent
	} else if len(view.Parents) == 1 {
		result.ParentCode = view.Parents[0]
	}
	return result
}

// Historical SKUs retain their catalog metadata in rec_sku_vectors after the
// SKU leaves the orderable catalog. Look them up only when needed.
func loadSalesOfferLines(ctx context.Context, tenantID string, c *Catalog, excludedGroups []string, purchases map[string][]models.CustomerPurchase) (map[string]salesOfferLine, error) {
	lines := make(map[string]salesOfferLine)
	var unknown []string
	for _, customer := range purchases {
		for _, purchase := range customer {
			sku := purchase.SKU
			if _, seen := lines[sku]; seen {
				continue
			}
			if c.IsExcludedSKU(sku) {
				lines[sku] = salesOfferLine{excluded: true}
				continue
			}
			if line := c.Line(c.LineOfSKU(sku)); line != nil {
				match := salesOfferVariant(line, sku, true)
				for _, copySKU := range line.Copies {
					if strings.EqualFold(copySKU.SKU, sku) {
						match = salesOfferVariant(line, copySKU.Parent, false)
						break
					}
				}
				lines[sku] = match
				continue
			}
			lines[sku] = salesOfferLine{}
			unknown = append(unknown, sku)
		}
	}
	for batch := range slices.Chunk(unknown, vectorPageSize) {
		var historical []models.RecSKUVector
		if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND ma IN ?", tenantID, batch).Find(&historical).Error; err != nil {
			return nil, err
		}
		for _, row := range historical {
			groups := SplitGroups(row.Groups)
			sku := strings.ToUpper(strings.TrimSpace(row.MA))
			if overlapFold(groups, excludedGroups) {
				lines[sku] = salesOfferLine{excluded: true}
				continue
			}
			if row.LineKey == "" {
				continue
			}
			var vector []float32
			if raw, err := DecodeVector(row.Vector, row.Dims); err == nil && row.Dims == c.Dims {
				vector = normalize(raw)
			}
			lines[sku] = salesOfferLine{SalesOfferProduct: SalesOfferProduct{Line: row.LineKey, Brand: strings.TrimSpace(row.Brand), Groups: groups}, vector: vector}
		}
	}
	return lines, nil
}

func matchSalesOfferCustomer(target salesOfferLine, lines map[string]salesOfferLine, purchases []models.CustomerPurchase, settings Settings, now time.Time) SalesOfferCustomer {
	out := SalesOfferCustomer{Reason: "no_history_in_window", Brands: []string{}, TopProducts: []SalesOfferPurchase{}}
	if len(purchases) == 0 {
		return out
	}
	metadata := make(map[string]salesOfferLine)
	vectors := make(map[string]*accumulator)
	keysBySKU := make(map[string]string)
	purchaseDays := make(map[string]bool)
	for _, row := range purchases {
		line := lines[row.SKU]
		if line.excluded {
			continue
		}
		if row.Quantity > 0 {
			day := row.OrderDate.In(vnZone).Format(dateLayout)
			purchaseDays[day] = true
			out.LastPurchaseDate = max(out.LastPurchaseDate, day)
		}
		if line.Line == "" || line.Brand == "" {
			continue
		}
		if _, seen := keysBySKU[row.SKU]; seen {
			continue
		}
		// A shared web name can cover variants of different brands or groups.
		// Keep their sales separate so a purchase proves only its own brand.
		groups := make([]string, len(line.Groups))
		for i, group := range line.Groups {
			groups[i] = foldText(group)
		}
		sort.Strings(groups)
		key := line.Line + "\x00" + foldText(line.Brand) + "\x00" + strings.Join(groups, "\x00")
		keysBySKU[row.SKU] = key
		if saved, ok := metadata[key]; !ok || line.Brand < saved.Brand {
			metadata[key] = line
		}
		if len(line.vector) > 0 {
			if vectors[key] == nil {
				vectors[key] = &accumulator{}
			}
			vectors[key].add(line.vector, 1)
		}
	}
	out.PurchaseDays = len(purchaseDays)
	if out.PurchaseDays == 0 {
		return out
	}
	stats := lineStats(purchases, func(sku string) string { return keysBySKU[sku] }, settings.Lambda(), now)
	if len(stats) == 0 {
		out.Reason = "history_products_unidentified"
		return out
	}
	ranked := make([]*LineStat, 0, len(stats))
	for _, stat := range stats {
		ranked = append(ranked, stat)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Weight != ranked[j].Weight {
			return ranked[i].Weight > ranked[j].Weight
		}
		return ranked[i].Key < ranked[j].Key
	})
	brands := make(map[string]string)
	targetBrand := foldText(target.Brand)
	var sameBrandRank, bestPriority int
	var bestSim float64
	out.Reason = "brand_not_purchased"
	for _, stat := range ranked {
		line := metadata[stat.Key]
		if vector := vectors[stat.Key]; vector != nil {
			line.vector = vector.mean()
		}
		brand := foldText(line.Brand)
		if _, seen := brands[brand]; !seen {
			brands[brand] = line.Brand
		}
		insight := SalesOfferPurchase{Line: line.Line, Brand: line.Brand, Groups: line.Groups, PurchaseDays: stat.Days, LastPurchaseDate: stat.Last.In(vnZone).Format(dateLayout)}
		if len(out.TopProducts) < salesOfferTopProducts {
			out.TopProducts = append(out.TopProducts, insight)
		}
		if brand != targetBrand {
			continue
		}
		sameBrandRank++
		// Only exact historical matches may qualify beyond the usual anchors.
		beyondAnchors := sameBrandRank > salesOfferAnchors
		if beyondAnchors && line.Line != target.Line {
			continue
		}
		reason, priority, similarity := salesOfferSimilarity(target, line, settings)
		if beyondAnchors && reason != "same_product_line" {
			continue
		}
		if priority > 0 && (priority > bestPriority || (priority == bestPriority && similarity > bestSim)) {
			bestPriority, bestSim = priority, similarity
			out.Eligible, out.Reason, out.MatchedProduct = true, reason, &insight
			out.Similarity = nil
			if reason == "similar_product" {
				score := round3(similarity)
				out.Similarity = &score
			}
		}
	}
	if !out.Eligible && sameBrandRank > 0 {
		out.Reason = "products_not_similar"
	}
	for _, brand := range brands {
		out.Brands = append(out.Brands, brand)
	}
	sort.Strings(out.Brands)
	return out
}

func salesOfferSimilarity(target, bought salesOfferLine, settings Settings) (reason string, priority int, similarity float64) {
	sameGroup := overlapFold(target.Groups, bought.Groups)
	if target.Line == bought.Line && (sameGroup || len(target.Groups) == 0 || len(bought.Groups) == 0) {
		return "same_product_line", 3, 1
	}
	if settings.UpsellRequireSameGroup && !sameGroup {
		return "", 0, 0
	}
	if len(target.vector) > 0 && len(target.vector) == len(bought.vector) {
		if sim := dot(target.vector, bought.vector); sim >= settings.UpsellMinSimilarity {
			return "similar_product", 2, sim
		}
		return "", 0, 0
	}
	if sameGroup {
		return "same_category", 1, 0
	}
	return "", 0, 0
}
