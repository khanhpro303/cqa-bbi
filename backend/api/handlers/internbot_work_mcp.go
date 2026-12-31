package handlers

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The internal work tools of a linked staff member who writes 1:1 to an
// Internbot, signed as StaffMessage like an email to a customer
// (internbotStaffCaller): find and progress, really read and written, by the
// rules of Đồng nghiệp. Assigning work and reminding of it need a bot that may
// write to people first, which an Internbot does not. The app's data and
// internal groups stay with Đồng nghiệp's own chat too; the long-term memory
// does not (engine.GroupPermissionContext.MemoryStaff).

var internbotWorkTools = []string{agents.ToolInternalWorkFind, agents.ToolInternalWorkProgress}

func internbotWorkMCPTools() (tools []erpMCPTool) {
	for _, tool := range dongNghiepMCPTools() {
		if slices.Contains(internbotWorkTools, tool.Name) {
			tools = append(tools, tool)
		}
	}
	return tools
}

// internbotWorkMCPScope is dongNghiepMCPScope for a turn an Internbot answers.
func internbotWorkMCPScope(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext) (dongNghiepCaller, bool) {
	if p == nil || p.StaffMessage == nil {
		return dongNghiepCaller{}, false
	}
	staff, ok := internbotStaffCaller(ctx, tenantID, agentType, p, *p.StaffMessage)
	if !ok {
		return dongNghiepCaller{}, false
	}
	scope, enabled, err := dongNghiepScopeForChannel(ctx, staff.scope.channel)
	if err != nil || !enabled || scope.agent.Key != p.AgentKey {
		return dongNghiepCaller{}, false
	}
	scope.internbot = true
	caller := staff.dongNghiepCaller
	caller.scope = scope
	return caller, true
}

func visibleInternbotWorkMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if _, ok := internbotWorkMCPScope(ctx, tenantID, agentType, turn.permissions); !ok {
		return nil
	}
	return turn.filter(internbotWorkMCPTools())
}

func handleInternbotWorkMCPTool(ctx context.Context, tenantID, agentType string,
	p *engine.GroupPermissionContext, name string, raw map[string]json.RawMessage) gin.H {
	caller, ok := internbotWorkMCPScope(ctx, tenantID, agentType, p)
	if !ok || !slices.Contains(internbotWorkTools, name) || !p.ToolAllowed(name) {
		return staffToolRefusal(ctx, tenantID, agentType, p)
	}
	return dongNghiepMCPResult(runDongNghiepMCPTool(ctx, caller, name, raw))
}
