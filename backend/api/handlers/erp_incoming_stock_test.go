package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestIncomingStockViaSharedMCP(t *testing.T) {
	setupWarehouseFixture(t)
	const report = `{"code":200,"success":true,"count":4,"total":4,"data":[
		{"MA_HANG":"TAIDAT-RED-3XL","TRANG_THAI":"Chưa thực hiện","SL_DAT":2,"CON_LAI":null,"SO_LUONG_NHAP":null,"DA_GIAO":null,
		 "NHA_CUNG_CAP":"secret vendor","DON_GIA":23456,"GIA_TRI_MUA":46912,"MA_PHIEU":"secret order","DU_KIEN_VE_KHO":"2027-01-09","TEN_HANG":"secret upstream name"},
		{"MA_HANG":"TAIDAT-BLACK-XXXL","TRANG_THAI":"Chưa thực hiện","SL_DAT":9,"CON_LAI":0,"SO_LUONG_NHAP":9,"DA_GIAO":9},
		{"MA_HANG":"ZERO-STOCK","TRANG_THAI":"Chưa thực hiện","SL_DAT":3,"CON_LAI":null},
		{"MA_HANG":"FOREIGN-SKU","TRANG_THAI":"Chưa thực hiện","SL_DAT":7,"CON_LAI":null}]}`
	previous := http.DefaultTransport
	var calls int
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/web/session/authenticate" {
			return previous.RoundTrip(req)
		}
		calls++
		if req.Method != http.MethodGet || req.URL.Path != "/rest_api/private/thth_don_mua_hang/search" || req.Header.Get("Cookie") != "session_id=fixture" {
			t.Errorf("unexpected purchase progress request: %s %s", req.Method, req.URL.Path)
		}
		var body map[string]string
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Errorf("invalid purchase progress query: %v", err)
		}
		from, fromErr := time.Parse(time.DateOnly, body["TU_NGAY"])
		to, toErr := time.Parse(time.DateOnly, body["DEN_NGAY"])
		if fromErr != nil || toErr != nil || len(body) != 2 || !from.Equal(to.AddDate(-1, 0, 0)) {
			t.Errorf("unexpected report window: %v", body)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(report))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	client := native.MCPClient{Handler: ERPMCPHandler()}
	ctx := context.Background()
	for _, tier := range []string{"public", "private"} {
		t.Run(tier, func(t *testing.T) {
			group, agentToken := "public-group", "fixture-public-token"
			if tier == "private" {
				group, agentToken = "private_bot", "fixture-agent-token"
			}
			p := engine.GroupPermissionContext{
				TenantID: stockFixtureTenant, AgentType: tier, AgentKey: "kho", AgentTools: []string{engine.ToolLookupIncomingStock},
				Groups: []engine.GroupPermission{{GroupID: group, Resources: []engine.ResourcePermission{
					{Resource: "inventory", IsEnabled: true, ProductGroups: []string{"mũ"}, Brands: []string{"ls2"}},
				}}},
			}
			sign := func(p engine.GroupPermissionContext) native.Auth {
				token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
				if err != nil {
					t.Fatal(err)
				}
				return native.Auth{AgentToken: agentToken, PermissionToken: token}
			}
			auth := sign(p)
			listed, err := client.ListTools(ctx, stockFixtureTenant, auth)
			if err != nil || len(listed) != 1 || listed[0].Name != engine.ToolLookupIncomingStock || !strings.Contains(listed[0].Description, engine.IncomingStockGuide(nil)) {
				t.Fatalf("unexpected incoming stock tool: %v %v", listed, err)
			}
			const sku = `{"sku":"TAIDAT-RED-3XL"}`
			pWithoutTool := p
			pWithoutTool.AgentTools = nil
			for _, tc := range []struct {
				auth       native.Auth
				args, want string
				isError    bool
				requests   int
			}{
				{auth, sku, `"incoming_status":"planned"`, false, 1},
				{auth, `{"line_name":"Tài Đạt Adventure","size":"XXXL"}`, `"incoming_status":"planned"`, false, 1},
				{auth, `{"line_name":"Tài Đạt Adventure","color":"Đen","size":"3XL"}`, `"incoming_status":"unconfirmed"`, false, 1},
				{auth, `{"sku":"ZERO-STOCK"}`, `"incoming_status":"unconfirmed"`, false, 0},
				{auth, `{"sku":"TAIDAT-RED-3XL","line_name":"Tài Đạt Adventure"}`, "tool_error", true, 0},
				{native.Auth{AgentToken: agentToken}, sku, "forbidden_token", true, 0},
				{sign(pWithoutTool), sku, "tool_not_allowed", true, 0},
			} {
				before := calls
				res, err := client.CallTool(ctx, stockFixtureTenant, tc.auth, engine.ToolLookupIncomingStock, json.RawMessage(tc.args))
				if err != nil || res.IsError != tc.isError || !strings.Contains(res.Text, tc.want) || calls-before != tc.requests {
					t.Errorf("call %s = %+v, %v, report calls %d", tc.args, res, err, calls-before)
				}
				if tc.auth == auth && tc.args == sku && res.Text != `{"incoming_status":"planned"}` {
					t.Errorf("exact SKU should return just the status: %s", res.Text)
				}
				for _, hidden := range []string{"secret", "23456", "46912", "1250000", "2027-01-09", "CON_LAI", "SO_LUONG_NHAP", "TAIDAT-BLACK-XXXL", "FOREIGN-SKU"} {
					if strings.Contains(res.Text, hidden) {
						t.Errorf("incoming result exposed %q: %s", hidden, res.Text)
					}
				}
			}
			p.Groups[0].Resources[0].IsEnabled = false
			auth = sign(p)
			listed, err = client.ListTools(ctx, stockFixtureTenant, auth)
			if err != nil || len(listed) != 0 {
				t.Errorf("listed tool without inventory grant: %v %v", listed, err)
			}
			res, err := client.CallTool(ctx, stockFixtureTenant, auth, engine.ToolLookupIncomingStock, json.RawMessage(sku))
			if err != nil || !res.IsError || !strings.Contains(res.Text, "forbidden_scope") {
				t.Errorf("call without inventory grant = %+v %v", res, err)
			}
		})
	}
}
