package handlers

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

// previewContextParts are the blocks a real turn adds only when the turn has
// them (a channel setting, a group chat, an open cart or mission...): the
// preview lists them apart, with when they are added.
var previewContextParts = []struct{ key, when string }{
	{engine.PromptChatMemoryContext, "Khi kênh bật Trí nhớ hội thoại và khách đã có hồ sơ."},
	{engine.PromptChatFiles, "Khi người nhắn vừa gửi file hoặc đã gửi file trong 6 giờ trước đó (kèm nội dung đọc được từ file)."},
	{engine.PromptGroupAssistant, "Khi khách nhắn trong nhóm Zalo."},
	{engine.PromptOrderCart, "Khi khách đang có giỏ hàng."},
	{engine.PromptOrderPricesHidden, "Khi khách đang có giỏ hàng trong một nhóm đã cấu hình chủ nhóm."},
	{engine.PromptSalesMissionGuide, "Khi khách có nhiệm vụ bán hàng đang chạy (kèm thông tin lô hàng, không có giá sàn)."},
	{engine.PromptSalesCustomerContext, "Khi khách có nhiệm vụ bán hàng và Bộ điều phối bán hàng bật Nạp sẵn hồ sơ khách: kèm kết quả các công cụ chỉ đọc agent có, trong phạm vi quyền ERP của cuộc chat."},
	{engine.PromptComplaintBot, "Khi kênh bật Khiếu nại (kèm các khiếu nại đang mở của khách)."},
	{engine.PromptComplaintStaff, "Khi kênh Zalo OA bật Khiếu nại và người nhắn riêng là nhân viên."},
	{engine.PromptUnansweredHandover, "Khi kênh bật chuyển nhân viên câu bot chưa trả lời được."},
	{engine.PromptReconciliationSkill, "Khi kênh bật đối soát và khách hỏi đối soát."},
	{engine.PromptInternalWorkGuide, "Khi nhân viên đã xác thực chat riêng với kênh bật Đồng nghiệp và agent có công cụ việc nội bộ (kèm thời điểm hiện tại và tên người nhắn)."},
	{engine.PromptInternalWorkUnlinked, "Thay cho hướng dẫn Đồng nghiệp khi Zalo của nhân viên chưa gắn tài khoản CQA: lượt đó không có công cụ việc nội bộ."},
	{engine.PromptInternalWorkQuoted, "Khi tin nhắn riêng đó trích dẫn tin bot đã gửi về một việc (kèm mã, tên và trạng thái của việc)."},
	{engine.PromptInternalWorkGroup, "Khi nhân viên trích dẫn tin việc hoặc gọi bot kèm mã việc trong nhóm nội bộ đã bật Báo tiến độ việc ngay trong nhóm. Lượt đó chỉ có công cụ tra việc và cập nhật tiến độ."},
	{engine.PromptInternalWorkInternbot, "Thay cho hướng dẫn Đồng nghiệp khi nhân viên đã liên kết nhắn riêng với tài khoản Zalo cá nhân ở chế độ Internbot. Lượt đó chỉ có công cụ tra việc và cập nhật tiến độ."},
}

// conditionalParts are the previewContextParts plan's agent can get, among
// keys when given.
func conditionalParts(tenantID string, plan agents.Plan, keys ...string) (out []agents.PromptPart) {
	for _, cp := range previewContextParts {
		if !plan.UsesRule(cp.key) || (len(keys) > 0 && !slices.Contains(keys, cp.key)) {
			continue
		}
		p, _ := engine.LookupTaskPrompt(cp.key)
		source, tools := agents.TaskPromptScope(cp.key)
		text := strings.TrimSpace(engine.TaskPromptInstructions(tenantID, cp.key))
		if text != "" {
			out = append(out, agents.PromptPart{Key: cp.key, Title: p.Title, Source: source, Tools: tools, When: cp.when, Text: text})
		}
	}
	return out
}

// AIAgentPromptPreview shows the prompt an agent being edited would read on a
// customer turn on Zalo OA: its prompt (with the coordinator's voice), the
// blocks every such turn adds (workers.AddTurnRules, the same function the
// worker and the test consoles use) and, apart, the blocks added only when
// the turn has them.
//
// POST /tenants/:tenantId/ai-agents/prompt-preview
//
//	{"kind", "audience", "tools": [...], "system_prompt", "team_id"}
//	{"agent_id"} is optional and loads the saved agent's playbooks and
//	guide mode (on demand or inline). {"playbooks", "inline_guides"} are
//	optional and preview the agent's draft topics and mode instead.
func AIAgentPromptPreview(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var req struct {
		AgentID      string                     `json:"agent_id"`
		Kind         string                     `json:"kind"`
		Audience     string                     `json:"audience"`
		Tools        []string                   `json:"tools"`
		SystemPrompt string                     `json:"system_prompt"`
		TeamID       string                     `json:"team_id"`
		Playbooks    map[string]agents.Playbook `json:"playbooks"`
		InlineGuides *bool                      `json:"inline_guides"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || utf8.RuneCountInString(req.SystemPrompt) > 60000 || len(req.Playbooks) > 16 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !mayAccessAgentKind(c, req.Kind, "r") {
		denyAgentKind(c)
		return
	}
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	agent := agents.Agent{TenantID: tenantID, Key: "preview", Kind: req.Kind, Audience: req.Audience, SystemPrompt: strings.TrimSpace(req.SystemPrompt)}
	for _, t := range req.Tools {
		if _, ok := agents.LookupTool(t); ok && !slices.Contains(agent.Tools, t) {
			agent.Tools = append(agent.Tools, t)
		}
	}
	if req.AgentID != "" {
		saved, err := agents.GetAgent(ctx, tenantID, req.AgentID)
		if err != nil {
			agentError(c, "get prompt preview agent", err)
			return
		}
		// Playbooks are private agent configuration. Check the saved kind
		// before copying its index into a draft whose kind is request data.
		if !mayAccessAgentKind(c, saved.Kind, "r") {
			denyAgentKind(c)
			return
		}
		agent.Options.Playbooks = saved.Options.Playbooks
		agent.Options.InlineGuides = saved.Options.InlineGuides
	}
	// The editor's draft topics: the user's own text, so no kind check.
	if req.Playbooks != nil {
		agent.Options.Playbooks = req.Playbooks
	}
	if req.InlineGuides != nil {
		agent.Options.InlineGuides = *req.InlineGuides
	}
	selection := agents.Selection{Agent: agent}
	switch {
	case req.TeamID != "":
		if team, err := agents.TeamByID(ctx, tenantID, req.TeamID); err == nil {
			if !mayAccessAgentKind(c, team.Kind, "r") {
				denyAgentKind(c)
				return
			}
			selection.Team = team
		}
	case agent.IsSales():
		if team, ok, err := agents.SalesTeam(ctx, tenantID); err == nil && ok {
			selection.Team = team
		}
	}
	plan := agents.Plan{Mode: agents.ModeAgent, Selection: selection}
	tier := agents.TierPublic
	if agent.Audience == agents.AudienceStaff {
		tier = agents.TierPrivate
	}
	c.JSON(http.StatusOK, buildPromptPreview(ctx, tenantID, plan, tier))
}

type promptPreview struct {
	Parts   []agents.PromptPart `json:"parts"`
	Context []agents.PromptPart `json:"context"`
	// Chars and Tokens count the blocks of every turn (Parts).
	Chars  int `json:"chars"`
	Tokens int `json:"tokens"`
}

// onPersonalZalo marks a rule or guide of the personal Zalo section.
const onPersonalZalo = "Chỉ trên Zalo cá nhân."

func buildPromptPreview(ctx context.Context, tenantID string, plan agents.Plan, tier string) promptPreview {
	out := promptPreview{Parts: []agents.PromptPart{}, Context: []agents.PromptPart{}}
	base := strings.TrimSpace(plan.Selection.SystemPrompt())
	out.Parts = append(out.Parts, agents.PromptPart{Key: "agent", Title: "Prompt của agent", Source: "agent", Text: base})
	// A verified customer of a CRM group that grants every ERP resource: the
	// tools decide what the agent reads.
	scope := engine.GroupPermissionContext{TenantID: tenantID, AgentType: tier, CustomerCode: "KH_MAU", ZaloUserID: "preview"}
	if tier == agents.TierPublic {
		group := engine.GroupPermission{GroupID: "preview", GroupName: "preview"}
		for _, r := range []string{"products", "inventory", "orders", "customers", "debt"} {
			group.Resources = append(group.Resources, engine.ResourcePermission{Resource: r, IsEnabled: true, ScopeType: "own", AllBrands: true})
		}
		scope.Groups = []engine.GroupPermission{group}
	}
	plan.Sign(&scope)
	promotion := PromotionPromptForTurn(ctx, &scope)
	// A prompt that is never empty keeps every block in the system prompt,
	// where the preview reads it; an agent without a prompt runs on its
	// Langflow flow's own prompt, and the blocks ride on the message.
	prompt := base
	if prompt == "" {
		prompt = "-"
	}
	workers.AddTurnRules("", prompt, workers.TurnRules{
		TenantID: tenantID, Plan: plan, ERP: &scope, Promotion: &promotion,
		ProductAdvice:   plan.UsesRule(engine.PromptProductAdvice),
		KnowledgeImages: plan.UsesRule(engine.PromptKnowledgeImages),
	}, func(part agents.PromptPart) { out.Parts = append(out.Parts, part) })

	// Guides are not in the prompt: the agent reads each one on demand, or
	// gets it with the first result of a tool it is about.
	guideTurn := agents.GuideTurn{TenantID: tenantID, Permissions: &scope}
	guides := plan.Guides(tenantID, false)
	everywhere := len(guides)
	for _, g := range plan.Guides(tenantID, true) {
		if !slices.ContainsFunc(guides[:everywhere], func(o agents.Guide) bool { return o.Key == g.Key }) {
			guides = append(guides, g)
		}
	}
	for i, g := range guides {
		if text := g.Render(guideTurn); text != "" {
			where := ""
			if i >= everywhere {
				where = onPersonalZalo + " "
			}
			out.Context = append(out.Context, agents.PromptPart{Key: "guide:" + g.Key, Title: g.Summary, Source: "guide", Tools: g.JITTools,
				When: where + "Agent tự đọc qua " + agents.ToolReadAgentPlaybook + " (topic " + g.Key + ") khi cần, hoặc nhận kèm kết quả lần đầu gọi công cụ liên quan.", Text: text})
		}
	}
	out.Context = append(out.Context, conditionalParts(tenantID, plan)...)
	// Section rules of the personal Zalo section ride only on personal Zalo.
	oa := plan.ReplyGuideParts(tenantID, false, false)
	for _, part := range plan.ReplyGuideParts(tenantID, false, true) {
		if !slices.ContainsFunc(oa, func(o agents.PromptPart) bool { return o.Key == part.Key }) {
			part.When = onPersonalZalo
			out.Context = append(out.Context, part)
		}
	}
	var all strings.Builder
	for _, part := range out.Parts {
		all.WriteString(part.Text)
		all.WriteString("\n\n")
	}
	text := strings.TrimSpace(all.String())
	out.Chars, out.Tokens = utf8.RuneCountInString(text), ai.EstimateTokens(text)
	return out
}

// ListAIAgentTools returns the MCP tools an agent can be given, with the AI
// Engine rules each adds to the agent's prompt (and the tenant's section
// rules gated by it), and the rules every agent reads.
func ListAIAgentTools(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	type ruleRef struct {
		Key    string `json:"key"`
		Title  string `json:"title"`
		Source string `json:"source"`
	}
	toolRules := map[string][]ruleRef{}
	for tool, keys := range agents.ToolRules() {
		for _, key := range keys {
			p, _ := engine.LookupTaskPrompt(key)
			toolRules[tool] = append(toolRules[tool], ruleRef{Key: key, Title: p.Title, Source: "tool"})
		}
	}
	var shared []ruleRef
	for _, p := range engine.TaskPrompts() {
		if scope, _ := agents.TaskPromptScope(p.Key); scope == "shared" {
			shared = append(shared, ruleRef{Key: p.Key, Title: p.Title, Source: "shared"})
		}
	}
	rules, err := engine.SectionRules(c.Request.Context(), tenantID)
	if err != nil {
		log.Printf("[agents] section rules tenant=%s: %v", tenantID, err)
	}
	for _, r := range rules {
		ref := ruleRef{Key: "rule:" + r.ID, Title: r.Title, Source: "custom"}
		if len(r.Tools) == 0 {
			shared = append(shared, ref)
		}
		for _, t := range r.Tools {
			toolRules[t] = append(toolRules[t], ref)
		}
	}
	c.JSON(http.StatusOK, gin.H{"tools": agents.Catalog(), "runtimes": agentRuntimes(), "tool_rules": toolRules, "shared_rules": shared,
		"builtin_guides": agents.BuiltinGuides(), "new_agent": agents.RuntimeForNewAgent(tenantID)})
}

// visibleAgentTools are the tool names the agent editor offers, for the
// section rule tool picker.
func visibleAgentTools() []string {
	var out []string
	for _, t := range agents.Catalog() {
		if !t.Hidden {
			out = append(out, t.Name)
		}
	}
	return out
}
