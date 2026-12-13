package dropship

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGHNBooksSenderPaidAndReadsVerifiedOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Token") != "fixture-token" || req.Header.Get("ShopId") != "36" {
			t.Errorf("missing GHN account headers")
			http.Error(w, "bad credentials", http.StatusForbidden)
			return
		}
		switch req.URL.Path {
		case "/create":
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["payment_type_id"] != float64(1) || body["cod_amount"] != float64(0) || body["client_order_code"] != "ref" || body["is_new_to_address"] != true {
				t.Errorf("unexpected carrier request %+v", body)
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"order_code":"B044","total_fee":19200}}`))
		case "/detail-by-client-code":
			if req.URL.Query().Get("client_order_code") != "ref" {
				t.Error("wrong lookup reference")
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"order_code":"B044","client_order_code":"ref","shop_id":36,"status":"delivered"}}`))
		case "/soc":
			_, _ = w.Write([]byte(`{"code":200,"data":{"order_code":"B044","detail":{"total":21200}}}`))
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	created, err := createGHN(t.Context(), server.Client(), server.URL, "fixture-token", "36", "ref", Input{})
	if err != nil || created.Code != "B044" || created.Fee == nil || *created.Fee != 19200 {
		t.Fatalf("createGHN() = %+v, %v", created, err)
	}
	verified, err := lookupGHN(t.Context(), server.Client(), server.URL, "fixture-token", "36", "ref")
	if err != nil || verified.Status != "delivered" || verified.Fee == nil || *verified.Fee != 21200 {
		t.Fatalf("lookupGHN() = %+v, %v", verified, err)
	}
}

func TestCallbackIgnoresAmountsAndRejectsAmbiguousForm(t *testing.T) {
	ref, code, err := callbackReference("ghtk", "application/x-www-form-urlencoded", []byte("partner_id=ref&label_id=code&fee=50000000&status_id=4"))
	if err != nil || ref != "ref" || code != "code" {
		t.Fatalf("callbackReference() = %q, %q, %v", ref, code, err)
	}
	if _, _, err := callbackReference("ghtk", "application/x-www-form-urlencoded", []byte("partner_id=cross-tenant&partner_id=ref")); err == nil {
		t.Fatal("accepted an ambiguous reference")
	}
}
