package handlers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"slices"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A turn of the in-app chat presents this credential to the ERP MCP server,
// tied to its signed grant, as a task run does (agentTaskERPTokenPrefix): the
// tenant's ERP token stays in the server.
const appChatERPTokenPrefix = "agent-app-erp:"

func appChatERPCredential(permissionToken string) string {
	digest := sha256.Sum256([]byte(permissionToken))
	return appChatERPTokenPrefix + hex.EncodeToString(digest[:])
}

// authorizeAppChatERP checks an in-app chat credential: the grant is signed
// for this tenant and for a member who still belongs to it, comes from no
// Zalo chat, and names only tools the member may use right now. It returns
// the tier and the ERP token the server reads ERP with ("" when ERP is off).
func authorizeAppChatERP(ctx context.Context, tenantID, wrapped, permissionToken string) (string, string) {
	if permissionToken == "" || subtle.ConstantTimeCompare([]byte(wrapped), []byte(appChatERPCredential(permissionToken))) != 1 || db.DB == nil {
		return "", ""
	}
	cfg, err := config.Load()
	if err != nil {
		return "", ""
	}
	scope, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || scope.TenantID != tenantID || !appChatGrant(scope) {
		return "", ""
	}
	person, err := agentTaskPerson(ctx, tenantID, scope.StaffUserID)
	if err != nil || person.role == "" {
		return "", ""
	}
	offered := agents.AppChatTools(person.role, person.may)
	if slices.ContainsFunc(scope.AgentTools, func(name string) bool { return !slices.Contains(offered, name) }) {
		return "", ""
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, append(slices.Clone(erpActivationKeys), "ai_agent_erp_token_private", "ai_agent_erp_token")...)
	if err != nil {
		return agents.TierPrivate, ""
	}
	return agents.TierPrivate, personalZaloERPAgentToken(settings, agents.TierPrivate)
}

// appChatGrant reports whether a verified grant is one of the in-app chat:
// only its own fields, and nothing of a Zalo chat, a task or a test.
func appChatGrant(p *engine.GroupPermissionContext) bool {
	return p != nil && p.AppChatTurnID != "" && p.StaffUserID != "" && p.StaffID == "" &&
		p.AgentType == agents.TierPrivate && p.AgentKey == agents.AppChatAgentKey &&
		p.ChannelID == "" && p.ZaloUserID == "" && p.ZaloGroupID == "" && !p.GroupChat && !p.PersonalZalo &&
		p.AgentTaskID == "" && !p.DryRun && !p.Simulate && p.Assistants == nil
}

// refuseAppChatTool keeps the turns of the in-app chat to reading: a tool that
// writes runs only for the action its person has just confirmed, and only that
// one tool is signed then (runAppChatTool). Other turns are not concerned.
func refuseAppChatTool(p *engine.GroupPermissionContext, name string) string {
	if p.AppChatTurnID == "" {
		return ""
	}
	switch agents.AppChatRuleFor(name).Mode {
	case agents.AppChatRead:
		return ""
	case agents.AppChatConfirm:
		if p.AppChatActionID != "" {
			return ""
		}
		return `{"error":"needs_confirmation","message":"Thao tác này cần người dùng bấm xác nhận trên thẻ."}`
	}
	return `{"error":"tool_not_allowed","message":"Công cụ này không dùng trong chat của ứng dụng."}`
}

// appChatScope is the grant of one turn, or of one confirmed action of it: the
// staff bot's ERP scope, the member behind it, and tools.
func appChatScope(ctx context.Context, tenantID, userID, turnID string, tools []string) (engine.GroupPermissionContext, error) {
	scope, err := engine.ResolvePrivateERPPermissions(ctx, tenantID)
	if err != nil {
		return scope, err
	}
	scope.AppChatTurnID, scope.TurnID, scope.StaffUserID = turnID, "app-chat:"+turnID, userID
	agents.Selection{Agent: agents.AppChatAgent(tenantID, tools)}.ApplyTo(&scope)
	scope.AgentTools = slices.Clone(tools) // and none that comes with a turn
	return scope, nil
}
