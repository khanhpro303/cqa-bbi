package native

import (
	"context"
	"log"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/sepay"
)

func (r *Runtime) sepayConnected(ctx context.Context, tenantID string) bool {
	status, err := r.sepay.Tokens.Status(ctx, tenantID)
	if err != nil {
		log.Printf("[agents/native] SePay configuration unavailable for tenant %s", tenantID)
		return false
	}
	return status.Connected
}

func (r *Runtime) sepayAuthorized(ctx context.Context, in agents.RunInput) bool {
	if r.sepay.Tokens == nil || r.sepayKey == "" || r.sepayStaff == nil || in.Tier != agents.TierPrivate || !in.Agent.SePayLookupEnabled() || in.SenderID == "" {
		return false
	}
	// Accept only the signed 1:1 inbox grants produced by the live bot.
	// The OA collection worker adds its grant in-process for merged turns.
	// Check the signed token and current staff membership again at execution.
	p, err := engine.VerifyPermissionToken(in.PermissionToken, r.sepayKey)
	if err != nil || p.TenantID == "" || p.TenantID != in.Agent.TenantID || p.ZaloUserID == "" ||
		p.AgentType != agents.TierPrivate || p.AgentKey == "" || p.AgentKey != in.Agent.Key || p.ChannelID == "" ||
		p.GroupChat || p.ZaloGroupID != "" || p.DryRun || p.Simulate {
		return false
	}
	if p.PersonalZalo {
		// Personal Zalo passes the same scoped pseudonym for the sender and
		// session. Bind both to the scope signed for this verified identity.
		return p.InternalWorkTurnID != "" && p.PersonalZaloSessionID == in.SessionID && p.PersonalZaloSessionID == in.SenderID && r.sepayStaff(ctx, *p)
	}
	verified := (p.VerifiedZaloOAInbox && p.InternalWorkTurnID != "") || sepay.VerifiedOAInbox(ctx, p.TenantID, p.ChannelID, p.ZaloUserID)
	return verified && p.ZaloUserID == in.SenderID && r.sepayStaff(ctx, *p)
}

func (r *Runtime) callTool(ctx context.Context, in agents.RunInput, call ai.ToolCall) (ToolResult, error) {
	if sepay.IsTool(call.Name) {
		if !r.sepayAuthorized(ctx, in) {
			return refusal("tool_not_allowed", "Chỉ nhân viên có Zalo đã gắn tài khoản CQA, trong cuộc trò chuyện nội bộ 1:1, mới được tra cứu SePay."), nil
		}
		result, err := r.sepay.Call(ctx, in.Agent.TenantID, call.Name, call.Arguments)
		return ToolResult{Text: result.Text, IsError: result.IsError}, err
	}
	return r.Tools.CallTool(ctx, in.Agent.TenantID, Auth{AgentToken: in.AgentToken, PermissionToken: in.PermissionToken}, call.Name, call.Arguments)
}
