package pkg

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRecentReceivedSKUsKeepsLatestPostedMainWarehousePurchaseReceipt(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != cloudifyWarehouseReceiptSearchPath || r.URL.Query().Get("db") != "bbi" {
			t.Errorf("unexpected request %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
			body["TU_NGAY"] != "2026-12-01" || body["DEN_NGAY"] != "2026-12-15" {
			t.Errorf("unexpected receipt search: %v, %v", body, err)
		}
		calls.Add(1)
		_, _ = fmt.Fprint(w, `{"code":200,"message":"Success","success":true,"count":5,"total":5,"data":[
			{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"2026-12-10","NHAP_KHO_CHI_TIET":[
				{"MA_HANG":"BAG-1","KHO":"1.KHO-TONG","SO_LUONG":2},
				{"MA_HANG":"BAG-2","KHO":"KHO-KY-GUI","SO_LUONG":3},
				{"MA_HANG":"BAG-3","KHO":"1.KHO-TONG","SO_LUONG":0}]},
			{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"2026-12-12","NHAP_KHO_CHI_TIET":[
				{"MA_HANG":"bag-1","KHO":"1.kho-tong","SO_LUONG":1}]},
			{"TRANG_THAI_GHI_SO":"Chua_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"2026-12-14","NHAP_KHO_CHI_TIET":[
				{"MA_HANG":"BAG-1","KHO":"1.KHO-TONG","SO_LUONG":5}]},
			{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"TRA_LAI","NGAY_CHUNG_TU":"2026-12-15","NHAP_KHO_CHI_TIET":[
				{"MA_HANG":"BAG-1","KHO":"1.KHO-TONG","SO_LUONG":5}]},
			{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"2026-11-30","NHAP_KHO_CHI_TIET":[
				{"MA_HANG":"BAG-2","KHO":"1.KHO-TONG","SO_LUONG":5}]}
		]}`)
	}))
	defer srv.Close()
	c := &CloudifyClient{BaseURL: srv.URL, DB: "bbi", Login: "u", Password: "p"}
	seedSession(c)
	t.Cleanup(c.InvalidateSession)

	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, err := c.RecentReceivedSKUs(t.Context(), []string{" BAG-1 ", "BAG-2", "BAG-3", ""}, from, from.AddDate(0, 0, 14))
	if err != nil || len(got) != 1 || got["BAG-1"] != "2026-12-12" {
		t.Fatalf("received=%v, error=%v", got, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("receipt search calls=%d, want 1", calls.Load())
	}
}

func TestRecentReceivedSKUsRejectsIncompleteOrInvalidReceiptResponses(t *testing.T) {
	for _, tc := range []struct {
		name, response string
	}{
		{"missing data", `{"code":200,"message":"Success"}`},
		{"wrong application code", `{"code":500,"data":[]}`},
		{"explicit failure", `{"code":200,"success":false,"data":[]}`},
		{"partial count", `{"code":200,"count":2,"data":[{}]}`},
		{"partial total", `{"code":200,"total":2,"data":[{}]}`},
		{"invalid JSON", `{"code":200,"data":`},
		{"invalid posted document date", `{"code":200,"data":[{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"15/12/2026","NHAP_KHO_CHI_TIET":[]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()
			c := &CloudifyClient{BaseURL: srv.URL, DB: t.Name(), Login: "u", Password: "p"}
			seedSession(c)
			t.Cleanup(c.InvalidateSession)
			_, err := c.RecentReceivedSKUs(t.Context(), []string{"BAG-1"}, time.Now(), time.Now())
			if err == nil {
				t.Fatal("expected strict response validation error")
			}
		})
	}
}

func TestRecentReceivedSKUsReauthenticatesOnceAfterUnauthorized(t *testing.T) {
	var authCalls, searchCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/session/authenticate":
			authCalls.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "session_id", Value: "fresh"})
			_, _ = fmt.Fprint(w, `{"result":{"uid":1}}`)
		case cloudifyWarehouseReceiptSearchPath:
			if searchCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = fmt.Fprint(w, `{"code":200,"data":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &CloudifyClient{BaseURL: srv.URL, DB: "reauth", Login: "u", Password: "p"}
	seedSession(c)
	t.Cleanup(c.InvalidateSession)

	got, err := c.RecentReceivedSKUs(t.Context(), []string{"BAG-1"}, time.Now(), time.Now())
	if err != nil || len(got) != 0 || authCalls.Load() != 1 || searchCalls.Load() != 2 {
		t.Fatalf("received=%v err=%v auth=%d searches=%d", got, err, authCalls.Load(), searchCalls.Load())
	}
}
