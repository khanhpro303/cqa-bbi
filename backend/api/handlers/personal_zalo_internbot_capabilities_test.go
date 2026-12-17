package handlers

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/promotions"
)

// withoutTenantPrompts makes tool descriptions use the default prompts:
// these tests read tool names only.
func withoutTenantPrompts(t *testing.T) {
	saved := db.DB
	db.DB = nil
	t.Cleanup(func() { db.DB = saved })
}

func internbotTestSettings(erpOn bool) map[string]models.AppSetting {
	s := map[string]models.AppSetting{"chatbot_active": {ValuePlain: "true"}}
	if erpOn {
		s["erp_integration_active"] = models.AppSetting{ValuePlain: "true"}
		s["ai_agent_erp_token_public"] = models.AppSetting{ValuePlain: "public-token"}
	}
	return s
}

func internbotTestFlow() engine.LangflowConfig {
	return engine.LangflowConfig{
		APIURL: "https://lf.example", APIKey: "key", FlowID: "staff-flow", PublicFlowID: "customer-flow",
		APIURLSource: engine.LangflowSourceTenant, APIKeySource: engine.LangflowSourceTenant,
		FlowIDSource: engine.LangflowSourceTenant, PublicFlowIDSource: engine.LangflowSourceTenant,
	}
}

func internbotAgentPlan(members ...agents.Agent) agents.Plan {
	return agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Agent: members[0], Candidates: members}}
}

func TestInternbotCapabilitiesLegacy(t *testing.T) {
	withoutTenantPrompts(t)
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), internbotTestFlow(), agents.Plan{Mode: agents.ModeLegacy}, true)
	if got.AgentsEnabled {
		t.Fatal("agents reported on in legacy mode")
	}
	if got.Guest.Status != internbotReady || !reflect.DeepEqual(got.Guest.Tools, []string{"search_knowledge"}) {
		t.Fatalf("guest = %+v, want documents only", got.Guest)
	}
	// The HTTP capability handler applies the workspace's bot policy after
	// this calculation of tools supported by the verified flow.
	wantVerified := []string{
		agents.ToolSearchProductByImage, agents.ToolLookupCustomerDebt,
		"search_products", "search_product_variants", "inventory_by_sku", "inventory_by_line",
		engine.ToolLookupIncomingStock,
		"find_customer", "lookup_order", "lookup_debt", "search_knowledge",
		"recommend_products", "customer_purchase_history", "lookup_delivery", agents.ToolLookupPaymentAccount,
	}
	wantVerified = append(wantVerified, "order_cart_update", "order_cart_view",
		"order_cart_checkout", "order_cart_clear", "draft_order_update")
	if got.Verified.Status != internbotReady || !reflect.DeepEqual(got.Verified.Tools, wantVerified) {
		t.Fatalf("verified = %+v, want %v", got.Verified, wantVerified)
	}
	// A CRM group chat never gets customer or debt lookups, in Chatbot or
	// Internbot (preparePersonalZaloDirectGrant).
	wantGroup := slices.DeleteFunc(slices.Clone(wantVerified), func(name string) bool {
		return name == "find_customer" || name == "lookup_debt" || name == agents.ToolLookupCustomerDebt
	})
	if got.CRMGroup.Status != internbotReady || !reflect.DeepEqual(got.CRMGroup.Tools, wantGroup) {
		t.Fatalf("crm group = %+v, want %v", got.CRMGroup, wantGroup)
	}
	blocked := map[string]string{}
	for _, b := range got.Blocked {
		blocked[b.Name] = b.Reason
	}
	if blocked["draft_order_cancel"] != internbotBlockedPersonal {
		t.Errorf("cancel order blocked reason = %q, want %q", blocked["draft_order_cancel"], internbotBlockedPersonal)
	}
	// Complaints are simulated: the would-be record goes to the supervisor group.
	if _, ok := blocked["complaint_record"]; ok || !reflect.DeepEqual(got.Simulated, []string{"complaint_record"}) {
		t.Errorf("simulated = %v, complaint_record blocked = %q", got.Simulated, blocked["complaint_record"])
	}
}

func TestInternbotCapabilitiesComplaintsOff(t *testing.T) {
	withoutTenantPrompts(t)
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), internbotTestFlow(), agents.Plan{Mode: agents.ModeLegacy}, false)
	if len(got.Simulated) != 0 {
		t.Errorf("simulated = %v with complaints off", got.Simulated)
	}
	found := false
	for _, b := range got.Blocked {
		if b.Name == "complaint_record" {
			found = b.Reason == internbotBlockedComplaintsOff
		}
	}
	if !found {
		t.Errorf("complaint_record not blocked as complaints_off: %+v", got.Blocked)
	}
}

// Every public tool is usable by Internbot for a verified customer or
// listed as blocked. Staff tools belong to a different bot tier.
func TestInternbotCapabilitiesCoverEveryCatalogTool(t *testing.T) {
	withoutTenantPrompts(t)
	previous := promotionService
	promotionService = promotions.New(nil, promotions.NewCDPSource("host=fixture.invalid")).ForTenant("tenant")
	t.Cleanup(func() { promotionService = previous })
	previousShipments := shipmentToolVisible
	shipmentToolVisible = func(string) bool { return true }
	t.Cleanup(func() { shipmentToolVisible = previousShipments })
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), internbotTestFlow(), agents.Plan{Mode: agents.ModeLegacy}, true)
	seen := map[string]bool{}
	for _, name := range append(slices.Clone(got.Verified.Tools), got.CRMGroup.Tools...) {
		seen[name] = true
	}
	for _, name := range got.Simulated {
		seen[name] = true
	}
	for _, b := range got.Blocked {
		if seen[b.Name] {
			t.Errorf("%s is both usable and blocked", b.Name)
		}
		seen[b.Name] = true
	}
	for _, tool := range agents.Catalog() {
		if !tool.Hidden && slices.Contains(tool.Tiers, agents.TierPublic) && !seen[tool.Name] {
			t.Errorf("catalog tool %s is missing from the Internbot capabilities", tool.Name)
		}
	}
}

func TestInternbotCapabilitiesERPOff(t *testing.T) {
	withoutTenantPrompts(t)
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(false), internbotTestFlow(), agents.Plan{Mode: agents.ModeLegacy}, true)
	if got.Verified.Status != internbotERPOff || !reflect.DeepEqual(got.Verified.Tools, []string{"search_knowledge"}) {
		t.Fatalf("verified = %+v, want documents only with erp_off", got.Verified)
	}
}

func TestInternbotCapabilitiesUnconfiguredFlows(t *testing.T) {
	withoutTenantPrompts(t)
	flow := internbotTestFlow()
	flow.PublicFlowID = ""
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), flow, agents.Plan{Mode: agents.ModeLegacy}, true)
	if got.Guest.Status != internbotKnowledgeNotSet || len(got.Guest.Tools) != 0 {
		t.Errorf("guest = %+v, want knowledge_not_configured", got.Guest)
	}
	if got.Verified.Status != internbotFlowNotSet || len(got.Verified.Tools) != 0 {
		t.Errorf("verified = %+v, want flow_not_configured", got.Verified)
	}
}

func TestInternbotCapabilitiesChatbotOff(t *testing.T) {
	withoutTenantPrompts(t)
	settings := internbotTestSettings(true)
	settings["chatbot_active"] = models.AppSetting{ValuePlain: "false"}
	got := internbotCapabilitiesFor("tenant", settings, internbotTestFlow(), agents.Plan{Mode: agents.ModeLegacy}, true)
	if got.Guest.Status != internbotChatbotOff || got.Verified.Status != internbotChatbotOff || len(got.Verified.Tools) != 0 {
		t.Fatalf("got %+v, want everything off", got)
	}
}

func TestInternbotCapabilitiesFollowAgentTools(t *testing.T) {
	withoutTenantPrompts(t)
	sales := agents.Agent{Key: "sales", Name: "Bán hàng", Tools: []string{"search_products", "order_cart_update", "complaint_record"}}
	docs := agents.Agent{Key: "docs", Name: "Tư vấn", Tools: []string{"search_knowledge", "lookup_order"}}
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), internbotTestFlow(), internbotAgentPlan(sales, docs), true)
	if !got.AgentsEnabled {
		t.Fatal("agents reported off")
	}
	if want := []string{"search_products", "lookup_order", "search_knowledge", "order_cart_update"}; !reflect.DeepEqual(got.Verified.Tools, want) {
		t.Errorf("verified tools = %v, want %v", got.Verified.Tools, want)
	}
	if !reflect.DeepEqual(got.Simulated, []string{"complaint_record"}) {
		t.Errorf("simulated = %v, want the sales agent's complaint_record", got.Simulated)
	}
	if want := []string{"Bán hàng", "Tư vấn"}; !reflect.DeepEqual(got.Verified.Agents, want) {
		t.Errorf("verified agents = %v, want %v", got.Verified.Agents, want)
	}
	// Guests are answered only by agents that read documents.
	if !reflect.DeepEqual(got.Guest.Tools, []string{"search_knowledge"}) || !reflect.DeepEqual(got.Guest.Agents, []string{"Tư vấn"}) {
		t.Errorf("guest = %+v, want the document agent only", got.Guest)
	}
}

func TestInternbotCapabilitiesAgentsWithoutDocuments(t *testing.T) {
	withoutTenantPrompts(t)
	sales := agents.Agent{Key: "sales", Name: "Bán hàng", Tools: []string{"search_products"}}
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), internbotTestFlow(), internbotAgentPlan(sales), true)
	if got.Guest.Status != internbotNoDocumentAgent || len(got.Guest.Tools) != 0 {
		t.Errorf("guest = %+v, want no_document_agent", got.Guest)
	}
	if !reflect.DeepEqual(got.Verified.Tools, []string{"search_products"}) {
		t.Errorf("verified tools = %v", got.Verified.Tools)
	}
	// No agent records complaints: they are handed to the supervisor group.
	if len(got.Simulated) != 0 {
		t.Errorf("simulated = %v, want none", got.Simulated)
	}
}

func TestInternbotCapabilitiesSilentTeam(t *testing.T) {
	withoutTenantPrompts(t)
	got := internbotCapabilitiesFor("tenant", internbotTestSettings(true), internbotTestFlow(), agents.Plan{Mode: agents.ModeSilent}, true)
	if got.Guest.Status != internbotNoAgent || got.Verified.Status != internbotNoAgent {
		t.Fatalf("got %+v, want no_agent for both", got)
	}
}

// The MCP server refuses the tools the settings screen lists as blocked on
// Personal Zalo, whichever agent answers.
func TestPersonalZaloTurnRefusesOrderTools(t *testing.T) {
	withoutTenantPrompts(t)
	p := engine.GroupPermissionContext{TenantID: "tenant", AgentType: "public", PersonalZalo: true}
	turn := mcpTurn{permissions: &p}
	for _, tool := range erpMCPListedTools("tenant", "public", false, false) {
		refusal := turn.refuse(tool.Name)
		if personalZaloRefusedTool(tool.Name) != strings.Contains(refusal, "forbidden_scope") {
			t.Errorf("%s: refused=%t, refusal %q", tool.Name, personalZaloRefusedTool(tool.Name), refusal)
		}
	}
	oa := mcpTurn{permissions: &engine.GroupPermissionContext{TenantID: "tenant", AgentType: "public"}}
	if refusal := oa.refuse("order_cart_update"); refusal != "" {
		t.Errorf("Zalo OA cart refused: %s", refusal)
	}
}
