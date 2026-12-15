package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestRecentArrivalsSharedMCP(t *testing.T) {
	setupWarehouseFixture(t)
	previous := http.DefaultTransport
	var receipts, plans int
	http.DefaultTransport = warehouseFixtureTransport(func(r *http.Request) (*http.Response, error) {
		var report string
		switch r.URL.Path {
		case "/rest_api/private/nhapkho/search":
			receipts++
			var window map[string]string
			if err := json.NewDecoder(r.Body).Decode(&window); err != nil {
				t.Fatal(err)
			}
			today := time.Now().In(time.FixedZone("ICT", 7*3600))
			if window["TU_NGAY"] != today.AddDate(0, 0, -13).Format(time.DateOnly) || window["DEN_NGAY"] != today.Format(time.DateOnly) {
				t.Fatalf("non-inclusive window %v", window)
			}
			report = `{"code":200,"data":[{"TRANG_THAI_GHI_SO":"da_ghi_so","LOAI_NHAP_KHO":"MUA_HANG","NGAY_CHUNG_TU":"` + window["DEN_NGAY"] + `","TEN_DOI_TUONG":"secret","NHAP_KHO_CHI_TIET":[{"MA_HANG":"TAIDAT-RED-3XL","KHO":"KHOTONG","SO_LUONG":3},{"MA_HANG":"TAIDAT-BLACK-XXXL","KHO":"KHOTONG","SO_LUONG":2},{"MA_HANG":"ZERO-STOCK","KHO":"KHOTONG","SO_LUONG":1}]}]}`
		case "/rest_api/private/thth_don_mua_hang/search":
			plans++
			report = `{"code":200,"success":true,"count":1,"total":1,"data":[{"MA_HANG":"TAIDAT-RED-3XL","TRANG_THAI":"Chưa thực hiện","SL_DAT":2,"CON_LAI":2}]}`
		default:
			return previous.RoundTrip(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(report))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	client := native.MCPClient{Handler: ERPMCPHandler()}
	p := engine.GroupPermissionContext{TenantID: stockFixtureTenant, AgentType: "public", AgentKey: "kho", AgentTools: []string{engine.ToolLookupIncomingStock}, Groups: []engine.GroupPermission{{GroupID: "public-group", Resources: []engine.ResourcePermission{{Resource: "inventory", IsEnabled: true, ProductGroups: []string{"túi"}, Brands: []string{"ls2"}}}}}}
	token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	auth := native.Auth{AgentToken: "fixture-public-token", PermissionToken: token}
	for _, args := range []string{`{"category":"túi"}`, `{"category":"túi","mode":"all","sku":"A"}`, `{"category":"túi","mode":"recently_received","days":32}`, `{"category":"túi","mode":"all","days":0}`, `{"mode":"wrong","sku":"A"}`, `{"mode":"planned","days":1,"sku":"A"}`} {
		result, err := client.CallTool(t.Context(), stockFixtureTenant, auth, engine.ToolLookupIncomingStock, json.RawMessage(args))
		if err != nil || !result.IsError || receipts+plans != 0 {
			t.Fatalf("invalid %s: %+v %v", args, result, err)
		}
	}
	for _, mode := range []string{"recently_received", "all"} {
		result, err := client.CallTool(t.Context(), stockFixtureTenant, auth, engine.ToolLookupIncomingStock, json.RawMessage(`{"mode":"`+mode+`","category":"túi"}`))
		if err != nil || result.IsError {
			t.Fatalf("%s: %+v %v", mode, result, err)
		}
		for _, want := range []string{`"days":14`, `"recently_received":[`, `"in_stock":true`, `"in_stock":false`, "Túi A", "Túi B"} {
			if !strings.Contains(result.Text, want) {
				t.Errorf("%s missing %s", result.Text, want)
			}
		}
		for _, hidden := range []string{"secret", "ZERO-STOCK", "SO_LUONG", "1250000", "NGAY_CHUNG_TU"} {
			if strings.Contains(result.Text, hidden) {
				t.Errorf("leak: %s", result.Text)
			}
		}
		if strings.Contains(result.Text, `"planned":[{`) != (mode == "all") {
			t.Errorf("wrong plan: %s", result.Text)
		}
	}
	if receipts != 2 || plans != 1 {
		t.Fatalf("receipts=%d plans=%d", receipts, plans)
	}
}

func TestRecentArrivalConsoleCatalogRead(t *testing.T) {
	if !agentConsoleCatalogTool(engine.ToolLookupIncomingStock) || agentConsoleCatalogTool("order_cart_checkout") {
		t.Fatal("console should permit only catalog reads")
	}
	body := []byte(`{"recently_received":[{"sku":"A"},{"sku":"B"}],"planned":[{"sku":"B"},{"sku":"C"}],"vendor":"private"}`)
	if got := strings.Join(agentConsoleResultSKUs(erpMCPResult(body, false)), ","); got != "A,B,C" {
		t.Fatalf("trace=%s", got)
	}
}
