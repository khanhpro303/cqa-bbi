package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/engine"
)

func init() { agents.ToolDescriptions = mcpToolDescriptions }

// mcpToolDescriptions is what this MCP server tells a model about each tool
// it serves to tier: the text the guide tool mapping reads. Descriptions
// that depend on the turn (a promotion source, a granted scope) are their
// general form, so a mapping does not change from turn to turn.
func mcpToolDescriptions(tenantID, tier string) map[string]string {
	tools := erpMCPToolsForAgent(tier)
	tools = append(tools, erpMCPCartTools...)
	tools = append(tools, erpMCPOrderTools...)
	tools = append(tools, knowledgeMCPTool(tenantID), complaintMCPTool(), deliveryMCPTool(tenantID), paymentAccountMCPTool(tenantID), shipmentMCPTool(tenantID))
	if tier == agents.TierPrivate {
		tools = append(tools, shipmentStaffMCPTools(tenantID)...)
	}
	tools = append(tools, recommendTools(tenantID)...)
	tools = append(tools, reconciliationMCPTools()...)
	tools = append(tools, salesMissionMCPTools()...)
	tools = append(tools, dongNghiepMCPTools()...)
	if tier == agents.TierPrivate {
		tools = append(tools, staffDriveMCPTool(), lawMCPTool())
	}
	for _, spec := range agenttask.Specs() {
		tools = append(tools, agentTaskMCPTool(spec))
	}
	out := make(map[string]string, len(tools))
	for _, tool := range wordTools(engine.LoadToolTexts(context.Background(), tenantID), tools) {
		if _, seen := out[tool.Name]; !seen && tool.Name != agents.ToolReadAgentPlaybook {
			out[tool.Name] = tool.Description
		}
	}
	return out
}

// SuggestAIAgentGuideTools asks the tenant's AI which tools each named topic
// of an agent being edited is about, for the "AI gắn lại" button. Nothing is
// saved: the editor puts the answer in the draft, and saving keeps it.
//
// POST /tenants/:tenantId/ai-agents/guide-tools
//
//	{"kind", "audience", "tools": [...], "playbooks": {topic: {description, content}}, "topics": [topic...]}
func SuggestAIAgentGuideTools(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var req struct {
		Kind      string                     `json:"kind"`
		Audience  string                     `json:"audience"`
		Tools     []string                   `json:"tools"`
		Playbooks map[string]agents.Playbook `json:"playbooks"`
		Topics    []string                   `json:"topics"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Topics) == 0 || len(req.Topics) > 16 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !mayAccessAgentKind(c, strings.TrimSpace(req.Kind), "w") {
		denyAgentKind(c)
		return
	}
	draft := agents.Agent{Key: "draft", Name: "draft", Kind: req.Kind, Audience: req.Audience, Runtime: agents.RuntimeLangflow,
		Tools: req.Tools, KnowledgeTags: []string{}, Options: agents.Options{Playbooks: req.Playbooks}}
	tenantID := middleware.GetTenantID(c)
	suggested, err := agents.SuggestGuideTools(c.Request.Context(), tenantID, draft, req.Topics)
	var verr *agents.ValidationError
	switch {
	case errors.As(err, &verr):
		agentError(c, "suggest guide tools", err)
	case err != nil:
		log.Printf("[agents] suggest guide tools tenant=%s: %v", tenantID, err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "guide_mapper_unavailable"})
	default:
		c.JSON(http.StatusOK, gin.H{"topics": suggested})
	}
}
