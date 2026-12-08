package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/engine"
)

func deliveryFixtureLists() []map[string]any {
	line := func(id int, slip, order, customer string, partner int, note string) any {
		return map[string]any{
			"id": float64(id), "SO_PHIEU_XUAT": []any{float64(id + 100), slip}, "SO_DON_HANG": order,
			"MA_KHACH_HANG": []any{float64(partner), customer}, "TEN_KHACH_HANG": "Shop", "DIEN_THOAI": "0900000000",
			"DIA_CHI_GIAO_HANG": "12 Lê Lợi", "SO_TIEN_PHAI_THU": 250000.0, "GHI_CHU": note, "TRANG_THAI": "CHO_GIAO",
			"TEN_VAN_CHUYEN": "Xe Phương Trang", "create_date": "2026-12-08 01:00:00",
		}
	}
	return []map[string]any{
		{"id": float64(4), "name": "BKGH01211", "THOI_GIAN_LAP": "2026-12-06 02:00:00", "DIEN_GIAI": "Chuyến sáng",
			"BANG_KE_GIAO_HANG_CHI_TIET": []any{line(9, "XK0009", "DH0009", "S084 - Shop", 2773, "Gọi trước khi giao")}},
		{"id": float64(5), "name": "BKGH01212", "THOI_GIAN_LAP": "2026-12-07 02:00:00", "DIEN_GIAI": false,
			"BANG_KE_GIAO_HANG_CHI_TIET": []any{
				line(11, "XK0011", "DH0011", "S084 - Shop", 2773, ""),
				line(12, "XK0012", "DH0012", "S090 - Khác", 2900, ""),
			}},
	}
}

func TestDeliveryCustomerScope(t *testing.T) {
	ordersOwn := []engine.GroupPermission{{GroupID: "g1", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}}}}
	public := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", CustomerCodes: []string{"S084 - Shop", "S085"}, Groups: ordersOwn}
	if codes, _, err := deliveryCustomerScope(public, ""); err != nil || !slices.Equal(codes, []string{"S084", "S085"}) {
		t.Fatalf("own codes = %v %v", codes, err)
	}
	if codes, _, err := deliveryCustomerScope(public, "s085"); err != nil || !slices.Equal(codes, []string{"S085"}) {
		t.Fatalf("own pick = %v %v", codes, err)
	}
	if _, _, err := deliveryCustomerScope(public, "S090"); err == nil {
		t.Fatal("a customer read another customer's deliveries")
	}
	guest := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", PersonalZalo: true, Groups: ordersOwn}
	if _, _, err := deliveryCustomerScope(guest, ""); err == nil {
		t.Fatal("a customer without a code read deliveries")
	}
	noOrders := &engine.GroupPermissionContext{TenantID: "t", AgentType: "public", CustomerCodes: []string{"S084"}}
	if _, _, err := deliveryCustomerScope(noOrders, ""); err == nil {
		t.Fatal("orders resource off must refuse delivery lists")
	}

	staff := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private"}
	if codes, scope, err := deliveryCustomerScope(staff, ""); err != nil || codes != nil || scope != "all" {
		t.Fatalf("staff with every customer = %v %s %v", codes, scope, err)
	}
	if codes, _, err := deliveryCustomerScope(staff, "S090 - Khác"); err != nil || !slices.Equal(codes, []string{"S090"}) {
		t.Fatalf("staff pick = %v %v", codes, err)
	}
	limited := &engine.GroupPermissionContext{TenantID: "t", AgentType: "private", CustomerCode: "S084", Groups: []engine.GroupPermission{{
		GroupID: "private_bot", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}},
	}}}
	if _, _, err := deliveryCustomerScope(limited, "S090"); err == nil {
		t.Fatal("own scope read another customer")
	}
	if codes, _, err := deliveryCustomerScope(limited, ""); err != nil || !slices.Equal(codes, []string{"S084"}) {
		t.Fatalf("own scope = %v %v", codes, err)
	}
	limited.PersonalZalo = true
	if _, _, err := deliveryCustomerScope(limited, "S084"); err == nil {
		t.Fatal("a narrowed personal Zalo staff grant must read nothing")
	}
}

func TestDeliveryLookupResultFiltersAndHidesNotesFromCustomers(t *testing.T) {
	lines := cloudifyorders.ParseDeliveryLists(deliveryFixtureLists())
	mine := filterDeliveryLines(lines, []string{"S084"}, "")
	if len(mine) != 2 || mine[0].ListCode != "BKGH01212" || mine[1].ListCode != "BKGH01211" {
		t.Fatalf("own lines, newest list first = %+v", mine)
	}
	if got := filterDeliveryLines(lines, []string{"S084"}, " dh 0009 "); len(got) != 1 || got[0].OrderCode != "DH0009" {
		t.Fatalf("search by order code = %+v", got)
	}
	if got := filterDeliveryLines(lines, nil, "BKGH01212"); len(got) != 2 {
		t.Fatalf("search by list code = %+v", got)
	}

	customer, _ := json.Marshal(deliveryLookupResult(mine, 3, false, ""))
	staff, _ := json.Marshal(deliveryLookupResult(mine, 3, true, ""))
	for _, leak := range []string{"0900000000", "Gọi trước khi giao", "Chuyến sáng"} {
		if strings.Contains(string(customer), leak) {
			t.Errorf("customer result shows %q: %s", leak, customer)
		}
	}
	if !strings.Contains(string(staff), "Gọi trước khi giao") || strings.Contains(string(staff), "0900000000") {
		t.Errorf("staff result: %s", staff)
	}
	var body struct {
		Count      int              `json:"count"`
		ListCount  int              `json:"list_count"`
		OnTheWay   bool             `json:"on_the_way"`
		Deliveries []map[string]any `json:"deliveries"`
	}
	_ = json.Unmarshal(customer, &body)
	first := body.Deliveries[0]
	if body.Count != 2 || body.ListCount != 2 || !body.OnTheWay || first["ma_don"] != "DH0011" || first["trang_thai"] != "Chờ giao" ||
		first["ngay_len_bang_ke"] != "09:00 07/12/2026" || first["nha_van_chuyen"] != "Xe Phương Trang" {
		t.Fatalf("result = %s", customer)
	}
}

func TestLookupDeliveryMCPTool(t *testing.T) {
	setupWarehouseFixture(t)
	var since []time.Time
	saved := deliveryFetch
	deliveryFetch = func(_ context.Context, tenantID string, from, now time.Time) ([]map[string]any, error) {
		if tenantID != stockFixtureTenant {
			t.Errorf("tenant = %s", tenantID)
		}
		since = append(since, from)
		return deliveryFixtureLists(), nil
	}
	t.Cleanup(func() { deliveryFetch = saved })
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	call := func(agentToken string, permissions engine.GroupPermissionContext, body string) map[string]any {
		t.Helper()
		token, err := engine.SignPermissionToken(permissions, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", agentToken)
		req.Header.Set("X-Permission-Token", token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		var out struct {
			Result map[string]any `json:"result"`
		}
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &out) != nil {
			t.Fatalf("status %d: %s", res.Code, res.Body.String())
		}
		return out.Result
	}
	text := func(result map[string]any) string {
		content, _ := result["content"].([]any)
		first, _ := content[0].(map[string]any)
		s, _ := first["text"].(string)
		return s
	}

	staff := engine.GroupPermissionContext{TenantID: stockFixtureTenant, AgentType: "private", ZaloUserID: "staff"}
	listed := call("fixture-agent-token", staff, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools, _ := listed["tools"].([]any)
	if !slices.ContainsFunc(tools, func(tool any) bool { return tool.(map[string]any)["name"] == agents.ToolLookupDelivery }) {
		t.Fatalf("tools/list misses lookup_delivery: %v", listed)
	}

	result := call("fixture-agent-token", staff, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"lookup_delivery","arguments":{"customer_code":"S090","days":30}}}`)
	if result["isError"] != false || !strings.Contains(text(result), `"ma_don":"DH0012"`) || strings.Contains(text(result), "DH0011") ||
		!strings.Contains(text(result), `"days":14`) {
		t.Fatalf("staff lookup = %v", result)
	}
	if len(since) != 1 || time.Since(since[0]) < 13*24*time.Hour {
		t.Fatalf("read window = %v", since)
	}

	customer := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: "public", ZaloUserID: "customer", CustomerCodes: []string{"S084"},
		Groups: []engine.GroupPermission{{GroupID: "g1", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}}}},
	}
	result = call("fixture-public-token", customer, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"lookup_delivery","arguments":{}}}`)
	if result["isError"] != false || !strings.Contains(text(result), "DH0011") || strings.Contains(text(result), "DH0012") ||
		strings.Contains(text(result), "Gọi trước khi giao") {
		t.Fatalf("customer lookup = %v", result)
	}
	result = call("fixture-public-token", customer, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"lookup_delivery","arguments":{"customer_code":"S090"}}}`)
	if result["isError"] != true || strings.Contains(text(result), "DH0012") {
		t.Fatalf("customer read another customer: %v", result)
	}
	result = call("fixture-public-token", customer, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"lookup_delivery","arguments":{"phone":"0900000000"}}}`)
	if result["isError"] != true || !strings.Contains(text(result), "invalid_arguments") {
		t.Fatalf("unknown argument = %v", result)
	}

	// An agent without the tool cannot call it.
	scoped := staff
	scoped.AgentKey, scoped.AgentTools = "orders", []string{"lookup_order"}
	result = call("fixture-agent-token", scoped, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"lookup_delivery","arguments":{}}}`)
	if result["isError"] != true || !strings.Contains(text(result), "tool_not_allowed") {
		t.Fatalf("agent without the tool = %v", result)
	}
}
