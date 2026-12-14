package pkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// listStockServer answers LIST_MA_HANG the way Cloudify does: product rows in
// data, unknown codes in MA_KHONG_TIM_THAY. stock maps a SKU to its main
// warehouse available quantity; SKUs not in it are unknown, except those in
// silent, which are left out of both lists.
func listStockServer(t *testing.T, stock map[string]float64, silent map[string]bool) (*httptest.Server, *[][]string) {
	t.Helper()
	var mu sync.Mutex
	var lists [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest_api/private/"+InventoryTotalStockEndpoint || r.Method != http.MethodGet {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		codes := strings.Split(r.URL.Query().Get("LIST_MA_HANG"), ",")
		mu.Lock()
		lists = append(lists, codes)
		mu.Unlock()
		var rows []string
		notFound := []string{}
		for _, code := range codes {
			if q, ok := stock[code]; ok {
				rows = append(rows, fmt.Sprintf(`{"MA_HANG":%q,"SO_LUONG_TON_TONG":%v,"SO_LUONG_TON_KHA_DUNG":%v,"TON_KHO_CHI_TIET":[`+
					`{"CHI_NHANH_ID":3,"TEN_KHO":"KHO-TONG","SO_LUONG_TON":%v,"SO_LUONG_TON_KHA_DUNG":%v},`+
					`{"CHI_NHANH_ID":3,"TEN_KHO":"Kho Ký Gửi S062","SO_LUONG_TON":1.0,"SO_LUONG_TON_KHA_DUNG":1.0}]}`, code, q+1, q+1, q, q))
			} else if !silent[code] {
				notFound = append(notFound, code)
			}
		}
		missing, _ := json.Marshal(notFound)
		fmt.Fprintf(w, `{"code":200,"message":"Success","data":[%s],"MA_KHONG_TIM_THAY":%s}`, strings.Join(rows, ","), missing)
	}))
	t.Cleanup(srv.Close)
	return srv, &lists
}

func TestMainWarehouseAvailableStocks_OneListRequestWithUnknownCodes(t *testing.T) {
	srv, lists := listStockServer(t, map[string]float64{"1039770990020": 4, "5032421110030": 0}, nil)
	c := &CloudifyClient{BaseURL: srv.URL, DB: "db", Login: "u", Password: "p"}
	seedSession(c)

	got, notFound, err := c.MainWarehouseAvailableStocks(context.Background(), []string{"1039770990020", " 5032421110030", "GONE", "1039770990020", ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(*lists) != 1 || strings.Join((*lists)[0], ",") != "1039770990020,5032421110030,GONE" {
		t.Fatalf("want one request listing each SKU once, got %v", *lists)
	}
	if got["1039770990020"] != 4 || got["5032421110030"] != 0 || len(got) != 2 {
		t.Fatalf("main warehouse quantities: %v", got)
	}
	if strings.Join(notFound, ",") != "GONE" {
		t.Fatalf("unknown codes: %v", notFound)
	}
}

func TestWarehouseStocks_SplitsLongListsAndKeepsEveryWarehouse(t *testing.T) {
	stock := map[string]float64{}
	var skus []string
	for i := 0; i < InventoryBatchSize*2+5; i++ {
		sku := fmt.Sprintf("SKU-%03d", i)
		stock[sku] = float64(i)
		skus = append(skus, sku)
	}
	srv, lists := listStockServer(t, stock, nil)
	c := &CloudifyClient{BaseURL: srv.URL, DB: "db", Login: "u", Password: "p"}
	seedSession(c)

	got, notFound, err := c.WarehouseStocks(context.Background(), skus)
	if err != nil || len(notFound) != 0 {
		t.Fatalf("err=%v notFound=%v", err, notFound)
	}
	if len(*lists) != 3 {
		t.Fatalf("%d SKUs should take 3 requests, took %d", len(skus), len(*lists))
	}
	for _, list := range *lists {
		if len(list) > InventoryBatchSize {
			t.Fatalf("request with %d SKUs exceeds the batch size", len(list))
		}
	}
	s := got["SKU-007"]
	if len(got) != len(skus) || len(s.Rows) != 2 || s.MainAvailable() != 7 {
		t.Fatalf("SKU-007: %+v (total %d)", s, len(got))
	}
}

func TestMainWarehouseAvailableStocks_SKUMissingFromBothListsFails(t *testing.T) {
	srv, _ := listStockServer(t, map[string]float64{"A": 2}, map[string]bool{"B": true})
	c := &CloudifyClient{BaseURL: srv.URL, DB: "db", Login: "u", Password: "p"}
	seedSession(c)

	got, _, err := c.MainWarehouseAvailableStocks(context.Background(), []string{"A", "B"})
	var readErr *InventoryReadError
	if !errors.As(err, &readErr) || readErr.Failed["B"] == nil || len(readErr.Failed) != 1 {
		t.Fatalf("B was in neither list and must fail alone, got %v", err)
	}
	if got["A"] != 2 {
		t.Fatalf("A is still read: %v", got)
	}
}

func TestMainWarehouseAvailableStocks_FallsBackWhenListIsIgnored(t *testing.T) {
	var gets, posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets++
			// An old server: ignores LIST_MA_HANG, answers without MA_KHONG_TIM_THAY.
			_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
			return
		}
		posts++
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprintf(w, `{"code":200,"data":[{"MA_HANG":%q,"TON_KHO_CHI_TIET":[{"TEN_KHO":"KHO-TONG","SO_LUONG_TON_KHA_DUNG":3}]}]}`, body["MA_HANG"])
	}))
	defer srv.Close()
	c := &CloudifyClient{BaseURL: srv.URL, DB: "fallback-db", Login: "u", Password: "p"}
	seedSession(c)
	t.Cleanup(func() {
		inventoryBatchOff.Lock()
		delete(inventoryBatchOff.until, c.inventoryBatchKey())
		inventoryBatchOff.Unlock()
	})

	for round := 0; round < 2; round++ {
		got, _, err := c.MainWarehouseAvailableStocks(context.Background(), []string{"A", "B"})
		if err != nil || got["A"] != 3 || got["B"] != 3 {
			t.Fatalf("round %d: %v %v", round, got, err)
		}
	}
	if gets != 1 || posts != 4 {
		t.Fatalf("list should be tried once, then one SKU at a time: gets=%d posts=%d", gets, posts)
	}
}
