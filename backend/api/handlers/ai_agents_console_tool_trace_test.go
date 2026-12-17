package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestAgentConsoleToolTraceScopesAndRedactsResults(t *testing.T) {
	permissions := engine.GroupPermissionContext{TenantID: "catalog-tenant", TurnID: "agent-console:run-1", DryRun: true}
	trace := beginAgentConsoleToolTrace(permissions.TenantID, permissions.TurnID)
	t.Cleanup(trace.close)
	if agentConsoleTraceForTurn(&permissions) != trace {
		t.Fatal("signed preview scope did not select its own trace")
	}
	wrongTenant := permissions
	wrongTenant.TenantID = "other-tenant"
	live := permissions
	live.DryRun = false
	for _, scope := range []*engine.GroupPermissionContext{nil, &wrongTenant, &live} {
		if agentConsoleTraceForTurn(scope) != nil {
			t.Fatalf("trace returned for unrelated scope %+v", scope)
		}
	}

	trace.record("search_products", "", erpMCPResult([]byte(`{"parent_codes":["PARENT"],"data":[{"name":"Dòng"}]}`), false))
	trace.record("search_product_variants", "", erpMCPResult([]byte(`{"data":[{"ma":"SP001","don_gia_ban":40},{"MA":"SP002"},{"sku":"SP001"},{"ma_hang":"SP003"}]}`), false))
	trace.record("order_cart_checkout", "blocked", erpMCPResult([]byte(`{"data":[{"sku":"DO-NOT-CAPTURE"}]}`), true))
	trace.record("search_knowledge", "", erpMCPResult([]byte(`{"data":[{"sku":"TEXT-ONLY"}]}`), true))
	trace.record(agents.ToolReadAgentPlaybook, "", erpMCPResult([]byte(`{"content":"DO-NOT-CAPTURE-PLAYBOOK"}`), false))
	want := []agentConsoleToolCall{
		{Name: "search_products", Status: "ok"},
		{Name: "search_product_variants", Status: "ok", SKUs: []string{"SP001", "SP002", "SP003"}},
		{Name: "order_cart_checkout", Status: "blocked"},
		{Name: "search_knowledge", Status: "error"},
		{Name: agents.ToolReadAgentPlaybook, Status: "ok"},
	}
	if got := trace.calls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("trace = %+v, want %+v", got, want)
	}
	trace.close()
	if agentConsoleTraceForTurn(&permissions) != nil {
		t.Fatal("preview trace remained registered after its request ended")
	}
}

func TestAgentConsoleAmbiguousInventoryAsksInTheToolResult(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	savedDB := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = savedDB
		pool, _ := database.DB()
		_ = pool.Close()
	})
	const line = "ERP Fixture Line"
	if err := database.Callback().Query().After("gorm:query").Register("fixture:agent-console-stock-choice", func(query *gorm.DB) {
		if products, ok := query.Statement.Dest.(*[]models.CachedProduct); ok && !strings.Contains(query.Statement.SQL.String(), " AND ma = ") {
			*products = []models.CachedProduct{
				{MA: "FIXTURE-M", MA_CHA: "FIXTURE-PARENT", TEN_DONG_BO_WEB: line},
				{MA: "FIXTURE-L", MA_CHA: "FIXTURE-PARENT", TEN_DONG_BO_WEB: line},
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	permissions := &engine.GroupPermissionContext{TenantID: "fixture", AgentType: "public", TurnID: "agent-console:stock-choice", DryRun: true}
	for _, exact := range []bool{true, false} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/mcp/erp/fixture", nil)
		respondWithLiveDataV2(c, &pkg.CloudifyClient{}, "inventory", line, "", "", 10, nil, "own", permissions.TenantID, permissions, exact, "", "", "", orderLookupFilter{})
		var reply struct {
			Outcome string `json:"lookup_outcome"`
			Prompt  string `json:"customer_message"`
			Rich    bool   `json:"is_inventory_rich"`
		}
		body := describeERPProductLookup("inventory", w.Body.Bytes())
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || reply.Outcome != agentConsoleStockChoiceOutcome || !strings.Contains(reply.Prompt, line) || reply.Rich {
			t.Fatalf("inventory exact=%t should ask for clarification in the preview: %d %s", exact, w.Code, body)
		}
		if got := agentConsoleResultSKUs(erpMCPResult(body, false)); len(got) != 0 {
			t.Fatalf("inventory clarification claimed returned SKU: %v", got)
		}
	}
}
