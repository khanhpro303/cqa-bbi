package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// TestProductLookupMCPChannelMatrix locks the product lookup contract at the
// signed MCP boundary shared by Zalo OA, the Personal Zalo chatbot, and an
// Internbot draft. The public channels may see a concrete price and stock
// status, but never the numeric on-hand quantity or an unrelated sibling SKU.
func TestProductLookupMCPChannelMatrix(t *testing.T) {
	_, warehouseCalls := setupWarehouseFixture(t)

	// setupWarehouseFixture deliberately returns both 3XL aliases so its base
	// test can prove alias expansion. This test also supplies a colour filter;
	// emulate the final filtering MySQL performs and give the matched variant a
	// non-zero price so the price-only path is independently observable.
	const callbackName = "fixture:product-lookup-mcp"
	if err := db.DB.Callback().Query().After("fixture:warehouse").Register(callbackName, func(query *gorm.DB) {
		products, ok := query.Statement.Dest.(*[]models.CachedProduct)
		if !ok || !strings.Contains(query.Statement.SQL.String(), "LOWER(thuoc_tinh_1) LIKE") ||
			!containsFixtureVar(query.Statement.Vars, "%Đỏ%") {
			return
		}
		matched := (*products)[:0]
		for _, product := range *products {
			if strings.EqualFold(strings.TrimSpace(product.THUOC_TINH_1), "Đỏ") {
				product.DON_GIA_BAN = 1_250_000
				matched = append(matched, product)
			}
		}
		*products = matched
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(callbackName) })

	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)

	type channel struct {
		name      string
		personal  bool
		simulate  bool
		turnID    string
		sessionID string
	}
	channels := []channel{
		{name: "Zalo OA", turnID: "oa-product-lookup-turn"},
		{name: "Chatbot Zalo cá nhân", personal: true, turnID: "personal-product-lookup-turn", sessionID: "personal-product-lookup-session"},
		{name: "Internbot", personal: true, simulate: true, turnID: internbotERPReadPrefix + "product-lookup-turn", sessionID: "internbot-product-lookup-session"},
	}
	type agentMode struct {
		name       string
		agentKey   string
		agentTools []string
		allowed    bool
	}
	modes := []agentMode{
		{name: "agent tắt", allowed: true},
		{name: "agent bật", agentKey: "product_lookup", agentTools: []string{"search_products", "search_product_variants", "inventory_by_sku"}, allowed: true},
		{name: "agent thiếu tool", agentKey: "orders_only", agentTools: []string{"lookup_order"}},
	}

	for _, ch := range channels {
		for _, mode := range modes {
			t.Run(ch.name+"/"+mode.name, func(t *testing.T) {
				permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{
					TenantID:              stockFixtureTenant,
					ChannelID:             "fixture-" + strings.ReplaceAll(strings.ToLower(ch.name), " ", "-"),
					ZaloUserID:            "fixture-customer",
					AgentType:             "public",
					PersonalZalo:          ch.personal,
					PersonalZaloSessionID: ch.sessionID,
					TurnID:                ch.turnID,
					Simulate:              ch.simulate,
					AgentKey:              mode.agentKey,
					AgentTools:            mode.agentTools,
					Groups: []engine.GroupPermission{{GroupID: "fixture-product-group", Resources: []engine.ResourcePermission{
						{Resource: "products", IsEnabled: true, ScopeType: "own", ProductGroups: []string{"mũ"}, Brands: []string{"ls2"}},
						{Resource: "inventory", IsEnabled: true, ScopeType: "own", ProductGroups: []string{"mũ"}, Brands: []string{"ls2"}},
					}}},
				}, stockFixtureSigningKey)
				if err != nil {
					t.Fatal(err)
				}

				call := func(tool string, args map[string]any) productLookupMCPResult {
					t.Helper()
					params, err := json.Marshal(map[string]any{"name": tool, "arguments": args})
					if err != nil {
						t.Fatal(err)
					}
					requestBody, err := json.Marshal(map[string]any{
						"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": json.RawMessage(params),
					})
					if err != nil {
						t.Fatal(err)
					}
					req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(string(requestBody)))
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("X-Agent-Token", "fixture-public-token")
					req.Header.Set("X-Permission-Token", permission)
					res := httptest.NewRecorder()
					router.ServeHTTP(res, req)
					if res.Code != http.StatusOK {
						t.Fatalf("%s returned status %d: %s", tool, res.Code, res.Body.String())
					}
					var envelope struct {
						Result productLookupMCPResult `json:"result"`
					}
					if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil || len(envelope.Result.Content) != 1 {
						t.Fatalf("decode %s response: %v: %s", tool, err, res.Body.String())
					}
					return envelope.Result
				}

				lineArgs := map[string]any{
					"search":         "Tài Đạt Adventure",
					"exact_web_name": true,
					"parent_code":    "TAIDAT-LINE",
					"color":          "Đỏ",
					"size":           "size 3XL",
				}
				before := warehouseCalls.Load()
				if !mode.allowed {
					for _, invocation := range []struct {
						tool string
						args map[string]any
					}{
						{tool: "search_product_variants", args: lineArgs},
						{tool: "inventory_by_sku", args: map[string]any{"sku": "TAIDAT-RED-3XL"}},
					} {
						result := call(invocation.tool, invocation.args)
						if !result.IsError || !strings.Contains(result.Content[0].Text, `"error":"tool_not_allowed"`) {
							t.Errorf("%s ran outside the agent tool list: %+v", invocation.tool, result)
						}
					}
					if got := warehouseCalls.Load() - before; got != 0 {
						t.Errorf("refused product tools made %d warehouse requests", got)
					}
					return
				}

				price := call("search_product_variants", lineArgs)
				pricePayload := decodeProductLookupPayload(t, "price", price)
				assertExactRed3XLVariant(t, pricePayload, false)
				exactPrice := call("search_products", map[string]any{
					"search": "Tài Đạt Adventure", "exact_web_name": true, "intent": "price", "color": "Đỏ", "size": "size 3XL",
				})
				assertExactRed3XLVariant(t, decodeProductLookupPayload(t, "exact price", exactPrice), false)
				miss := call("inventory_by_sku", map[string]any{
					"search": "Tài Đạt Adventure", "exact_web_name": true, "color": "Trắng", "size": "XXL",
				})
				missPayload := decodeProductLookupPayload(t, "missing variant", miss)
				if len(missPayload.Data) != 0 || !strings.Contains(missPayload.Raw, `"lookup_outcome":"no_visible_match"`) || strings.Contains(missPayload.Raw, "is_inventory_rich") {
					t.Fatalf("missing attribute escaped exact scope or restarted picker: %s", missPayload.Raw)
				}
				if got := warehouseCalls.Load() - before; got != 0 {
					t.Errorf("price-only lookup made %d warehouse requests", got)
				}

				stockArgs := make(map[string]any, len(lineArgs)+1)
				for key, value := range lineArgs {
					stockArgs[key] = value
				}
				stockArgs["include_stock"] = true
				variantStock := call("search_product_variants", stockArgs)
				stockPayload := decodeProductLookupPayload(t, "variant stock", variantStock)
				assertExactRed3XLVariant(t, stockPayload, true)

				exactSKU := call("inventory_by_sku", map[string]any{"sku": "TAIDAT-RED-3XL"})
				skuPayload := decodeProductLookupPayload(t, "exact SKU stock", exactSKU)
				assertPublicStockOnly(t, skuPayload.Raw)
				if !strings.Contains(skuPayload.Raw, "TAIDAT-RED-3XL") ||
					strings.Contains(skuPayload.Raw, "TAIDAT-BLACK-XXXL") || strings.Contains(skuPayload.Raw, "TAIDAT-WHITE-XXL") {
					t.Errorf("exact SKU lookup returned a sibling: %s", skuPayload.Raw)
				}
				if got := warehouseCalls.Load() - before; got != 2 {
					t.Errorf("product flow made %d warehouse requests, want 2 (variant + exact SKU)", got)
				}
			})
		}
	}
}

type productLookupMCPResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
}

type productLookupPayload struct {
	Data []map[string]any `json:"data"`
	Raw  string           `json:"-"`
}

func decodeProductLookupPayload(t *testing.T, label string, result productLookupMCPResult) productLookupPayload {
	t.Helper()
	if result.IsError || len(result.Content) == 0 {
		t.Fatalf("%s failed: %+v", label, result)
	}
	// Items after the data are the guides an on-demand agent gets with its
	// first call of a tool (withJITGuides).
	for _, extra := range result.Content[1:] {
		if !strings.HasPrefix(extra.Text, "<huong_dan_nghiep_vu ") {
			t.Fatalf("%s returned an unexpected content item: %+v", label, result)
		}
	}
	payload := productLookupPayload{Raw: result.Content[0].Text}
	if err := json.Unmarshal([]byte(payload.Raw), &payload); err != nil {
		t.Fatalf("decode %s payload: %v: %s", label, err, payload.Raw)
	}
	return payload
}

func assertExactRed3XLVariant(t *testing.T, payload productLookupPayload, withStock bool) {
	t.Helper()
	if len(payload.Data) != 1 {
		t.Fatalf("exact line/color/size returned %d variants: %s", len(payload.Data), payload.Raw)
	}
	row := payload.Data[0]
	if row["ma"] != "TAIDAT-RED-3XL" || row["name"] != "Tài Đạt Adventure" || row["color"] != "Đỏ" || row["size"] != "3XL" {
		t.Errorf("wrong exact variant: %#v", row)
	}
	if price, ok := row["price"].(float64); !ok || price != 1_250_000 {
		t.Errorf("price path lost concrete variant price: %#v", row)
	}
	for _, sibling := range []string{"TAIDAT-BLACK-XXXL", "TAIDAT-WHITE-XXL"} {
		if strings.Contains(payload.Raw, sibling) {
			t.Errorf("exact line lookup leaked sibling %s: %s", sibling, payload.Raw)
		}
	}
	if withStock {
		assertPublicStockOnly(t, payload.Raw)
		if row["in_stock"] != true || row["stock_status"] != "còn hàng" {
			t.Errorf("missing public stock status: %#v", row)
		}
		return
	}
	for _, stockField := range []string{"in_stock", "stock_status", "stock_visibility", "stock_metric", "ton_kho"} {
		if strings.Contains(payload.Raw, stockField) {
			t.Errorf("price-only response contained %q: %s", stockField, payload.Raw)
		}
	}
}

func assertPublicStockOnly(t *testing.T, body string) {
	t.Helper()
	for _, want := range []string{`"in_stock":true`, `"stock_status":"còn hàng"`, `"stock_visibility":"status_only"`} {
		if !strings.Contains(body, want) {
			t.Errorf("public stock response missing %s: %s", want, body)
		}
	}
	for _, leaked := range []string{`"ton_kho"`, `"TON_KHO"`, `:7`} {
		if strings.Contains(body, leaked) {
			t.Errorf("public stock response leaked %q: %s", leaked, body)
		}
	}
}
