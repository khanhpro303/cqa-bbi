package pkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

func TestCloudifyCustomerDebtUsesDocumentedGETAndExactFilter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":42,"session_id":"auth-fixture"}}`)
		case customerDebtReportPath:
			if r.Method != http.MethodGet || r.Header.Get("Cookie") != "session_id=auth-fixture" ||
				r.Header.Get("Content-Type") != "application/json" || r.URL.Query().Get("session_id") != "" {
				t.Errorf("wrong request authentication or method: %s %s %v", r.Method, r.URL, r.Header)
			}
			var req CloudifyCustomerDebtRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("invalid GET body: %v", err)
			}
			if req != (CloudifyCustomerDebtRequest{Branch: "Fixture", StartDate: "2025-01-01", EndDate: "2026-12-08", IncludeDependentBranches: true, CustomerCodes: "S101 - Alpha", Account: "131", Currency: "VND"}) {
				t.Errorf("wrong request body: %+v", req)
			}
			fmt.Fprint(w, `{"code":200,"success":true,"count":1,"data":[{"SO_DU":100,"HAN_TT":"2026-12-01"}]}`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := CloudifyClient{BaseURL: srv.URL}
	rows, err := client.FetchCustomerDebtReport(context.Background(), CloudifyCustomerDebtRequest{
		Branch: "Fixture", StartDate: "2025-01-01", EndDate: "2026-12-08", CustomerCodes: "S101 - Alpha",
		IncludeDependentBranches: true, Account: "131", Currency: "VND",
	})
	if err != nil || len(rows) != 1 {
		t.Fatalf("unexpected rows/error: %v / %v", rows, err)
	}
}

func TestCloudifyCustomerDebtPOSTOnMethodNotAllowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":42,"session_id":"auth-fixture"}}`)
		case r.URL.Path != customerDebtReportPath:
			http.NotFound(w, r)
		case r.Method == http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case r.Method == http.MethodPost:
			q := r.URL.Query()
			if q.Get("DS_KHACH_HANG") != "S101 - Alpha" || q.Get("LOAI_TIEN") != "VND" || q.Get("DEN_NGAY") != "2026-12-08" {
				t.Errorf("POST lost report filters: %v", q)
			}
			fmt.Fprint(w, `{"code":200,"success":true,"count":0,"data":[]}`)
		default:
			t.Errorf("unexpected method: %s", r.Method)
		}
	}))
	defer srv.Close()
	client := CloudifyClient{BaseURL: srv.URL}
	rows, err := client.FetchCustomerDebtReport(context.Background(), CloudifyCustomerDebtRequest{
		Branch: "Fixture", StartDate: "2025-01-01", EndDate: "2026-12-08", CustomerCodes: "S101 - Alpha", Currency: "VND",
	})
	if err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("explicit empty dataset should succeed: %v / %v", rows, err)
	}
}

func TestCloudifyCustomerDebtRejectsIncompleteReport(t *testing.T) {
	for name, body := range map[string]string{
		"missing_count": `{"code":200,"success":true,"data":[]}`,
		"partial_data":  `{"code":200,"success":true,"count":2,"data":[{}]}`,
		"errored":       `{"code":400,"success":false,"count":0,"data":[]}`,
		"null":          `{"code":200,"success":true,"count":0,"data":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/web/session/authenticate" {
					fmt.Fprint(w, `{"result":{"uid":42,"session_id":"auth-fixture"}}`)
					return
				}
				fmt.Fprint(w, body)
			}))
			defer srv.Close()
			client := CloudifyClient{BaseURL: srv.URL}
			if _, err := client.FetchCustomerDebtReport(context.Background(), CloudifyCustomerDebtRequest{}); err == nil {
				t.Fatal("accepted incomplete report")
			}
		})
	}
}

func TestCloudifyDebtReportRecognizesOnlyExplicitUnknownCodeError(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		body string
		want []string
	}{
		{"production shape", customerDebtReportPath, `{"code":400,"description":"Mã khách hàng không tồn tại: KH-GIA-01 - Mẫu Đỏ, KH-GIA-02 - Mẫu Xanh","name":"Bad Request"}`,
			[]string{"KH-GIA-01 - Mẫu Đỏ", "KH-GIA-02 - Mẫu Xanh"}},
		{"unrelated bad request", customerDebtReportPath, `{"code":400,"description":"Thiếu chi nhánh"}`, nil},
		{"missing codes", customerDebtReportPath, `{"code":400,"description":"Mã khách hàng không tồn tại: ,"}`, nil},
		{"other report endpoint", "/rest_api/private/ct_cong_no_phai_thu/search", `{"code":400,"description":"Mã khách hàng không tồn tại: KH-OLD"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			target, err := url.Parse(srv.URL + tc.path)
			if err != nil {
				t.Fatal(err)
			}
			_, status, err := fetchCloudifyCustomerDebt(t.Context(), http.MethodGet, target, "session_id=fixture", nil)
			if status != http.StatusBadRequest || err == nil || err.Error() != "Cloudify report returned HTTP 400" {
				t.Fatalf("status=%d error=%v", status, err)
			}
			var rejected *CloudifyUnknownDebtCustomerCodesError
			if errors.As(err, &rejected) != (len(tc.want) > 0) {
				t.Fatalf("unexpected error type: %T", err)
			}
			if rejected != nil && !slices.Equal(rejected.Codes, tc.want) {
				t.Fatalf("rejected codes = %v, want %v", rejected.Codes, tc.want)
			}
		})
	}
}
