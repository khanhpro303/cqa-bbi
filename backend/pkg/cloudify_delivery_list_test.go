package pkg

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSearchDeliveryListsReadsLinesListsAndOrders(t *testing.T) {
	var mu sync.Mutex
	logins := 0
	expired := true
	var domain []any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/web/session/authenticate" {
			logins++
			http.SetCookie(w, &http.Cookie{Name: "session_id", Value: fmt.Sprintf("s%d", logins)})
			_, _ = fmt.Fprint(w, `{"result":{"uid":1}}`)
			return
		}
		var rpc struct {
			Params struct {
				Model  string         `json:"model"`
				Method string         `json:"method"`
				Args   []any          `json:"args"`
				Kwargs map[string]any `json:"kwargs"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/web/dataset/call_kw/"+rpc.Params.Model+"/"+rpc.Params.Method) {
			http.NotFound(w, r)
			return
		}
		if expired {
			// The cached session has expired: Odoo answers with code 100.
			expired = false
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","error":{"code":100,"message":"Odoo Session Expired","data":{"message":"Session expired"}}}`)
			return
		}
		switch rpc.Params.Model + "." + rpc.Params.Method {
		case "giao.hang.bang.ke.chi.tiet.search_read":
			domain, _ = rpc.Params.Args[0].([]any)
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","result":[
				{"id":12,"BANG_KE_ID":[5,"BKGH01212"],"NHAP_XUAT_ID":[90,"XK0002"],"DOI_TUONG_ID":[2773,"S148 - Biker 176"],"TRANG_THAI":"CHO_GIAO","SO_TIEN_PHAI_THU":0,"create_date":"2026-12-08 01:00:00"},
				{"id":11,"BANG_KE_ID":[5,"BKGH01212"],"NHAP_XUAT_ID":[89,"XK0001"],"DOI_TUONG_ID":[2773,"S148 - Biker 176"],"TRANG_THAI":"CHO_GIAO","SO_TIEN_PHAI_THU":150000,"create_date":"2026-12-07 02:00:00"}
			]}`)
		case "giao.hang.bang.ke.read":
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","result":[{"id":5,"name":"BKGH01212","TRANG_THAI":"HOAN_THANH","THOI_GIAN_LAP":"2026-12-07 02:00:00","NGUOI_VAN_CHUYEN_ID":[7,"Anh Tài"],"NGUOI_LAP_ID":false}]}`)
		case "stock.ex.nhap.xuat.kho.read":
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","result":[{"id":89,"LAP_TU_DON_DAT_HANG_STR":"DH0001","LAP_TU_DON_DAT_HANG":false},{"id":90,"LAP_TU_DON_DAT_HANG_STR":false,"LAP_TU_DON_DAT_HANG":[300,"DH0002"]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &CloudifyClient{BaseURL: srv.URL, DB: "bbi", Login: "api", Password: "secret"}
	t.Cleanup(client.InvalidateSession)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	since := time.Date(2026, 12, 5, 0, 0, 0, 0, time.FixedZone("ICT", 7*3600))
	rows, err := client.SearchDeliveryLists(ctx, DeliveryListFilter{Since: since})
	if err != nil {
		t.Fatal(err)
	}
	if logins != 2 {
		t.Fatalf("logins = %d, want a second sign-in after the expired session", logins)
	}
	if len(domain) != 7 || domain[0] != "|" || fmt.Sprint(domain[3]) != "[create_date >= 2026-12-04 17:00:00]" ||
		fmt.Sprint(domain[5]) != "[BANG_KE_ID.THOI_GIAN_LAP >= 2026-12-04 17:00:00]" ||
		fmt.Sprint(domain[6]) != "[BANG_KE_ID.write_date >= 2026-12-04 17:00:00]" {
		t.Fatalf("domain = %v", domain)
	}
	if len(rows) != 1 || rows[0]["name"] != "BKGH01212" || rows[0]["TEN_NGUOI_VAN_CHUYEN"] != "Anh Tài" {
		t.Fatalf("lists = %#v", rows)
	}
	items, _ := rows[0]["BANG_KE_GIAO_HANG_CHI_TIET"].([]any)
	lines := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if line, ok := item.(map[string]any); ok {
			lines = append(lines, line)
		}
	}
	if len(lines) != 2 || lines[0]["id"] != float64(11) || lines[0]["SO_DON_HANG"] != "DH0001" || lines[1]["SO_DON_HANG"] != "DH0002" ||
		fmt.Sprint(lines[0]["SO_PHIEU_XUAT"]) != "[89 XK0001]" || fmt.Sprint(lines[0]["MA_KHACH_HANG"]) != "[2773 S148 - Biker 176]" {
		t.Fatalf("lines = %#v", lines)
	}
	if _, ok := lines[0]["BANG_KE_ID"]; ok {
		t.Fatal("line keeps the raw list reference")
	}

	// The internal new-list notice reads one list by its record id.
	if _, err := client.SearchDeliveryLists(ctx, DeliveryListFilter{ListID: 5}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(domain) != 1 || fmt.Sprint(domain[0]) != "[BANG_KE_ID = 5]" {
		t.Fatalf("list id domain = %v", domain)
	}
}
