package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCreateViettelUsesBBIPaidNonCODContract(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v2/order/createOrder" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Token"); got != "vtp-token" {
			t.Fatalf("Token = %q", got)
		}
		var request viettelCreateRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.OrderNumber != "DROP-01" || !request.CheckUnique {
			t.Fatalf("unexpected idempotency fields: %+v", request)
		}
		if request.OrderPayment != 1 || request.MoneyCollection != 0 {
			t.Fatalf("unexpected payment fields: %+v", request)
		}
		if request.OrderService != "VCN" || request.ProductWeight != 750 ||
			request.ProductLength != 20 || request.ProductWidth != 15 || request.ProductHeight != 10 {
			t.Fatalf("unexpected parcel fields: %+v", request)
		}
		if request.SenderProvince != 1 || request.SenderDistrict == nil || *request.SenderDistrict != 12 || request.SenderWard != 49876 {
			t.Fatalf("unexpected three-level sender address: %+v", request)
		}
		if request.ReceiverProvince != 79 || request.ReceiverDistrict != nil || request.ReceiverWard != 26734 {
			t.Fatalf("unexpected two-level receiver address: %+v", request)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":200,"error":false,"message":"OK","data":{"ORDER_NUMBER":"15878180012","MONEY_TOTAL":16500}}`))
	}))
	defer server.Close()

	order, err := createViettel(context.Background(), server.Client(), server.URL, "vtp-token", "DROP-01", viettelInput())
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || order.Code != "15878180012" || order.Status != "created" || order.Fee == nil || *order.Fee != 16500 {
		t.Fatalf("requests=%d order=%+v", requests.Load(), order)
	}
}

func TestCreateViettelClassifiesProviderRejectionWithoutRetry(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":400,"error":true,"message":["Incorrect data: ORDER_SERVICE"],"data":null}`))
	}))
	defer server.Close()

	_, err := createViettel(context.Background(), server.Client(), server.URL, "vtp-token", "DROP-01", viettelInput())
	if !errors.Is(err, errCarrierRejected) {
		t.Fatalf("error = %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d", requests.Load())
	}
}

func TestCreateViettelKeepsUnverifiedSuccessUnconfirmed(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":200,"error":false,"message":"OK","data":{"ORDER_NUMBER":"","MONEY_TOTAL":16500}}`))
	}))
	defer server.Close()

	_, err := createViettel(context.Background(), server.Client(), server.URL, "vtp-token", "DROP-01", viettelInput())
	if !errors.Is(err, errCarrier) || errors.Is(err, errCarrierRejected) {
		t.Fatalf("error = %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d", requests.Load())
	}
}

func TestCreateViettelRejectsMissingServiceBeforeRequest(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	input := viettelInput()
	input.Parcel.ServiceCode = ""

	_, err := createViettel(context.Background(), server.Client(), server.URL, "vtp-token", "DROP-01", input)
	if !errors.Is(err, errCarrierRejected) {
		t.Fatalf("error = %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("requests = %d", requests.Load())
	}
}

func viettelInput() Input {
	return Input{
		Sender: Address{
			Name: "Kho BBI", Phone: "0901000000", Address: "1 Ly Thuong Kiet",
			ProvinceID: 1, DistrictID: 12, WardID: 49876,
		},
		Recipient: Address{
			Name: "Khach le", Phone: "0902000000", Address: "12 Nguyen Trai",
			ProvinceID: 79, DistrictID: 0, WardID: 26734,
		},
		Parcel: Parcel{
			Description: "My pham", WeightGrams: 750, LengthCM: 20, WidthCM: 15,
			HeightCM: 10, DeclaredValue: 500000, ServiceCode: "VCN",
		},
	}
}
