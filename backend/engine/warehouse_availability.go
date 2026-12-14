package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/pkg"
)

const WarehouseAvailabilityTimeout = 30 * time.Second

// WarehouseAvailableStockTTL is how long one SKU's available stock is reused
// before Cloudify is asked again. Stock moves, so it stays short, but a chat
// turn that checks a whole product line, or several chats asking about the
// same line, no longer send a Cloudify request each time.
var WarehouseAvailableStockTTL = 90 * time.Second

type availableStockEntry struct {
	quantity float64
	notFound bool
	at       time.Time
}

// stockFlight is one SKU being read right now. Callers that want the same
// SKU while it is read wait for it instead of asking Cloudify again.
type stockFlight struct {
	done     chan struct{}
	quantity float64
	notFound bool
	err      error
}

var availableStock = struct {
	sync.Mutex
	entries map[string]availableStockEntry
	flights map[string]*stockFlight
}{entries: map[string]availableStockEntry{}, flights: map[string]*stockFlight{}}

func availableStockKey(client *pkg.CloudifyClient, sku string) string {
	return strings.TrimRight(client.BaseURL, "/") + "|" + client.DB + "|" + sku
}

// cachedAvailableStockLocked reads the short cache; availableStock is locked.
func cachedAvailableStockLocked(key string) (availableStockEntry, bool) {
	ttl := WarehouseAvailableStockTTL
	if ttl <= 0 {
		return availableStockEntry{}, false
	}
	entry, ok := availableStock.entries[key]
	if !ok || time.Since(entry.at) >= ttl {
		return availableStockEntry{}, false
	}
	return entry, true
}

// storeAvailableStockLocked keeps a quantity; availableStock is locked.
func storeAvailableStockLocked(key string, entry availableStockEntry) {
	if WarehouseAvailableStockTTL <= 0 {
		return
	}
	if len(availableStock.entries) >= 50_000 {
		availableStock.entries = map[string]availableStockEntry{}
	}
	availableStock.entries[key] = entry
}

// ForgetWarehouseAvailableStock drops every cached quantity (tests, or after
// a write that changed stock).
func ForgetWarehouseAvailableStock() {
	availableStock.Lock()
	availableStock.entries = map[string]availableStockEntry{}
	availableStock.Unlock()
}

// AvailableStock is the main-warehouse available stock of a set of SKUs.
type AvailableStock struct {
	// Quantities holds every SKU that was read. A SKU Cloudify does not
	// know is listed with 0.
	Quantities map[string]float64
	// NotFound are the SKUs Cloudify answered it does not know
	// (MA_KHONG_TIM_THAY).
	NotFound map[string]bool
}

// WarehouseAvailableStock looks up each distinct, already authorized SKU,
// all of them in as few Cloudify requests as possible (LIST_MA_HANG), using
// quantities read in the last WarehouseAvailableStockTTL. A SKU Cloudify does
// not know has 0. A result may include individually verified quantities
// alongside an error. A caller reporting a total must use it only when every
// requested SKU succeeded.
func WarehouseAvailableStock(ctx context.Context, client *pkg.CloudifyClient, skus []string) (map[string]float64, error) {
	read, err := ReadWarehouseAvailableStock(ctx, client, skus, false)
	return read.Quantities, err
}

// ReadWarehouseAvailableStock is WarehouseAvailableStock that also says
// which SKUs Cloudify does not know. fresh skips the short cache (the last
// check before an order is confirmed) and refreshes it with what it reads.
func ReadWarehouseAvailableStock(ctx context.Context, client *pkg.CloudifyClient, skus []string, fresh bool) (AvailableStock, error) {
	ctx, cancel := context.WithTimeout(ctx, WarehouseAvailabilityTimeout)
	defer cancel()
	out := AvailableStock{Quantities: make(map[string]float64, len(skus)), NotFound: map[string]bool{}}

	type wait struct {
		sku    string
		flight *stockFlight
	}
	var waits []wait
	var owned []string
	ownedFlights := map[string]*stockFlight{}
	seen := make(map[string]bool, len(skus))

	availableStock.Lock()
	for _, sku := range skus {
		sku = strings.TrimSpace(sku)
		if sku == "" || seen[sku] {
			continue
		}
		seen[sku] = true
		key := availableStockKey(client, sku)
		if !fresh {
			if entry, ok := cachedAvailableStockLocked(key); ok {
				out.Quantities[sku] = entry.quantity
				if entry.notFound {
					out.NotFound[sku] = true
				}
				continue
			}
			if flight, ok := availableStock.flights[key]; ok {
				waits = append(waits, wait{sku, flight})
				continue
			}
		}
		flight := &stockFlight{done: make(chan struct{})}
		if _, busy := availableStock.flights[key]; !busy {
			availableStock.flights[key] = flight
		}
		owned = append(owned, sku)
		ownedFlights[sku] = flight
		waits = append(waits, wait{sku, flight})
	}
	availableStock.Unlock()

	if len(owned) > 0 {
		// The read is shared by every caller waiting on these SKUs, so one
		// caller leaving does not fail the others.
		flightCtx, flightCancel := context.WithTimeout(context.WithoutCancel(ctx), WarehouseAvailabilityTimeout)
		go func() {
			defer flightCancel()
			readAvailableStock(flightCtx, client, owned, ownedFlights)
		}()
	}

	var firstErr error
	for _, w := range waits {
		select {
		case <-ctx.Done():
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			return out, firstErr
		case <-w.flight.done:
		}
		if w.flight.err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("stock availability for %s: %w", w.sku, w.flight.err)
			}
			continue
		}
		out.Quantities[w.sku] = w.flight.quantity
		if w.flight.notFound {
			out.NotFound[w.sku] = true
		}
	}
	return out, firstErr
}

// readAvailableStock reads skus from Cloudify and finishes their flights.
func readAvailableStock(ctx context.Context, client *pkg.CloudifyClient, skus []string, flights map[string]*stockFlight) {
	quantities, notFound, err := client.MainWarehouseAvailableStocks(ctx, skus)
	var readErr *pkg.InventoryReadError
	if err != nil && !errors.As(err, &readErr) {
		readErr = &pkg.InventoryReadError{Failed: map[string]error{}}
		for _, sku := range skus {
			readErr.Failed[sku] = err
		}
	}
	if len(notFound) > 0 {
		log.Printf("[cloudify] stock: Cloudify does not know SKU(s) %s", strings.Join(notFound, ", "))
	}
	unknown := make(map[string]bool, len(notFound))
	for _, sku := range notFound {
		unknown[sku] = true
	}

	now := time.Now()
	availableStock.Lock()
	defer availableStock.Unlock()
	for _, sku := range skus {
		flight := flights[sku]
		key := availableStockKey(client, sku)
		switch quantity, ok := quantities[sku]; {
		case ok:
			flight.quantity = quantity
			storeAvailableStockLocked(key, availableStockEntry{quantity: quantity, at: now})
		case unknown[sku]:
			flight.notFound = true
			storeAvailableStockLocked(key, availableStockEntry{notFound: true, at: now})
		case readErr != nil && readErr.Failed[sku] != nil:
			flight.err = readErr.Failed[sku]
		default:
			flight.err = fmt.Errorf("ERP returned no stock for SKU")
		}
		if availableStock.flights[key] == flight {
			delete(availableStock.flights, key)
		}
		close(flight.done)
	}
}
