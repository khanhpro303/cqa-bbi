package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestERPRequestedStockQuantity(t *testing.T) {
	_, calls := setupWarehouseFixture(t)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	router.POST("/erp/:tenantId/query", ERPQuery)

	for _, tc := range []struct {
		name, args, status, outcome, sku string
		wantCalls                        int32
		legacy, deny                     bool
	}{
		{name: "enough", args: `"sku":"SP457996","requested_quantity":5`, status: "sufficient", sku: "SP457996", wantCalls: 1},
		{name: "exact amount", args: `"sku":"SP457996","requested_quantity":32`, status: "sufficient", sku: "SP457996", wantCalls: 1},
		{name: "physical stock cannot make up shortage", args: `"sku":"SP457996","requested_quantity":33`, status: "insufficient", sku: "SP457996", wantCalls: 1},
		{name: "exact color and size", args: `"search":"Tài Đạt Adventure","exact_web_name":true,"color":"Đỏ","size":"XXXL","requested_quantity":7`, status: "sufficient", sku: "TAIDAT-RED-3XL", wantCalls: 1},
		{name: "same model and size in another color cannot make up shortage", args: `"search":"Tài Đạt Adventure","exact_web_name":true,"color":"Đen","size":"3XL","requested_quantity":1`, status: "insufficient", sku: "TAIDAT-BLACK-XXXL", wantCalls: 1},
		{name: "ambiguous color", args: `"search":"Tài Đạt Adventure","exact_web_name":true,"size":"3XL","requested_quantity":1`, status: "unconfirmed", outcome: "ambiguous_variant"},
		{name: "no exact color", args: `"search":"Tài Đạt Adventure","exact_web_name":true,"color":"Đỏ đô","size":"3XL","requested_quantity":1`, status: "unconfirmed", outcome: "no_visible_match"},
		{name: "legacy exact SKU", args: `"resource":"inventory","search":"SP457996","requested_quantity":33`, status: "insufficient", sku: "SP457996", wantCalls: 1, legacy: true},
		{name: "legacy ambiguous color", args: `"resource":"inventory","search":"Tài Đạt Adventure","exact_web_name":true,"size":"3XL","requested_quantity":1`, status: "unconfirmed", outcome: "ambiguous_variant", legacy: true},
		{name: "invalid quantity", args: `"sku":"SP457996","requested_quantity":0`, outcome: "requested_quantity"},
		{name: "missing ERP stock", args: `"sku":"MISSING-STOCK","requested_quantity":1`, outcome: "erp_data_unavailable", wantCalls: 1},
		{name: "inventory permission denied", args: `"sku":"SP457996","requested_quantity":5`, outcome: "forbidden_scope", deny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{
				TenantID: stockFixtureTenant, AgentType: "public", ZaloUserID: "fixture-zalo",
				Groups: []engine.GroupPermission{{GroupID: "public-group", Resources: []engine.ResourcePermission{
					{Resource: "inventory", IsEnabled: !tc.deny, ScopeType: "own", ProductGroups: []string{"mũ"}, Brands: []string{"bulldog", "LS2"}},
				}}},
			}, stockFixtureSigningKey)
			if err != nil {
				t.Fatal(err)
			}

			path := "/mcp/erp/" + stockFixtureTenant
			input := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"inventory_by_sku","arguments":{%s}}}`, tc.args)
			if tc.legacy {
				path = "/erp/" + stockFixtureTenant + "/query"
				input = "{" + tc.args + "}"
			}
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(input))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Agent-Token", "fixture-public-token")
			req.Header.Set("X-Permission-Token", permission)
			res := httptest.NewRecorder()
			before := calls.Load()
			router.ServeHTTP(res, req)
			if got := calls.Load() - before; got != tc.wantCalls {
				t.Errorf("warehouse calls = %d, want %d", got, tc.wantCalls)
			}

			body := res.Body.String()
			if tc.status == "" {
				if !strings.Contains(body, tc.outcome) {
					t.Fatalf("expected error %q, got %d %s", tc.outcome, res.Code, body)
				}
				return
			}
			if !tc.legacy {
				var envelope struct {
					Result struct {
						IsError bool
						Content []struct{ Text string }
					}
				}
				if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil || envelope.Result.IsError || len(envelope.Result.Content) != 1 {
					t.Fatalf("unexpected MCP response: %d %s", res.Code, body)
				}
				body = envelope.Result.Content[0].Text
			}
			if res.Code != http.StatusOK || !strings.Contains(body, fmt.Sprintf(`"quantity_status":%q`, tc.status)) {
				t.Errorf("expected %s, got %d %s", tc.status, res.Code, body)
			}
			if tc.outcome != "" && !strings.Contains(body, fmt.Sprintf(`"lookup_outcome":%q`, tc.outcome)) {
				t.Errorf("missing lookup outcome %s in %s", tc.outcome, body)
			}
			if tc.sku != "" && !strings.Contains(body, fmt.Sprintf(`"sku":%q`, tc.sku)) {
				t.Errorf("missing exact SKU %s in %s", tc.sku, body)
			}
			for _, field := range []string{"ton_kho", "TON_KHO", "stock", "in_stock", "stock_status", "requested_quantity", "SO_LUONG_TON_KHA_DUNG"} {
				if strings.Contains(body, fmt.Sprintf("%q:", field)) {
					t.Errorf("quantity check included %s in %s", field, body)
				}
			}
		})
	}
}
