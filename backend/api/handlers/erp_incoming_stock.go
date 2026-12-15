package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

const recentArrivalLookupIDKey = "recent_arrival_lookup_id"

type incomingStockQuery struct {
	Search, Color, Size, Brand string
	Mode, Category             string
	Days                       int
	ByLine                     bool
}

func prepareIncomingStockQuery(args map[string]json.RawMessage, payload map[string]any) error {
	mode := "planned"
	if raw, ok := args["mode"]; ok {
		if json.Unmarshal(raw, &mode) != nil || (mode != "planned" && mode != "recently_received" && mode != "all") {
			return &erpMCPArgumentError{"mode"}
		}
	}
	if raw, ok := args["days"]; ok {
		var days int
		if mode == "planned" || json.Unmarshal(raw, &days) != nil || days < 1 || days > 31 {
			return &erpMCPArgumentError{"days"}
		}
	}
	field := ""
	for _, key := range []string{"sku", "line_name", "category"} {
		if _, ok := args[key]; ok {
			if field != "" || (key == "category" && mode == "planned") {
				return &erpMCPArgumentError{"sku, line_name hoặc category"}
			}
			field = key
		}
	}
	if field == "" && mode == "recently_received" {
		return nil
	}
	if field == "" {
		return &erpMCPArgumentError{"sku, line_name hoặc category"}
	}
	if field == "sku" {
		for _, key := range []string{"color", "size", "brand"} {
			if _, ok := args[key]; ok {
				return &erpMCPArgumentError{key}
			}
		}
	}
	var search string
	if json.Unmarshal(args[field], &search) != nil || strings.TrimSpace(search) == "" || len(search) > 300 {
		return &erpMCPArgumentError{field}
	}
	payload["exact_web_name"] = field == "line_name"
	return nil
}

func respondWithIncomingStock(c *gin.Context, client *pkg.CloudifyClient, permissions *engine.GroupPermissionContext,
	scope string, groups, brands []string, allBrands bool, query incomingStockQuery) {
	ctx := c.Request.Context()
	term := strings.TrimSpace(query.Search)
	if query.Category != "" {
		term = strings.TrimSpace(query.Category)
	}
	recent := query.Mode == "recently_received" || query.Mode == "all"
	if recent {
		if trace := agentConsoleTraceForTurn(permissions); trace != nil {
			trace.receiptRead.Store(true)
		}
		if lookupID := c.GetString(recentArrivalLookupIDKey); lookupID != "" {
			engine.AuthorizeRecentArrivalLookup(ctx, permissions, lookupID)
			// A valid signed lookup is sufficient evidence for a handover,
			// including an empty result or an unavailable upstream ERP.
			engine.RecordUnansweredLookup(ctx, permissions)
		}
	}
	if query.Days == 0 {
		query.Days = 14
	}
	reply := func(code int, count int, body gin.H) {
		writeAuditLog(permissions.TenantID, permissions, engine.ToolLookupIncomingStock, scope, groups, term, code, count, c.ClientIP())
		c.JSON(code, body)
	}
	var cached []models.CachedProduct
	catalog := db.DB.WithContext(ctx).Where("tenant_id = ?", permissions.TenantID)
	if recent {
		catalog = catalog.Scopes(engine.ExcludeDKCopies)
	}
	if query.Category != "" {
		pattern := "%" + escapeLike(term) + "%"
		catalog = catalog.Where("(ten_dong_bo_web LIKE ? ESCAPE '!' OR ten LIKE ? ESCAPE '!' OR list_ten_nhom_vthh LIKE ? ESCAPE '!')", pattern, pattern, pattern)
	} else if recent && term == "" {
		// A general request for recent arrivals has no category. Scope is
		// still restricted by the signed tenant, groups and brands below.
		catalog = catalog.Select("ma", "ten", "ten_dong_bo_web", "thuoc_tinh_1", "thuoc_tinh_2", "nhan_hieu_name", "list_ten_nhom_vthh")
	} else if query.ByLine {
		catalog = catalog.Where("ten_dong_bo_web = ?", term)
	} else {
		catalog = catalog.Where("ma = ?", term)
	}
	if err := catalog.Find(&cached).Error; err != nil {
		reply(http.StatusBadGateway, 0, gin.H{"error": "catalog_unavailable"})
		return
	}
	rows := filterWarehouseProducts(cachedProductsToMaps(cached), groups, brands, allBrands)
	rows = filterRequestedStockAttributes(rows, query.Color, query.Size, query.Brand)
	products := requestedStockProducts(rows)
	if len(products) == 0 {
		if recent {
			completeRecentArrivalLookup(ctx, c, permissions, nil)
			reply(http.StatusOK, 0, incomingLists(query, nil, nil, nil, nil))
			return
		}
		reply(http.StatusOK, 0, gin.H{"incoming_status": "unconfirmed",
			"customer_message": "Dạ em chưa xác nhận được đúng mẫu để kiểm tra kế hoạch nhập. Anh/chị cho em tên mẫu chính xác hoặc mã sản phẩm ạ."})
		return
	}
	if client.BaseURL == "" || client.Login == "" || client.Password == "" {
		reply(http.StatusServiceUnavailable, 0, gin.H{"error": "erp_credentials_missing"})
		return
	}
	slices.SortFunc(products, func(a, b requestedStockProduct) int { return strings.Compare(a.SKU, b.SKU) })
	skus := make([]string, 0, len(products))
	for _, product := range products {
		skus = append(skus, product.SKU)
	}
	today := time.Now().In(time.FixedZone("ICT", 7*3600))
	if recent {
		received, err := client.RecentReceivedSKUs(ctx, skus, today.AddDate(0, 0, 1-query.Days), today)
		if err != nil {
			reply(http.StatusBadGateway, 0, gin.H{"error": "receipts_unavailable"})
			return
		}
		var planned map[string]bool
		if query.Mode == "all" {
			planned, err = client.PlannedIncomingSKUs(ctx, skus, today.AddDate(-1, 0, 0), today)
			if err != nil {
				reply(http.StatusBadGateway, 0, gin.H{"error": "incoming_stock_unavailable"})
				return
			}
		}
		result := incomingLists(query, products, received, planned, func(ids []string) map[string]float64 {
			// A missing balance must not turn a confirmed receipt into an out-of-stock claim.
			balances, _ := engine.WarehouseAvailableStock(ctx, client, ids)
			return balances
		})
		var visible []string
		for _, row := range result["recently_received"].([]gin.H) {
			visible = append(visible, row["sku"].(string))
		}
		completed := completeRecentArrivalLookup(ctx, c, permissions, visible)
		if len(visible) > 0 && (isAgentConsoleERPTurn(permissions) || completed) {
			if photos, err := workers.RecentArrivalProductImages(ctx, permissions, visible, workers.RecentArrivalImageLimit); err == nil {
				result["photo_count"] = len(photos)
			}
		}
		reply(http.StatusOK, len(received)+len(planned), result)
		return
	}
	planned, err := client.PlannedIncomingSKUs(ctx, skus, today.AddDate(-1, 0, 0), today)
	if err != nil {
		reply(http.StatusBadGateway, 0, gin.H{"error": "incoming_stock_unavailable"})
		return
	}
	if len(planned) == 0 {
		reply(http.StatusOK, 0, gin.H{"incoming_status": "unconfirmed",
			"customer_message": "Dạ em chưa xác nhận được kế hoạch nhập cho mẫu này ạ."})
		return
	}
	if !query.ByLine {
		reply(http.StatusOK, 1, gin.H{"incoming_status": "planned"})
		return
	}
	variants := make([]gin.H, 0, len(planned))
	for _, product := range products {
		if planned[product.SKU] {
			variants = append(variants, publicStockIdentity(&product))
		}
	}
	reply(http.StatusOK, len(variants), gin.H{"incoming_status": "planned", "variants": variants})
}

func completeRecentArrivalLookup(ctx context.Context, c *gin.Context, permissions *engine.GroupPermissionContext, skus []string) bool {
	lookupID := c.GetString(recentArrivalLookupIDKey)
	if lookupID == "" {
		return false
	}
	return engine.CompleteRecentArrivalLookup(ctx, permissions, lookupID, skus)
}

// Products arrive sorted by SKU. Keep ties stable and cap the live stock read
// to one batch, offering distinct lines before additional sizes and colors.
func incomingLists(query incomingStockQuery, products []requestedStockProduct, received map[string]string, planned map[string]bool, stock func([]string) map[string]float64) gin.H {
	const limit = 20
	result := gin.H{"days": query.Days, "photo_count": 0}
	slices.SortStableFunc(products, func(a, b requestedStockProduct) int { return strings.Compare(received[b.SKU], received[a.SKU]) })
	selectRows := func(matches func(string) bool) []gin.H {
		rows := make([]gin.H, 0)
		seen := make(map[string]bool)
		var extra []gin.H
		for _, p := range products {
			if !matches(p.SKU) {
				continue
			}
			if len(rows) == limit {
				result["truncated"] = true
				break
			}
			if p.LineName != "" && seen[p.LineName] {
				if len(extra) < limit {
					extra = append(extra, publicStockIdentity(&p))
				} else {
					result["truncated"] = true
				}
				continue
			}
			seen[p.LineName] = true
			rows = append(rows, publicStockIdentity(&p))
		}
		if len(rows)+len(extra) > limit {
			result["truncated"] = true
			extra = extra[:limit-len(rows)]
		}
		return append(rows, extra...)
	}
	rows := selectRows(func(sku string) bool { return received[sku] != "" })
	if len(rows) > 0 {
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row["sku"].(string))
		}
		balances := stock(ids)
		for i, id := range ids {
			if n, ok := balances[id]; ok {
				rows[i]["in_stock"] = n > 0
			}
		}
		// Preserve receipt order within each availability group.
		rank := func(row gin.H) int {
			if row["in_stock"] == true {
				return 0
			}
			if row["in_stock"] == nil {
				return 1
			}
			return 2
		}
		slices.SortStableFunc(rows, func(a, b gin.H) int { return rank(a) - rank(b) })
	}
	result["recently_received"] = rows
	if query.Mode == "all" {
		result["planned"] = selectRows(func(sku string) bool { return planned[sku] })
	}
	return result
}
