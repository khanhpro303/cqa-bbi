package handlers

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// What an Internbot draft may look up, for the channel settings screen. The
// lists come from the same functions the chat turn and the ERP MCP server
// use (erpMCPListedTools, mcpTurn.filter, personalZaloRefusedTool,
// personalZaloERPAgentToken, agents.PlanTurn), so the screen cannot promise
// a tool the bot is refused, or hide one it has.

// Audience status values.
const (
	internbotReady               = "ready"
	internbotChatbotOff          = "chatbot_off"
	internbotNoAgent             = "no_agent"
	internbotNoDocumentAgent     = "no_document_agent"
	internbotKnowledgeNotSet     = "knowledge_not_configured"
	internbotFlowNotSet          = "flow_not_configured"
	internbotERPOff              = "erp_off"
	internbotBlockedPersonal     = "personal_zalo"
	internbotBlockedEscalates    = "internbot_escalates"
	internbotBlockedLiveCustomer = "live_customer_only"
	// internbotBlockedComplaintsOff: the channel's complaint handling is off.
	internbotBlockedComplaintsOff = "complaints_off"
	// internbotBlockedSalesMission: Internbot only tries a sales mission's
	// prices (nothing recorded, no deal closed); live negotiation is the
	// chatbot's.
	internbotBlockedSalesMission = "sales_mission"
	internbotAgentType            = "public"
)

type internbotAudience struct {
	Status string   `json:"status"`
	Tools  []string `json:"tools"`
	// Agents are the names of the agents that may answer this audience when
	// Agents AI is on; Tools is what any of them may use.
	Agents []string `json:"agents"`
}

type internbotBlockedTool struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type internbotCapabilities struct {
	AgentsEnabled bool              `json:"agents_enabled"`
	Guest         internbotAudience `json:"guest"`
	Verified      internbotAudience `json:"verified"`
	// CRMGroup is a group chat linked to a CRM group with a mã KH: the draft
	// runs the same grant as a verified customer, scoped to the group's mã KH.
	CRMGroup internbotAudience `json:"crm_group"`
	// Simulated are write tools Internbot runs without writing: what they
	// would record goes to the supervisor group with the draft.
	Simulated []string               `json:"simulated"`
	Blocked   []internbotBlockedTool `json:"blocked"`
}

// internbotSimulatedTool reports write tools an Internbot draft runs as a
// simulation (GroupPermissionContext.Simulate, see simulateComplaint): only
// complaint_record, when the channel's complaint handling is on. Without it
// generateInternbotDelivery hands complaints to the supervisor group.
func internbotSimulatedTool(name string) bool {
	return name == agents.ToolComplaintRecord
}

func internbotReadTool(name string) bool {
	return !personalZaloRefusedTool(name) && !internbotSimulatedTool(name)
}

// GetPersonalZaloInternbotCapabilities answers what Internbot can look up on
// this channel, per audience, with today's settings.
func GetPersonalZaloInternbotCapabilities(c *gin.Context) {
	channel, ok := getPersonalZaloImportChannel(c)
	if !ok {
		return
	}
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "internbot_capabilities_unavailable"})
		return
	}
	ctx := c.Request.Context()
	settings, err := loadPersonalZaloChatbotSettings(ctx, channel.TenantID, newPersonalZaloAI(cfg).settingKeys...)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "internbot_capabilities_unavailable"})
		return
	}
	// The customer audiences below are the public tier. Linked staff in a 1:1
	// chat get the Internbot draft as a direct reply with their own internal
	// access, as in Chatbot mode (personal_zalo_internbot_staff.go).
	plan, err := agents.PlanTurn(ctx, channel.TenantID, channel.ID, agents.TierPublic)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "internbot_capabilities_unavailable"})
		return
	}
	capabilities := internbotCapabilitiesFor(channel.TenantID, settings, engine.ResolveTenantLangflowConfig(settings, cfg), plan,
		customercases.EnabledFor(channel.Metadata))
	if hasPromotionSource(channel.TenantID) {
		access, err := loadPromotionBotAccess(ctx, channel.TenantID)
		if err != nil || !access[promotionBotInternbot] {
			disabledTool := func(name string) bool { return name == agents.ToolB2BPromotions }
			capabilities.Verified.Tools = slices.DeleteFunc(capabilities.Verified.Tools, disabledTool)
			capabilities.CRMGroup.Tools = slices.DeleteFunc(capabilities.CRMGroup.Tools, disabledTool)
		}
	}
	catalogAccess, err := catalogimage.LoadBotAccess(ctx, channel.TenantID)
	if err != nil || !catalogimage.Configured(cfg, channel.TenantID) || !catalogAccess[catalogimage.BotModeInternbot] {
		disabledTool := func(name string) bool { return name == agents.ToolSearchProductByImage }
		capabilities.Verified.Tools = slices.DeleteFunc(capabilities.Verified.Tools, disabledTool)
		capabilities.CRMGroup.Tools = slices.DeleteFunc(capabilities.CRMGroup.Tools, disabledTool)
	}
	c.JSON(http.StatusOK, capabilities)
}

// internbotCapabilitiesFor describes Internbot on a channel. complaintsOn is
// the channel's complaint handling switch.
func internbotCapabilitiesFor(tenantID string, settings map[string]models.AppSetting, flow engine.LangflowConfig, plan agents.Plan, complaintsOn bool) internbotCapabilities {
	out := internbotCapabilities{AgentsEnabled: plan.Mode != agents.ModeLegacy, Simulated: []string{}, Blocked: []internbotBlockedTool{}}
	listed := erpMCPListedTools(tenantID, internbotAgentType, false, false)
	simulated := map[string]bool{}
	if complaintsOn && plan.Mode != agents.ModeSilent && personalZaloChatbotMasterEnabled(settings) {
		for _, name := range internbotUsableTools(plan, listed, false, internbotSimulatedTool) {
			simulated[name] = true
			out.Simulated = append(out.Simulated, name)
		}
	}
	// The reconciliation skill uses the live source thread after authorization,
	// so neither tool is available to a standalone Internbot draft.
	for _, tool := range reconciliationMCPTools() {
		out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedLiveCustomer})
	}
	for _, tool := range salesMissionMCPTools() {
		out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedSalesMission})
	}
	for _, tool := range listed {
		switch {
		case isKiotVietReconcileTool(tool):
			out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedLiveCustomer})
		case tool.resource == resourceOrderCancel:
			out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedPersonal})
		case internbotSimulatedTool(tool.Name) && !complaintsOn:
			out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedComplaintsOff})
		case internbotSimulatedTool(tool.Name) && !simulated[tool.Name]:
			out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedEscalates})
		}
	}
	out.Guest = internbotGuestAudience(tenantID, flow, plan)
	out.Verified = internbotVerifiedAudience(tenantID, settings, flow, plan)
	out.CRMGroup = internbotVerifiedAudience(tenantID, settings, flow, plan)
	out.CRMGroup.Tools = internbotCRMGroupTools(out.CRMGroup.Tools, listed)
	if out.CRMGroup.Status == internbotReady {
		orderTools := internbotPreviewOrderTools(plan, listed)
		out.CRMGroup.Tools = append(out.CRMGroup.Tools, orderTools...)
		out.Verified.Tools = append(out.Verified.Tools, orderTools...)
	}
	if !personalZaloChatbotMasterEnabled(settings) {
		out.Guest = internbotAudience{Status: internbotChatbotOff, Tools: []string{}, Agents: out.Guest.Agents}
		out.Verified = internbotAudience{Status: internbotChatbotOff, Tools: []string{}, Agents: out.Verified.Agents}
		out.CRMGroup = internbotAudience{Status: internbotChatbotOff, Tools: []string{}, Agents: out.CRMGroup.Agents}
	}
	return out
}

// internbotCRMGroupTools drops the ERP tools whose resource a CRM group chat
// never gets: preparePersonalZaloDirectGrant keeps only the group resources
// personalZaloGroupChatResource allows, so customer and debt lookups go.
func internbotCRMGroupTools(tools []string, listed []erpMCPTool) []string {
	resources := make(map[string]string, len(listed))
	for _, tool := range listed {
		resources[tool.Name] = tool.resource
	}
	return slices.DeleteFunc(tools, func(name string) bool {
		// Group ERP resources only: complaint and knowledge tools are
		// granted apart from the group's ERP permissions.
		switch resource := resources[name]; resource {
		case "products", "product_variants", "inventory", "orders", "customers", "debt",
			resourceOrderCreate, resourceOrderUpdate, resourceOrderCancel:
			return !personalZaloGroupChatResource(resource)
		}
		return false
	})
}

// Settings are per channel: list tools that a group can use if it is granted
// the corresponding resource, while respecting each candidate's tool list.
func internbotPreviewOrderTools(plan agents.Plan, listed []erpMCPTool) []string {
	var tools []string
	for _, tool := range listed {
		if tool.resource != resourceOrderCreate && tool.resource != resourceOrderUpdate {
			continue
		}
		if plan.Mode == agents.ModeAgent && !slices.ContainsFunc(plan.Selection.Candidates, func(agent agents.Agent) bool {
			return agent.HasTool(tool.Name)
		}) {
			continue
		}
		tools = append(tools, tool.Name)
	}
	return tools
}

// internbotGuestAudience follows the guest draft (engine.RunPersonalZaloGuestDraft):
// a knowledge preview token, no complaint permission, and a dry-run agent scope.
func internbotGuestAudience(tenantID string, flow engine.LangflowConfig, plan agents.Plan) internbotAudience {
	if plan.Mode == agents.ModeSilent {
		return internbotAudience{Status: internbotNoAgent, Tools: []string{}, Agents: []string{}}
	}
	if !plan.KeepGuestCandidates(false) {
		return internbotAudience{Status: internbotNoDocumentAgent, Tools: []string{}, Agents: []string{}}
	}
	if !internbotRunsNative(plan) && !engine.GuestKnowledgeConfigured(flow) {
		return internbotAudience{Status: internbotKnowledgeNotSet, Tools: []string{}, Agents: internbotAgentNames(plan)}
	}
	tools := internbotUsableTools(plan, erpMCPListedTools(tenantID, internbotAgentType, true, false), true, internbotReadTool)
	return internbotAudience{Status: internbotReady, Tools: tools, Agents: internbotAgentNames(plan)}
}

// internbotVerifiedAudience follows the draft of a verified customer's 1:1
// chat and of a CRM group chat, which personalZaloInternbotIdentity both
// gives a public identity (preparePersonalZaloDirectGrant): the ERP token
// when ERP is on, else a knowledge preview token.
func internbotVerifiedAudience(tenantID string, settings map[string]models.AppSetting, flow engine.LangflowConfig, plan agents.Plan) internbotAudience {
	if plan.Mode == agents.ModeSilent {
		return internbotAudience{Status: internbotNoAgent, Tools: []string{}, Agents: []string{}}
	}
	names := internbotAgentNames(plan)
	native := internbotRunsNative(plan)
	if !native && (flow.APIURL == "" || flow.PublicFlowID == "" || canonicalAIFlowID(flow.PublicFlowID) == canonicalAIFlowID(flow.FlowID)) {
		return internbotAudience{Status: internbotFlowNotSet, Tools: []string{}, Agents: names}
	}
	if personalZaloERPAgentToken(settings, internbotAgentType) == "" {
		_, source := flow.FlowFor(internbotAgentType)
		if !native && (source != engine.LangflowSourceTenant || flow.APIKeySource != engine.LangflowSourceTenant) {
			return internbotAudience{Status: internbotERPOff, Tools: []string{}, Agents: names}
		}
		tools := internbotUsableTools(plan, erpMCPListedTools(tenantID, internbotAgentType, true, false), false, internbotReadTool)
		return internbotAudience{Status: internbotERPOff, Tools: tools, Agents: names}
	}
	tools := internbotUsableTools(plan, erpMCPListedTools(tenantID, internbotAgentType, false, false), false, internbotReadTool)
	return internbotAudience{Status: internbotReady, Tools: tools, Agents: names}
}

// internbotUsableTools keeps the listed tools keep accepts that a Personal
// Zalo customer turn may call: through each candidate agent's signed scope
// when agents are on.
func internbotUsableTools(plan agents.Plan, listed []erpMCPTool, dryRun bool, keep func(string) bool) []string {
	scopes := []engine.GroupPermissionContext{{AgentType: internbotAgentType, PersonalZalo: true, DryRun: dryRun}}
	if plan.Mode == agents.ModeAgent {
		scopes = scopes[:0]
		for _, a := range plan.Selection.Candidates {
			sel := plan.Selection
			sel.Agent = a
			p := engine.GroupPermissionContext{AgentType: internbotAgentType, PersonalZalo: true, DryRun: dryRun}
			sel.ApplyTo(&p)
			scopes = append(scopes, p)
		}
	}
	allowed := map[string]bool{}
	for i := range scopes {
		for _, tool := range (mcpTurn{permissions: &scopes[i]}).filter(listed) {
			allowed[tool.Name] = true
		}
	}
	out := []string{}
	for _, tool := range listed {
		if allowed[tool.Name] && keep(tool.Name) {
			out = append(out, tool.Name)
		}
	}
	return out
}

// internbotRunsNative reports whether every agent that may draft runs on the
// native runtime: the drafts then need none of the tenant's Langflow flows.
func internbotRunsNative(plan agents.Plan) bool {
	if plan.Mode != agents.ModeAgent || len(plan.Selection.Candidates) == 0 || !agents.RuntimeAvailable(agents.RuntimeNative) {
		return false
	}
	for _, a := range plan.Selection.Candidates {
		if a.Runtime != agents.RuntimeNative {
			return false
		}
	}
	return true
}

func internbotAgentNames(plan agents.Plan) []string {
	names := []string{}
	if plan.Mode != agents.ModeAgent {
		return names
	}
	for _, a := range plan.Selection.Candidates {
		names = append(names, a.Name)
	}
	return names
}
