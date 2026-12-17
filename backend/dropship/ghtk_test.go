package dropship

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCreateGHTKBBIPaysShippingWithoutCOD(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/services/shipment/order" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Token"); got != "ghtk-token" {
			t.Fatalf("Token = %q", got)
		}
		var request struct {
			Order    ghtkOrder `json:"order"`
			Products []struct {
				Weight float64 `json:"weight"`
				Length int     `json:"length"`
				Width  int     `json:"width"`
				Height int     `json:"height"`
			} `json:"products"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Order.ID != "DROP-01" || request.Order.PickMoney != 0 || request.Order.FreeShip != 1 {
			t.Fatalf("unexpected payment fields: %+v", request.Order)
		}
		if len(request.Products) != 1 || request.Products[0].Weight != 0.75 {
			t.Fatalf("unexpected product weight: %+v", request.Products)
		}
		product := request.Products[0]
		if product.Length != 20 || product.Width != 15 || product.Height != 10 {
			t.Errorf("unexpected product dimensions: %+v", product)
		}
		if request.Order.Street != "12 Nguyen Trai" {
			t.Fatalf("street fallback = %q", request.Order.Street)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"order":{"partner_id":"DROP-01","label":"S1.A1.42","fee":"30400","insurance_fee":15000,"status_id":2}}`))
	}))
	defer server.Close()

	order, err := createGHTK(context.Background(), server.Client(), server.URL, map[string]string{"Token": "ghtk-token"}, "DROP-01", ghtkInput())
	if err != nil {
		t.Fatal(err)
	}
	if order.Code != "S1.A1.42" || order.Status != "2" || order.Fee != nil {
		t.Fatalf("unexpected order: %+v", order)
	}
}

func TestCreateGHTKDuplicateReconcilesAuthenticatedMatchingOrder(t *testing.T) {
	t.Parallel()
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/services/shipment/order":
			_, _ = w.Write([]byte(`{"success":false,"message":"exists","error":{"code":"ORDER_ID_EXIST","partner_id":"DROP-01","ghtk_label":"S1.A1.42"}}`))
		case "/services/shipment/v2/S1.A1.42":
			if got := r.Header.Get("Token"); got != "ghtk-token" {
				t.Fatalf("Token = %q", got)
			}
			_, _ = w.Write([]byte(`{"success":true,"order":{"label_id":"S1.A1.42","partner_id":"DROP-01","status":"5","status_text":"Đã lấy hàng","ship_money":"30400","is_freeship":"1","pick_money":0,"insurance":"15000","ext_fees":[{"amount":5000}]}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	order, err := createGHTK(context.Background(), server.Client(), server.URL, map[string]string{"Token": "ghtk-token"}, "DROP-01", ghtkInput())
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || order.Code != "S1.A1.42" || order.Status != "5" || order.Fee == nil || *order.Fee != 50400 {
		t.Fatalf("requests=%d order=%+v", requests, order)
	}
}

func TestLookupGHTKRejectsMismatchedPartnerReference(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"order":{"label_id":"S1.A1.42","partner_id":"OTHER","status":"5","ship_money":30400}}`))
	}))
	defer server.Close()

	if _, err := lookupGHTK(context.Background(), server.Client(), server.URL, map[string]string{"Token": "ghtk-token"}, "DROP-01", "S1.A1.42"); err == nil {
		t.Fatal("expected mismatched partner reference to fail")
	}
}

func ghtkInput() Input {
	return Input{
		Sender: Address{
			Name: "Kho BBI", Phone: "0901000000", Address: "1 Ly Thuong Kiet",
			Province: "Ha Noi", District: "Hoan Kiem", Ward: "Cua Nam",
		},
		Recipient: Address{
			Name: "Khach le", Phone: "0902000000", Address: "12 Nguyen Trai",
			Province: "Ho Chi Minh", District: "Quan 1", Ward: "Ben Thanh",
		},
		Parcel: Parcel{
			Description: "My pham", WeightGrams: 750, LengthCM: 20, WidthCM: 15,
			HeightCM: 10, DeclaredValue: 500000, ServiceCode: "road",
		},
	}
}
