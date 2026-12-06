package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

func init() {
	salesmissions.LiveLookup = salesMissionLiveProduct
}

// salesMissionLiveTimeout bounds the Cloudify read of the mission form and
// of a save, which falls back to the synced prices when it runs out.
const salesMissionLiveTimeout = 10 * time.Second

// salesMissionLiveProduct reads the stock of each SKU (the product, then its
// "_DK" copy) from Cloudify's main warehouse, and the product's prices when
// the stock answer carries them.
func salesMissionLiveProduct(ctx context.Context, tenantID string, skus []string) (salesmissions.LiveProduct, error) {
	out := salesmissions.LiveProduct{Stock: map[string]float64{}}
	cfg, err := config.Load()
	if err != nil {
		return out, err
	}
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil {
		return out, err
	}
	if erpURL == "" || erpLogin == "" || erpPassword == "" {
		return out, errors.New("ERP is not configured")
	}
	client := &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}
	ctx, cancel := context.WithTimeout(ctx, salesMissionLiveTimeout)
	defer cancel()
	for i, sku := range skus {
		product, err := client.MainWarehouseProduct(ctx, sku)
		if err != nil {
			return out, fmt.Errorf("live product %s: %w", sku, err)
		}
		out.Stock[sku] = product.Available
		if i > 0 {
			continue
		}
		if v, ok := pkg.InventoryNumber(product.Fields, "DON_GIA_BAN"); ok && v > 0 {
			out.ListPrice = v
		}
		if v, ok := pkg.InventoryNumber(product.Fields, "DON_GIA_MUA_GAN_NHAT"); ok && v > 0 {
			out.PurchasePrice = v
		}
	}
	return out, nil
}

// SalesMissionProduct returns what the mission form shows for a product:
// the ERP selling price, the company's latest purchase price (internal),
// live stock including the "_DK" copy, and with ?customer= the customer's
// last purchase of it.
func SalesMissionProduct(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	sku := strings.TrimSpace(c.Query("sku"))
	if sku == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sku_required"})
		return
	}
	facts, err := salesmissions.LookupProduct(c.Request.Context(), tenantID, sku, c.Query("customer"), true)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"product": facts})
}
