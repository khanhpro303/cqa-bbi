package handlers

import (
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
)

type incomingStockQuery struct {
	Search, Color, Size string
	ByLine              bool
}

func prepareIncomingStockQuery(args map[string]json.RawMessage, payload map[string]any) error {
	_, bySKU := args["sku"]
	_, byLine := args["line_name"]
	if bySKU == byLine {
		return &erpMCPArgumentError{"sku hoặc line_name"}
	}
	field := "line_name"
	if bySKU {
		field = "sku"
		if len(args) != 1 {
			return &erpMCPArgumentError{field}
		}
	}
	var search string
	if json.Unmarshal(args[field], &search) != nil || strings.TrimSpace(search) == "" || len(search) > 300 {
		return &erpMCPArgumentError{field}
	}
	payload["exact_web_name"] = byLine
	return nil
}

func respondWithIncomingStock(c *gin.Context, client *pkg.CloudifyClient, permissions *engine.GroupPermissionContext,
	scope string, groups, brands []string, allBrands bool, query incomingStockQuery) {
	ctx := c.Request.Context()
	term := strings.TrimSpace(query.Search)
	reply := func(code int, count int, body gin.H) {
		writeAuditLog(permissions.TenantID, permissions, engine.ToolLookupIncomingStock, scope, groups, term, code, count, c.ClientIP())
		c.JSON(code, body)
	}
	var cached []models.CachedProduct
	catalog := db.DB.WithContext(ctx).Where("tenant_id = ?", permissions.TenantID)
	if query.ByLine {
		catalog = catalog.Where("ten_dong_bo_web = ?", term)
	} else {
		catalog = catalog.Where("ma = ?", term)
	}
	if err := catalog.Find(&cached).Error; err != nil {
		reply(http.StatusBadGateway, 0, gin.H{"error": "catalog_unavailable"})
		return
	}
	rows := filterWarehouseProducts(cachedProductsToMaps(cached), groups, brands, allBrands)
	rows = filterRequestedStockAttributes(rows, query.Color, query.Size, "")
	products := requestedStockProducts(rows)
	if len(products) == 0 {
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
