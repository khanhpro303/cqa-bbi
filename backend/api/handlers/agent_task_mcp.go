package handlers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A run of an agent on a task given on the app presents this credential,
// tied to its signed grant, instead of an ERP agent token: the tenant's
// token stays in the server, and the grant names the task.
const agentTaskERPTokenPrefix = "agent-task-erp:"

func agentTaskERPCredential(permissionToken string) string {
	digest := sha256.Sum256([]byte(permissionToken))
	return agentTaskERPTokenPrefix + hex.EncodeToString(digest[:])
}

// agentTaskToolbox serves the task tools (set by SetAgentTasks).
var agentTaskToolbox = agenttask.Toolbox{}

// authorizeAgentTaskERP checks a task credential: the grant is signed for
// this tenant, names a running task of the grant's agent, and opens only
// tools that work in a task. It returns the tier and the ERP token the
// server uses for the ERP reads of the run ("" when ERP is off).
func authorizeAgentTaskERP(ctx context.Context, tenantID, wrapped, permissionToken string) (string, string) {
	if permissionToken == "" || subtle.ConstantTimeCompare([]byte(wrapped), []byte(agentTaskERPCredential(permissionToken))) != 1 || db.DB == nil {
		return "", ""
	}
	cfg, err := config.Load()
	if err != nil {
		return "", ""
	}
	scope, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || scope.TenantID != tenantID || scope.AgentTaskID == "" || scope.AgentType != agents.TierPrivate ||
		scope.AgentKey == "" || scope.ChannelID != "" || scope.ZaloGroupID != "" || scope.ZaloUserID != "" || scope.DryRun ||
		slices.ContainsFunc(scope.AgentTools, func(name string) bool { return !agents.ToolServesTasks(name) }) {
		return "", ""
	}
	store := agenttask.Store{DB: db.DB}
	task, err := store.Get(ctx, tenantID, scope.AgentTaskID)
	if err != nil || task.Status != agenttask.Running {
		return "", ""
	}
	agent, err := agents.GetAgent(ctx, tenantID, task.AgentID)
	if err != nil || agent.Key != scope.AgentKey {
		return "", ""
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, append(slices.Clone(erpActivationKeys), "ai_agent_erp_token_private", "ai_agent_erp_token")...)
	if err != nil {
		return agents.TierPrivate, ""
	}
	return agents.TierPrivate, personalZaloERPAgentToken(settings, agents.TierPrivate)
}

func agentTaskMCPTool(spec agenttask.ToolSpec) erpMCPTool {
	return erpMCPTool{Name: spec.Name, Description: spec.Description, InputSchema: spec.Schema, resource: "agent_task"}
}

// visibleAgentTaskMCPTools are the task tools of a task run.
func visibleAgentTaskMCPTools(turn mcpTurn) []erpMCPTool {
	if turn.invalid || turn.permissions == nil || turn.permissions.AgentTaskID == "" {
		return nil
	}
	var out []erpMCPTool
	for _, spec := range agenttask.Specs() {
		if turn.permissions.ToolAllowed(spec.Name) {
			out = append(out, agentTaskMCPTool(spec))
		}
	}
	return out
}

func handleAgentTaskMCPTool(ctx context.Context, tenantID string, permission *engine.GroupPermissionContext, name string, args map[string]json.RawMessage) gin.H {
	if permission == nil || permission.AgentTaskID == "" || permission.TenantID != tenantID || db.DB == nil {
		return erpMCPResult([]byte(`{"error":"forbidden_token","message":"Công cụ này chỉ dùng khi làm việc được giao."}`), true)
	}
	box := agentTaskToolbox
	if box.Store.DB == nil {
		box.Store = AgentTaskStore()
	}
	res := box.Call(ctx, agenttask.Caller{TenantID: tenantID, TaskID: permission.AgentTaskID, AgentKey: permission.AgentKey}, name, args)
	return erpMCPResult([]byte(res.Text), res.IsError)
}
