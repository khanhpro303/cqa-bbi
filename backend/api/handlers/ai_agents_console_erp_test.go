package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestAIAgentConsoleERPRejectsUnauthorizedContext(t *testing.T) {
	handler := NewAIAgentTestConsole(&config.Config{EncryptionKey: stockFixtureSigningKey})
	tenant, team, customer := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	for _, tc := range []struct {
		name, role, audience, contextType, errorCode string
		status                                       int
	}{
		{"member impersonation", "member", "customer", "customer", "console_context_forbidden", http.StatusForbidden},
		{"staff impersonation", "owner", "staff", "customer", "console_context_invalid", http.StatusBadRequest},
		{"unknown context type", "owner", "customer", "tenant", "console_context_invalid", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, out := agentsTestRequest(t, handler, http.MethodPost, "", tenant, tc.role, map[string]any{
				"team_id": team, "audience": tc.audience, "message": "Mẫu này còn hàng không?", "reply": true,
				"context_type": tc.contextType, "context_id": customer,
			})
			if w.Code != tc.status || out["error"] != tc.errorCode {
				t.Fatalf("context response = %d %v; want %d %s", w.Code, out, tc.status, tc.errorCode)
			}
		})
	}
}

func TestAIAgentConsoleERPReadOnlyMySQL(t *testing.T) {
	tenant := connectAgentsConsoleMySQL(t)
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	cfg := &config.Config{EncryptionKey: stockFixtureSigningKey, LangflowAPIURL: "https://langflow-console.test"}
	ctx := context.Background()
	now := time.Now()
	create := func(value any) {
		t.Helper()
		if err := db.DB.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}

	customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, Name: "ERP fixture customer",
		ZaloUserID: "zalo-erp-customer", Status: "approved", CustomerCode: "S101", CreatedAt: now, UpdatedAt: now}
	pending := customer
	pending.ID, pending.ZaloUserID, pending.Name, pending.Status = pkg.NewUUID(), "zalo-pending", "ERP fixture pending", "pending_approval"
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "Console fixture",
		ExternalID: pkg.NewUUID(), CredentialsEncrypted: []byte("fixture"), Metadata: "{}", IsActive: true, CreatedAt: now, UpdatedAt: now}
	customerGroup := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "ERP fixture CRM permission",
		ChannelID: channel.ID, CreatedAt: now, UpdatedAt: now}
	zaloGroup := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, Name: "ERP fixture Zalo group",
		ChannelID: channel.ID, ZaloGroupID: "zalo-erp-group", CustomerCode: "S201", CreatedAt: now, UpdatedAt: now}
	archived := zaloGroup
	archived.ID, archived.ZaloGroupID, archived.Name = pkg.NewUUID(), "zalo-archived", "ERP fixture archived"
	archived.ArchivedAt.Time, archived.ArchivedAt.Valid = now, true
	t.Cleanup(func() {
		db.DB.Where("group_id = ?", customerGroup.ID).Delete(&models.CRMGroupCustomer{})
		for _, m := range []any{
			&models.ERPAuditLog{}, &models.OrderAction{}, &models.CachedProduct{}, &models.ERPEndpoint{}, &models.CRMGroupCustomerCode{},
			&models.ZaloCustomerCode{}, &models.CRMGroup{}, &models.ZaloCustomer{}, &models.Channel{},
		} {
			db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	for _, row := range []any{&customer, &pending, &channel, &customerGroup, &zaloGroup, &archived} {
		create(row)
	}
	create(&models.CRMGroupCustomer{GroupID: customerGroup.ID, ZaloCustomerID: customer.ID})
	create(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: zaloGroup.ID, CustomerCode: "S201", IsPrimary: true, CreatedAt: now, UpdatedAt: now})
	create(&models.CRMGroupCustomerCode{ID: pkg.NewUUID(), TenantID: tenant, GroupID: zaloGroup.ID, CustomerCode: "S202", CreatedAt: now, UpdatedAt: now})
	for key, value := range map[string]string{
		"erp_integration_active": "true", "ai_agent_erp_token_public": "console-erp-test-token", "ai_engine_langflow_token": "fixture-flow-key",
	} {
		create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value, CreatedAt: now, UpdatedAt: now})
	}
	for _, tc := range []struct{ group, brand, sku string }{
		{customerGroup.ID, "LS2", "CONSOLE-LS2"},
		{zaloGroup.ID, "HJC", "CONSOLE-HJC"},
	} {
		create(&models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: tenant, GroupID: tc.group, Resource: "products",
			IsEnabled: true, ScopeType: "own", Brands: tc.brand, CreatedAt: now, UpdatedAt: now})
		create(&models.ERPEndpoint{ID: pkg.NewUUID(), TenantID: tenant, GroupID: tc.group, Resource: "inventory",
			IsEnabled: true, ScopeType: "own", Brands: tc.brand, CreatedAt: now, UpdatedAt: now})
		// AllBrands defaults to true in GORM, so persist the explicit restriction.
		if err := db.DB.Model(&models.ERPEndpoint{}).Where("tenant_id = ? AND group_id = ?", tenant, tc.group).
			Update("all_brands", false).Error; err != nil {
			t.Fatal(err)
		}
		create(&models.CachedProduct{ID: pkg.NewUUID(), TenantID: tenant, MA: tc.sku, MA_CHA: "CONSOLE-LINE",
			TEN: "Mẫu chạy thử", TEN_DONG_BO_WEB: "Mẫu chạy thử", NHAN_HIEU_NAME: tc.brand, DON_GIA_BAN: 900_000,
			CreatedAt: now, UpdatedAt: now})
	}

	w, out := agentsTestRequest(t, ListAIAgentTestContexts, http.MethodGet, "?search=ERP%20fixture", tenant, "owner", nil)
	items, ok := out["items"].([]any)
	if w.Code != http.StatusOK || !ok || len(items) != 2 {
		t.Fatalf("list ERP contexts = %d %v", w.Code, out)
	}
	contextTypes := map[string]any{}
	for _, item := range items {
		row := item.(map[string]any)
		contextTypes[row["id"].(string)] = row["type"]
	}
	if contextTypes[customer.ID] != "customer" || contextTypes[zaloGroup.ID] != "group" {
		t.Fatalf("listed unavailable ERP contexts: %v", items)
	}
	if w, _ := agentsTestRequest(t, ListAIAgentTestContexts, http.MethodGet, "", tenant, "member", nil); w.Code != http.StatusForbidden {
		t.Fatalf("member listed ERP contexts: %d", w.Code)
	}

	old, _ := agents.RuntimeFor(agents.RuntimeNative)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, old) })
	mcp := ERPMCPHandler()
	var seen []engine.GroupPermissionContext
	var lastCredential, lastPermission string
	request := func(ctx context.Context, requestTenant, token, permission, method, tool string, args map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		requestBody, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method,
			"params": map[string]any{"name": tool, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp/erp/"+requestTenant, bytes.NewReader(requestBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Permission-Token", permission)
		req.Header.Set("X-Agent-Token", token)
		res := httptest.NewRecorder()
		mcp.ServeHTTP(res, req)
		return res
	}
	runTools := agentConsoleERPTestRuntime(func(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
		scope, err := engine.VerifyPermissionToken(in.PermissionToken, cfg.EncryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		if !scope.DryRun || scope.AgentType != agents.TierPublic || scope.ChannelID != "" || scope.ZaloGroupID != "" ||
			scope.SalesSandboxMissionID != "" || scope.ZaloUserID == customer.ZaloUserID || scope.CustomerCode != in.CustomerCode {
			t.Fatalf("unsafe test scope: %+v", scope)
		}
		if in.AgentToken != agentConsoleERPCredential(in.PermissionToken) {
			t.Fatal("runtime did not receive a credential bound to its exact test grant")
		}
		lastCredential, lastPermission = in.AgentToken, in.PermissionToken
		seen = append(seen, *scope)
		rpc := func(method, tool string, args map[string]any) string {
			t.Helper()
			res := request(ctx, tenant, in.AgentToken, in.PermissionToken, method, tool, args)
			if res.Code != http.StatusOK {
				t.Fatalf("MCP %s: %d %s", method, res.Code, res.Body.String())
			}
			return res.Body.String()
		}
		differentScope := *scope
		differentScope.TurnID += "-different"
		differentPermission, err := engine.SignPermissionToken(differentScope, cfg.EncryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ tenant, permission string }{
			{tenant, ""},
			{tenant, differentPermission},
			{pkg.NewUUID(), in.PermissionToken},
		} {
			if response := request(ctx, tc.tenant, in.AgentToken, tc.permission, "tools/list", "", nil); response.Code != http.StatusUnauthorized {
				t.Fatalf("test credential accepted outside its grant: %d %s", response.Code, response.Body.String())
			}
		}
		list := rpc("tools/list", "", nil)
		if !strings.Contains(list, "search_product_variants") || strings.Contains(list, "order_cart_checkout") {
			t.Fatalf("unexpected tools: %s", list)
		}
		raw := rpc("tools/call", "search_product_variants", map[string]any{"parent_code": "CONSOLE-LINE"})
		var envelope struct{ Result productLookupMCPResult }
		if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
			t.Fatal(err)
		}
		payload := decodeProductLookupPayload(t, "console product variants", envelope.Result)
		expectedSKU := "CONSOLE-LS2"
		if scope.GroupChat {
			expectedSKU = "CONSOLE-HJC"
		}
		if len(payload.Data) != 1 || payload.Data[0]["ma"] != expectedSKU {
			t.Fatalf("wrong scoped catalog response: %s", payload.Raw)
		}
		if got := rpc("tools/call", "order_cart_checkout", map[string]any{}); !strings.Contains(got, "dry_run") && !strings.Contains(got, "tool_not_allowed") {
			t.Fatalf("order checkout was not blocked by dry run: %s", got)
		}
		trace := agentConsoleTraceForTurn(scope)
		if trace == nil || trace.receiptRead.Load() {
			t.Fatal("unexpected prior receipt")
		}
		raw = rpc("tools/call", engine.ToolLookupIncomingStock, map[string]any{"mode": "recently_received", "category": "fixture-no-match"})
		if !trace.receiptRead.Load() || !strings.Contains(raw, "recently_received") {
			t.Fatalf("console did not record a scoped empty receipt read: %s", raw)
		}
		return agents.RunResult{Text: "Agent có thể nhắc MODEL-ONLY."}, nil
	})
	agents.RegisterRuntime(agents.RuntimeNative, runTools)
	agent, err := agents.SaveAgent(ctx, tenant, "admin", agents.Agent{Key: "console-erp", Name: "Console ERP",
		Audience: agents.AudienceCustomer, Runtime: agents.RuntimeNative, Provider: "openai", Model: "gpt-5-mini",
		SystemPrompt: "Hãy tra danh mục.", Tools: []string{"search_product_variants", engine.ToolLookupIncomingStock, "order_cart_checkout"}, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	team, err := agents.SaveTeam(ctx, tenant, "admin", agents.TeamInput{Name: "Console ERP", DefaultAgentID: agent.ID,
		Members: []agents.MemberInput{{AgentID: agent.ID, Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	flowAgent, err := agents.SaveAgent(ctx, tenant, "admin", agents.Agent{Key: "console-flow", Name: "Console Langflow",
		Audience: agents.AudienceCustomer, Runtime: agents.RuntimeLangflow, LangflowFlowID: "fixture-flow",
		SystemPrompt: "Hãy tra danh mục.", Tools: agent.Tools, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	flowTeam, err := agents.SaveTeam(ctx, tenant, "admin", agents.TeamInput{Name: "Console Langflow", DefaultAgentID: flowAgent.ID,
		Members: []agents.MemberInput{{AgentID: flowAgent.ID, Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	previousTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "langflow-console.test" || req.Header.Get("x-api-key") != "fixture-flow-key" {
			t.Fatalf("unexpected Langflow connection: %s", req.URL)
		}
		body := `{"data":{"nodes":[{"id":"fixture-agent","data":{"node":{"template":{"system_prompt":{}}}}}]}}`
		if req.URL.Path == "/api/v1/run/fixture-flow" {
			var payload struct {
				Tweaks struct {
					CustomerCode string `json:"customer_code"`
				} `json:"tweaks"`
			}
			if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			_, err := runTools(req.Context(), agents.RunInput{
				AgentToken:      req.Header.Get("X-Langflow-Global-Var-CQA_ERP_AGENT_TOKEN"),
				PermissionToken: req.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"),
				CustomerCode:    payload.Tweaks.CustomerCode,
			})
			if err != nil {
				t.Fatal(err)
			}
			body = `{"outputs":[{"outputs":[{"results":{"message":{"text":"Agent có thể nhắc MODEL-ONLY."}}}]}]}`
		} else if req.URL.Path != "/api/v1/flows/fixture-flow" {
			t.Fatalf("unexpected Langflow request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	handler := NewAIAgentTestConsole(cfg)
	run := func(teamID, kind, id, code string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		return agentsTestRequest(t, handler, http.MethodPost, "", tenant, "owner", map[string]any{
			"team_id": teamID, "audience": "customer", "message": "Mẫu chạy thử giá bao nhiêu?", "reply": true,
			"context_type": kind, "context_id": id, "customer_code": code,
		})
	}
	for _, tc := range []struct {
		teamID, kind, id, code, expectedSKU, groupID, runtime string
	}{
		{team.ID, "customer", customer.ID, "S101", "CONSOLE-LS2", customerGroup.ID, "native"},
		{team.ID, "group", zaloGroup.ID, "S202", "CONSOLE-HJC", zaloGroup.ID, "native"},
		{flowTeam.ID, "group", zaloGroup.ID, "S202", "CONSOLE-HJC", zaloGroup.ID, "agent_flow"},
	} {
		w, out := run(tc.teamID, tc.kind, tc.id, tc.code)
		if w.Code != http.StatusOK || out["runtime"] != tc.runtime || !strings.Contains(w.Body.String(), "MODEL-ONLY") {
			t.Fatalf("%s reply = %d %v", tc.kind, w.Code, out)
		}
		if response := request(ctx, tenant, lastCredential, lastPermission, "tools/list", "", nil); response.Code != http.StatusUnauthorized {
			t.Fatalf("test credential stayed active after the reply: %d %s", response.Code, response.Body.String())
		}
		scope := seen[len(seen)-1]
		if scope.CustomerCode != tc.code || len(scope.Groups) != 1 || scope.Groups[0].GroupID != tc.groupID ||
			scope.GroupChat != (tc.kind == "group") {
			t.Fatalf("%s received a mismatched grant: %+v", tc.kind, scope)
		}
		var response struct {
			ToolCalls []struct {
				Name, Status string
				SKUs         []string
			} `json:"tool_calls"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.ToolCalls) != 3 || response.ToolCalls[2].Name != engine.ToolLookupIncomingStock || response.ToolCalls[2].Status != "ok" || response.ToolCalls[0].Name != "search_product_variants" ||
			response.ToolCalls[0].Status != "ok" || !slices.Equal(response.ToolCalls[0].SKUs, []string{tc.expectedSKU}) ||
			response.ToolCalls[1].Name != "order_cart_checkout" || response.ToolCalls[1].Status != "blocked" || len(response.ToolCalls[1].SKUs) != 0 {
			t.Fatalf("trace does not match the actual MCP calls: %+v", response.ToolCalls)
		}
	}
	for _, tc := range []struct {
		kind, id, code string
		status         int
	}{
		{"customer", customer.ID, "S202", http.StatusBadRequest},
		{"customer", pending.ID, "S101", http.StatusNotFound},
		{"group", archived.ID, "S201", http.StatusNotFound},
		{"group", customerGroup.ID, "", http.StatusNotFound},
	} {
		if w, out := run(team.ID, tc.kind, tc.id, tc.code); w.Code != tc.status {
			t.Fatalf("rejected context = %d %v; want %d", w.Code, out, tc.status)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("forbidden contexts ran the model: %d runs", len(seen))
	}
	var writes int64
	if err := db.DB.Model(&models.OrderAction{}).Where("tenant_id = ?", tenant).Count(&writes).Error; err != nil || writes != 0 {
		t.Fatalf("console changed real orders: count %d, error %v", writes, err)
	}
}

type agentConsoleERPTestRuntime func(context.Context, agents.RunInput) (agents.RunResult, error)

func (r agentConsoleERPTestRuntime) Run(ctx context.Context, in agents.RunInput) (agents.RunResult, error) {
	return r(ctx, in)
}
