package pkg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWarehouseStock_EveryWarehouseOfTheExactSKU(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["MA_HANG"] != "SP1" {
			t.Fatalf("body = %v", body)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":[` +
			`{"MA_HANG":"SP1_DK","TON_KHO_CHI_TIET":[{"TEN_KHO":"KHO-TONG","SO_LUONG_TON_KHA_DUNG":99}]},` +
			`{"MA_HANG":"SP1","DON_GIA_BAN":1200000,"TON_KHO_CHI_TIET":[` +
			`{"TEN_KHO":"KHO-TONG","SO_LUONG_TON":12,"SO_LUONG_TON_KHA_DUNG":10},` +
			`{"TEN_KHO":"Kho NG","SO_LUONG_TON":"4","SO_LUONG_TON_KHA_DUNG":"3"},` +
			`{"TEN_KHO":"kho  ng","SO_LUONG_TON_KHA_DUNG":1}]}]}`))
	}))
	defer srv.Close()
	c := &CloudifyClient{BaseURL: srv.URL, DB: "db", Login: "u", Password: "p"}
	seedSession(c)

	got, err := c.WarehouseStock(context.Background(), "SP1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 2 {
		t.Fatalf("rows = %+v", got.Rows)
	}
	// "Kho NG" and "kho  ng" are one warehouse.
	if got.Rows[0].Warehouse != "KHO-TONG" || got.Rows[0].Available != 10 || got.Rows[0].Physical != 12 ||
		got.Rows[1].Warehouse != "Kho NG" || got.Rows[1].Available != 4 || got.Rows[1].Physical != 4 {
		t.Fatalf("rows = %+v", got.Rows)
	}
	if got.MainAvailable() != 10 {
		t.Fatalf("main = %v", got.MainAvailable())
	}
	if v, ok := InventoryNumber(got.Fields, "DON_GIA_BAN"); !ok || v != 1_200_000 {
		t.Fatalf("fields = %v", got.Fields)
	}
}

func TestWarehouseStock_FailsClosed(t *testing.T) {
	for name, data := range map[string]string{
		"no rows":                   `[]`,
		"no exact match":            `[{"MA_HANG":"SP1_DK","TON_KHO_CHI_TIET":[]}]`,
		"warehouse list missing":    `[{"MA_HANG":"SP1"}]`,
		"warehouse without name":    `[{"MA_HANG":"SP1","TON_KHO_CHI_TIET":[{"SO_LUONG_TON_KHA_DUNG":1}]}]`,
		"available missing":         `[{"MA_HANG":"SP1","TON_KHO_CHI_TIET":[{"TEN_KHO":"KHO-TONG","SO_LUONG_TON":1}]}]`,
		"totals without warehouses": `[{"MA_HANG":"SP1","SO_LUONG_TON_TONG":5,"SO_LUONG_TON_KHA_DUNG":5,"TON_KHO_CHI_TIET":[]}]`,
	} {
		var items []map[string]interface{}
		if err := json.Unmarshal([]byte(data), &items); err != nil {
			t.Fatal(err)
		}
		if got, err := warehouseStockFromInventoryItems(items, "SP1"); err == nil {
			t.Errorf("%s: expected an error, got %+v", name, got)
		}
	}
	// No warehouse rows and both totals zero: confirmed empty.
	var items []map[string]interface{}
	_ = json.Unmarshal([]byte(`[{"MA_HANG":"SP1","SO_LUONG_TON_TONG":0,"SO_LUONG_TON_KHA_DUNG":0,"TON_KHO_CHI_TIET":[]}]`), &items)
	if got, err := warehouseStockFromInventoryItems(items, "SP1"); err != nil || len(got.Rows) != 0 {
		t.Fatalf("empty product: %+v %v", got, err)
	}
}
