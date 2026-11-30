package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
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
	internbotReady            = "ready"
	internbotChatbotOff       = "chatbot_off"
	internbotNoAgent          = "no_agent"
	internbotNoDocumentAgent  = "no_document_agent"
	internbotKnowledgeNotSet  = "knowledge_not_configured"
	internbotFlowNotSet       = "flow_not_configured"
	internbotERPOff           = "erp_off"
	internbotBlockedPersonal  = "personal_zalo"
	internbotBlockedEscalates = "internbot_escalates"
	internbotAgentType        = "public"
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
	CRMGroup internbotAudience      `json:"crm_group"`
	Blocked  []internbotBlockedTool `json:"blocked"`
}

// internbotDraftRefusedTool reports tools an Internbot draft never gets to
// use although the customer's tier has them. Drafts do not record
// complaints: generateInternbotDelivery hands a complaint to the supervisor
// group instead, and personalZaloAI.generate signs no complaint permission
// for a draft (options.draft), so complaint_record is refused.
func internbotDraftRefusedTool(name string) bool {
	return name == agents.ToolComplaintRecord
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
	// Internbot answers customers only (staff are left alone): the public tier.
	plan, err := agents.PlanTurn(ctx, channel.TenantID, channel.ID, agents.TierPublic)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "internbot_capabilities_unavailable"})
		return
	}
	c.JSON(http.StatusOK, internbotCapabilitiesFor(channel.TenantID, settings, engine.ResolveTenantLangflowConfig(settings, cfg), plan))
}

func internbotCapabilitiesFor(tenantID string, settings map[string]models.AppSetting, flow engine.LangflowConfig, plan agents.Plan) internbotCapabilities {
	out := internbotCapabilities{AgentsEnabled: plan.Mode != agents.ModeLegacy, Blocked: []internbotBlockedTool{}}
	for _, tool := range erpMCPListedTools(tenantID, internbotAgentType, false, false) {
		switch {
		case personalZaloRefusedTool(tool.Name):
			out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedPersonal})
		case internbotDraftRefusedTool(tool.Name):
			out.Blocked = append(out.Blocked, internbotBlockedTool{Name: tool.Name, Reason: internbotBlockedEscalates})
		}
	}
	out.Guest = internbotGuestAudience(tenantID, flow, plan)
	out.Verified = internbotVerifiedAudience(tenantID, settings, flow, plan)
	out.CRMGroup = internbotVerifiedAudience(tenantID, settings, flow, plan)
	if !personalZaloChatbotMasterEnabled(settings) {
		out.Guest = internbotAudience{Status: internbotChatbotOff, Tools: []string{}, Agents: out.Guest.Agents}
		out.Verified = internbotAudience{Status: internbotChatbotOff, Tools: []string{}, Agents: out.Verified.Agents}
		out.CRMGroup = internbotAudience{Status: internbotChatbotOff, Tools: []string{}, Agents: out.CRMGroup.Agents}
	}
	return out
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
	if !engine.GuestKnowledgeConfigured(flow) {
		return internbotAudience{Status: internbotKnowledgeNotSet, Tools: []string{}, Agents: internbotAgentNames(plan)}
	}
	tools := internbotUsableTools(plan, erpMCPListedTools(tenantID, internbotAgentType, true, false), true)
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
	if flow.APIURL == "" || flow.PublicFlowID == "" || canonicalAIFlowID(flow.PublicFlowID) == canonicalAIFlowID(flow.FlowID) {
		return internbotAudience{Status: internbotFlowNotSet, Tools: []string{}, Agents: names}
	}
	if personalZaloERPAgentToken(settings, internbotAgentType) == "" {
		_, source := flow.FlowFor(internbotAgentType)
		if source != engine.LangflowSourceTenant || flow.APIKeySource != engine.LangflowSourceTenant {
			return internbotAudience{Status: internbotERPOff, Tools: []string{}, Agents: names}
		}
		tools := internbotUsableTools(plan, erpMCPListedTools(tenantID, internbotAgentType, true, false), false)
		return internbotAudience{Status: internbotERPOff, Tools: tools, Agents: names}
	}
	tools := internbotUsableTools(plan, erpMCPListedTools(tenantID, internbotAgentType, false, false), false)
	return internbotAudience{Status: internbotReady, Tools: tools, Agents: names}
}

// internbotUsableTools keeps the listed tools a Personal Zalo customer turn
// may call: through each candidate agent's signed scope when agents are on,
// without the tools Personal Zalo or a draft refuses.
func internbotUsableTools(plan agents.Plan, listed []erpMCPTool, dryRun bool) []string {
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
		if allowed[tool.Name] && !personalZaloRefusedTool(tool.Name) && !internbotDraftRefusedTool(tool.Name) {
			out = append(out, tool.Name)
		}
	}
	return out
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
