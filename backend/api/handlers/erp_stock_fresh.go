package handlers

import (
	"context"
	"log"

	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// freshAvailableStock reads the available main-warehouse stock of skus from
// Cloudify now, skipping the short cache, in LIST_MA_HANG requests (one per
// 50 SKUs). It is the last check before an order is confirmed, so the order
// never asks Cloudify for more than it can still promise (Cloudify refuses
// with "vượt quá số lượng tồn khả dụng"). ok is false when Cloudify is not
// configured or any SKU could not be read; SKUs Cloudify does not know are
// in NotFound with 0.
func freshAvailableStock(ctx context.Context, client *pkg.CloudifyClient, skus []string) (engine.AvailableStock, bool) {
	if client == nil {
		return engine.AvailableStock{}, false
	}
	read, err := engine.ReadWarehouseAvailableStock(ctx, client, skus, true)
	if err != nil {
		log.Printf("[order_stock] stock check before confirmation failed for %d SKU(s): %v", len(skus), err)
		return read, false
	}
	return read, true
}
