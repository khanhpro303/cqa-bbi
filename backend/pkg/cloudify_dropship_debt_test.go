package pkg

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCloudifyReceivableDetailUsesDocumentedReadOnlyEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":42,"session_id":"detail-fixture"}}`)
		case receivableDetailPath:
			if r.Method != http.MethodGet || r.Header.Get("Cookie") != "session_id=detail-fixture" || r.URL.Query().Get("db") != "bbi" {
				t.Errorf("wrong detail request: %s %s %v", r.Method, r.URL, r.Header)
			}
			var request CloudifyReceivableDetailRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			want := CloudifyReceivableDetailRequest{
				Branch: "BBI NỘI BỘ", StartDate: "2026-12-12", EndDate: "2026-12-13",
				IncludeDependentBranches: true, CustomerCodes: "DL01", ViewByAccounting: true,
				CombineSimilarEntries: false, Account: "131", Currency: "VND",
			}
			if request != want {
				t.Errorf("request = %+v, want %+v", request, want)
			}
			fmt.Fprint(w, `{"code":200,"success":true,"count":1,"data":[{"SO_CHUNG_TU":"PC03757"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := CloudifyClient{BaseURL: srv.URL, DB: "bbi"}
	rows, err := client.FetchReceivableDetail(context.Background(), CloudifyReceivableDetailRequest{
		Branch: "BBI NỘI BỘ", StartDate: "2026-12-12", EndDate: "2026-12-13",
		IncludeDependentBranches: true, CustomerCodes: "DL01", ViewByAccounting: true,
		Account: "131", Currency: "VND",
	})
	if err != nil || len(rows) != 1 {
		t.Fatalf("FetchReceivableDetail() = %v, %v", rows, err)
	}
}
