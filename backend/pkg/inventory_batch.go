package pkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
)

// InventoryBatchSize is how many SKUs one lay_ton_kho_san_pham request
// carries in LIST_MA_HANG. A cart, a size run or a product line fits in one
// request; a longer list is split so a single answer stays small and fast.
const InventoryBatchSize = 50

// inventoryBatchParallel is how many LIST_MA_HANG requests one read sends at
// once. The shared Cloudify transport still caps the rate for the process.
const inventoryBatchParallel = 2

// errInventoryBatchUnsupported is returned when Cloudify answers a LIST_MA_HANG
// request in a way that shows it did not use the list (an old server, a
// proxy that drops the parameter). The caller then reads those SKUs one by
// one, the way it did before the list parameter existed.
var errInventoryBatchUnsupported = errors.New("Cloudify did not accept LIST_MA_HANG")

// inventoryBatchRetryAfter is how long a host that did not take LIST_MA_HANG
// is read one SKU at a time before the list is tried again, so a server
// without the parameter is not asked twice for every read.
const inventoryBatchRetryAfter = 10 * time.Minute

var inventoryBatchOff = struct {
	sync.Mutex
	until map[string]time.Time
}{until: map[string]time.Time{}}

func (c *CloudifyClient) inventoryBatchKey() string {
	return strings.TrimRight(c.BaseURL, "/") + "|" + c.DB
}

func (c *CloudifyClient) inventoryBatchUsable() bool {
	inventoryBatchOff.Lock()
	defer inventoryBatchOff.Unlock()
	return time.Now().After(inventoryBatchOff.until[c.inventoryBatchKey()])
}

func (c *CloudifyClient) inventoryBatchRefused(err error) {
	inventoryBatchOff.Lock()
	inventoryBatchOff.until[c.inventoryBatchKey()] = time.Now().Add(inventoryBatchRetryAfter)
	inventoryBatchOff.Unlock()
	log.Printf("[cloudify] %v; reading stock one SKU at a time for %s", err, inventoryBatchRetryAfter)
}

// inventoryRead is the raw answer for a set of SKUs: the product rows of each
// SKU that Cloudify returned, the SKUs Cloudify said it does not know
// (MA_KHONG_TIM_THAY), and the SKUs that could not be read.
type inventoryRead struct {
	rows     map[string][]map[string]interface{}
	notFound map[string]bool
	failed   map[string]error
}

// readInventoryRows asks Cloudify for the stock of skus, InventoryBatchSize
// SKUs per request. Each SKU ends up in exactly one of rows, notFound or
// failed.
func (c *CloudifyClient) readInventoryRows(ctx context.Context, skus []string) inventoryRead {
	out := inventoryRead{
		rows:     map[string][]map[string]interface{}{},
		notFound: map[string]bool{},
		failed:   map[string]error{},
	}
	unique := uniqueInventorySKUs(skus)
	if len(unique) == 0 {
		return out
	}
	var mu sync.Mutex
	var group errgroup.Group
	group.SetLimit(inventoryBatchParallel)
	for start := 0; start < len(unique); start += InventoryBatchSize {
		chunk := unique[start:min(start+InventoryBatchSize, len(unique))]
		group.Go(func() error {
			part := c.readInventoryChunk(ctx, chunk)
			mu.Lock()
			defer mu.Unlock()
			for sku, rows := range part.rows {
				out.rows[sku] = rows
			}
			for sku := range part.notFound {
				out.notFound[sku] = true
			}
			for sku, err := range part.failed {
				out.failed[sku] = err
			}
			return nil
		})
	}
	_ = group.Wait()
	return out
}

func (c *CloudifyClient) readInventoryChunk(ctx context.Context, chunk []string) inventoryRead {
	out := inventoryRead{
		rows:     map[string][]map[string]interface{}{},
		notFound: map[string]bool{},
		failed:   map[string]error{},
	}
	if !c.inventoryBatchUsable() {
		return c.readInventoryOneByOne(ctx, chunk)
	}
	items, notFound, err := c.inventoryList(ctx, chunk)
	if errors.Is(err, errInventoryBatchUnsupported) {
		c.inventoryBatchRefused(err)
		return c.readInventoryOneByOne(ctx, chunk)
	}
	if err != nil {
		for _, sku := range chunk {
			out.failed[sku] = err
		}
		return out
	}
	grouped, err := groupInventoryItems(items)
	if err != nil {
		for _, sku := range chunk {
			out.failed[sku] = err
		}
		return out
	}
	for _, sku := range chunk {
		switch {
		case len(grouped[sku]) > 0:
			out.rows[sku] = grouped[sku]
		case notFound[sku]:
			out.notFound[sku] = true
		default:
			out.failed[sku] = fmt.Errorf("ERP returned no product rows")
		}
	}
	return out
}

// readInventoryOneByOne is the pre-LIST_MA_HANG path: one {"MA_HANG": sku}
// request per SKU.
func (c *CloudifyClient) readInventoryOneByOne(ctx context.Context, chunk []string) inventoryRead {
	out := inventoryRead{
		rows:     map[string][]map[string]interface{}{},
		notFound: map[string]bool{},
		failed:   map[string]error{},
	}
	for _, sku := range chunk {
		if err := ctx.Err(); err != nil {
			out.failed[sku] = err
			continue
		}
		items, err := c.searchCustomEndpointWithBodyContext(ctx, InventoryTotalStockEndpoint, map[string]interface{}{"MA_HANG": sku})
		if err != nil {
			out.failed[sku] = err
			continue
		}
		grouped, err := groupInventoryItems(items)
		if err != nil {
			out.failed[sku] = err
			continue
		}
		if len(grouped[sku]) == 0 {
			out.failed[sku] = fmt.Errorf("ERP returned no product rows")
			continue
		}
		out.rows[sku] = grouped[sku]
	}
	return out
}

// groupInventoryItems files the product rows by their exact MA_HANG. A row
// without a code makes the whole answer unreadable, as in the one-SKU path.
func groupInventoryItems(items []map[string]interface{}) (map[string][]map[string]interface{}, error) {
	grouped := make(map[string][]map[string]interface{}, len(items))
	for i, item := range items {
		code, ok := item["MA_HANG"].(string)
		if !ok || code == "" {
			return nil, fmt.Errorf("product row %d has missing or invalid MA_HANG", i)
		}
		grouped[code] = append(grouped[code], item)
	}
	return grouped, nil
}

// inventoryList sends one GET lay_ton_kho_san_pham?LIST_MA_HANG=a,b,c, the
// shape Cloudify documented for the list parameter, re-authenticating once
// on an expired session.
func (c *CloudifyClient) inventoryList(ctx context.Context, skus []string) ([]map[string]interface{}, map[string]bool, error) {
	session, err := c.getSessionContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("get session: %w", err)
	}
	items, notFound, status, err := c.doInventoryList(ctx, skus, session)
	if err != nil || (status != http.StatusUnauthorized && status != http.StatusForbidden) {
		return items, notFound, err
	}
	c.InvalidateSession()
	session, err = c.getSessionContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("re-authenticate after session expiry: %w", err)
	}
	items, notFound, status, err = c.doInventoryList(ctx, skus, session)
	if err == nil && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
		return nil, nil, fmt.Errorf("Cloudify refused authorization for %s after re-authentication", InventoryTotalStockEndpoint)
	}
	return items, notFound, err
}

// inventoryListAnswer is the LIST_MA_HANG answer: the product rows in data
// and the codes Cloudify does not know in MA_KHONG_TIM_THAY.
type inventoryListAnswer struct {
	Code     json.RawMessage          `json:"code"`
	Data     []map[string]interface{} `json:"data"`
	NotFound *[]interface{}           `json:"MA_KHONG_TIM_THAY"`
}

func (c *CloudifyClient) doInventoryList(ctx context.Context, skus []string, session string) ([]map[string]interface{}, map[string]bool, int, error) {
	apiURL := fmt.Sprintf("%s/rest_api/private/%s", strings.TrimRight(c.BaseURL, "/"), InventoryTotalStockEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("create request: %w", err)
	}
	q := req.URL.Query()
	if c.DB != "" {
		q.Set("db", c.DB)
	}
	if session != "" {
		q.Set("session_id", strings.TrimPrefix(session, "session_id="))
	}
	q.Set("LIST_MA_HANG", strings.Join(skus, ","))
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Cookie", session)

	resp, err := cloudifyHTTPClient(2*time.Minute, false).Do(req)
	if err != nil {
		var requestErr *url.Error
		if errors.As(err, &requestErr) {
			err = requestErr.Err
		}
		return nil, nil, 0, fmt.Errorf("Cloudify API request to %s failed: %w", InventoryTotalStockEndpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, nil, resp.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, nil, resp.StatusCode, fmt.Errorf("read response body: %w", err)
	}
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, nil, resp.StatusCode, fmt.Errorf("%w (HTTP %d)", errInventoryBatchUnsupported, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		preview := string(body)
		if len(preview) > 300 {
			preview = preview[:300]
		}
		return nil, nil, resp.StatusCode, fmt.Errorf("Cloudify returned HTTP %d: %s", resp.StatusCode, preview)
	}
	var answer inventoryListAnswer
	if err := json.Unmarshal(body, &answer); err != nil || answer.NotFound == nil || answer.Data == nil && len(*answer.NotFound) == 0 {
		// No MA_KHONG_TIM_THAY (or nothing at all): the list was not used.
		return nil, nil, resp.StatusCode, fmt.Errorf("%w (answer without MA_KHONG_TIM_THAY)", errInventoryBatchUnsupported)
	}
	if code := strings.Trim(string(answer.Code), `" `); code != "" && code != "200" {
		return nil, nil, resp.StatusCode, fmt.Errorf("Cloudify stock list returned code %s", code)
	}
	notFound := make(map[string]bool, len(*answer.NotFound))
	for _, v := range *answer.NotFound {
		if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
			notFound[s] = true
		}
	}
	return answer.Data, notFound, resp.StatusCode, nil
}

func uniqueInventorySKUs(skus []string) []string {
	seen := make(map[string]bool, len(skus))
	out := make([]string, 0, len(skus))
	for _, sku := range skus {
		sku = strings.TrimSpace(sku)
		if sku == "" || seen[sku] {
			continue
		}
		seen[sku] = true
		out = append(out, sku)
	}
	return out
}

// InventoryReadError lists the SKUs whose stock could not be read. The
// quantities returned beside it are still good for the other SKUs.
type InventoryReadError struct {
	Failed map[string]error
}

func (e *InventoryReadError) Error() string {
	skus := make([]string, 0, len(e.Failed))
	for sku := range e.Failed {
		skus = append(skus, sku)
	}
	sort.Strings(skus)
	if len(skus) == 1 {
		return fmt.Sprintf("inventory stock MA_HANG=%s: %v", skus[0], e.Failed[skus[0]])
	}
	return fmt.Sprintf("inventory stock not read for %d SKU(s) %s: %v", len(skus), strings.Join(skus, ", "), e.Failed[skus[0]])
}

func inventoryReadError(failed map[string]error) error {
	if len(failed) == 0 {
		return nil
	}
	return &InventoryReadError{Failed: failed}
}

func sortedInventorySKUs(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for sku := range set {
		out = append(out, sku)
	}
	sort.Strings(out)
	return out
}

// MainWarehouseAvailableStocks reads SO_LUONG_TON_KHA_DUNG of the main
// warehouse for many SKUs with LIST_MA_HANG requests (InventoryBatchSize
// SKUs each), with the same checks as MainWarehouseAvailableStock. notFound
// lists the SKUs Cloudify does not know (MA_KHONG_TIM_THAY); they have no
// quantity. err is an *InventoryReadError naming the SKUs that could not be
// read; the quantities of the other SKUs are still returned.
func (c *CloudifyClient) MainWarehouseAvailableStocks(ctx context.Context, skus []string) (map[string]float64, []string, error) {
	read := c.readInventoryRows(ctx, skus)
	out := make(map[string]float64, len(read.rows))
	for sku, rows := range read.rows {
		quantity, err := mainWarehouseAvailableStockFromInventoryItems(rows, sku)
		if err != nil {
			read.failed[sku] = err
			continue
		}
		out[sku] = quantity
	}
	return out, sortedInventorySKUs(read.notFound), inventoryReadError(read.failed)
}

// WarehouseStocks reads every warehouse row of many SKUs with LIST_MA_HANG
// requests, with the same checks as WarehouseStock. notFound and err work as
// in MainWarehouseAvailableStocks.
func (c *CloudifyClient) WarehouseStocks(ctx context.Context, skus []string) (map[string]SKUWarehouseStock, []string, error) {
	read := c.readInventoryRows(ctx, skus)
	out := make(map[string]SKUWarehouseStock, len(read.rows))
	for sku, rows := range read.rows {
		stock, err := warehouseStockFromInventoryItems(rows, sku)
		if err != nil {
			read.failed[sku] = err
			continue
		}
		out[sku] = stock
	}
	return out, sortedInventorySKUs(read.notFound), inventoryReadError(read.failed)
}
