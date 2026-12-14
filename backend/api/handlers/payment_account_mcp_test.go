package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/engine"
)

// "Xin lại stk": the bot reads the account printed on order receipts, for the
// same people who may read the customer's orders.
func TestLookupPaymentAccountMCPTool(t *testing.T) {
	setupWarehouseFixture(t)
	saved := loadPaymentProfiles
	profiles := cloudifyorders.PaymentProfileConfig{ReceiptProfileID: "orders", Profiles: []cloudifyorders.PaymentProfile{
		{ID: "orders", Name: "Thanh toán đơn hàng", Description: "Tiền hàng theo phiếu xác nhận",
			PaymentAccount: cloudifyorders.PaymentAccount{BankBIN: "970436", AccountNo: "0071000123456", AccountName: "CONG TY BBI"}},
		{ID: "deposit", Name: "Đặt cọc", Description: "Khách đặt cọc lô hàng",
			PaymentAccount: cloudifyorders.PaymentAccount{BankBIN: "999999", AccountNo: "123456789", AccountName: "CONG TY BBI"}},
	}}
	loadPaymentProfiles = func(tenantID string) (cloudifyorders.PaymentProfileConfig, error) {
		if tenantID != stockFixtureTenant {
			t.Errorf("tenant = %s", tenantID)
		}
		return profiles, nil
	}
	t.Cleanup(func() { loadPaymentProfiles = saved })
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	call := func(agentToken string, permissions engine.GroupPermissionContext, body string) (map[string]any, string) {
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
		text := ""
		if content, ok := out.Result["content"].([]any); ok && len(content) > 0 {
			text, _ = content[0].(map[string]any)["text"].(string)
		}
		return out.Result, text
	}
	const callTool = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"lookup_payment_account","arguments":{}}}`

	customer := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: "public", ZaloUserID: "customer", CustomerCodes: []string{"S052"},
		Groups: []engine.GroupPermission{{GroupID: "g1", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}}}},
	}
	listed, _ := call("fixture-public-token", customer, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	tools, _ := listed["tools"].([]any)
	if !slices.ContainsFunc(tools, func(tool any) bool { return tool.(map[string]any)["name"] == agents.ToolLookupPaymentAccount }) {
		t.Fatalf("tools/list misses lookup_payment_account: %v", listed)
	}
	result, text := call("fixture-public-token", customer, callTool)
	if result["isError"] != false || !strings.Contains(text, `"ngan_hang":"Vietcombank"`) || !strings.Contains(text, `"so_tai_khoan":"0071000123456"`) ||
		!strings.Contains(text, `"dung_cho_don_hang":true`) || !strings.Contains(text, `"ngan_hang":"Ngân hàng mã BIN 999999"`) {
		t.Fatalf("customer lookup = %v", result)
	}

	// No orders grant, no account.
	noOrders := customer
	noOrders.Groups = []engine.GroupPermission{{GroupID: "g1", Resources: []engine.ResourcePermission{{Resource: "products", IsEnabled: true, ScopeType: "all"}}}}
	if result, text = call("fixture-public-token", noOrders, callTool); result["isError"] != true || strings.Contains(text, "0071000123456") {
		t.Fatalf("customer without orders grant = %v", result)
	}
	// An unidentified customer gets nothing either.
	guest := customer
	guest.CustomerCodes = nil
	if result, text = call("fixture-public-token", guest, callTool); result["isError"] != true || strings.Contains(text, "0071000123456") {
		t.Fatalf("customer without a code = %v", result)
	}
	// Arguments are refused.
	if result, text = call("fixture-public-token", customer,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"lookup_payment_account","arguments":{"order":"DH1"}}}`); result["isError"] != true || !strings.Contains(text, "invalid_arguments") {
		t.Fatalf("arguments = %v", result)
	}
	// An agent without the tool cannot call it.
	scoped := customer
	scoped.AgentKey, scoped.AgentTools = "orders", []string{"lookup_order"}
	if result, text = call("fixture-public-token", scoped, callTool); result["isError"] != true || !strings.Contains(text, "tool_not_allowed") {
		t.Fatalf("agent without the tool = %v", result)
	}
	// Nothing configured: the bot hands over instead of inventing one.
	profiles = cloudifyorders.PaymentProfileConfig{}
	if result, text = call("fixture-public-token", customer, callTool); result["isError"] != false || !strings.Contains(text, `"count":0`) {
		t.Fatalf("no accounts = %v", result)
	}
}
