package handlers

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactOrderPriceTextKeepsQuantitiesAndDelivery(t *testing.T) {
	raw := `{"status":"success","orders":[{"order_id":"DH01","total":2500000,"status_name":"Đang giao",
		"don_dat_hang_chi_tiet":[{"MA_HANG":[1,"SP1"],"SO_LUONG":2,"DON_GIA":1250000,"THANH_TIEN":2500000,"CHIET_KHAU":0}]}],
		"orders_summary":{"total_orders":1,"total_quantity":2,"total_value":2500000,"by_status":[{"status":"5","count":1,"value":2500000}]},
		"deliveries":[{"TEN_VAN_CHUYEN":"Viettel","NGAY_GIAO":"2026-12-08","SO_TIEN_PHAI_THU":2500000,"TRANG_THAI_GIAO":"CHO_GIAO"}]}`
	got := redactOrderPriceText(raw)
	for _, leak := range []string{"2500000", "1250000", "DON_GIA", "THANH_TIEN", "CHIET_KHAU", "total_value", `"total"`, `"value"`, "SO_TIEN_PHAI_THU"} {
		if strings.Contains(got, leak) {
			t.Errorf("redacted result leaks %s: %s", leak, got)
		}
	}
	for _, keep := range []string{`"total_orders":1`, `"total_quantity":2`, `"SO_LUONG":2`, "NGAY_GIAO", "TRANG_THAI_GIAO", "Viettel", `"prices_hidden":true`} {
		if !strings.Contains(got, keep) {
			t.Errorf("redacted result lost %s: %s", keep, got)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("redacted result is not JSON: %v", err)
	}
	if plain := "not json"; redactOrderPriceText(plain) != plain {
		t.Error("text that is not a JSON object passes through")
	}
}
