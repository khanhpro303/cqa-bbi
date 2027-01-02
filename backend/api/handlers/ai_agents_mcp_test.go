package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The agents catalog is what the settings UI offers and what migrated agents
// get; it must name exactly the tools this server can serve.
func TestAgentCatalogMatchesMCPTools(t *testing.T) {
	served := map[string]bool{
		knowledgeMCPToolName: true, complaintMCPTool().Name: true,
		agents.ToolReadAgentPlaybook: true,
	}
	for _, tool := range erpMCPTools {
		served[tool.Name] = true
	}
	for _, tool := range erpMCPCartTools {
		served[tool.Name] = true
	}
	for _, tool := range erpMCPOrderTools {
		served[tool.Name] = true
	}
	for _, tool := range recommendTools("fixture") {
		served[tool.Name] = true
	}
	served[deliveryMCPTool("fixture").Name] = true
	served[paymentAccountMCPTool("fixture").Name] = true
	served[shipmentMCPTool("fixture").Name] = true
	listed := map[string]bool{}
	// Staff shipment tools: listed to the staff tier once shipping is on.
	for _, tool := range shipmentStaffMCPTools("fixture") {
		served[tool.Name] = true
		listed[tool.Name] = true
	}
	for _, agentType := range []string{"public", "private"} {
		tools := append(erpMCPToolsForAgent(agentType), listedOrderTools()...)
		tools = append(tools, recommendTools("fixture")...)
		for _, tool := range append(tools, knowledgeMCPTool("fixture"), complaintMCPTool(), deliveryMCPTool("fixture"), paymentAccountMCPTool("fixture"), shipmentMCPTool("fixture")) {
			listed[tool.Name] = true
		}
	}
	for _, tool := range reconciliationMCPTools() {
		served[tool.Name] = true
		listed[tool.Name] = true
	}
	for _, tool := range salesMissionMCPTools() {
		served[tool.Name] = true
		listed[tool.Name] = true
	}
	// Long-term memory comes with a verified staff turn, never ticked.
	for _, tool := range agentMemoryMCPTools() {
		served[tool.Name] = true
		listed[tool.Name] = false
	}
	// So do the tools that run a member's personal assistants.
	for _, tool := range assistantMCPTools() {
		served[tool.Name] = true
		listed[tool.Name] = false
	}
	// And the one that reads the app's modules.
	appRead := appReadMCPTool(appReadModules()).Name
	served[appRead], listed[appRead] = true, false
	// And the one that draws in the in-app chat.
	served[chartMCPTool().Name], listed[chartMCPTool().Name] = true, false
	// Vietnamese law, ticked on a staff agent.
	served[lawMCPTool().Name], listed[lawMCPTool().Name] = true, true
	for _, tool := range dongNghiepMCPTools() {
		served[tool.Name] = true
		// The configuration catalog includes the workflows that use a
		// verified human turn. Runtime discovery is tested separately.
		listed[tool.Name] = true
	}
	// What the bot knows of internal groups comes with a staff chat too.
	for _, tool := range internalGroupMCPTools() {
		served[tool.Name] = true
		listed[tool.Name] = false
	}
	// So do the tools that train the vault of notes, for whoever may.
	for _, tool := range secondBrainTools(true) {
		served[tool.Name] = true
		listed[tool.Name] = false
	}
	// So does the button of the Messages page, for whoever may press it.
	served[agents.ToolMessageCustomer], listed[agents.ToolMessageCustomer] = true, false
	// So do the pages of the app and its agents, for whoever may use them. The
	// in-app chat serves its own of the first three (appChatTools).
	for _, name := range agents.StaffAppTools {
		served[name], listed[name] = true, false
	}
	// Task tools are served on a task run. Those every task run gets are
	// hidden from configuration; the others are ticked on the agent.
	auto := agents.Agent{OwnerUserID: "fixture", Options: agents.Options{Delegates: []string{"fixture"}}}.TaskTools()
	for _, spec := range agenttask.Specs() {
		served[spec.Name] = true
		listed[spec.Name] = !slices.Contains(auto, spec.Name)
	}
	names := make([]string, 0, len(served))
	for name := range served {
		names = append(names, name)
		info, ok := agents.LookupTool(name)
		if !ok {
			t.Errorf("MCP tool %s is missing from the agents catalog", name)
			continue
		}
		// The playbook reader is hidden from manual agent configuration but its
		// static schema remains discoverable to Langflow before a signed turn.
		if info.Hidden == listed[name] && name != agents.ToolReadAgentPlaybook {
			t.Errorf("catalog hidden=%t for %s, but the server lists it=%t", info.Hidden, name, listed[name])
		}
	}
	sort.Strings(names)
	catalog := make([]string, 0, len(names))
	for _, tool := range agents.Catalog() {
		catalog = append(catalog, tool.Name)
	}
	sort.Strings(catalog)
	if strings.Join(catalog, ",") != strings.Join(names, ",") {
		t.Errorf("catalog %v, server %v", catalog, names)
	}
}

func TestERPMCPAgentToolAllowlist(t *testing.T) {
	_, calls := setupWarehouseFixture(t)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	router.POST("/api/v1/tenants/:tenantId/erp/query", ERPQuery)
	signed := func(agentKey string, tools []string, dryRun bool) string {
		token, err := engine.SignPermissionToken(engine.GroupPermissionContext{
			TenantID: stockFixtureTenant, AgentType: "private", ZaloUserID: "fixture-zalo",
			AgentKey: agentKey, AgentTools: tools, DryRun: dryRun,
			Groups: []engine.GroupPermission{{GroupID: "private_bot", Resources: []engine.ResourcePermission{
				{Resource: "inventory", IsEnabled: true, ScopeType: "all", ProductGroups: []string{"mũ"}, Brands: []string{"bulldog"}},
			}}},
		}, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	request := func(permission, body string) string {
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", "fixture-agent-token")
		req.Header.Set("X-Permission-Token", permission)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("status %d: %s", res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	listNames := func(permission string) []string {
		var data struct {
			Result struct {
				Tools []struct{ Name string }
			}
		}
		body := request(permission, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		if err := json.Unmarshal([]byte(body), &data); err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(data.Result.Tools))
		for _, tool := range data.Result.Tools {
			names = append(names, tool.Name)
		}
		sort.Strings(names)
		return names
	}
	const sku = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"inventory_by_sku","arguments":{"sku":"SP457996"}}}`
	const line = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"inventory_by_line","arguments":{"line_name":"Bulldog DOGO"}}}`
	const cart = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"order_cart_update","arguments":{}}}`

	stock := signed("kho", []string{"inventory_by_sku", "order_cart_update"}, false)
	if got := listNames(stock); strings.Join(got, ",") != "inventory_by_sku,order_cart_update" {
		t.Errorf("agent tool list = %v", got)
	}
	before := calls.Load()
	if body := request(stock, sku); !strings.Contains(body, `\"ton_kho\":32`) {
		t.Errorf("allowed tool failed: %s", body)
	}
	if body := request(stock, line); !strings.Contains(body, "tool_not_allowed") || !strings.Contains(body, `"isError":true`) {
		t.Errorf("tool outside the agent ran: %s", body)
	}
	if got := calls.Load() - before; got != 1 {
		t.Errorf("warehouse requests = %d, want 1 (the refused call must not reach the ERP)", got)
	}
	raw := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+stockFixtureTenant+"/erp/query",
		strings.NewReader(`{"resource":"inventory","search":"SP457996","tool":"inventory_by_sku"}`))
	raw.Header.Set("Content-Type", "application/json")
	raw.Header.Set("X-Agent-Token", "fixture-agent-token")
	raw.Header.Set("X-Permission-Token", stock)
	rawResponse := httptest.NewRecorder()
	router.ServeHTTP(rawResponse, raw)
	if rawResponse.Code != http.StatusForbidden || !strings.Contains(rawResponse.Body.String(), "tool_not_allowed") {
		t.Fatalf("direct ERP query bypassed specialist scope: %d %s", rawResponse.Code, rawResponse.Body.String())
	}
	if got := calls.Load() - before; got != 1 {
		t.Errorf("direct ERP query reached the warehouse: %d total requests, want 1", got)
	}

	dry := signed("kho", []string{"inventory_by_sku", "order_cart_update"}, true)
	if got := listNames(dry); strings.Join(got, ",") != "inventory_by_sku" {
		t.Errorf("dry-run tool list = %v", got)
	}
	if body := request(dry, cart); !strings.Contains(body, "dry_run") {
		t.Errorf("dry run called a write tool: %s", body)
	}

	// No agent in the token: all visible tools for this tenant. The fixture
	// has no CDP source, image index, managed KiotViet customer or shipping
	// page. Sales mission tools need an agent and a customer with a mission.
	legacy := listNames(signed("", nil, false))
	var wantLegacy []string
	for _, tool := range agents.Catalog() {
		if tool.Group == agents.ToolGroupInternalWork {
			continue // Requires a signed, verified Personal Zalo staff turn.
		}
		if tool.Group == agents.ToolGroupTeamwork || tool.TasksOnly {
			continue // Requires a signed run of an agent task.
		}
		if tool.Name == agents.ToolEmailCustomer || tool.Name == agents.ToolSearchDrive || tool.Name == agents.ToolSearchLaw {
			continue // Requires a verified staff turn of an agent it is ticked on.
		}
		if !tool.Hidden && tool.Name != agents.ToolB2BPromotions && tool.Name != agents.ToolSearchProductByImage && tool.Name != agents.ToolLookupShipment &&
			!isShipmentStaffTool(tool.Name) && tool.Name != agents.ToolReconcileKiotVietInvoices && !isCustomerDebtTool(tool.Name) && !isOrderApprovalTool(tool.Name) && tool.Group != agents.ToolGroupReconciliation && tool.Group != agents.ToolGroupSales {
			wantLegacy = append(wantLegacy, tool.Name)
		}
	}
	sort.Strings(wantLegacy)
	if strings.Join(legacy, ",") != strings.Join(wantLegacy, ",") {
		t.Errorf("legacy tools = %v, want %v", legacy, wantLegacy)
	}
	wantDiscovery := append(append([]string{}, wantLegacy...), agents.ToolLookupCustomerDebt, agents.ToolDraftDebtReminder,
		agents.ToolDraftOrderApprove, agents.ToolDraftOrderUnapprove, agents.ToolReadAgentPlaybook)
	// The staff tier discovers the memory tools' schema; a call needs a
	// verified staff turn.
	wantDiscovery = append(wantDiscovery, agents.MemoryTools...)
	sort.Strings(wantDiscovery)
	if got := listNames(""); strings.Join(got, ",") != strings.Join(wantDiscovery, ",") {
		t.Errorf("tool list for discovery without a permission token = %v, want %v", got, wantDiscovery)
	}
	// An agent with no tools gets none, not all.
	if got := listNames(signed("rong", nil, false)); len(got) != 0 {
		t.Errorf("tool list for an agent without tools = %v", got)
	}
	// Invalid or mismatched tokens cannot fall back to an unscoped tool list
	// or run any tool.
	other, _ := engine.SignPermissionToken(engine.GroupPermissionContext{
		TenantID: "other-tenant", AgentType: "private", AgentKey: "kho", AgentTools: []string{"inventory_by_sku"},
	}, stockFixtureSigningKey)
	const search = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"tài liệu"}}}`
	for name, token := range map[string]string{"foreign tenant": other, "malformed": "invalid-token"} {
		t.Run(name, func(t *testing.T) {
			if got := listNames(token); len(got) != 0 {
				t.Errorf("unverified token exposed tools: %v", got)
			}
			if body := request(token, search); !strings.Contains(body, "forbidden_token") ||
				!strings.Contains(body, `"isError":true`) {
				t.Errorf("unverified token could search knowledge: %s", body)
			}
		})
	}
}

// Long-term memory is a capability of a verified staff turn: the tools are
// listed and served only when the signed token names the staff member, and a
// customer turn never sees them, whatever tools the agent carries.
func TestERPMCPMemoryToolsNeedStaffIdentity(t *testing.T) {
	setupWarehouseFixture(t)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	sign := func(p engine.GroupPermissionContext) string {
		p.TenantID, p.AgentType = stockFixtureTenant, "private"
		token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	request := func(permission, body string) string {
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", "fixture-agent-token")
		req.Header.Set("X-Permission-Token", permission)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Body.String()
	}
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	remember := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"remember","arguments":{"content":"Chị Thuần S084 không thích bị nhắc nợ lúc 9h"}}}`

	// ApplyTo gives a staff turn the memory tools, whatever the agent.
	staff := engine.GroupPermissionContext{AgentType: "private", StaffID: "staff-1", ZaloUserID: "z1"}
	agents.Selection{Agent: agents.Agent{Key: "noi-bo", Tools: []string{"inventory_by_sku"}, Options: agents.Options{InlineGuides: true}}}.ApplyTo(&staff)
	for _, tool := range agents.MemoryTools {
		if !slices.Contains(staff.AgentTools, tool) {
			t.Fatalf("staff grant lacks %s: %v", tool, staff.AgentTools)
		}
	}
	if body := request(sign(staff), list); !strings.Contains(body, `"remember"`) || !strings.Contains(body, `"recall_memory"`) {
		t.Errorf("staff turn does not list the memory tools: %s", body)
	}

	// An Internbot answering staff in their own chat keeps its permission mode
	// (no staff identity for the ERP), but remembers what they teach.
	internbot := engine.GroupPermissionContext{AgentType: "private", Simulate: true, MemoryStaff: &engine.MemoryStaff{StaffID: "staff-1"}}
	agents.Selection{Agent: agents.Agent{Key: "noi-bo", Tools: []string{"inventory_by_sku"}, Options: agents.Options{InlineGuides: true}}}.ApplyTo(&internbot)
	if body := request(sign(internbot), list); !strings.Contains(body, `"remember"`) || !strings.Contains(body, `"forget_memory"`) {
		t.Errorf("staff turn on an Internbot does not list the memory tools: %s", body)
	}

	// The same tools signed without a staff member: not listed, not served.
	anonymous := staff
	anonymous.StaffID = ""
	if body := request(sign(anonymous), list); strings.Contains(body, `"remember"`) {
		t.Errorf("turn without staff identity lists the memory tools: %s", body)
	}
	if body := request(sign(anonymous), remember); !strings.Contains(body, "no_staff_identity") || !strings.Contains(body, `"isError":true`) {
		t.Errorf("remember ran without a staff identity: %s", body)
	}

	// A customer turn never gets them from ApplyTo.
	customer := engine.GroupPermissionContext{AgentType: "public", StaffID: "staff-1", MemoryStaff: &engine.MemoryStaff{StaffID: "staff-1"}}
	agents.Selection{Agent: agents.Agent{Key: "khach", Tools: []string{"inventory_by_sku"}}}.ApplyTo(&customer)
	if slices.ContainsFunc(customer.AgentTools, agents.IsMemoryTool) {
		t.Errorf("customer grant has memory tools: %v", customer.AgentTools)
	}
}

// The tools that run a member's personal assistants come only with a turn
// signed for it, in the member's own chat: every other turn, discovery
// included, lists what it listed before they existed.
func TestERPMCPAssistantToolsNeedTheirGrant(t *testing.T) {
	setupWarehouseFixture(t)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	request := func(p *engine.GroupPermissionContext, body string) string {
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+stockFixtureTenant, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", "fixture-agent-token")
		if p != nil {
			token, err := engine.SignPermissionToken(*p, stockFixtureSigningKey)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Permission-Token", token)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Body.String()
	}
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"my_assistants","arguments":{}}}`
	turn := func(change func(*engine.GroupPermissionContext)) *engine.GroupPermissionContext {
		p := engine.GroupPermissionContext{TenantID: stockFixtureTenant, AgentType: agents.TierPrivate, StaffID: "staff-1", StaffUserID: "user-1", ZaloUserID: "z1"}
		if change != nil {
			change(&p)
		}
		agents.Selection{Agent: agents.Agent{Key: "noi-bo", Tools: []string{"inventory_by_sku"}, Options: agents.Options{InlineGuides: true}}}.ApplyTo(&p)
		return &p
	}
	grant := &engine.AssistantsGrant{UserID: "user-1", TurnID: "turn-1"}

	granted := turn(func(p *engine.GroupPermissionContext) { p.Assistants = grant })
	// Internbot simulates what the turn does for customers, not this.
	internbot := turn(func(p *engine.GroupPermissionContext) { p.Assistants, p.Simulate = grant, true })
	for _, p := range []*engine.GroupPermissionContext{granted, internbot} {
		if got := request(p, list); !strings.Contains(got, `"my_assistants"`) || !strings.Contains(got, `"save_my_assistant"`) || !strings.Contains(got, `"my_assistant_work"`) {
			t.Errorf("simulate %v: granted turn lists %s", p.Simulate, got)
		}
	}
	plain := turn(nil)
	if slices.ContainsFunc(plain.AgentTools, agents.IsAssistantTool) {
		t.Errorf("a turn without the grant is signed %v", plain.AgentTools)
	}
	without := granted.AgentTools[:len(granted.AgentTools)-len(agents.AssistantTools)]
	if !slices.Equal(without, plain.AgentTools) {
		t.Errorf("the grant changed the other tools: %v, want %v", without, plain.AgentTools)
	}

	refused := map[string]*engine.GroupPermissionContext{
		"no permission token":            nil,
		"no grant":                       plain,
		"tools signed without the grant": turn(nil),
		"customer":                       turn(func(p *engine.GroupPermissionContext) { p.Assistants, p.AgentType = grant, agents.TierPublic }),
		"group":                          turn(func(p *engine.GroupPermissionContext) { p.Assistants, p.GroupChat = grant, true }),
		"dry run":                        turn(func(p *engine.GroupPermissionContext) { p.Assistants, p.DryRun = grant, true }),
		"task run":                       turn(func(p *engine.GroupPermissionContext) { p.Assistants, p.AgentTaskID = grant, "task-1" }),
	}
	refused["tools signed without the grant"].AgentTools = append(slices.Clone(plain.AgentTools), agents.AssistantTools...)
	for name, p := range refused {
		if got := request(p, list); strings.Contains(got, "my_assistant") {
			t.Errorf("%s: listed in %s", name, got)
		}
		if got := request(p, call); !strings.Contains(got, `"isError":true`) {
			t.Errorf("%s: served %s", name, got)
		}
	}
}
