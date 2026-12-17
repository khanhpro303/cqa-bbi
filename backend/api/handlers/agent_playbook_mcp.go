package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

// agentPlaybookMCPTool exposes only the small discovery contract. Role-specific
// content is loaded after a signed agent turn asks for one exact topic.
func agentPlaybookMCPTool() erpMCPTool {
	return erpMCPTool{
		Name:        agents.ToolReadAgentPlaybook,
		Description: "Đọc hướng dẫn nghiệp vụ chi tiết của chính trợ lý đang trả lời. Chỉ gọi khi yêu cầu hiện tại cần một quy trình hoặc quy tắc chuyên môn chưa có trong ngữ cảnh. Mỗi lần truyền đúng một topic phù hợp. Đọc hướng dẫn cho công việc đang xử lý.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"topic": gin.H{"type": "string", "description": "Một topic chính xác được system prompt của trợ lý liệt kê."},
			},
			"required": []string{"topic"}, "additionalProperties": false,
		},
	}
}

func handleAgentPlaybookTool(ctx context.Context, tenantID, agentType string,
	permissions *engine.GroupPermissionContext, args map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if permissions == nil || permissions.AgentKey == "" || permissions.AgentPlaybookID == "" ||
		permissions.TenantID != tenantID || permissions.AgentType != agentType ||
		!permissions.ToolAllowed(agents.ToolReadAgentPlaybook) {
		return result(gin.H{"error": "forbidden_scope"}, true)
	}
	if len(args) != 1 {
		return result(gin.H{"error": "invalid_arguments", "message": "Công cụ chỉ nhận một topic."}, true)
	}
	var topic string
	raw, ok := args["topic"]
	if !ok || json.Unmarshal(raw, &topic) != nil || topic == "" || topic != strings.TrimSpace(topic) {
		return result(gin.H{"error": "invalid_argument", "field": "topic"}, true)
	}
	agent, err := agents.GetAgent(ctx, tenantID, permissions.AgentPlaybookID)
	if err != nil || !agent.IsActive || agent.Key != permissions.AgentKey ||
		!agent.Serves(agents.AudienceForTier(agentType)) || !agent.HasPlaybooks() {
		return result(gin.H{"error": "playbook_unavailable"}, true)
	}
	playbook, ok := agent.Options.Playbooks[topic]
	if !ok {
		return result(gin.H{"error": "unknown_topic", "topic": topic}, true)
	}
	return result(gin.H{"topic": topic, "content": playbook.Content}, false)
}
