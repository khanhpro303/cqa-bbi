package handlers

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	quantityStatusSufficient   = "sufficient"
	quantityStatusInsufficient = "insufficient"
	quantityStatusUnconfirmed  = "unconfirmed"
)

type requestedStockQuery struct {
	Search       string
	ExactSKU     bool
	ExactWebName bool
	Color        string
	Size         string
	Brand        string
	Quantity     int
}

type requestedStockProduct struct {
	SKU, Name, LineName, Color, Size string
}

func respondWithRequestedStockQuantity(
	c *gin.Context,
	client *pkg.CloudifyClient,
	permissions *engine.GroupPermissionContext,
	scope string,
	groups, brands []string,
	allBrands bool,
	query requestedStockQuery,
) {
	product, outcome, err := resolveRequestedStockProduct(c.Request.Context(), permissions.TenantID, groups, brands, allBrands, query)
	if err != nil {
		writeAuditLog(permissions.TenantID, permissions, "inventory", scope, groups, query.Search, http.StatusBadGateway, 0, c.ClientIP())
		c.JSON(http.StatusBadGateway, gin.H{"error": "catalog_unavailable"})
		return
	}
	if product == nil {
		writeAuditLog(permissions.TenantID, permissions, "inventory", scope, groups, query.Search, http.StatusOK, 0, c.ClientIP())
		message := "Dạ em chưa xác nhận được đúng mẫu, màu và size để kiểm tra số lượng anh/chị cần ạ."
		if outcome == "no_visible_match" {
			message = "Dạ em chưa xác nhận được mẫu này trong dữ liệu em có thể tra cứu ạ."
		}
		c.JSON(http.StatusOK, gin.H{
			"status":           "success",
			"resource":         "inventory",
			"data":             []gin.H{},
			"count":            0,
			"quantity_status":  quantityStatusUnconfirmed,
			"lookup_outcome":   outcome,
			"customer_message": message,
			"stock_visibility": "status_only",
			"stock_metric":     "available",
			"warehouse":        engine.MainWarehouseCode,
		})
		return
	}

	sku := strings.TrimSpace(product.SKU)
	totals, err := engine.WarehouseAvailableStock(c.Request.Context(), client, []string{sku})
	if err != nil {
		writeAuditLog(permissions.TenantID, permissions, "inventory", scope, groups, query.Search, http.StatusBadGateway, 0, c.ClientIP())
		c.JSON(http.StatusBadGateway, gin.H{"error": "warehouse_stock_unavailable"})
		return
	}
	available, ok := totals[sku]
	if !ok {
		writeAuditLog(permissions.TenantID, permissions, "inventory", scope, groups, query.Search, http.StatusBadGateway, 0, c.ClientIP())
		c.JSON(http.StatusBadGateway, gin.H{"error": "warehouse_stock_unavailable"})
		return
	}
	status := quantityStatusInsufficient
	if available >= float64(query.Quantity) {
		status = quantityStatusSufficient
	}
	writeAuditLog(permissions.TenantID, permissions, "inventory", scope, groups, query.Search, http.StatusOK, 1, c.ClientIP())
	c.JSON(http.StatusOK, gin.H{
		"status":           "success",
		"resource":         "inventory",
		"data":             []gin.H{publicStockIdentity(product)},
		"count":            1,
		"quantity_status":  status,
		"stock_visibility": "status_only",
		"stock_metric":     "available",
		"warehouse":        engine.MainWarehouseCode,
	})
}

func resolveRequestedStockProduct(
	ctx context.Context,
	tenantID string,
	groups, brands []string,
	allBrands bool,
	query requestedStockQuery,
) (*requestedStockProduct, string, error) {
	var rows []map[string]any
	switch {
	case query.ExactSKU || (!query.ExactWebName && !hasVariantAttribute(query.Color, query.Size, query.Brand) && strings.TrimSpace(query.Search) != ""):
		var products []models.CachedProduct
		err := db.DB.WithContext(ctx).Where("tenant_id = ? AND ma = ?", tenantID, strings.TrimSpace(query.Search)).Find(&products).Error
		if err != nil {
			return nil, "", err
		}
		rows = cachedProductsToMaps(products)
	case query.ExactWebName && strings.TrimSpace(query.Search) != "":
		var products []models.CachedProduct
		if err := db.DB.WithContext(ctx).
			Where("tenant_id = ? AND ten_dong_bo_web = ?", tenantID, strings.TrimSpace(query.Search)).
			Find(&products).Error; err != nil {
			return nil, "", err
		}
		rows = filterRequestedStockAttributes(cachedProductsToMaps(products), query.Color, query.Size, query.Brand)
	default:
		return nil, "ambiguous_variant", nil
	}

	products := requestedStockProducts(filterWarehouseProducts(rows, groups, brands, allBrands))
	if len(products) == 0 {
		return nil, "no_visible_match", nil
	}
	if len(products) != 1 {
		return nil, "ambiguous_variant", nil
	}
	return &products[0], "", nil
}

func filterRequestedStockAttributes(rows []map[string]any, color, size, brand string) []map[string]any {
	color = strings.TrimSpace(color)
	sizes := variantSizeValues(size)
	brand = strings.ToLower(strings.TrimSpace(brand))
	filtered := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if color != "" && !strings.EqualFold(strings.TrimSpace(getMapString(row, "THUOC_TINH_1", "thuoc_tinh_1")), color) {
			continue
		}
		if len(sizes) > 0 {
			rowSize := strings.ToLower(strings.TrimSpace(getMapString(row, "THUOC_TINH_2", "thuoc_tinh_2")))
			if !slices.Contains(sizes, rowSize) {
				continue
			}
		}
		if brand != "" {
			rowBrand := strings.ToLower(strings.TrimSpace(getMapString(row, "NHAN_HIEU_NAME", "nhan_hieu_name", "brand")))
			if !strings.Contains(rowBrand, brand) {
				continue
			}
		}
		filtered = append(filtered, row)
	}
	return filtered
}

func requestedStockProducts(rows []map[string]any) []requestedStockProduct {
	unique := make(map[string]requestedStockProduct, len(rows))
	for _, row := range rows {
		sku := strings.TrimSpace(getMapString(row, "MA", "ma", "code", "ma_hang"))
		if sku == "" {
			continue
		}
		unique[sku] = requestedStockProduct{
			SKU:      sku,
			Name:     getMapString(row, "TEN", "ten", "ten_hang"),
			LineName: getMapString(row, "TEN_DONG_BO_WEB", "ten_dong_bo_web"),
			Color:    getMapString(row, "THUOC_TINH_1", "thuoc_tinh_1"),
			Size:     getMapString(row, "THUOC_TINH_2", "thuoc_tinh_2"),
		}
	}
	products := make([]requestedStockProduct, 0, len(unique))
	for _, product := range unique {
		products = append(products, product)
	}
	return products
}

func publicStockIdentity(product *requestedStockProduct) gin.H {
	return gin.H{
		"sku":       product.SKU,
		"name":      product.Name,
		"line_name": product.LineName,
		"color":     product.Color,
		"size":      product.Size,
	}
}
