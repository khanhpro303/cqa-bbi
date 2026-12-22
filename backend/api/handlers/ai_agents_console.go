package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

// agentConsoleBrief is an agent as the test console shows it.
type agentConsoleBrief struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

func briefAgent(a agents.Agent) agentConsoleBrief {
	return agentConsoleBrief{ID: a.ID, Key: a.Key, Name: a.Name}
}

// agentConsoleUsage is what the console's reply cost.
type agentConsoleUsage struct {
	Provider     string  `json:"provider"`
	Model        string  `json:"model"`
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	Estimated    bool    `json:"estimated"`
	CostUSD      float64 `json:"cost_usd"`
}

// agentRouterAsk is the model the coordinator asks on personal Zalo turns
// and in the test console (a seam for tests).
var agentRouterAsk = agents.TenantAsk

// errAgentConsoleFlow means the agent has no flow the console may run.
var (
	errAgentConsoleFlow             = errors.New("agent console flow not configured")
	errBudgetFeedbackRequiresNative = errors.New("agent console budget feedback requires the native runtime")
)

// NewAIAgentTestConsole runs one message through a team's coordinator, as a
// chat turn would, and with reply=true lets the chosen agent answer it.
//
// POST /tenants/:tenantId/ai-agents/test
//
//	{"team_id", "audience": "customer"|"staff", "message",
//	 "current_agent": key of the agent already in the chat (optional),
//	 "reply": bool, "session_id": uuid from an earlier reply (optional),
//	 "budget_feedback": bool, optional for a native reply,
//	 "context_type": "customer"|"group", "context_id", "customer_code" (optional)}
//
// A selected customer or Zalo group gives the dry run that role's catalog and
// stock read permissions. Otherwise the reply uses only knowledge search.
func NewAIAgentTestConsole(cfg *config.Config) gin.HandlerFunc {
	client := engine.NewLangflowPreviewClient(cfg)
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
		var req struct {
			TeamID         string `json:"team_id"`
			Audience       string `json:"audience"`
			Message        string `json:"message"`
			CurrentAgent   string `json:"current_agent"`
			Reply          bool   `json:"reply"`
			SessionID      string `json:"session_id"`
			BudgetFeedback bool   `json:"budget_feedback"`
			ContextType    string `json:"context_type"`
			ContextID      string `json:"context_id"`
			CustomerCode   string `json:"customer_code"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		message := strings.TrimSpace(req.Message)
		if message == "" || utf8.RuneCountInString(message) > 2000 || strings.TrimSpace(req.TeamID) == "" ||
			(req.Audience != agents.AudienceCustomer && req.Audience != agents.AudienceStaff) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
		role := middleware.GetTenantRole(c)
		// Staff agents read staff-only knowledge: same rule as the
		// knowledge chat preview.
		if tenantID == "" || userID == "" || (req.Audience == agents.AudienceStaff && role != "owner" && role != "admin") {
			c.JSON(http.StatusForbidden, gin.H{"error": "console_forbidden"})
			return
		}
		contextID := strings.TrimSpace(req.ContextID)
		customerCode := strings.TrimSpace(req.CustomerCode)
		useERP := req.ContextType != "" || contextID != "" || customerCode != ""
		if useERP {
			if !canUseAgentConsoleERP(role) {
				c.JSON(http.StatusForbidden, gin.H{"error": "console_context_forbidden"})
				return
			}
			if req.Audience != agents.AudienceCustomer || (req.ContextType != "customer" && req.ContextType != "group") ||
				contextID == "" || len(contextID) > 36 || utf8.RuneCountInString(customerCode) > 50 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "console_context_invalid"})
				return
			}
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
		defer cancel()
		// Test-console turns read as console runs on the agent session page.
		ctx = agentsession.WithSource(ctx, agentsession.SourceConsole)

		team, err := agents.TeamByID(ctx, tenantID, strings.TrimSpace(req.TeamID))
		if err != nil {
			agentError(c, "test console team", err)
			return
		}
		if team.Kind == agents.KindSales {
			c.JSON(http.StatusForbidden, gin.H{"error": "agent_kind_forbidden"})
			return
		}
		sel, ok := team.Pick(req.Audience)
		if !ok {
			c.JSON(http.StatusOK, gin.H{"silent": true, "candidates": []agentConsoleBrief{}})
			return
		}
		plan := agents.Plan{Mode: agents.ModeAgent, Selection: sel, Reason: sel.Reason}
		if key := strings.TrimSpace(req.CurrentAgent); key != "" && !plan.StickTo(key) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "current_agent_not_in_team"})
			return
		}
		routed := plan.NeedsRouting() && !plan.Stuck()
		routerReason := plan.Route(ctx, tenantID, agentRouterAsk(cfg, tenantID), agents.RouterInput(message))
		plan.Reason = plan.Selection.Reason

		candidates := make([]agentConsoleBrief, len(plan.Selection.Candidates))
		for i, a := range plan.Selection.Candidates {
			candidates[i] = briefAgent(a)
		}
		out := gin.H{
			"agent": briefAgent(plan.Selection.Agent), "reason": plan.Selection.Reason,
			"router_reason": routerReason, "routed": routed, "candidates": candidates,
		}
		if !req.Reply {
			c.JSON(http.StatusOK, out)
			return
		}

		tier := agents.TierPublic
		if req.Audience == agents.AudienceStaff {
			tier = agents.TierPrivate
		}
		scope := engine.GroupPermissionContext{TenantID: tenantID, AgentType: tier, DryRun: true}
		sessionScope := "agent-console:" + tier
		if useERP {
			scope, err = resolveAgentConsoleERP(ctx, tenantID, req.ContextType, contextID, customerCode)
			switch {
			case errors.Is(err, errAgentConsoleCustomerCode):
				c.JSON(http.StatusBadRequest, gin.H{"error": "console_context_invalid", "routing": out})
				return
			case errors.Is(err, gorm.ErrRecordNotFound):
				c.JSON(http.StatusNotFound, gin.H{"error": "console_context_unavailable", "routing": out})
				return
			case err != nil:
				agentError(c, "resolve test console context", err)
				return
			}
			if agentConsolePublicERPToken(ctx, tenantID) == "" {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "console_erp_unconfigured", "routing": out})
				return
			}
			grant := scope
			plan.Sign(&grant)
			grant.AgentTools = agentConsoleCatalogTools(grant.AgentTools)
			// Labels of the saved agent: an edit keeps the test chat going.
			grant.AgentTeamID, grant.AgentSavedAt = "", 0
			sessionScope += "/" + team.ID + "/" + req.ContextType + "/" + contextID + "/" + personalZaloPermissionsHash(grant)
		}
		if tier == agents.TierPrivate && !useERP {
			// The person testing plays the staff member: the agent reads their
			// long-term memory (the dry run keeps nothing new).
			scope.StaffUserID = userID
		}
		session, err := knowledgePreviewSession(tenantID, userID, sessionScope, req.SessionID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_console_session"})
			return
		}
		scope.ZaloUserID = session.flowSessionID
		var trace *agentConsoleToolTrace
		if useERP {
			scope.TurnID = agentConsoleERPTurnPrefix + uuid.NewString()
			trace = beginAgentConsoleToolTrace(tenantID, scope.TurnID)
			defer trace.close()
		}
		result, runtimeName, err := runAgentConsoleReply(ctx, cfg, client, scope, plan, message, req.BudgetFeedback)
		if trace != nil {
			out["tool_calls"] = trace.calls()
		}
		switch {
		case errors.Is(err, errBudgetFeedbackRequiresNative):
			c.JSON(http.StatusBadRequest, gin.H{"error": "console_budget_feedback_requires_native", "routing": out})
			return
		case errors.Is(err, errAgentConsoleFlow):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "console_flow_not_configured", "routing": out})
			return
		case err != nil:
			log.Printf("[agents] test console tenant=%s agent=%s runtime=%s failed: %v", tenantID, plan.Selection.Agent.Key, runtimeName, err)
			c.JSON(http.StatusBadGateway, gin.H{"error": "console_reply_failed", "routing": out})
			return
		}
		answer, _ := engine.ParseKnowledgeImageReply(result.Text, engine.MaxKnowledgeReplyImages)
		answer, _ = workers.ParseRecentArrivalImageRequest(answer)
		usage := agentConsoleUsage{
			Provider: result.Usage.Provider, Model: result.Usage.Model,
			InputTokens: result.Usage.InputTokens, OutputTokens: result.Usage.OutputTokens,
			Estimated: !result.Usage.HasUsage,
		}
		if usage.Estimated {
			usage.InputTokens = ai.EstimateTokens(message)
			usage.OutputTokens = ai.EstimateTokens(result.Text)
		}
		usage.CostUSD = (ai.AIResponse{Provider: usage.Provider, Model: usage.Model, InputTokens: usage.InputTokens,
			OutputTokens: usage.OutputTokens, ReportedCostUSD: result.Usage.ReportedCostUSD}).UsageCostUSD()
		out["reply"] = strings.TrimSpace(answer)
		out["runtime"] = runtimeName
		costSource := "unavailable"
		switch {
		case result.Usage.ReportedCostUSD != nil && *result.Usage.ReportedCostUSD >= 0:
			costSource = "reported"
		case usage.CostUSD > 0:
			costSource = "estimated"
		}
		out["usage"] = struct {
			agentConsoleUsage
			CostSource string `json:"cost_source"`
		}{usage, costSource}
		if result.Meter != nil {
			out["meter"] = result.Meter
		}
		out["session_id"] = session.id
		c.JSON(http.StatusOK, out)
	}
}

// runAgentConsoleReply lets the plan's agent answer message on its runtime
// with a dry-run scope (see NewAIAgentTestConsole). It
// returns the runtime used: "native", or the Langflow flow source
// ("agent_flow" or "tier_flow").
func runAgentConsoleReply(ctx context.Context, cfg *config.Config, client *engine.LangflowClient, scope engine.GroupPermissionContext,
	plan agents.Plan, message string, budgetFeedback bool) (agents.RunResult, string, error) {
	rules := workers.TurnRules{TenantID: scope.TenantID, Plan: plan, KnowledgeImages: plan.UsesRule(engine.PromptKnowledgeImages), AllowQuiet: scope.GroupChat}
	if isAgentConsoleERPTurn(&scope) {
		// A copy enables the standard product prompt rules. Only runConsoleTurn
		// signs permissions, with DryRun still set on the actual grant.
		previewRules := scope
		previewRules.DryRun = false
		plan.Sign(&previewRules)
		previewRules.AgentTools = agentConsoleCatalogTools(previewRules.AgentTools)
		rules.ERP = &previewRules
	}
	rules.Memory = agentmemory.PromptBlock(ctx, &scope, agentmemory.TurnScope{GuidesOnDemand: plan.GuidesOnDemand()})
	input, prompt := workers.AddTurnRules(message, plan.BasePrompt(), rules, nil)
	return runConsoleTurn(ctx, cfg, client, consoleTurn{
		tenantID: scope.TenantID, tier: scope.AgentType, plan: plan, sessionID: scope.ZaloUserID, message: message,
		input: input, scope: scope, systemPrompt: prompt, meter: &agents.MeterOptions{Feedback: budgetFeedback},
	})
}

// consoleTurn is one test-console turn: scope must be a DryRun scope.
type consoleTurn struct {
	tenantID, tier     string
	plan               agents.Plan
	sessionID, message string
	// input is what the model reads as the message (message plus the rules
	// that ride on it when there is no system prompt); empty = message.
	input        string
	scope        engine.GroupPermissionContext
	systemPrompt string
	history      []chatmemory.RecentTurn
	meter        *agents.MeterOptions
	// agentToken is the ERP MCP token the turn presents; empty = a
	// knowledge preview token (documents only). The sales console sends the
	// tenant's customer token, as a real chat does, so the agent reaches its
	// mission tools and its read tools; the signed dry run still refuses
	// every other write.
	agentToken string
}

// runConsoleTurn runs a test-console turn on the plan's runtime (see
// runAgentConsoleReply).
func runConsoleTurn(ctx context.Context, cfg *config.Config, client *engine.LangflowClient, t consoleTurn) (agents.RunResult, string, error) {
	tenantID, tier, plan, sessionID, message := t.tenantID, t.tier, t.plan, t.sessionID, t.message
	if cfg == nil || cfg.EncryptionKey == "" || !t.scope.DryRun {
		return agents.RunResult{}, "", errAgentConsoleFlow
	}
	scope := t.scope
	plan.Sign(&scope)
	scopedERP := isAgentConsoleERPTurn(&scope)
	if scopedERP {
		scope.AgentTools = agentConsoleCatalogTools(scope.AgentTools)
	}
	permission, err := engine.SignPermissionToken(scope, cfg.EncryptionKey)
	if err != nil {
		return agents.RunResult{}, "", err
	}
	agentToken := t.agentToken
	if scopedERP {
		agentToken = agentConsoleERPCredential(permission)
	} else if agentToken == "" {
		agentToken, err = signKnowledgePreviewToken(cfg.EncryptionKey, tenantID, tier)
		if err != nil {
			return agents.RunResult{}, "", err
		}
	}
	input, prompt := t.input, t.systemPrompt
	if input == "" {
		input = message
	}
	finish := func(res agents.RunResult, source string, err error) (agents.RunResult, string, error) {
		if trace := agentConsoleTraceForTurn(&scope); err == nil && trace != nil && !trace.receiptRead.Load() {
			res.Text = workers.EnforceArrivalHandover(ctx, message, res.Text, &scope, permission, agentToken)
		}
		return res, source, err
	}
	in := agents.RunInput{
		Agent: plan.Selection.Agent, Tier: tier, SessionID: sessionID, SenderID: sessionID,
		Input: input, SystemPrompt: prompt, PermissionToken: permission, AgentToken: agentToken,
		History: t.history, CustomerCode: scope.CustomerCode,
		Deadline: time.Now().Add(75 * time.Second),
	}
	if rt, ok := plan.NativeRuntime(); ok {
		in.Meter = t.meter
		res, err := rt.Run(ctx, in)
		return finish(res, "native", err)
	}
	if t.meter != nil && t.meter.Feedback {
		return agents.RunResult{}, "", errBudgetFeedbackRequiresNative
	}

	var rows []models.AppSetting
	if db.DB == nil || db.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key IN ?", tenantID, engine.LangflowSettingKeys).Find(&rows).Error != nil {
		return agents.RunResult{}, "", errors.New("load Langflow settings")
	}
	settings := make(map[string]models.AppSetting, len(rows))
	for _, row := range rows {
		settings[row.SettingKey] = row
	}
	lf := engine.ResolveTenantLangflowConfig(settings, cfg)
	tierFlow, tierSource := lf.PublicFlowID, lf.PublicFlowIDSource
	if tier == agents.TierPrivate {
		tierFlow, tierSource = lf.FlowID, lf.FlowIDSource
	}
	flowID, agentFlow := plan.Flow(tierFlow)
	source := "tier_flow"
	if agentFlow {
		source = "agent_flow"
	}
	// Only the tenant's own Langflow key, and only a flow the tenant chose
	// (the agent's, or its saved AI Engine flow): environment defaults may
	// belong to another tenant. A customer agent never runs on the staff
	// flow.
	if lf.APIURL == "" || lf.APIKeySource != engine.LangflowSourceTenant || flowID == "" ||
		(!agentFlow && tierSource != engine.LangflowSourceTenant) ||
		(tier == agents.TierPublic && lf.FlowID != "" && flowID == lf.FlowID) {
		return agents.RunResult{}, source, errAgentConsoleFlow
	}
	in.LangflowURL, in.LangflowAPIKey, in.FlowID = lf.APIURL, lf.APIKey, flowID
	res, err := agents.LangflowRuntime{Client: client}.Run(ctx, in)
	return finish(res, source, err)
}
