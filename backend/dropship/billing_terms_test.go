package dropship

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthenticatedCarrierBillingTerms(t *testing.T) {
	for _, tc := range []struct {
		name, ghn, ghtk   string
		missing, mismatch bool
	}{
		{"sender pays", `"payment_type_id":1,"cod_amount":0`, `"is_freeship":"1","pick_money":0`, false, false},
		{"recipient pays", `"payment_type_id":2,"cod_amount":0`, `"is_freeship":0,"pick_money":0`, false, true},
		{"COD changed", `"payment_type_id":1,"cod_amount":300`, `"is_freeship":1,"pick_money":"300"`, false, true},
		{"COD unavailable", `"payment_type_id":1`, `"is_freeship":1`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/detail-by-client-code":
					fmt.Fprintf(w, `{"code":200,"data":{"order_code":"GHN1","client_order_code":"ref","shop_id":36,%s}}`, tc.ghn)
				case "/soc":
					fmt.Fprint(w, `{"code":200,"data":{"order_code":"GHN1","detail":{"total":4024}}}`)
				case "/services/shipment/v2/ref":
					fmt.Fprintf(w, `{"success":true,"order":{"label_id":"GHTK1","partner_id":"ref","status":"1","ship_money":"4024",%s}}`, tc.ghtk)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			ghn, err := lookupGHN(t.Context(), server.Client(), server.URL, "fixture", "36", "ref")
			if err != nil {
				t.Fatal(err)
			}
			ghtk, err := lookupGHTK(t.Context(), server.Client(), server.URL, nil, "ref", "")
			if err != nil {
				t.Fatal(err)
			}
			for _, got := range []CarrierOrder{ghn, ghtk} {
				if got.BillingTermsUnknown != tc.missing || got.BillingTermsMismatch != tc.mismatch ||
					(got.Fee == nil) != (tc.missing || tc.mismatch) {
					t.Fatalf("unexpected verified order %#v", got)
				}
			}
		})
	}
}
