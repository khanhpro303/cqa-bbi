package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

func init() {
	salesmissions.LiveLookup = salesMissionLiveProduct
	salesmissions.LiveStock = salesMissionLiveStock
}

// salesMissionLiveTimeout bounds the Cloudify read of the mission form and
// of a save, which falls back to the synced prices when it runs out.
const salesMissionLiveTimeout = 10 * time.Second

// salesMissionLotTimeout bounds the stock read of a whole line (one call per
// SKU and per "_DK" copy).
const salesMissionLotTimeout = 30 * time.Second

// salesMissionStockTTL: a lot check re-run while the manager picks colours
// and sizes reuses what Cloudify said a minute ago.
const salesMissionStockTTL = time.Minute

func salesMissionCloudify(tenantID string) (*pkg.CloudifyClient, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil {
		return nil, err
	}
	if erpURL == "" || erpLogin == "" || erpPassword == "" {
		return nil, errors.New("ERP is not configured")
	}
	return &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}, nil
}

// salesMissionLiveProduct reads the stock of each SKU (the product, then its
// "_DK" copy) in every warehouse from Cloudify, and the product's prices
// when the stock answer carries them.
func salesMissionLiveProduct(ctx context.Context, tenantID string, skus []string) (salesmissions.LiveProduct, error) {
	out := salesmissions.LiveProduct{Stock: map[string]float64{}}
	ctx, cancel := context.WithTimeout(ctx, salesMissionLiveTimeout)
	defer cancel()
	stock, err := salesMissionLiveStock(ctx, tenantID, skus, true)
	out.Warehouses = stock
	for i, sku := range skus {
		s, ok := stock[sku]
		if !ok {
			continue
		}
		out.Stock[sku] = s.MainAvailable()
		if i > 0 {
			continue
		}
		if v, ok := pkg.InventoryNumber(s.Fields, "DON_GIA_BAN"); ok && v > 0 {
			out.ListPrice = v
		}
		if v, ok := pkg.InventoryNumber(s.Fields, "DON_GIA_MUA_GAN_NHAT"); ok && v > 0 {
			out.PurchasePrice = v
		}
	}
	return out, err
}

type salesStockEntry struct {
	stock pkg.SKUWarehouseStock
	at    time.Time
}

var salesStockCache = struct {
	sync.Mutex
	entries map[string]salesStockEntry
}{entries: map[string]salesStockEntry{}}

// salesMissionLiveStock reads every warehouse's stock of skus, a few SKUs
// at a time. The answer holds the SKUs read; the error says which were not.
// fresh skips the one-minute cache, which the lot check uses while the
// manager picks colours, sizes and warehouses.
func salesMissionLiveStock(ctx context.Context, tenantID string, skus []string, fresh bool) (map[string]pkg.SKUWarehouseStock, error) {
	out := make(map[string]pkg.SKUWarehouseStock, len(skus))
	var want []string
	seen := map[string]bool{}
	salesStockCache.Lock()
	for _, sku := range skus {
		sku = strings.TrimSpace(sku)
		if sku == "" || seen[sku] {
			continue
		}
		seen[sku] = true
		if e, ok := salesStockCache.entries[tenantID+"|"+sku]; ok && !fresh && time.Since(e.at) < salesMissionStockTTL {
			out[sku] = e.stock
			continue
		}
		want = append(want, sku)
	}
	if len(salesStockCache.entries) > 20_000 {
		salesStockCache.entries = map[string]salesStockEntry{}
	}
	salesStockCache.Unlock()
	if len(want) == 0 {
		return out, nil
	}
	client, err := salesMissionCloudify(tenantID)
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, salesMissionLotTimeout)
	defer cancel()
	// One LIST_MA_HANG request per 50 SKUs. A SKU Cloudify does not know
	// (MA_KHONG_TIM_THAY) holds nothing in any warehouse.
	read, notFound, readErr := client.WarehouseStocks(ctx, want)
	for _, sku := range notFound {
		read[sku] = pkg.SKUWarehouseStock{SKU: sku}
	}
	if len(notFound) > 0 {
		log.Printf("[sales-missions] Cloudify does not know SKU(s) %s", strings.Join(notFound, ", "))
	}
	now := time.Now()
	salesStockCache.Lock()
	for sku, s := range read {
		out[sku] = s
		salesStockCache.entries[tenantID+"|"+sku] = salesStockEntry{stock: s, at: now}
	}
	salesStockCache.Unlock()
	if readErr != nil {
		log.Printf("[sales-missions] %v", readErr)
		var failed []string
		var batchErr *pkg.InventoryReadError
		if errors.As(readErr, &batchErr) {
			for sku := range batchErr.Failed {
				failed = append(failed, sku)
			}
			sort.Strings(failed)
		}
		return out, fmt.Errorf("stock not read for %d SKU(s): %s", len(failed), strings.Join(failed, ", "))
	}
	return out, nil
}

// SalesMissionLotCheck checks a lot while the manager sets it up: the SKUs
// of a line narrowed by colour and size, their available stock in every
// warehouse, the part the allowed warehouses hold, and what does not add up.
func SalesMissionLotCheck(c *gin.Context) {
	var q salesmissions.LotQuery
	if err := c.ShouldBindJSON(&q); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
		return
	}
	q.IncludeSizeStock = true
	check, err := salesmissions.CheckLot(c.Request.Context(), middleware.GetTenantID(c), q)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"lot": check})
}

// SalesMissionProduct returns what the mission form shows for a product:
// the ERP selling price, the company's latest purchase price (internal),
// live stock including the "_DK" copy (in the warehouses ?warehouse= names,
// by default the main one), and with ?customer= the customer's last
// purchase of it.
func SalesMissionProduct(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	sku := strings.TrimSpace(c.Query("sku"))
	if sku == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "sku_required"})
		return
	}
	facts, err := salesmissions.LookupProductIn(c.Request.Context(), tenantID, sku, c.Query("customer"), true, c.QueryArray("warehouse"))
	if err != nil {
		salesMissionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"product": facts})
}
