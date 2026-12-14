package engine

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

const WarehouseAvailabilityTimeout = 30 * time.Second

var warehouseAvailabilitySlots = make(chan struct{}, 12)

// WarehouseAvailableStockTTL is how long one SKU's available stock is reused
// before Cloudify is asked again. Stock moves, so it stays short, but a chat
// turn that checks a whole product line, or several chats asking about the
// same line, no longer send one Cloudify request per SKU each time.
var WarehouseAvailableStockTTL = 90 * time.Second

type availableStockEntry struct {
	quantity float64
	at       time.Time
}

var availableStock = struct {
	sync.Mutex
	entries map[string]availableStockEntry
	flight  singleflight.Group
}{entries: map[string]availableStockEntry{}}

func availableStockKey(client *pkg.CloudifyClient, sku string) string {
	return strings.TrimRight(client.BaseURL, "/") + "|" + client.DB + "|" + sku
}

func cachedAvailableStock(key string) (float64, bool) {
	ttl := WarehouseAvailableStockTTL
	if ttl <= 0 {
		return 0, false
	}
	availableStock.Lock()
	defer availableStock.Unlock()
	entry, ok := availableStock.entries[key]
	if !ok || time.Since(entry.at) >= ttl {
		return 0, false
	}
	return entry.quantity, true
}

func storeAvailableStock(key string, quantity float64) {
	if WarehouseAvailableStockTTL <= 0 {
		return
	}
	availableStock.Lock()
	defer availableStock.Unlock()
	if len(availableStock.entries) >= 50_000 {
		availableStock.entries = map[string]availableStockEntry{}
	}
	availableStock.entries[key] = availableStockEntry{quantity: quantity, at: time.Now()}
}

// ForgetWarehouseAvailableStock drops every cached quantity (tests, or after
// a write that changed stock).
func ForgetWarehouseAvailableStock() {
	availableStock.Lock()
	availableStock.entries = map[string]availableStockEntry{}
	availableStock.Unlock()
}

// mainWarehouseAvailableStock reads one SKU from the short cache, or from
// Cloudify with concurrent requests for the same SKU merged into one.
func mainWarehouseAvailableStock(ctx context.Context, client *pkg.CloudifyClient, sku string) (float64, error) {
	key := availableStockKey(client, sku)
	if quantity, ok := cachedAvailableStock(key); ok {
		return quantity, nil
	}
	result := availableStock.flight.DoChan(key, func() (any, error) {
		if quantity, ok := cachedAvailableStock(key); ok {
			return quantity, nil
		}
		// Shared by every caller waiting on this SKU, so one caller leaving
		// does not fail the others.
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), WarehouseAvailabilityTimeout)
		defer cancel()
		select {
		case warehouseAvailabilitySlots <- struct{}{}:
			defer func() { <-warehouseAvailabilitySlots }()
		case <-flightCtx.Done():
			return 0.0, flightCtx.Err()
		}
		quantity, err := client.MainWarehouseAvailableStock(flightCtx, sku)
		if err != nil {
			return 0.0, err
		}
		storeAvailableStock(key, quantity)
		return quantity, nil
	})
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return 0, r.Err
		}
		return r.Val.(float64), nil
	}
}

// WarehouseAvailableStock looks up each distinct, already authorized SKU. A
// result may include individually verified quantities alongside an error. A
// caller reporting a total must use it only when every requested SKU succeeded.
func WarehouseAvailableStock(ctx context.Context, client *pkg.CloudifyClient, skus []string) (map[string]float64, error) {
	ctx, cancel := context.WithTimeout(ctx, WarehouseAvailabilityTimeout)
	defer cancel()
	quantities := make(map[string]float64, len(skus))
	seen := make(map[string]struct{}, len(skus))
	var mu sync.Mutex
	var group errgroup.Group
	group.SetLimit(4)
	for _, sku := range skus {
		sku = strings.TrimSpace(sku)
		if _, found := seen[sku]; sku == "" || found {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		seen[sku] = struct{}{}
		group.Go(func() error {
			quantity, err := mainWarehouseAvailableStock(ctx, client, sku)
			if err != nil {
				return fmt.Errorf("stock availability for %s: %w", sku, err)
			}
			mu.Lock()
			quantities[sku] = quantity
			mu.Unlock()
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return quantities, err
	}
	return quantities, ctx.Err()
}
