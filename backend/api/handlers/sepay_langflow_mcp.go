package handlers

import (
	"context"
	"encoding/json"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func authorizedSePayLangflow(ctx context.Context, p *engine.GroupPermissionContext) (sepay.Client, string, bool) {
	if !agents.SePayLangflowActive(ctx, p) {
		return sepay.Client{}, "", false
	}
	cfg, err := config.Load()
	if err != nil || cfg.EncryptionKey == "" || !SePayMCPStaffAllowed(ctx, *p) {
		return sepay.Client{}, "", false
	}
	agent, err := agents.GetAgent(ctx, p.TenantID, p.SePayLangflowAgentID)
	if err != nil || !agent.IsActive || agent.Key != p.AgentKey || agent.Runtime != agents.RuntimeLangflow || !agent.SePayLookupEnabled() {
		return sepay.Client{}, "", false
	}
	client := sepay.Client{Tokens: sepay.NewConnectionStore(cfg.EncryptionKey)}
	status, err := client.Tokens.Status(ctx, p.TenantID)
	return client, cfg.EncryptionKey, err == nil && status.Connected
}

func visibleSePayLangflowTools(ctx context.Context, p *engine.GroupPermissionContext) []erpMCPTool {
	if _, _, allowed := authorizedSePayLangflow(ctx, p); !allowed {
		return nil
	}
	specs := append(sepay.Tools(nil), agents.SePayReportToolSpec(nil))
	tools := make([]erpMCPTool, 0, len(specs))
	for _, tool := range specs {
		tools = append(tools, worded(toolWords(engine.ToolTextKey(tool.Name), nil), erpMCPTool{Name: tool.Name, InputSchema: tool.Parameters}))
	}
	return tools
}

func handleSePayLangflowTool(ctx context.Context, p *engine.GroupPermissionContext, name string, args map[string]json.RawMessage) gin.H {
	client, key, allowed := authorizedSePayLangflow(ctx, p)
	if !allowed {
		return erpMCPResult([]byte("Chỉ nhân viên có Zalo đã gắn tài khoản CQA, trong cuộc trò chuyện nội bộ 1:1, mới được tra cứu SePay."), true)
	}
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	payload, err := json.Marshal(args)
	if err != nil {
		return erpMCPResult([]byte("Tham số tra cứu SePay không hợp lệ."), true)
	}
	result, err := agents.SePayLangflowCall(ctx, p, key, name, payload, client.Call, func() bool {
		_, _, allowed := authorizedSePayLangflow(ctx, p)
		return allowed
	})
	if err != nil {
		return erpMCPResult([]byte("Chưa gọi được SePay. Vui lòng thử lại sau."), true)
	}
	return erpMCPResult([]byte(result.Text), result.IsError)
}
