package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func stockTestServer(t *testing.T, delay time.Duration, calls *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/web/session/authenticate" {
			http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "s"})
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":{"uid":1,"session_id":"s"}}`))
			return
		}
		if r.URL.Path != "/rest_api/private/"+pkg.InventoryTotalStockEndpoint || r.Method != http.MethodGet {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		atomic.AddInt32(calls, 1)
		time.Sleep(delay)
		var rows []string
		notFound := []string{}
		for _, code := range strings.Split(r.URL.Query().Get("LIST_MA_HANG"), ",") {
			if strings.HasPrefix(code, "GONE") {
				notFound = append(notFound, code)
				continue
			}
			rows = append(rows, fmt.Sprintf(`{"MA_HANG":%q,"TON_KHO_CHI_TIET":[{"TEN_KHO":"KHO-TONG","SO_LUONG_TON":5,"SO_LUONG_TON_KHA_DUNG":3}]}`, code))
		}
		missing, _ := json.Marshal(notFound)
		fmt.Fprintf(w, `{"code":200,"data":[%s],"MA_KHONG_TIM_THAY":%s}`, strings.Join(rows, ","), missing)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestWarehouseAvailableStock_ReusesRecentQuantities(t *testing.T) {
	ForgetWarehouseAvailableStock()
	t.Cleanup(ForgetWarehouseAvailableStock)
	var calls int32
	srv := stockTestServer(t, 0, &calls)
	client := &pkg.CloudifyClient{BaseURL: srv.URL, DB: "cache-test", Login: "u", Password: "p"}

	skus := []string{"A", "B", "C"}
	for round := 0; round < 3; round++ {
		got, err := WarehouseAvailableStock(context.Background(), client, skus)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 || got["A"] != 3 {
			t.Fatalf("round %d: unexpected quantities %#v", round, got)
		}
	}
	if calls != 1 {
		t.Fatalf("three rounds over three SKUs should ask Cloudify once (one list), asked %d", calls)
	}

	ForgetWarehouseAvailableStock()
	if _, err := WarehouseAvailableStock(context.Background(), client, []string{"A"}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("after the cache is cleared one SKU should be asked again, total %d", calls)
	}
}

func TestWarehouseAvailableStock_MergesConcurrentAsksForOneSKU(t *testing.T) {
	ForgetWarehouseAvailableStock()
	t.Cleanup(ForgetWarehouseAvailableStock)
	var calls int32
	srv := stockTestServer(t, 50*time.Millisecond, &calls)
	client := &pkg.CloudifyClient{BaseURL: srv.URL, DB: "flight-test", Login: "u", Password: "p"}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := WarehouseAvailableStock(context.Background(), client, []string{"SAME"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("six chats asking for one SKU at once should send one request, sent %d", calls)
	}
}

func TestReadWarehouseAvailableStock_FreshSkipsCacheAndKnowsUnknownCodes(t *testing.T) {
	ForgetWarehouseAvailableStock()
	t.Cleanup(ForgetWarehouseAvailableStock)
	var calls int32
	srv := stockTestServer(t, 0, &calls)
	client := &pkg.CloudifyClient{BaseURL: srv.URL, DB: "fresh-test", Login: "u", Password: "p"}

	if _, err := WarehouseAvailableStock(context.Background(), client, []string{"A", "B"}); err != nil {
		t.Fatal(err)
	}
	read, err := ReadWarehouseAvailableStock(context.Background(), client, []string{"A", "B", "GONE-1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("the order check must read Cloudify again even with a cached quantity, calls=%d", calls)
	}
	if read.Quantities["A"] != 3 || read.Quantities["GONE-1"] != 0 || !read.NotFound["GONE-1"] || read.NotFound["A"] {
		t.Fatalf("unexpected read %+v", read)
	}
	// What the fresh read saw serves the next ordinary lookup, unknown code included.
	again, err := ReadWarehouseAvailableStock(context.Background(), client, []string{"A", "GONE-1"}, false)
	if err != nil || calls != 2 || !again.NotFound["GONE-1"] {
		t.Fatalf("cached read: %+v err=%v calls=%d", again, err, calls)
	}
}

func TestWarehouseAvailableStock_TTLZeroDisablesCache(t *testing.T) {
	ForgetWarehouseAvailableStock()
	old := WarehouseAvailableStockTTL
	WarehouseAvailableStockTTL = 0
	t.Cleanup(func() { WarehouseAvailableStockTTL = old; ForgetWarehouseAvailableStock() })
	var calls int32
	srv := stockTestServer(t, 0, &calls)
	client := &pkg.CloudifyClient{BaseURL: srv.URL, DB: "nocache-test", Login: "u", Password: "p"}
	for i := 0; i < 2; i++ {
		if _, err := WarehouseAvailableStock(context.Background(), client, []string{"A"}); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("with TTL 0 every ask goes live, got %d calls", calls)
	}
}

func TestClaimProductCatalogSync_OnePullPerTenantAtATime(t *testing.T) {
	job := models.Job{ID: "j1", TenantID: "tenant-claim-test"}
	release, err := claimProductCatalogSync(context.Background(), job)
	if err != nil {
		t.Skipf("needs the test database: %v", err)
	}
	if _, err := claimProductCatalogSync(context.Background(), job); err == nil {
		t.Fatal("a second pull for the same tenant must be refused while the first runs")
	}
	release()
	again, err := claimProductCatalogSync(context.Background(), job)
	if err != nil {
		t.Fatalf("after release a pull may start again: %v", err)
	}
	again()
}
