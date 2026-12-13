package dropship

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestVNPostReportsUATAndDoesNotEnableProduction(t *testing.T) {
	service := New(nil, "")
	if !errors.Is(service.SaveConnection(t.Context(), "tenant", "vnpost", ConnectionInput{Sandbox: false}), errProvider) {
		t.Fatal("production VNPost configuration was accepted")
	}
	if got := carrierBase(models.DropshipConnection{Provider: "vnpost", Sandbox: true}); got != vnpostSandboxBaseURL {
		t.Fatalf("VNPost sandbox endpoint = %q", got)
	}
}

func TestVNPostCreatesUATWithoutCollectionAndReconcilesExactSender(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Token") != "uat-test-token" {
			t.Error("missing VNPost token")
		}
		switch req.URL.Path {
		case "/CreateOrder":
			var body struct {
				Mode     int    `json:"orderCreationStatus"`
				Customer string `json:"customerCode"`
				Info     struct {
					Ref      string `json:"saleOrderCode"`
					Province string `json:"senderProvinceCode"`
					District string `json:"senderDistrictCode"`
					Addons   []any  `json:"addonService"`
				} `json:"informationOrder"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.Mode != 1 || body.Customer != "UAT" || body.Info.Ref != "test-order" ||
				body.Info.Province != "01" || body.Info.District != "VNPOST" || body.Info.Addons == nil || len(body.Info.Addons) != 0 {
				t.Errorf("VNPost request = %+v", body)
			}
			_, _ = w.Write([]byte(`{"itemCode":"EM800000003VN","status":1,"saleOrderCode":"test-order","senderCode":"UAT","totalFee":19700,"codAmount":0}`))
		case "/getOrder":
			if req.URL.Query().Get("type") != "2" || req.URL.Query().Get("code") != "test-order" {
				t.Error("VNPost lookup must use merchant reference")
			}
			_, _ = w.Write([]byte(`[{"results":[{"itemCode":"EM800000003VN","status":6,"saleOrderCode":"test-order","senderCode":"UAT","codAmount":0}]}]`))
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	created, err := createVNPost(t.Context(), server.Client(), server.URL, "uat-test-token", "UAT", "", "test-order", Input{
		Sender: Address{ProvinceCode: "01"},
	})
	if err != nil || created.Code != "EM800000003VN" || created.Fee == nil || *created.Fee != 19700 {
		t.Fatalf("createVNPost() = %+v, %v", created, err)
	}
	order, err := lookupVNPost(t.Context(), server.Client(), server.URL, "uat-test-token", "UAT", "test-order", created.Code)
	if err != nil || order.Status != "6" {
		t.Fatalf("lookupVNPost() = %+v, %v", order, err)
	}
	if _, err := lookupVNPost(t.Context(), server.Client(), server.URL, "uat-test-token", "OTHER", "test-order", created.Code); err == nil {
		t.Fatal("accepted the shipment of another customer")
	}
}
