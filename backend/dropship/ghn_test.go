package dropship

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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
			_, _ = w.Write([]byte(`{"code":200,"data":{"order_code":"B044","client_order_code":"ref","shop_id":36,"status":"delivered","payment_type_id":1,"cod_amount":0}}`))
		case "/soc":
			_, _ = w.Write([]byte(`{"code":200,"data":{"order_code":"B044","detail":{"total":21200}}}`))
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	created, err := createGHN(t.Context(), server.Client(), server.URL, "fixture-token", "36", "ref", Input{})
	if err != nil || created.Code != "B044" || created.Fee != nil {
		t.Fatalf("createGHN() = %+v, %v", created, err)
	}
	verified, err := lookupGHN(t.Context(), server.Client(), server.URL, "fixture-token", "36", "ref")
	if err != nil || verified.Status != "delivered" || verified.Fee == nil || *verified.Fee != 21200 {
		t.Fatalf("lookupGHN() = %+v, %v", verified, err)
	}
}

func TestGHNOnlyAllowsResubmissionAfterDefiniteCreateRejection(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		rejected bool
	}{
		{"validated input", 400, `{"code":400,"code_message":"PHONE_INVALID","data":null,"message":"private sample detail"}`, true},
		{"invalid note", 400, `{"code":400,"code_message":"USER_ERR_COMMON","data":null}`, true},
		{"wrong shop", 400, `{"code":400,"code_message":"CLIENT_NOT_OWNER_OF_SHOP","data":null}`, true},
		{"route unavailable", 400, `{"code":400,"code_message":"ROUTE_NOT_FOUND_SERVICE","data":null}`, true},
		{"duplicate", 400, `{"code":400,"code_message":"DUPLICATE_CLIENT_ORDER_CODE","data":null}`, false},
		{"order present", 400, `{"code":400,"code_message":"USER_ERR_COMMON","data":{"order_code":"B044"}}`, false},
		{"wrong envelope", 400, `{"code":409,"code_message":"USER_ERR_COMMON","data":null}`, false},
		{"unknown bad request", 400, `{"code":400,"message":"private sample detail"}`, false},
		{"bad request without JSON", 400, `private sample detail`, false},
		{"oversized bad request", 400, `{"code":400,"code_message":"PHONE_INVALID","data":null,"message":"` + strings.Repeat("x", 17<<10) + `"}`, false},
		{"conflict", 409, `{"code":409,"code_message":"ORDER_EXISTS","data":null}`, false},
		{"unclassified unprocessable", 422, `{}`, false},
		{"server error", 500, `{"code":500,"code_message":"SERVER_ERROR_COMMON","data":null}`, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			_, err := createGHN(t.Context(), server.Client(), server.URL, "fixture-token", "36", "ref", Input{})
			if err == nil || errors.Is(err, errCarrierRejected) != test.rejected {
				t.Fatalf("error = %v, definite rejection wanted = %t", err, test.rejected)
			}
			if strings.Contains(err.Error(), "private sample detail") {
				t.Fatal("carrier response details leaked in error text")
			}
		})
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
