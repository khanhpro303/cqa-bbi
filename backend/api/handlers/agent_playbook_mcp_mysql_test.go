package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type playbookRPCResult struct {
	Result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	} `json:"result"`
}

func TestAgentPlaybookMCPMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })

	now := time.Now()
	tenant, otherTenant := pkg.NewUUID(), pkg.NewUUID()
	for _, id := range []string{tenant, otherTenant} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: id,
			SettingKey: "ai_agent_erp_token_public", ValuePlain: "pub-" + id,
			CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	playbooks := func(product, debt string) string {
		data, _ := json.Marshal(map[string]any{"playbooks": map[string]any{
			"products": map[string]string{"description": "Sản phẩm", "content": product},
			"debt":     map[string]string{"description": "Công nợ", "content": debt},
		}})
		return string(data)
	}
	agentIDs := make(map[string]string)
	createAgent := func(tenantID, key, audience, product, debt string, active bool) {
		t.Helper()
		tools, _ := json.Marshal([]string{agents.ToolReadAgentPlaybook})
		id := pkg.NewUUID()
		if err := db.DB.Create(&models.AIAgent{
			ID: id, TenantID: tenantID, Key: key, Name: key, Audience: audience,
			Runtime: agents.RuntimeLangflow, Tools: string(tools), KnowledgeTags: "[]", Options: playbooks(product, debt),
			IsActive: active, CreatedAt: now, UpdatedAt: now,
		}).Error; err != nil {
			t.Fatal(err)
		}
		if !active {
			if err := db.DB.Model(&models.AIAgent{}).Where("id = ?", id).Update("is_active", false).Error; err != nil {
				t.Fatal(err)
			}
		}
		agentIDs[tenantID+"/"+key] = id
	}
	createAgent(tenant, "customer", agents.AudienceCustomer, "CUSTOMER_PRODUCT", "CUSTOMER_DEBT_SECRET", true)
	createAgent(tenant, "staff", agents.AudienceStaff, "STAFF_PRODUCT", "STAFF_DEBT", true)
	createAgent(tenant, "inactive", agents.AudienceCustomer, "INACTIVE_PRODUCT", "INACTIVE_DEBT", false)
	createAgent(otherTenant, "customer", agents.AudienceCustomer, "OTHER_TENANT_PRODUCT", "OTHER_DEBT", true)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	sign := func(tenantID, tier, key string, tools []string) string {
		t.Helper()
		token, err := engine.SignPermissionToken(engine.GroupPermissionContext{
			TenantID: tenantID, AgentType: tier, ZaloUserID: "fixture-zalo",
			AgentKey: key, AgentGuideID: agentIDs[tenantID+"/"+key], AgentTools: tools,
		}, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	call := func(tenantID, appToken, permission, method string, params any) playbookRPCResult {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": method, "params": params,
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenantID, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", appToken)
		if permission != "" {
			req.Header.Set("X-Permission-Token", permission)
		}
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var out playbookRPCResult
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode response: %v: %s", err, rec.Body.String())
		}
		return out
	}
	invoke := func(tier, key, topic string, tools []string) playbookRPCResult {
		return call(tenant, "pub-"+tenant, sign(tenant, tier, key, tools), "tools/call", map[string]any{
			"name": agents.ToolReadAgentPlaybook, "arguments": map[string]any{"topic": topic},
		})
	}

	listed := call(tenant, "pub-"+tenant, "", "tools/list", map[string]any{})
	found := false
	for _, tool := range listed.Result.Tools {
		found = found || tool.Name == agents.ToolReadAgentPlaybook
	}
	if !found {
		t.Fatal("unsigned Langflow discovery did not list the playbook tool")
	}
	previewToken, err := signKnowledgePreviewToken(stockFixtureSigningKey, tenant, agents.TierPublic)
	if err != nil {
		t.Fatal(err)
	}
	guestPreview := call(tenant, previewToken, "", "tools/list", map[string]any{})
	for _, tool := range guestPreview.Result.Tools {
		if tool.Name == agents.ToolReadAgentPlaybook {
			t.Fatal("anonymous knowledge preview listed role-scoped playbooks")
		}
	}
	previewScope := engine.GroupPermissionContext{
		TenantID: tenant, AgentType: agents.TierPublic, ZaloUserID: "console",
		AgentKey: "customer", AgentGuideID: agentIDs[tenant+"/customer"],
		AgentTools: []string{agents.ToolReadAgentPlaybook}, DryRun: true,
	}
	previewPermission, err := engine.SignPermissionToken(previewScope, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	signedPreview := call(tenant, previewToken, previewPermission, "tools/list", map[string]any{})
	previewFound := false
	for _, tool := range signedPreview.Result.Tools {
		previewFound = previewFound || tool.Name == agents.ToolReadAgentPlaybook
	}
	if !previewFound {
		t.Fatal("signed agent preview did not list its playbook reader")
	}
	legacyList := call(tenant, "pub-"+tenant,
		sign(tenant, agents.TierPublic, "", []string{agents.ToolReadAgentPlaybook}),
		"tools/list", map[string]any{})
	for _, tool := range legacyList.Result.Tools {
		if tool.Name == agents.ToolReadAgentPlaybook {
			t.Fatal("signed legacy turn listed role-scoped playbooks")
		}
	}

	got := invoke(agents.TierPublic, "customer", "products", []string{agents.ToolReadAgentPlaybook})
	if got.Result.IsError || len(got.Result.Content) != 1 ||
		!strings.Contains(got.Result.Content[0].Text, "CUSTOMER_PRODUCT") ||
		strings.Contains(got.Result.Content[0].Text, "CUSTOMER_DEBT_SECRET") {
		t.Fatalf("one-topic result leaked or failed: %+v", got.Result)
	}
	for name, result := range map[string]playbookRPCResult{
		"wrong audience":         invoke(agents.TierPublic, "staff", "products", []string{agents.ToolReadAgentPlaybook}),
		"inactive agent":         invoke(agents.TierPublic, "inactive", "products", []string{agents.ToolReadAgentPlaybook}),
		"tool removed from turn": invoke(agents.TierPublic, "customer", "products", nil),
		"unknown topic":          invoke(agents.TierPublic, "customer", "missing", []string{agents.ToolReadAgentPlaybook}),
		"legacy turn":            invoke(agents.TierPublic, "", "products", []string{agents.ToolReadAgentPlaybook}),
	} {
		if !result.Result.IsError {
			t.Errorf("%s unexpectedly read a playbook: %+v", name, result.Result)
		}
	}

	foreign := call(tenant, "pub-"+tenant,
		sign(otherTenant, agents.TierPublic, "customer", []string{agents.ToolReadAgentPlaybook}),
		"tools/call", map[string]any{"name": agents.ToolReadAgentPlaybook, "arguments": map[string]any{"topic": "products"}})
	if !foreign.Result.IsError || len(foreign.Result.Content) != 1 ||
		foreign.Result.Content[0].Text != "{\"error\":\"forbidden_token\"}" {
		t.Fatalf("foreign tenant token was not refused: %+v", foreign.Result)
	}

	// Built-in guides render for the signed scope, and the first call of a
	// tool a guide is about carries that guide once per turn.
	sellerTools, _ := json.Marshal([]string{"search_products", "inventory_by_sku"})
	sellerID := pkg.NewUUID()
	if err := db.DB.Create(&models.AIAgent{ID: sellerID, TenantID: tenant, Key: "seller", Name: "seller", Audience: agents.AudienceCustomer,
		Runtime: agents.RuntimeLangflow, Tools: string(sellerTools), KnowledgeTags: "[]", Options: "{}", IsActive: true, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	sellerScope := engine.GroupPermissionContext{TenantID: tenant, AgentType: agents.TierPublic, ZaloUserID: "fixture-zalo", CustomerCode: "KH1",
		TurnID: "turn-seller", AgentKey: "seller", AgentGuideID: sellerID,
		AgentTools: []string{"search_products", "inventory_by_sku", agents.ToolReadAgentPlaybook},
		Groups: []engine.GroupPermission{{GroupID: "g", Resources: []engine.ResourcePermission{
			{Resource: "products", IsEnabled: true, ScopeType: "own", AllBrands: true},
			{Resource: "inventory", IsEnabled: true, ScopeType: "own", AllBrands: true},
		}}}}
	sellerToken, err := engine.SignPermissionToken(sellerScope, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	builtin := call(tenant, "pub-"+tenant, sellerToken, "tools/call", map[string]any{"name": agents.ToolReadAgentPlaybook, "arguments": map[string]any{"topic": "san-pham"}})
	if builtin.Result.IsError || !strings.Contains(builtin.Result.Content[0].Text, "search_products") {
		t.Fatalf("built-in product guide = %+v", builtin.Result)
	}
	debtGuide := call(tenant, "pub-"+tenant, sellerToken, "tools/call", map[string]any{"name": agents.ToolReadAgentPlaybook, "arguments": map[string]any{"topic": "cong-no"}})
	if !debtGuide.Result.IsError || !strings.Contains(debtGuide.Result.Content[0].Text, "san-pham") {
		t.Fatalf("a guide of a tool the agent lacks was served: %+v", debtGuide.Result)
	}
	jitToken := sellerToken + "-jit" // a distinct turn for the delivery memory
	first := withJITGuides(t.Context(), tenant, agents.TierPublic, jitToken, &sellerScope, "search_products", erpMCPResult([]byte(`{"data":[]}`), false))
	content, _ := first["content"].([]gin.H)
	if len(content) != 2 || !strings.Contains(content[1]["text"].(string), `topic="san-pham"`) {
		t.Fatalf("first product call did not carry its guide: %+v", first)
	}
	again := withJITGuides(t.Context(), tenant, agents.TierPublic, jitToken, &sellerScope, "inventory_by_sku", erpMCPResult([]byte(`{"data":[]}`), false))
	if content, _ := again["content"].([]gin.H); len(content) != 1 {
		t.Fatalf("guide attached twice in one turn: %+v", again)
	}
	readFirst := sellerToken + "-read"
	guideDeliveries.mark(readFirst, "san-pham")
	if got := withJITGuides(t.Context(), tenant, agents.TierPublic, readFirst, &sellerScope, "search_products", erpMCPResult([]byte(`{}`), false)); len(got["content"].([]gin.H)) != 1 {
		t.Fatalf("guide attached after the agent read it: %+v", got)
	}

	extra := call(tenant, "pub-"+tenant,
		sign(tenant, agents.TierPublic, "customer", []string{agents.ToolReadAgentPlaybook}),
		"tools/call", map[string]any{"name": agents.ToolReadAgentPlaybook,
			"arguments": map[string]any{"topic": "products", "agent": "staff"}})
	if !extra.Result.IsError || !strings.Contains(extra.Result.Content[0].Text, "invalid_arguments") {
		t.Fatalf("caller-controlled agent argument was accepted: %+v", extra.Result)
	}
}
