package handlers

import (
	"context"
	"log"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// Staff look a customer and a SKU up to prepare an order: in the in-app chat,
// on Zalo and in the work given to an assistant. These lookups find what the
// order tools accept (resolveDraftCustomer, resolveDraftLines).

// withMissedCustomers adds to Cloudify's answer the customers its search
// missed that are on cached_customers, the list the app shows and orders are
// checked against. The code asked for comes first, other matches last.
func withMissedCustomers(ctx context.Context, tenantID, search string, limit int, live []map[string]interface{}) []map[string]interface{} {
	cached, exact, err := cachedCustomersMatching(ctx, tenantID, search, limit)
	if err != nil {
		log.Printf("[erp_query] customer cache not read: %v", err)
		return live
	}
	found := make(map[string]bool, len(live))
	for _, row := range live {
		found[strings.ToUpper(leadingCustomerCode(getMapString(row, "MA", "code", "ma")))] = true
	}
	var missed []map[string]interface{}
	for _, row := range cached {
		if !found[strings.ToUpper(leadingCustomerCode(row.MA))] {
			missed = append(missed, map[string]interface{}{"MA": row.MA, "HO_VA_TEN": row.HO_VA_TEN, "DIEN_THOAI": row.DIEN_THOAI, "DIA_CHI": row.DIA_CHI})
		}
	}
	if exact {
		return append(missed, live...)
	}
	return append(live, missed...)
}

// cachedCustomersMatching finds customers by code, or else by part of the
// code, name or phone number. exact: by code.
func cachedCustomersMatching(ctx context.Context, tenantID, search string, limit int) (rows []models.CachedCustomer, exact bool, err error) {
	search = strings.TrimSpace(search)
	if search == "" {
		return nil, false, nil
	}
	escape := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace
	find := func(where string, args ...any) error {
		return db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Where(where, args...).Order("ma").Limit(limit).Find(&rows).Error
	}
	code := leadingCustomerCode(search)
	if err = find("ma = ? OR ma LIKE ? ESCAPE '!'", code, escape(code)+" - %"); err != nil || len(rows) > 0 {
		return rows, true, err
	}
	text := "%" + escape(search) + "%"
	err = find("ma LIKE ? ESCAPE '!' OR ho_va_ten LIKE ? ESCAPE '!' OR dien_thoai LIKE ? ESCAPE '!'", text, text, text)
	return rows, false, err
}

// staffCatalog is the part of the catalog a turn may see.
type staffCatalog struct {
	tenantID       string
	groups, brands []string
	allBrands      bool
}

func (p staffCatalog) visible(ctx context.Context, column, code string) ([]map[string]interface{}, error) {
	var rows []models.CachedProduct
	err := db.DB.WithContext(ctx).Scopes(engine.ExcludeDKCopies, func(query *gorm.DB) *gorm.DB {
		return query.Where("tenant_id = ?", p.tenantID).Where(map[string]any{column: code})
	}).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return filterProductsByBrands(filterProductsByGroups(cachedProductsToMaps(rows), p.groups), p.brands, p.allBrands), nil
}

// parentOf reads what search_product_variants was given as parent_code.
// known: it is a parent the turn may see, returned as given. A SKU the turn
// may see comes back as its parent (itself when it has none) and its own row.
func (p staffCatalog) parentOf(ctx context.Context, code string) (parent string, known bool, sku []map[string]interface{}, err error) {
	rows, err := p.visible(ctx, "ma_cha", engine.RealParentOf(code))
	if err != nil || len(rows) > 0 {
		return code, len(rows) > 0, nil, err
	}
	if sku, err = p.visible(ctx, "ma", code); err != nil || len(sku) == 0 {
		return code, false, nil, err
	}
	if parent = getMapString(sku[0], "MA_CHA", "ma_cha"); parent == "" {
		parent = code
	}
	return parent, true, sku, nil
}

// unknownParentResponse says how to go on when parent_code is no parent the
// turn may see. An empty result would tell the assistant to stop looking. A
// line outside the grant reads the same as one that does not exist.
func unknownParentResponse() gin.H {
	return gin.H{
		"status":  "unknown_parent_code",
		"message": "parent_code này không phải mã cha trong danh mục được xem. Gọi search_products với tên mẫu để lấy parent_codes, rồi gọi lại search_product_variants bằng mã đó. Nếu search_products cũng không có kết quả thì dừng tra mục này.",
	}
}

// hasVariantChoices: the variant search found the line and lists what it has.
func hasVariantChoices(response gin.H) bool {
	for _, key := range []string{"available_colors", "available_sizes", "available_brands"} {
		if values, _ := response[key].([]string); len(values) > 0 {
			return true
		}
	}
	return false
}
