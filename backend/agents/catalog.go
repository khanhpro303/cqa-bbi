// Package agents runs the chatbot as specialist agents behind a coordinator
// ("Bộ điều phối"). A channel points at a team; the team holds the agents
// that answer through it. Each agent has its own prompt, model, MCP tools and
// knowledge. Who is chatting still decides the security tier (public or
// private) and the data scope, which stay in the signed permission token: an
// agent only narrows the tools its tier already has.
package agents

import (
	"slices"
	"sort"
)

// Tool groups shown in the configuration UI.
const (
	ToolGroupProducts       = "products"
	ToolGroupOrders         = "orders"
	ToolGroupDebt           = "debt"
	ToolGroupCustomers      = "customers"
	ToolGroupKiotViet       = "kiotviet"
	ToolGroupKnowledge      = "knowledge"
	ToolGroupComplaints     = "complaints"
	ToolGroupReconciliation = "reconciliation"
	ToolGroupSales          = "sales"
	ToolGroupInternalWork   = "internal_work"
)

// ToolInfo describes one MCP tool of /mcp/erp/:tenantId for agent settings.
// Writes marks tools that change data or message the customer; a dry-run
// turn (the test console) may not call them.
type ToolInfo struct {
	Name   string   `json:"name"`
	Group  string   `json:"group"`
	Tiers  []string `json:"tiers"`
	Writes bool     `json:"writes"`
	// Hidden tools still answer but are not offered for new agents.
	Hidden bool `json:"hidden,omitempty"`
}

var bothTiers = []string{TierPublic, TierPrivate}

// toolCatalog lists every tool the ERP MCP server serves. A test in
// api/handlers keeps it in step with the server's tool list.
var toolCatalog = []ToolInfo{
	{Name: "search_products", Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: ToolSearchProductByImage, Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "search_product_variants", Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "inventory_by_sku", Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "inventory_by_line", Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "lookup_incoming_stock", Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "lookup_b2b_promotions", Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "find_customer", Group: ToolGroupCustomers, Tiers: bothTiers},
	{Name: "lookup_order", Group: ToolGroupOrders, Tiers: bothTiers},
	{Name: ToolLookupDelivery, Group: ToolGroupOrders, Tiers: bothTiers},
	{Name: ToolLookupShipment, Group: ToolGroupOrders, Tiers: bothTiers},
	{Name: ToolLookupPaymentAccount, Group: ToolGroupOrders, Tiers: bothTiers},
	{Name: "lookup_debt", Group: ToolGroupDebt, Tiers: bothTiers},
	{Name: ToolLookupCustomerDebt, Group: ToolGroupDebt, Tiers: bothTiers},
	{Name: ToolDraftDebtReminder, Group: ToolGroupDebt, Tiers: []string{TierPrivate}},
	{Name: "order_cart_update", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "order_cart_view", Group: ToolGroupOrders, Tiers: bothTiers},
	{Name: "order_cart_checkout", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "order_cart_clear", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "draft_order_create", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true, Hidden: true},
	{Name: "draft_order_update", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: "draft_order_cancel", Group: ToolGroupOrders, Tiers: bothTiers, Writes: true},
	{Name: ToolDraftOrderApprove, Group: ToolGroupOrders, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolDraftOrderUnapprove, Group: ToolGroupOrders, Tiers: []string{TierPrivate}, Writes: true},
	{Name: "search_knowledge", Group: ToolGroupKnowledge, Tiers: bothTiers},
	{Name: ToolReadAgentPlaybook, Group: ToolGroupKnowledge, Tiers: bothTiers, Hidden: true},
	{Name: "complaint_record", Group: ToolGroupComplaints, Tiers: bothTiers, Writes: true},
	{Name: "recommend_products", Group: ToolGroupProducts, Tiers: bothTiers},
	{Name: "customer_purchase_history", Group: ToolGroupOrders, Tiers: bothTiers},
	// Staff/all agents may be reused by a public channel. The live MCP scope,
	// rather than the editable agent audience, enforces verified customer-only use.
	{Name: "lookup_reconciliation_summary", Group: ToolGroupReconciliation, Tiers: bothTiers},
	{Name: "send_reconciliation_statement", Group: ToolGroupReconciliation, Tiers: bothTiers, Writes: true},
	{Name: ToolReconcileKiotVietInvoices, Group: ToolGroupKiotViet, Tiers: bothTiers},
	// Sales missions (package salesmissions): listed only on a verified
	// customer turn whose mã KH has a mission, whatever the agent audience.
	{Name: ToolSalesMissionOffer, Group: ToolGroupSales, Tiers: bothTiers, Writes: true},
	{Name: ToolSalesMissionClose, Group: ToolGroupSales, Tiers: bothTiers, Writes: true},
	{Name: ToolSalesMissionAsk, Group: ToolGroupSales, Tiers: bothTiers, Writes: true},
	{Name: ToolInternalWorkFind, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}},
	{Name: ToolInternalWorkPlan, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolInternalWorkCommit, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolInternalWorkProgress, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true},
	{Name: ToolInternalWorkReminder, Group: ToolGroupInternalWork, Tiers: []string{TierPrivate}, Writes: true},
}

// Tool names the prompt composer and the worker look for.
const (
	ToolComplaintRecord           = "complaint_record"
	ToolLookupOrder               = "lookup_order"
	ToolLookupDelivery            = "lookup_delivery"        // Cloudify delivery lists (bảng kê giao hàng)
	ToolLookupShipment            = "lookup_shipment"        // carrier shipments and their journey (package dropship)
	ToolLookupPaymentAccount      = "lookup_payment_account" // company bank account for transfers
	ToolLookupDebt                = "lookup_debt"
	ToolLookupCustomerDebt        = "lookup_customer_debt"
	ToolDraftDebtReminder         = "draft_debt_reminder"
	ToolDraftOrderApprove         = "draft_order_approve"
	ToolDraftOrderUnapprove       = "draft_order_unapprove"
	ToolB2BPromotions             = "lookup_b2b_promotions"
	ToolSearchProductByImage      = "search_product_by_image"
	ToolReadAgentPlaybook         = "read_agent_playbook"
	ToolReconcileKiotVietInvoices = "reconcile_kiotviet_invoices"
	// Product recommendations (package recommend).
	ToolRecommendProducts = "recommend_products"
	ToolPurchaseHistory   = "customer_purchase_history"
	toolCartPrefix        = "order_cart_"
	// Sales missions (package salesmissions).
	ToolSalesMissionOffer    = "sales_mission_offer"
	ToolSalesMissionClose    = "sales_mission_close"
	ToolSalesMissionAsk      = "sales_mission_ask_manager"
	ToolInternalWorkFind     = "internal_work_find"
	ToolInternalWorkPlan     = "internal_work_plan"
	ToolInternalWorkCommit   = "internal_work_commit"
	ToolInternalWorkProgress = "internal_work_progress"
	ToolInternalWorkReminder = "internal_work_reminder"
)

// SalesRequiredTools are ticked on every sales agent and on no other agent.
var SalesRequiredTools = []string{ToolSalesMissionAsk, ToolSalesMissionClose, ToolSalesMissionOffer}

// Catalog returns a copy of the tool catalog.
func Catalog() []ToolInfo {
	out := make([]ToolInfo, len(toolCatalog))
	for i, t := range toolCatalog {
		t.Tiers = append([]string(nil), t.Tiers...)
		out[i] = t
	}
	return out
}

// LookupTool returns the catalog entry for name.
func LookupTool(name string) (ToolInfo, bool) {
	for _, t := range toolCatalog {
		if t.Name == name {
			return t, true
		}
	}
	return ToolInfo{}, false
}

// ToolResultShareable reports whether a run log may keep name's result: a
// tool the catalog offers to customers (public tier) answers with data a
// customer may see. Staff-only tools, and tools outside the catalog (SePay
// lookups, reports), keep only their name, arguments and status there.
func ToolResultShareable(name string) bool {
	t, ok := LookupTool(name)
	return ok && slices.Contains(t.Tiers, TierPublic)
}

// ToolWrites reports whether name changes data or messages the customer.
// Unknown names count as writes so a dry run never calls them.
func ToolWrites(name string) bool {
	t, ok := LookupTool(name)
	return !ok || t.Writes
}

// AllToolNames is the shared legacy toolset for both bot tiers. It
// includes hidden tools and excludes tools reserved for a role or sales agents.
func AllToolNames() []string {
	names := make([]string, 0, len(toolCatalog))
	for _, t := range toolCatalog {
		if t.Name == ToolReadAgentPlaybook || t.Group == ToolGroupSales || t.Group == ToolGroupInternalWork || !toolServesTier(t, TierPublic) || !toolServesTier(t, TierPrivate) {
			continue
		}
		names = append(names, t.Name)
	}
	sort.Strings(names)
	return names
}

func toolServesTier(t ToolInfo, tier string) bool {
	for _, v := range t.Tiers {
		if v == tier {
			return true
		}
	}
	return false
}
