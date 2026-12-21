package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/dropship"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

func shipmentFixture() models.DropshipShipment {
	at := time.Date(2026, 12, 16, 3, 30, 0, 0, time.UTC)
	fee := int64(36000)
	details, _ := json.Marshal(map[string]any{
		"recipient_name": "Trần Văn B", "recipient_area": "Huyện Chương Mỹ, Hà Nội", "weight": 2360,
		"sorting_code": "HN-01-01-TM01", "cod": 250000, "delivery_fee": 30000, "payer": 1,
		"warehouse_hint": "kệ 3", "message": "Thông báo gốc của hãng", "carrier_error": "Lỗi gốc của hãng",
		"is_part_delivery": true, "_phase": "delivered",
	})
	return models.DropshipShipment{
		ID: "ship-1", TenantID: stockFixtureTenant, Provider: "goship", Origin: "carrier", State: "created",
		Carrier: "ghn", CarrierCode: "GS6ZE234V6", TrackingCode: "GAPBLXAE", CarrierReference: "SML-003749",
		CarrierStatus: "905", CustomerCode: "S084", CarrierFee: &fee, CarrierUpdatedAt: &at, UpdatedAt: at,
		TrackingURL: "https://donhang.ghn.vn/?order_code=GAPBLXAE", Details: details,
	}
}

func TestShipmentLookupResultHidesMoneyAndInternalsFromCustomers(t *testing.T) {
	row := shipmentFixture()
	row.StatusLabel = "Trạng thái gốc của hãng"
	found := dropship.AgentResult{
		Shipments: []dropship.AgentShipment{{View: dropship.ViewOf(row), Events: []models.DropshipShipmentEvent{
			{Code: "905", Label: "Mốc gốc của hãng", Description: "Mô tả gốc của hãng", At: *row.CarrierUpdatedAt},
			{Code: "unknown-code", Phase: "unknown-phase", At: *row.CarrierUpdatedAt},
		}}},
		Total: 1, ByPhase: map[string]int{dropship.PhaseDelivered: 1},
	}
	customer, _ := json.Marshal(shipmentLookupResult(found, 14, false, false, shipmentLookupArgs{}))
	staff, _ := json.Marshal(shipmentLookupResult(found, 14, true, true, shipmentLookupArgs{}))

	for _, want := range []string{`"ma_van_don":"GAPBLXAE"`, `"hang_van_chuyen":"Giao Hàng Nhanh"`, `"giai_doan":"Đã giao"`,
		`"ma_don":"SML-003749"`, "Trần Văn B", "2360 g", `"trang_thai":"Giao thành công"`, `"trang_thai":"Chưa rõ trạng thái"`, `"cap_nhat_luc":"10:30 16/12/2026"`} {
		if !strings.Contains(string(customer), want) {
			t.Errorf("customer result misses %s: %s", want, customer)
		}
	}
	for _, leak := range []string{"36000", "250000", "30000", "so_tien", "HN-01-01-TM01", "kệ 3", "warehouse_hint", "S084",
		"GS6ZE234V6", "_phase", "theo_giai_doan", "chua_gan_khach"} {
		if strings.Contains(string(customer), leak) {
			t.Errorf("customer result shows %q: %s", leak, customer)
		}
	}
	for _, sourceText := range []string{"gốc của hãng", "warehouse_hint", "unknown-code", "unknown-phase"} {
		if strings.Contains(string(customer), sourceText) || strings.Contains(string(staff), sourceText) {
			t.Errorf("carrier text or unknown metadata %q reached the model", sourceText)
		}
	}
	for _, want := range []string{`"phi_van_chuyen":36000`, "250000", "người gửi trả", "HN-01-01-TM01",
		`"ma_nguon":"GS6ZE234V6"`, `"ma_khach_hang":"S084"`, `"theo_giai_doan":{"Đã giao":1}`} {
		if !strings.Contains(string(staff), want) {
			t.Errorf("staff result misses %s: %s", want, staff)
		}
	}
	// Owner-guarded groups drop every money field the same way as order tools.
	if redacted := redactOrderPriceText(string(staff)); strings.Contains(redacted, "36000") || strings.Contains(redacted, "250000") ||
		!strings.Contains(redacted, "GAPBLXAE") {
		t.Errorf("price redaction left money in: %s", redacted)
	}
}

func TestLookupShipmentMCPTool(t *testing.T) {
	setupWarehouseFixture(t)
	visible := true
	saved := shipmentToolVisible
	shipmentToolVisible = func(string) bool { return visible }
	t.Cleanup(func() { shipmentToolVisible = saved })

	// The dry-run database answers the inbox reads and records each query.
	var mu sync.Mutex
	var queries []string
	err := db.DB.Callback().Query().After("gorm:query").Register("fixture:shipments", func(q *gorm.DB) {
		switch result := q.Statement.Dest.(type) {
		case *[]models.DropshipShipment:
			mu.Lock()
			queries = append(queries, q.Dialector.Explain(q.Statement.SQL.String(), q.Statement.Vars...))
			mu.Unlock()
			*result = []models.DropshipShipment{shipmentFixture()}
		case *[]models.DropshipShipmentEvent:
			*result = []models.DropshipShipmentEvent{{ShipmentID: "ship-1", Code: "905", Label: "Giao thành công", At: time.Now()}}
		}
	})
	if err != nil {
		t.Fatal(err)
	}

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
	listed := func(permissions engine.GroupPermissionContext) bool {
		result, _ := call("fixture-agent-token", permissions, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		tools, _ := result["tools"].([]any)
		return slices.ContainsFunc(tools, func(tool any) bool { return tool.(map[string]any)["name"] == agents.ToolLookupShipment })
	}

	staff := engine.GroupPermissionContext{TenantID: stockFixtureTenant, AgentType: "private", ZaloUserID: "staff"}
	if !listed(staff) {
		t.Fatal("tools/list misses lookup_shipment while the shipping page is on")
	}
	result, text := call("fixture-agent-token", staff, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"lookup_shipment","arguments":{"search":"GAPBLXAE"}}}`)
	if result["isError"] != false || !strings.Contains(text, `"ma_van_don":"GAPBLXAE"`) || !strings.Contains(text, `"phi_van_chuyen":36000`) {
		t.Fatalf("staff lookup = %v", result)
	}
	if last := queries[len(queries)-1]; !strings.Contains(last, "tracking_code = 'GAPBLXAE'") || strings.Contains(last, "customer_code IN") ||
		!strings.Contains(last, "sandbox = false") {
		t.Fatalf("staff query = %s", last)
	}

	customer := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: "public", ZaloUserID: "customer", CustomerCodes: []string{"S084"},
		Groups: []engine.GroupPermission{{GroupID: "g1", Resources: []engine.ResourcePermission{{Resource: "orders", IsEnabled: true, ScopeType: "own"}}}},
	}
	result, text = call("fixture-public-token", customer, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"lookup_shipment","arguments":{"status":"active","days":200}}}`)
	if result["isError"] != false || strings.Contains(text, "36000") || !strings.Contains(text, `"days":90`) {
		t.Fatalf("customer lookup = %v", result)
	}
	if last := queries[len(queries)-1]; !strings.Contains(last, "customer_code IN ('S084')") {
		t.Fatalf("customer query is not scoped: %s", last)
	}
	before := len(queries)
	result, text = call("fixture-public-token", customer, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"lookup_shipment","arguments":{"customer_code":"S090"}}}`)
	if result["isError"] != true || len(queries) != before {
		t.Fatalf("customer read another customer: %v", result)
	}
	for _, args := range []string{`{"phone":"0900"}`, `{"status":"lost"}`} {
		result, text = call("fixture-public-token", customer, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"lookup_shipment","arguments":`+args+`}}`)
		if result["isError"] != true || !strings.Contains(text, "invalid_arguments") {
			t.Fatalf("bad arguments %s = %v", args, result)
		}
	}

	// A dry-run turn may read test shipments; an agent without the tool may not call it.
	dry := staff
	dry.DryRun = true
	if _, text = call("fixture-agent-token", dry, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"lookup_shipment","arguments":{}}}`); strings.Contains(queries[len(queries)-1], "sandbox") {
		t.Fatalf("dry run hid test shipments: %s", queries[len(queries)-1])
	}
	scoped := staff
	scoped.AgentKey, scoped.AgentTools = "orders", []string{"lookup_order"}
	if result, text = call("fixture-agent-token", scoped, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"lookup_shipment","arguments":{}}}`); result["isError"] != true ||
		!strings.Contains(text, "tool_not_allowed") {
		t.Fatalf("agent without the tool = %v", result)
	}

	// The shipping page off hides the tool and refuses calls.
	visible = false
	if listed(staff) {
		t.Fatal("lookup_shipment listed while the shipping page is off")
	}
	if result, text = call("fixture-agent-token", staff, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"lookup_shipment","arguments":{}}}`); result["isError"] != true {
		t.Fatalf("call while hidden = %v", result)
	}
}

// A customer who holds the tracking code of a parcel the shop has not given
// anyone yet sees its journey only: not whose order it is or where it goes.
func TestShipmentLookupResultUnclaimedParcelShowsJourneyOnly(t *testing.T) {
	row := shipmentFixture()
	row.CustomerCode = ""
	found := dropship.AgentResult{Shipments: []dropship.AgentShipment{{View: dropship.ViewOf(row), Events: []models.DropshipShipmentEvent{
		{Code: "905", At: *row.CarrierUpdatedAt},
	}}}, Total: 1}
	customer, _ := json.Marshal(shipmentLookupResult(found, 14, false, false, shipmentLookupArgs{Search: "GAPBLXAE"}))
	for _, want := range []string{`"chua_gan_tai_khoan":true`, `"ma_van_don":"GAPBLXAE"`, `"giai_doan":"Đã giao"`, `"hanh_trinh"`, `"link_tra_cuu"`} {
		if !strings.Contains(string(customer), want) {
			t.Errorf("unclaimed result misses %s: %s", want, customer)
		}
	}
	for _, leak := range []string{"SML-003749", "Trần Văn B", "Chương Mỹ", "thong_tin", "ma_don"} {
		if strings.Contains(string(customer), leak) {
			t.Errorf("unclaimed result shows %q: %s", leak, customer)
		}
	}
	staff, _ := json.Marshal(shipmentLookupResult(found, 14, true, true, shipmentLookupArgs{Search: "GAPBLXAE"}))
	if !strings.Contains(string(staff), `"chua_gan_khach":true`) || !strings.Contains(string(staff), "Trần Văn B") {
		t.Errorf("staff see the loose parcel in full: %s", staff)
	}
}

func TestShipmentStaffToolsRefuseOutsideTheirScope(t *testing.T) {
	visible := shipmentToolVisible
	t.Cleanup(func() { shipmentToolVisible = visible })
	shipmentToolVisible = func(string) bool { return true }
	grant := func(tier string, resources ...string) *engine.GroupPermissionContext {
		granted := make([]engine.ResourcePermission, 0, len(resources))
		for _, resource := range resources {
			granted = append(granted, engine.ResourcePermission{Resource: resource, IsEnabled: true, ScopeType: "all"})
		}
		return &engine.GroupPermissionContext{TenantID: stockFixtureTenant, AgentType: tier, Groups: []engine.GroupPermission{{
			GroupID: "private_bot", Resources: granted,
		}}}
	}
	writer := func(tier string, enabled bool) *engine.GroupPermissionContext {
		if !enabled {
			return grant(tier)
		}
		return grant(tier, "orders", resourceOrderUpdate)
	}
	call := func(permissions *engine.GroupPermissionContext, name string, args map[string]any) string {
		raw := map[string]json.RawMessage{}
		for key, value := range args {
			raw[key], _ = json.Marshal(value)
		}
		body, _ := json.Marshal(handleShipmentStaffTool(t.Context(), stockFixtureTenant, permissions, name, raw))
		return string(body)
	}
	for _, name := range []string{agents.ToolAssignShipment, agents.ToolDraftShipment} {
		if got := call(writer(agents.TierPublic, true), name, map[string]any{"code": "GS1"}); !strings.Contains(got, "forbidden_token") {
			t.Errorf("%s ran on a customer turn: %s", name, got)
		}
		if got := call(writer(agents.TierPrivate, false), name, map[string]any{"code": "GS1"}); !strings.Contains(got, "forbidden_scope") {
			t.Errorf("%s ran without order write access: %s", name, got)
		}
	}
	if got := call(writer(agents.TierPrivate, true), agents.ToolAssignShipment, map[string]any{"code": "GS1", "extra": 1}); !strings.Contains(got, "invalid_arguments") {
		t.Errorf("unknown argument accepted: %s", got)
	}
	// Reading orders is not changing them: the assignment needs the update grant.
	if got := call(grant(agents.TierPrivate, "orders"), agents.ToolAssignShipment, map[string]any{"code": "GS1"}); !strings.Contains(got, "forbidden_scope") {
		t.Errorf("assigned with read access only: %s", got)
	}
	// A preview turn (dry run, Internbot draft) never saves an assignment.
	for _, preview := range []func(*engine.GroupPermissionContext){
		func(p *engine.GroupPermissionContext) { p.DryRun = true },
		func(p *engine.GroupPermissionContext) { p.Simulate = true },
		func(p *engine.GroupPermissionContext) { p.TurnID = internbotERPReadPrefix + "turn" },
	} {
		permissions := writer(agents.TierPrivate, true)
		preview(permissions)
		if got := call(permissions, agents.ToolAssignShipment, map[string]any{"code": "GS1"}); !strings.Contains(got, "dry_run") {
			t.Errorf("assigned in a preview turn: %s", got)
		}
		turn := mcpTurn{permissions: permissions}
		if refused := turn.refuse(agents.ToolAssignShipment); !strings.Contains(refused, "dry_run") {
			t.Errorf("preview turn may call the assignment: %q", refused)
		}
		for _, tool := range turn.filter(shipmentStaffMCPTools(stockFixtureTenant)) {
			if tool.Name == agents.ToolAssignShipment {
				t.Error("preview turn lists the assignment")
			}
		}
	}
	got := call(writer(agents.TierPrivate, true), agents.ToolDraftShipment, map[string]any{
		"customer_code": "KH1", "recipient": map[string]any{"name": "Chị Lan"}, "parcel": map[string]any{"weight_grams": 800},
	})
	for _, want := range []string{"need_more", "order_reference", "recipient.phone", "parcel.description"} {
		if !strings.Contains(got, want) {
			t.Errorf("draft without the required fields: %s", got)
		}
	}
	shipmentToolVisible = func(string) bool { return false }
	if got := call(writer(agents.TierPrivate, true), agents.ToolDraftShipment, nil); !strings.Contains(got, "shipping_unavailable") {
		t.Errorf("tool ran with shipping off: %s", got)
	}
}
