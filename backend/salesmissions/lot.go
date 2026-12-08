package salesmissions

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A lot is either one SKU or a whole product line (mã cha) narrowed by
// colour and size, with a quantity per SKU. Either way it may only use the
// available stock (tồn khả dụng) of the warehouses the manager allows; by
// default that is the main warehouse.

// Lot modes.
const (
	LotSKU  = "sku"
	LotLine = "line"
)

// Limits on a lot.
const (
	MaxLotItems   = 300
	maxLotFilters = 100
	// maxLineVariants bounds the SKUs of one line read from the cache.
	maxLineVariants = 500
	// briefLotLines bounds the SKU lines the bot reads in the brief.
	briefLotLines = 80
)

// LotItem is one SKU of a line lot.
type LotItem = models.SalesLotItem

// LiveStock reads the stock of skus in every warehouse from Cloudify. fresh
// skips any short-lived cache. A SKU missing from the answer could not be
// read. The API layer sets it; nil (tests, no ERP) means stock is unknown.
var LiveStock func(ctx context.Context, tenantID string, skus []string, fresh bool) (map[string]pkg.SKUWarehouseStock, error)

// WarehouseRule says whose available stock a lot may use.
type WarehouseRule struct{ keys map[string]bool }

// NewWarehouseRule allows the named warehouses; none means the main
// warehouse.
func NewWarehouseRule(names []string) WarehouseRule {
	r := WarehouseRule{}
	for _, n := range names {
		if k := pkg.NormalizeWarehouseName(n); k != "" {
			if r.keys == nil {
				r.keys = map[string]bool{}
			}
			r.keys[k] = true
		}
	}
	return r
}

// Default reports whether the rule is the main warehouse only.
func (r WarehouseRule) Default() bool { return len(r.keys) == 0 }

// Allows reports whether the lot may use the warehouse's stock.
func (r WarehouseRule) Allows(warehouse string) bool {
	if r.Default() {
		return pkg.IsMainWarehouse(warehouse)
	}
	return r.keys[pkg.NormalizeWarehouseName(warehouse)]
}

// UsableStock adds up the available stock of skus (a SKU and its "_DK"
// copy) in the warehouses rule allows. ok is false when one of them could
// not be read. Negative stock counts as none.
func UsableStock(stock map[string]pkg.SKUWarehouseStock, rule WarehouseRule, skus ...string) (float64, bool) {
	var total float64
	for _, sku := range skus {
		if sku == "" {
			continue
		}
		s, ok := stock[sku]
		if !ok {
			return 0, false
		}
		for _, r := range s.Rows {
			if rule.Allows(r.Warehouse) && r.Available > 0 {
				total += r.Available
			}
		}
	}
	return total, true
}

// LotQuery is a lot being set up: what the mission form sends to be checked.
type LotQuery struct {
	Mode       string   `json:"lot_mode"`
	SKU        string   `json:"sku"`
	LineCode   string   `json:"line_code"`
	Colors     []string `json:"lot_colors"`
	Sizes      []string `json:"lot_sizes"`
	Warehouses []string `json:"lot_warehouses"`
	// Items are the manager's quantities per SKU of a line lot; nil takes
	// all the usable stock of every SKU.
	Items []LotItem `json:"lot_items"`
	// Quantity is the lot of a SKU lot.
	Quantity     int    `json:"quantity"`
	CustomerCode string `json:"customer_code"`
	// MissionID is the mission being edited: its own lot is not an overlap.
	MissionID string `json:"mission_id"`
	// Refresh reads Cloudify again instead of the last minute's answer.
	Refresh bool `json:"refresh"`
	// IncludeSizeStock is enabled for the preview, where every size needs a total.
	IncludeSizeStock bool `json:"-"`
}

// LotCheck is the answer: the SKUs, where their available stock is, and
// whether the lot makes sense. PurchasePrice is internal like the floor
// price; it never reaches the bot.
type LotCheck struct {
	Mode     string `json:"lot_mode"`
	SKU      string `json:"sku,omitempty"`
	LineCode string `json:"line_code,omitempty"`
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	// Colors and Sizes are every colour and size of the line, picked or not.
	Colors []LotOption `json:"colors"`
	Sizes  []LotOption `json:"sizes"`
	// Warehouses are every warehouse holding stock of the picked SKUs.
	Warehouses []LotWarehouse `json:"warehouses"`
	// DefaultWarehouses: no warehouse was chosen, the main warehouse is used.
	DefaultWarehouses bool         `json:"default_warehouses"`
	Variants          []LotVariant `json:"variants"`
	// StockKnown: every picked SKU's stock was read.
	StockKnown bool `json:"stock_known"`
	// Usable is the available stock in the allowed warehouses; Elsewhere
	// the available stock in the others.
	Usable    float64 `json:"usable"`
	Elsewhere float64 `json:"elsewhere"`
	// Quantity is the lot.
	Quantity      int           `json:"quantity"`
	ListPrice     float64       `json:"list_price"`
	ListPriceMax  float64       `json:"list_price_max"`
	PurchasePrice float64       `json:"purchase_price"`
	PurchaseSKU   string        `json:"purchase_sku,omitempty"`
	CustomerLast  *LastPurchase `json:"customer_last,omitempty"`
	Overlaps      []LotOverlap  `json:"overlaps,omitempty"`
	Issues        []LotIssue    `json:"issues"`
	// OK: no issue blocks saving.
	OK        bool      `json:"ok"`
	CheckedAt time.Time `json:"checked_at"`
}

// LotOption is a colour or size of the line.
type LotOption struct {
	Value    string `json:"value"`
	Variants int    `json:"variants"`
	Picked   bool   `json:"picked"`
	// Image is a product photo of the colour (the ERP LINK_ANH of one of
	// its SKUs), for the colour picker; empty for sizes.
	Image string `json:"image,omitempty"`
	// Available is the size's stock for the chosen colors and warehouses.
	// It is omitted when any matching SKU could not be read.
	Available *float64 `json:"available,omitempty"`
}

// LotWarehouse is one warehouse's available stock of the picked SKUs.
type LotWarehouse struct {
	Name      string  `json:"name"`
	Main      bool    `json:"main"`
	Allowed   bool    `json:"allowed"`
	Available float64 `json:"available"`
	Physical  float64 `json:"physical"`
}

// LotVariant is one picked SKU.
type LotVariant struct {
	SKU     string  `json:"sku"`
	Name    string  `json:"name"`
	Color   string  `json:"color"`
	Size    string  `json:"size"`
	Price   float64 `json:"price"`
	Image   string  `json:"image,omitempty"`
	CopySKU string  `json:"copy_sku,omitempty"`
	Known   bool    `json:"stock_known"`
	// Usable counts the "_DK" copy; CopyUsable is the copy's share.
	Usable     float64 `json:"usable"`
	CopyUsable float64 `json:"copy_usable"`
	Elsewhere  float64 `json:"elsewhere"`
	// ByWarehouse is the available stock (SKU and copy) per warehouse.
	ByWarehouse map[string]float64 `json:"by_warehouse"`
	Quantity    int                `json:"quantity"`
}

// LotIssue is something the manager should know about the lot. Level
// "error" blocks saving; "warning" and "info" do not.
type LotIssue struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// LotOverlap is another open mission selling some of the same SKUs.
type LotOverlap struct {
	MissionID    string   `json:"mission_id"`
	Title        string   `json:"title"`
	CustomerCode string   `json:"customer_code"`
	Status       string   `json:"status"`
	Quantity     int      `json:"quantity"`
	SKUs         []string `json:"skus"`
}

// cleanList trims, drops empty and repeated (case-insensitive) values.
func cleanList(values []string, limit int) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range values {
		v = oneLine(v)
		k := strings.ToLower(v)
		if v == "" || seen[k] || len(out) >= limit {
			continue
		}
		seen[k] = true
		out = append(out, v)
	}
	return out
}

// attr reads a colour or size from the cache; "_DK" copies carry "false".
// productImage keeps an ERP LINK_ANH that a browser can load: an absolute
// http(s) URL without credentials ("false" and relative paths are dropped).
func productImage(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	return raw
}

func attr(v string) string {
	v = oneLine(v)
	if strings.EqualFold(v, "false") {
		return ""
	}
	return v
}

func pickedSet(values []string) map[string]bool {
	if len(values) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, v := range values {
		out[strings.ToLower(v)] = true
	}
	return out
}

// lineVariants reads the real SKUs of a line (no "_DK" copy) and the copies
// by real SKU.
func lineVariants(ctx context.Context, tenantID, lineCode string) ([]models.CachedProduct, map[string]string, error) {
	lineCode = engine.RealParentOf(lineCode)
	var rows []models.CachedProduct
	err := conn(ctx).Where("tenant_id = ? AND ma_cha = ?", tenantID, lineCode).Scopes(engine.ExcludeDKCopies).
		Order("ma").Limit(maxLineVariants).Find(&rows).Error
	if err != nil {
		return nil, nil, err
	}
	copies, err := copySKUs(ctx, tenantID, rows)
	return rows, copies, err
}

// copySKUs maps each real SKU to its "_DK" copy, where the cache has one.
func copySKUs(ctx context.Context, tenantID string, rows []models.CachedProduct) (map[string]string, error) {
	want := make([]string, 0, len(rows))
	for _, r := range rows {
		want = append(want, r.MA+"_DK")
	}
	out := map[string]string{}
	if len(want) == 0 {
		return out, nil
	}
	var found []string
	if err := conn(ctx).Model(&models.CachedProduct{}).Where("tenant_id = ? AND ma IN ?", tenantID, want).Pluck("ma", &found).Error; err != nil {
		return nil, err
	}
	for _, c := range found {
		out[strings.TrimSuffix(c, "_DK")] = c
	}
	return out, nil
}

// CopySKUs maps each of skus to its "_DK" copy, where the cache has one.
func CopySKUs(ctx context.Context, tenantID string, skus []string) map[string]string {
	rows := make([]models.CachedProduct, 0, len(skus))
	for _, s := range skus {
		rows = append(rows, models.CachedProduct{MA: s})
	}
	out, err := copySKUs(ctx, tenantID, rows)
	if err != nil {
		return map[string]string{}
	}
	return out
}

// purchasePrices reads the company's latest purchase prices of skus.
func purchasePrices(ctx context.Context, tenantID string, skus []string) map[string]float64 {
	out := map[string]float64{}
	if len(skus) == 0 {
		return out
	}
	var rows []struct {
		MA                   string
		DON_GIA_MUA_GAN_NHAT float64
	}
	conn(ctx).Model(&models.ERPRawProduct{}).Select("ma, don_gia_mua_gan_nhat").Where("tenant_id = ? AND ma IN ?", tenantID, skus).Scan(&rows)
	for _, r := range rows {
		if r.DON_GIA_MUA_GAN_NHAT > out[r.MA] {
			out[r.MA] = r.DON_GIA_MUA_GAN_NHAT
		}
	}
	return out
}

// CheckLot checks a lot against the ERP: which SKUs it holds, where their
// available stock is, and whether the quantities fit the allowed warehouses.
func CheckLot(ctx context.Context, tenantID string, q LotQuery) (LotCheck, error) {
	q.Mode = strings.TrimSpace(q.Mode)
	if q.Mode == "" {
		q.Mode = LotSKU
	}
	q.Colors, q.Sizes = cleanList(q.Colors, maxLotFilters), cleanList(q.Sizes, maxLotFilters)
	q.Warehouses = cleanList(q.Warehouses, maxLotFilters)
	rule := NewWarehouseRule(q.Warehouses)
	out := LotCheck{
		Mode: q.Mode, DefaultWarehouses: rule.Default(), CheckedAt: now(),
		Variants: []LotVariant{}, Warehouses: []LotWarehouse{}, Issues: []LotIssue{},
	}

	var picked []models.CachedProduct
	var copies map[string]string
	var sizeStockSKUs map[string][]string
	var extraStockSKUs []string
	switch q.Mode {
	case LotSKU:
		sku := strings.TrimSpace(q.SKU)
		if sku == "" {
			return out, fieldErr("sku", "cần mã SKU sản phẩm")
		}
		var p models.CachedProduct
		if err := conn(ctx).Where("tenant_id = ? AND ma = ?", tenantID, sku).Limit(1).Find(&p).Error; err != nil {
			return out, err
		}
		if p.MA == "" {
			return out, fieldErr("sku", "không tìm thấy mã SKU %s trong dữ liệu ERP", sku)
		}
		if engine.IsDKCopy(p.MA, p.MA_CHA) {
			return out, dkCopyErr(p.MA)
		}
		picked = []models.CachedProduct{p}
		var err error
		if copies, err = copySKUs(ctx, tenantID, picked); err != nil {
			return out, err
		}
		out.SKU, out.Name, out.Unit = p.MA, oneLine(p.TEN), strings.TrimSpace(p.DVT)
	case LotLine:
		code := engine.RealParentOf(q.LineCode)
		if code == "" {
			return out, fieldErr("line_code", "chọn dòng sản phẩm")
		}
		all, cps, err := lineVariants(ctx, tenantID, code)
		if err != nil {
			return out, err
		}
		if len(all) == 0 {
			return out, fieldErr("line_code", "không tìm thấy dòng %s trong dữ liệu ERP", code)
		}
		copies = cps
		out.LineCode, out.SKU = code, code
		out.Name, out.Unit = lineName(all), strings.TrimSpace(all[0].DVT)
		colors, sizes := pickedSet(q.Colors), pickedSet(q.Sizes)
		colorCount, sizeCount := map[string]*LotOption{}, map[string]*LotOption{}
		if q.IncludeSizeStock {
			sizeStockSKUs = make(map[string][]string)
		}
		count := func(m map[string]*LotOption, v string, chosen map[string]bool, image string) {
			if v == "" {
				return
			}
			k := strings.ToLower(v)
			if m[k] == nil {
				m[k] = &LotOption{Value: v, Picked: chosen[k]}
			}
			m[k].Variants++
			if m[k].Image == "" {
				m[k].Image = image
			}
		}
		for _, p := range all {
			color, size := attr(p.THUOC_TINH_1), attr(p.THUOC_TINH_2)
			count(colorCount, color, colors, productImage(p.LINK_ANH))
			count(sizeCount, size, sizes, "")
			if colors != nil && !colors[strings.ToLower(color)] {
				continue
			}
			sizeKey := strings.ToLower(size)
			selected := sizes == nil || sizes[sizeKey]
			if sizeStockSKUs != nil && size != "" {
				skus := []string{p.MA}
				if copySKU := copies[p.MA]; copySKU != "" {
					skus = append(skus, copySKU)
				}
				sizeStockSKUs[sizeKey] = append(sizeStockSKUs[sizeKey], skus...)
				if !selected {
					extraStockSKUs = append(extraStockSKUs, skus...)
				}
			}
			if selected {
				picked = append(picked, p)
			}
		}
		out.Colors, out.Sizes = sortedOptions(colorCount), sortedOptions(sizeCount)
	default:
		return out, fieldErr("lot_mode", "cách chọn lô không hợp lệ")
	}

	// Read the picked SKUs first, then any additional SKUs needed for the size picker.
	skus := make([]string, 0, 2*len(picked))
	for _, p := range picked {
		skus = append(skus, p.MA)
		if c := copies[p.MA]; c != "" {
			skus = append(skus, c)
		}
	}
	stockSKUs := append(skus, extraStockSKUs...)
	var stock map[string]pkg.SKUWarehouseStock
	if LiveStock != nil && len(stockSKUs) > 0 {
		var err error
		stock, err = LiveStock(ctx, tenantID, stockSKUs, q.Refresh)
		if err != nil && len(stock) == 0 {
			stock = nil
		}
	}
	if sizeStockSKUs != nil {
		setSizeAvailability(out.Sizes, sizeStockSKUs, stock, rule)
	}
	if len(picked) == 0 {
		out.Issues = append(out.Issues, LotIssue{"error", "no_variant", fmt.Sprintf("Không có mã nào của dòng %s khớp màu và size đã chọn.", out.LineCode)})
		return finishCheck(out), nil
	}

	quantities := map[string]int{}
	for _, it := range q.Items {
		if sku := strings.TrimSpace(it.SKU); sku != "" && it.Quantity > 0 {
			quantities[strings.ToUpper(sku)] = it.Quantity
		}
	}
	purchase := purchasePrices(ctx, tenantID, skus)
	warehouses := map[string]*LotWarehouse{}
	var unknown []string
	out.StockKnown = true
	for _, p := range picked {
		v := LotVariant{SKU: p.MA, Name: oneLine(p.TEN), Color: attr(p.THUOC_TINH_1), Size: attr(p.THUOC_TINH_2),
			Price: p.DON_GIA_BAN, Image: productImage(p.LINK_ANH), CopySKU: copies[p.MA], ByWarehouse: map[string]float64{}}
		v.Known = stock != nil
		for _, sku := range []string{p.MA, v.CopySKU} {
			if sku == "" || stock == nil {
				continue
			}
			s, ok := stock[sku]
			if !ok {
				v.Known = false
				continue
			}
			if sku == p.MA {
				if price, ok := pkg.InventoryNumber(s.Fields, "DON_GIA_BAN"); ok && price > 0 {
					v.Price = price
				}
				if price, ok := pkg.InventoryNumber(s.Fields, "DON_GIA_MUA_GAN_NHAT"); ok && price > 0 {
					purchase[p.MA] = price
				}
			}
			for _, r := range s.Rows {
				w := warehouses[pkg.NormalizeWarehouseName(r.Warehouse)]
				if w == nil {
					w = &LotWarehouse{Name: r.Warehouse, Main: pkg.IsMainWarehouse(r.Warehouse), Allowed: rule.Allows(r.Warehouse)}
					warehouses[pkg.NormalizeWarehouseName(r.Warehouse)] = w
				}
				qty := math.Max(r.Available, 0)
				w.Available += qty
				w.Physical += math.Max(r.Physical, 0)
				v.ByWarehouse[r.Warehouse] += qty
				if w.Allowed {
					v.Usable += qty
					if sku != p.MA {
						v.CopyUsable += qty
					}
				} else {
					v.Elsewhere += qty
				}
			}
		}
		if !v.Known {
			out.StockKnown = false
			unknown = append(unknown, p.MA)
		}
		switch {
		case q.Mode == LotSKU:
			v.Quantity = q.Quantity
		case q.Items == nil:
			if v.Known {
				v.Quantity = int(math.Floor(v.Usable))
			}
		default:
			v.Quantity = quantities[strings.ToUpper(p.MA)]
		}
		out.Variants = append(out.Variants, v)
	}
	for _, w := range warehouses {
		out.Warehouses = append(out.Warehouses, *w)
	}
	// Chosen warehouses without any stock of these SKUs are still listed.
	for _, name := range q.Warehouses {
		if warehouses[pkg.NormalizeWarehouseName(name)] == nil {
			out.Warehouses = append(out.Warehouses, LotWarehouse{Name: name, Main: pkg.IsMainWarehouse(name), Allowed: true})
		}
	}
	sort.SliceStable(out.Warehouses, func(i, j int) bool {
		a, b := out.Warehouses[i], out.Warehouses[j]
		if a.Main != b.Main {
			return a.Main
		}
		if a.Available != b.Available {
			return a.Available > b.Available
		}
		return a.Name < b.Name
	})

	// Totals, prices and issues.
	var zero []string
	var over []string
	var copyUsed float64
	var noPrice int
	skusInLot := []string{}
	for _, v := range out.Variants {
		out.Usable += v.Usable
		out.Elsewhere += v.Elsewhere
		out.Quantity += v.Quantity
		if v.Quantity <= 0 {
			if v.Known && v.Usable < 1 && q.Mode == LotLine {
				zero = append(zero, v.SKU)
			}
			continue
		}
		skusInLot = append(skusInLot, v.SKU)
		if v.Known && float64(v.Quantity) > v.Usable+1e-9 {
			over = append(over, variantLabel(v, q.Mode)+fmt.Sprintf(": lô %d, kho được dùng còn %s", v.Quantity, formatQty(v.Usable)))
		}
		if v.CopyUsable > 0 {
			copyUsed += math.Min(v.CopyUsable, float64(v.Quantity))
		}
		if v.Price <= 0 {
			noPrice++
		} else {
			if out.ListPrice == 0 || v.Price < out.ListPrice {
				out.ListPrice = v.Price
			}
			out.ListPriceMax = math.Max(out.ListPriceMax, v.Price)
		}
		if p := purchase[v.SKU]; p > out.PurchasePrice {
			out.PurchasePrice, out.PurchaseSKU = p, v.SKU
		}
	}
	unit := unitText(out.Unit)
	if len(unknown) > 0 {
		level := "error"
		if q.Mode == LotSKU {
			level = "warning"
		}
		out.Issues = append(out.Issues, LotIssue{level, "stock_unknown",
			fmt.Sprintf("Chưa đọc được tồn kho từ Cloudify của %d mã (%s). Bấm kiểm tra lại sau ít phút.", len(unknown), listSome(unknown, 5))})
	}
	if out.Quantity <= 0 && (out.StockKnown || q.Items != nil || q.Mode == LotSKU) {
		msg := "Lô chưa có số lượng nào."
		if q.Mode == LotLine && out.StockKnown {
			msg = "Các mã đã chọn không còn tồn khả dụng ở kho được dùng."
			if out.Elsewhere > 0 {
				msg += fmt.Sprintf(" Còn %s %s ở kho chưa được chọn.", formatQty(out.Elsewhere), unit)
			}
		}
		out.Issues = append(out.Issues, LotIssue{"error", "empty_lot", msg})
	}
	if len(over) > 0 {
		msg := "Số lượng lô lớn hơn tồn khả dụng ở kho được dùng: " + listSome(over, 5) + "."
		if q.Mode == LotSKU {
			msg = fmt.Sprintf("Lô %d %s nhưng kho được dùng chỉ còn %s %s khả dụng.", out.Quantity, unit, formatQty(out.Usable), unit)
		}
		out.Issues = append(out.Issues, LotIssue{"error", "over_stock", msg})
	}
	if len(zero) > 0 {
		out.Issues = append(out.Issues, LotIssue{"info", "zero_stock_variants",
			fmt.Sprintf("%d mã hết tồn khả dụng ở kho được dùng nên không có trong lô (%s).", len(zero), listSome(zero, 5))})
	}
	if out.Elsewhere > 0 {
		var other []string
		for _, w := range out.Warehouses {
			if !w.Allowed && w.Available > 0 {
				other = append(other, fmt.Sprintf("%s %s", w.Name, formatQty(w.Available)))
			}
		}
		out.Issues = append(out.Issues, LotIssue{"info", "stock_elsewhere",
			fmt.Sprintf("Còn %s %s khả dụng ở kho không được dùng (%s). Bot không bán phần này.", formatQty(out.Elsewhere), unit, listSome(other, 6))})
	}
	if copyUsed > 0 {
		out.Issues = append(out.Issues, LotIssue{"info", "copy_stock",
			fmt.Sprintf("%s %s trong lô nằm ở mã bản sao _DK (cùng sản phẩm, không có giá). Đơn vẫn lên bằng mã chính; nếu Cloudify báo thiếu tồn khi khách xác nhận, nhân viên xử lý mã _DK trước.", formatQty(copyUsed), unit)})
	}
	if q.Mode == LotLine && out.ListPriceMax > out.ListPrice && out.ListPrice > 0 {
		out.Issues = append(out.Issues, LotIssue{"warning", "price_mixed",
			fmt.Sprintf("Giá bán trên ERP khác nhau giữa các mã (%s đến %s). Giá chào, giá sàn và giá chốt áp dụng chung cho mọi mã trong lô.",
				orderactions.FormatVND(out.ListPrice), orderactions.FormatVND(out.ListPriceMax))})
	}
	if noPrice > 0 {
		out.Issues = append(out.Issues, LotIssue{"warning", "no_price", fmt.Sprintf("%d mã trong lô chưa có giá bán trên ERP.", noPrice)})
	}
	for _, name := range q.Warehouses {
		if w := warehouses[pkg.NormalizeWarehouseName(name)]; w == nil && out.StockKnown {
			out.Issues = append(out.Issues, LotIssue{"info", "warehouse_empty", fmt.Sprintf("Kho %s không có hàng của các mã này.", name)})
		}
	}
	out.Overlaps = overlaps(ctx, tenantID, q.MissionID, skusInLot)
	for _, o := range out.Overlaps {
		out.Issues = append(out.Issues, LotIssue{"warning", "overlap",
			fmt.Sprintf("Nhiệm vụ \"%s\" (%s, %s) cũng đang bán %s. Tồn khả dụng chưa trừ phần đã giao cho nhiệm vụ đó.",
				oneLine(o.Title), o.CustomerCode, StatusLabel(o.Status), listSome(o.SKUs, 4))})
	}
	if code := strings.ToUpper(strings.TrimSpace(q.CustomerCode)); code != "" {
		last, err := CustomerLastPurchase(ctx, tenantID, code, skus...)
		if err == nil {
			out.CustomerLast = last
		}
	}
	return finishCheck(out), nil
}

func finishCheck(out LotCheck) LotCheck {
	out.OK = true
	for _, i := range out.Issues {
		if i.Level == "error" {
			out.OK = false
		}
	}
	return out
}

// FirstError is the first blocking issue's message ("" when none).
func (c LotCheck) FirstError() string {
	for _, i := range c.Issues {
		if i.Level == "error" {
			return i.Message
		}
	}
	return ""
}

// Items are the lot's SKUs with a quantity.
func (c LotCheck) Items() []LotItem {
	var out []LotItem
	for _, v := range c.Variants {
		if v.Quantity > 0 {
			out = append(out, LotItem{SKU: v.SKU, Name: v.Name, Color: v.Color, Size: v.Size, Quantity: v.Quantity, Price: v.Price})
		}
	}
	return out
}

func setSizeAvailability(sizes []LotOption, skusBySize map[string][]string, stock map[string]pkg.SKUWarehouseStock, rule WarehouseRule) {
	for i := range sizes {
		skus := skusBySize[strings.ToLower(sizes[i].Value)]
		if available, ok := UsableStock(stock, rule, skus...); ok {
			sizes[i].Available = &available
		}
	}
}

func sortedOptions(m map[string]*LotOption) []LotOption {
	out := make([]LotOption, 0, len(m))
	for _, o := range m {
		out = append(out, *o)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := sizeRank(out[i].Value), sizeRank(out[j].Value)
		if a != b {
			return a < b
		}
		return vietnamese.CompareString(out[i].Value, out[j].Value) < 0
	})
	return out
}

var vietnamese = collate.New(language.Vietnamese, collate.IgnoreCase)

// sizeRank puts clothing and helmet sizes in the order people read them
// (XS, S, M, L, XL, XXL...); anything else comes after, alphabetically.
func sizeRank(v string) int {
	order := []string{"XXXS", "XXS", "XS", "S", "M", "L", "XL", "XXL", "2XL", "XXXL", "3XL", "4XL", "5XL"}
	u := strings.ToUpper(strings.TrimSpace(v))
	for i, s := range order {
		if u == s {
			return i
		}
	}
	return len(order)
}

// lineName is the line's web name, or the name its SKUs share.
func lineName(rows []models.CachedProduct) string {
	counts := map[string]int{}
	best := ""
	for _, r := range rows {
		n := oneLine(r.TEN_DONG_BO_WEB)
		if n == "" {
			continue
		}
		counts[n]++
		if counts[n] > counts[best] {
			best = n
		}
	}
	if best != "" {
		return best
	}
	// The words every SKU name starts with ("LS2 FF818 Storm III").
	words := strings.Fields(rows[0].TEN)
	for _, r := range rows[1:] {
		other := strings.Fields(r.TEN)
		n := 0
		for n < len(words) && n < len(other) && strings.EqualFold(words[n], other[n]) {
			n++
		}
		words = words[:n]
	}
	if len(words) == 0 {
		return oneLine(rows[0].TEN)
	}
	return strings.Join(words, " ")
}

func variantLabel(v LotVariant, mode string) string {
	parts := []string{v.SKU}
	if mode == LotLine {
		if attrs := strings.Trim(v.Color+" / "+v.Size, " /"); attrs != "" {
			parts = append(parts, "("+attrs+")")
		}
	}
	return strings.Join(parts, " ")
}

func listSome(values []string, n int) string {
	if len(values) <= n {
		return strings.Join(values, ", ")
	}
	return strings.Join(values[:n], ", ") + fmt.Sprintf(" và %d mục khác", len(values)-n)
}

func formatQty(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.2f", v)
}

// overlaps lists the other open missions that sell some of skus.
func overlaps(ctx context.Context, tenantID, missionID string, skus []string) []LotOverlap {
	if len(skus) == 0 {
		return nil
	}
	want := map[string]bool{}
	for _, s := range skus {
		want[strings.ToUpper(s)] = true
	}
	var rows []models.SalesMission
	conn(ctx).Where("tenant_id = ? AND sandbox = ? AND id <> ? AND status IN ?", tenantID, false, missionID,
		[]string{StatusActive, StatusAwaitingConfirm, StatusNeedsManager, StatusPaused}).
		Order("created_at").Limit(200).Find(&rows)
	var out []LotOverlap
	for _, m := range rows {
		o := LotOverlap{MissionID: m.ID, Title: m.Title, CustomerCode: m.CustomerCode, Status: m.Status}
		for _, it := range MissionItems(m) {
			if want[strings.ToUpper(it.SKU)] {
				o.SKUs = append(o.SKUs, it.SKU)
				o.Quantity += it.Quantity
			}
		}
		if len(o.SKUs) > 0 {
			out = append(out, o)
		}
	}
	return out
}

// MissionItems are the SKUs a mission sells: its line items, or its one SKU.
func MissionItems(m models.SalesMission) []LotItem {
	if m.LotMode == LotLine {
		var out []LotItem
		for _, it := range m.LotItems {
			if it.Quantity > 0 {
				out = append(out, it)
			}
		}
		return out
	}
	return []LotItem{{SKU: m.SKU, Name: m.ProductName, Quantity: m.Quantity, Price: m.ListPrice}}
}

// IsLine reports whether the mission sells a product line.
func IsLine(m models.SalesMission) bool { return m.LotMode == LotLine }
