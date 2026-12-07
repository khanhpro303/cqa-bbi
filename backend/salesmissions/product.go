package salesmissions

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/recommend"
)

// ProductFacts is what the mission form shows about the product of a lot,
// and what saving checks against: the ERP list price, the company's latest
// purchase price and, for one customer, what they last paid for it.
//
// PurchasePrice is internal like the floor price: it is never written into
// the mission brief or a tool result.
type ProductFacts struct {
	SKU  string `json:"sku"`
	Name string `json:"name"`
	Unit string `json:"unit"`
	// ListPrice is the ERP selling price (DON_GIA_BAN).
	ListPrice float64 `json:"list_price"`
	// PurchasePrice is the company's latest purchase price
	// (DON_GIA_MUA_GAN_NHAT); 0 = unknown. Floor prices may not go below it.
	PurchasePrice float64 `json:"purchase_price"`
	// SyncedAt is when the product sync job last read these prices.
	SyncedAt time.Time `json:"synced_at"`
	// Live: ListPrice/PurchasePrice were read from Cloudify just now.
	Live bool `json:"live"`
	// CopySKU is the SKU's "_DK" copy, which holds part of its stock.
	CopySKU string `json:"copy_sku,omitempty"`
	// Stock is the available stock of the SKU plus its copy in the
	// warehouses the lot may use; nil when it could not be read.
	Stock *float64 `json:"stock"`
	// CustomerLast is the customer's latest purchase of the SKU (or its
	// copy), nil when none or no customer was given.
	CustomerLast *LastPurchase `json:"customer_last,omitempty"`
}

// LastPurchase is one past sales line of a customer.
type LastPurchase struct {
	Price    float64   `json:"price"`
	Quantity float64   `json:"quantity"`
	Date     time.Time `json:"date"`
	OrderRef string    `json:"order_ref"`
}

// LiveProduct is what Cloudify answers now for one SKU.
type LiveProduct struct {
	// Stock: main-warehouse available stock per SKU asked.
	Stock map[string]float64
	// Warehouses: every warehouse's stock per SKU asked, when read. It wins
	// over Stock, and is needed when the lot allows other warehouses.
	Warehouses map[string]pkg.SKUWarehouseStock
	// ListPrice and PurchasePrice: 0 when Cloudify did not return them.
	ListPrice     float64
	PurchasePrice float64
}

// LiveLookup reads a product from Cloudify now: the SKU first, then its
// copies (stock only). The API layer sets it; nil (tests, no ERP) means the
// synced prices are used and stock is unknown.
var LiveLookup func(ctx context.Context, tenantID string, skus []string) (LiveProduct, error)

// errDKCopy: "_DK" copies carry no price; a lot is sold by the real SKU.
func dkCopyErr(sku string) error {
	return fieldErr("sku", "mã %s là bản sao _DK (không có giá bán); chọn mã chính của sản phẩm", sku)
}

// LookupProduct reads the facts of sku from the synced ERP products and, if
// live is set and LiveLookup is available, from Cloudify now. customerCode
// adds the customer's last purchase of it. Stock is the main warehouse's.
func LookupProduct(ctx context.Context, tenantID, sku, customerCode string, live bool) (ProductFacts, error) {
	return LookupProductIn(ctx, tenantID, sku, customerCode, live, nil)
}

// LookupProductIn is LookupProduct with stock counted in the warehouses a
// lot may use (none: the main warehouse).
func LookupProductIn(ctx context.Context, tenantID, sku, customerCode string, live bool, warehouses []string) (ProductFacts, error) {
	rule := NewWarehouseRule(warehouses)
	sku = strings.TrimSpace(sku)
	var product models.CachedProduct
	err := conn(ctx).Where("tenant_id = ? AND ma = ?", tenantID, sku).Take(&product).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ProductFacts{}, fieldErr("sku", "không tìm thấy mã SKU %s trong dữ liệu ERP", sku)
	}
	if err != nil {
		return ProductFacts{}, err
	}
	if engine.IsDKCopy(product.MA, product.MA_CHA) {
		return ProductFacts{}, dkCopyErr(product.MA)
	}
	f := ProductFacts{
		SKU: product.MA, Name: strings.TrimSpace(product.TEN), Unit: strings.TrimSpace(product.DVT),
		ListPrice: product.DON_GIA_BAN, SyncedAt: product.UpdatedAt,
	}
	// The purchase price lives only in the raw sync table (see
	// models.ERPRawProduct).
	var purchase []float64
	conn(ctx).Model(&models.ERPRawProduct{}).Where("tenant_id = ? AND ma = ?", tenantID, product.MA).Limit(1).Pluck("don_gia_mua_gan_nhat", &purchase)
	if len(purchase) > 0 {
		f.PurchasePrice = purchase[0]
	}
	var copies []string
	conn(ctx).Model(&models.CachedProduct{}).Where("tenant_id = ? AND ma = ?", tenantID, product.MA+"_DK").Limit(1).Pluck("ma", &copies)
	if len(copies) > 0 {
		f.CopySKU = copies[0]
	}
	if live && LiveLookup != nil {
		skus := []string{f.SKU}
		if f.CopySKU != "" {
			skus = append(skus, f.CopySKU)
		}
		now, err := LiveLookup(ctx, tenantID, skus)
		if err != nil {
			log.Printf("[salesmissions] live product %s: %v", f.SKU, err)
		}
		if now.ListPrice > 0 {
			f.ListPrice, f.Live = now.ListPrice, true
		}
		if now.PurchasePrice > 0 {
			f.PurchasePrice, f.Live = now.PurchasePrice, true
		}
		switch {
		case err != nil:
		case len(now.Warehouses) > 0:
			if total, ok := UsableStock(now.Warehouses, rule, skus...); ok {
				f.Stock = &total
			}
		case rule.Default() && len(now.Stock) == len(skus):
			var total float64
			for _, q := range now.Stock {
				total += q
			}
			f.Stock = &total
		}
	}
	if customerCode = strings.ToUpper(strings.TrimSpace(customerCode)); customerCode != "" {
		last, err := CustomerLastPurchase(ctx, tenantID, customerCode, f.SKU, f.CopySKU)
		if err != nil {
			log.Printf("[salesmissions] last purchase %s %s: %v", customerCode, f.SKU, err)
		}
		f.CustomerLast = last
	}
	return f, nil
}

// CustomerLastPurchase returns the customer's latest purchase of any of skus
// from the sales history the recommender syncs (Agents AI › Gợi ý sản
// phẩm), nil when there is none. The price is the line's amount after
// discount divided by its quantity.
func CustomerLastPurchase(ctx context.Context, tenantID, customerCode string, skus ...string) (*LastPurchase, error) {
	codes := make([]string, 0, len(skus))
	for _, s := range skus {
		if s = strings.TrimSpace(s); s != "" {
			codes = append(codes, s)
		}
	}
	if len(codes) == 0 || strings.TrimSpace(customerCode) == "" {
		return nil, nil
	}
	run, err := recommend.LoadActiveRun(ctx, conn(ctx), tenantID)
	if err != nil || run.RunID == "" {
		return nil, err
	}
	var rows []models.CustomerPurchase
	err = conn(ctx).Where("tenant_id = ? AND run_id = ? AND customer_code = ? AND sku IN ? AND quantity > 0 AND amount > 0",
		tenantID, run.RunID, strings.ToUpper(strings.TrimSpace(customerCode)), codes).
		Order("order_date DESC, id DESC").Limit(1).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	r := rows[0]
	return &LastPurchase{Price: r.Amount / r.Quantity, Quantity: r.Quantity, Date: r.OrderDate, OrderRef: r.OrderRef}, nil
}
