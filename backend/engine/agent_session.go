package engine

import (
	"context"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/vietbui/chat-quality-agent/agentsession"
)

// AgentRunMeta labels an agent run (package agentsession) with what the
// turn's permission token and billing scope say about it: the chat, who
// asked, the CRM group, the agent. The token is the one the caller signed
// for this turn and is read without checking its signature: the labels are
// shown to managers and decide nothing.
func AgentRunMeta(ctx context.Context, permissionToken string, meta agentsession.Meta) agentsession.Meta {
	fill(&meta.Source, agentsession.SourceFrom(ctx))
	ask, title := agentsession.AskFrom(ctx)
	fill(&meta.Ask, ask)
	fill(&meta.Title, title)
	signed := peekPermissionToken(permissionToken)
	if signed != nil {
		meta = PermissionRunMeta(signed, meta)
	}
	if scope, ok := AIUsageScopeFrom(ctx); ok {
		fill(&meta.ChannelID, scope.ChannelID)
		fill(&meta.RequesterID, scope.SenderExternalID)
		fill(&meta.RequesterName, scope.SenderName)
		fill(&meta.GroupID, scope.GroupID)
		fill(&meta.Tier, scope.AgentType)
		fill(&meta.AgentKey, scope.AgentKey)
	}
	fill(&meta.AgentID, agentsession.AgentIDFrom(ctx, meta.AgentKey))
	if signed != nil {
		meta.Setup = agentsession.SetupFrom(ctx, meta.AgentKey, signed.AgentTools)
	}
	return meta
}

// PermissionRunMeta fills meta from a turn's permission context.
func PermissionRunMeta(p *GroupPermissionContext, meta agentsession.Meta) agentsession.Meta {
	if p == nil {
		return meta
	}
	fill(&meta.ChannelID, p.ChannelID)
	fill(&meta.RequesterID, p.ZaloUserID)
	fill(&meta.ZaloGroupID, p.ZaloGroupID)
	fill(&meta.AgentKey, p.AgentKey)
	fill(&meta.Tier, p.AgentType)
	fill(&meta.CustomerCode, p.CustomerCode)
	for _, turn := range []string{p.TurnID, p.ComplaintTurnID, p.InternalWorkTurnID} {
		fill(&meta.TurnID, turn)
	}
	fill(&meta.GroupID, p.ComplaintCRMGroupID)
	// A 1:1 customer has the CRM groups that scope their data; the first
	// names who they buy for. Staff scope is not a group.
	if meta.GroupID == "" && p.ZaloGroupID == "" && len(p.Groups) > 0 && p.Groups[0].GroupID != "private_bot" {
		meta.GroupID, meta.GroupName = p.Groups[0].GroupID, p.Groups[0].GroupName
	}
	return meta
}

func fill(dst *string, value string) {
	if *dst == "" {
		*dst = strings.TrimSpace(value)
	}
}

// peekPermissionToken decodes a permission token's claims without verifying
// it. Only for labels and the shape of a Langflow request: authorization
// always uses VerifyPermissionToken.
func peekPermissionToken(token string) *GroupPermissionContext {
	if strings.TrimSpace(token) == "" {
		return nil
	}
	claims := &permissionClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		return nil
	}
	return &claims.Permissions
}

// langflowRun starts the agent run of a Langflow flow call: the flow's
// tool calls reach the ERP MCP server with the same permission token and
// join this run there.
func langflowRun(ctx context.Context, sessionID, zaloUserID, message, flowID, permissionToken string) *agentsession.Run {
	p := peekPermissionToken(permissionToken)
	if p != nil && p.SePayLangflowTurnID != "" {
		return nil
	}
	meta := AgentRunMeta(ctx, permissionToken, agentsession.Meta{
		Runtime: agentsession.RuntimeLangflow, FlowID: flowID, ConversationKey: sessionID, Brief: message,
	})
	fill(&meta.RequesterID, zaloUserID)
	tenantID := ""
	if p != nil {
		tenantID = p.TenantID
	}
	if tenantID == "" {
		if scope, ok := langflowUsageTenant(ctx); ok {
			tenantID = scope
		}
	}
	return agentsession.Start(tenantID, agentsession.TokenKey(permissionToken), meta)
}

func langflowUsageTenant(ctx context.Context) (string, bool) {
	sink, ok := ctx.Value(langflowUsageKey{}).(langflowUsageLog)
	return sink.tenantID, ok && sink.tenantID != ""
}
