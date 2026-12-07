package pkg

import (
	"context"
	"fmt"
	"math"
	"strings"
)

// WarehouseQty is one warehouse's stock of a SKU, as Cloudify's
// lay_ton_kho_san_pham lists it in TON_KHO_CHI_TIET.
type WarehouseQty struct {
	// Warehouse is TEN_KHO exactly as Cloudify writes it ("KHO-TONG").
	Warehouse string `json:"warehouse"`
	// Available is SO_LUONG_TON_KHA_DUNG: stock not yet promised to orders.
	Available float64 `json:"available"`
	// Physical is SO_LUONG_TON (what is on the shelf), 0 when missing.
	Physical float64 `json:"physical"`
}

// SKUWarehouseStock is every warehouse row of one SKU, with the product row
// Cloudify returned beside it (price fields such as DON_GIA_BAN).
type SKUWarehouseStock struct {
	SKU    string
	Rows   []WarehouseQty
	Fields map[string]interface{}
}

// IsMainWarehouse reports whether a warehouse name is the main warehouse
// ("Kho Tổng", "KHO-TONG", "1.KHO-TONG"), the only one the chatbot sells
// from unless a sales lot says otherwise.
func IsMainWarehouse(name string) bool {
	return isInventoryMainWarehouse(name)
}

// MainAvailable sums the available stock of the main warehouse rows.
func (s SKUWarehouseStock) MainAvailable() float64 {
	var total float64
	for _, r := range s.Rows {
		if IsMainWarehouse(r.Warehouse) {
			total += r.Available
		}
	}
	return total
}

// WarehouseStock reads one exact SKU's stock in every warehouse.
func (c *CloudifyClient) WarehouseStock(ctx context.Context, sku string) (SKUWarehouseStock, error) {
	if strings.TrimSpace(sku) == "" {
		return SKUWarehouseStock{}, fmt.Errorf("warehouse stock: SKU is required")
	}
	items, err := c.searchCustomEndpointWithBodyContext(ctx, InventoryTotalStockEndpoint, map[string]interface{}{"MA_HANG": sku})
	if err != nil {
		return SKUWarehouseStock{}, fmt.Errorf("warehouse stock MA_HANG=%s: %w", sku, err)
	}
	out, err := warehouseStockFromInventoryItems(items, sku)
	if err != nil {
		return SKUWarehouseStock{}, fmt.Errorf("warehouse stock MA_HANG=%s: %w", sku, err)
	}
	return out, nil
}

// warehouseStockFromInventoryItems keeps the warehouse rows of the exact SKU,
// one per warehouse name (rows of a duplicated product row are added up). It
// fails closed like the main-warehouse reader: a row without a warehouse name
// or a readable available quantity is an error, not zero. A product with no
// warehouse rows has no stock only when both product totals say 0.
func warehouseStockFromInventoryItems(items []map[string]interface{}, sku string) (SKUWarehouseStock, error) {
	if len(items) == 0 {
		return SKUWarehouseStock{}, fmt.Errorf("ERP returned no product rows")
	}
	out := SKUWarehouseStock{SKU: sku}
	index := map[string]int{}
	matching := 0
	for itemIndex, item := range items {
		code, ok := item["MA_HANG"].(string)
		if !ok || code == "" {
			return SKUWarehouseStock{}, fmt.Errorf("product row %d has missing or invalid MA_HANG", itemIndex)
		}
		if code != sku {
			continue
		}
		matching++
		if out.Fields == nil {
			out.Fields = item
		}
		details, ok := item["TON_KHO_CHI_TIET"].([]interface{})
		if !ok {
			return SKUWarehouseStock{}, fmt.Errorf("product row %d has missing or invalid TON_KHO_CHI_TIET", itemIndex)
		}
		if len(details) == 0 {
			physical, hasPhysical := strictInventoryNumber(item["SO_LUONG_TON_TONG"])
			available, hasAvailable := strictInventoryNumber(item["SO_LUONG_TON_KHA_DUNG"])
			if !hasPhysical || !hasAvailable || physical != 0 || available != 0 {
				return SKUWarehouseStock{}, fmt.Errorf("product row %d has stock totals but no warehouse rows", itemIndex)
			}
			continue
		}
		for detailIndex, detail := range details {
			row, ok := detail.(map[string]interface{})
			if !ok {
				return SKUWarehouseStock{}, fmt.Errorf("warehouse row %d.%d has invalid shape", itemIndex, detailIndex)
			}
			name, ok := row["TEN_KHO"].(string)
			name = strings.TrimSpace(name)
			if !ok || name == "" {
				return SKUWarehouseStock{}, fmt.Errorf("warehouse row %d.%d has missing or invalid TEN_KHO", itemIndex, detailIndex)
			}
			available, ok := strictInventoryNumber(row["SO_LUONG_TON_KHA_DUNG"])
			if !ok {
				return SKUWarehouseStock{}, fmt.Errorf("warehouse row %d.%d has missing or invalid SO_LUONG_TON_KHA_DUNG", itemIndex, detailIndex)
			}
			physical, _ := strictInventoryNumber(row["SO_LUONG_TON"])
			key := NormalizeWarehouseName(name)
			if i, seen := index[key]; seen {
				out.Rows[i].Available += available
				out.Rows[i].Physical += physical
			} else {
				index[key] = len(out.Rows)
				out.Rows = append(out.Rows, WarehouseQty{Warehouse: name, Available: available, Physical: physical})
			}
		}
	}
	if matching == 0 {
		return SKUWarehouseStock{}, fmt.Errorf("ERP returned no exact SKU match")
	}
	for _, r := range out.Rows {
		if math.IsNaN(r.Available) || math.IsInf(r.Available, 0) {
			return SKUWarehouseStock{}, fmt.Errorf("warehouse %s stock is not finite", r.Warehouse)
		}
	}
	return out, nil
}
