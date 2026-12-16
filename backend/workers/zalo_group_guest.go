package workers

import (
	"context"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// ZaloGroupGuestTurn deliberately has no quote, archived history, order,
// CRM identity, pending action or attachment from another participant.
type ZaloGroupGuestTurn struct {
	GroupID, SenderID, SenderName, Text, TurnID string
	Addressed                                   bool
}

func groupGuestGrant(ch models.Channel, t ZaloGroupGuestTurn, plan agents.Plan) engine.GroupPermissionContext {
	complaints := customercases.EnabledFor(ch.Metadata) && plan.Allows(agents.ToolComplaintRecord)
	p := engine.GroupPermissionContext{
		TenantID: ch.TenantID, ChannelID: ch.ID, ZaloGroupID: t.GroupID, ZaloUserID: t.SenderID,
		PersonalZalo: ch.ChannelType == "personal_zalo_import", AgentType: agents.TierPublic,
		GroupChat: true, GroupGuest: true, TurnID: t.TurnID, DryRun: !complaints,
	}
	plan.Sign(&p)
	p.RestrictToKnowledge()
	if complaints {
		p.Complaints, p.Retry, p.ComplaintTurnID = true, true, t.TurnID
		p.AgentTools = append(p.AgentTools, agents.ToolComplaintRecord)
	}
	return p
}

const groupComplaintAck = "Dạ, em đã ghi nhận vấn đề anh/chị báo ạ."

// HandleZaloGroupGuest is terminal for both transports. Do not fall through
// to normal group work, order confirmation, staff handover or group memory.
func HandleZaloGroupGuest(ctx context.Context, cfg *config.Config, ch models.Channel, t ZaloGroupGuestTurn) (string, error) {
	t.Text = strings.TrimSpace(engine.RedactPersonalZaloSecrets(t.Text))
	if t.Text == "" || t.TurnID == "" || strings.EqualFold(strings.Fields(t.Text)[0], "verify") || (!t.Addressed && !customercases.EnabledFor(ch.Metadata)) {
		return "", nil
	}
	access, err := engine.ResolveZaloGroupAccess(ctx, ch, t.GroupID, t.SenderID)
	if err != nil || !access.Allowed || !access.Guest {
		return "", err
	}
	plan, err := agents.PlanTurn(ctx, ch.TenantID, ch.ID, agents.TierPublic)
	if err != nil || plan.Mode == agents.ModeSilent || !plan.KeepGuestCandidates(customercases.EnabledFor(ch.Metadata)) {
		return "", err
	}
	if plan.NeedsRouting() {
		plan.Route(ctx, ch.TenantID, agentRouterAsk(cfg, ch.TenantID), agents.RouterInput(t.Text))
	}
	p := groupGuestGrant(ch, t, plan)
	scope := engine.AIUsageScope{ChannelID: ch.ID, SenderExternalID: t.SenderID, SenderName: t.SenderName, GroupID: t.GroupID, AgentType: agents.TierPublic, AgentKey: plan.AgentKey()}
	ctx = engine.WithAIUsageScope(ctx, scope)
	// Product defects also have an automatic server-side path. Limit this
	// path to the sender's own message, and require the same grant as MCP.
	if p.Complaints && customercases.IsZaloProductDefect(ctx, ch.TenantID, t.TurnID, t.Text) {
		if !currentGroupGuest(ctx, ch, t, access, true) {
			return "", nil
		}
		_, err := customercases.RecordZaloProductDefect(ctx, customercases.Report{
			TenantID: ch.TenantID, ChannelID: ch.ID, ZaloGroupID: t.GroupID, ZaloUserID: t.SenderID,
			SubjectType: "user", SubjectID: t.SenderID, SubjectOnly: true, TurnID: t.TurnID,
			ReporterName: t.SenderName, CustomerName: t.SenderName, Detail: t.Text,
		})
		if err != nil || !t.Addressed || !currentGroupGuest(ctx, ch, t, access, true) {
			return "", err
		}
		return groupComplaintAck, nil
	}
	if !t.Addressed {
		return "", nil
	}
	signed, err := engine.SignPermissionToken(p, cfg.EncryptionKey)
	if err != nil {
		return "", err
	}
	flow := engine.ResolveTenantLangflowConfig(engine.LoadLangflowTenantSettings(ch.TenantID), cfg)
	flow.PublicFlowID, _ = plan.Flow(flow.PublicFlowID)
	var runner engine.FlowRunner = engine.NewLangflowClient(cfg)
	if rt, ok := plan.NativeRuntime(); ok {
		runner = agents.NativeTurn{Runtime: rt, Agent: plan.Selection.Agent, Tier: agents.TierPublic, UserText: t.Text, MessageID: t.TurnID}
	}
	// A new, sender-specific public session cannot inherit a previous
	// verified participant's answers or a group chat transcript.
	session := strings.Join([]string{"group-guest", ch.ID, access.CRMGroupID, t.GroupID, t.SenderID, t.TurnID}, "\x00")
	guide := ""
	if p.Complaints {
		guide = engine.BuildTaskPrompt(ch.TenantID, engine.PromptComplaintBot, map[string]string{"cases": ""}) + "\n" + engine.TaskPromptText(ch.TenantID, engine.PromptPZComplaintGroup)
	}
	ctx = engine.WithLangflowUsageLog(ctx, ch.TenantID, scope)
	result, runErr := engine.RunPersonalZaloGuestKnowledge(ctx, runner, flow, cfg.EncryptionKey, ch.TenantID, session, t.Text, signed, guide, "", "", p.Complaints, plan.GuestKnowledgeRules())
	if !currentGroupGuest(ctx, ch, t, access, false) {
		return "", nil
	}
	if p.Complaints {
		state, err := customercases.LookupComplaintTurn(ctx, ch.TenantID, t.TurnID)
		if err != nil {
			return "", err
		}
		if state.Recorded {
			return groupComplaintAck, nil
		}
	}
	if errors.Is(runErr, engine.ErrGuestKnowledgeNotConfigured) {
		return engine.GuestKnowledgeUnavailableReply, nil
	}
	if runErr != nil {
		return "", runErr
	}
	reply, _ := engine.ParseKnowledgeImageReply(result.Text, 0)
	reply = customercases.StripRefs(normalizeLangflowReply(reply))
	if strings.Contains(reply, engine.HumanReviewMarker) {
		return engine.GuestKnowledgeUnavailableReply, nil
	}
	return reply, nil
}

func currentGroupGuest(ctx context.Context, ch models.Channel, t ZaloGroupGuestTurn, initial engine.ZaloGroupAccess, write bool) bool {
	latest, ok := engine.CurrentZaloGroupChannel(ctx, ch, t.GroupID)
	if !ok || (write && !customercases.EnabledFor(latest.Metadata)) {
		return false
	}
	return initial.Guest && initial.StillMatches(ctx, latest, t.GroupID, t.SenderID)
}

// ZaloGroupDefectAllowed applies the same public agent grant to the automatic
// defect recorder, which runs before the normal conversation router.
func ZaloGroupDefectAllowed(ctx context.Context, cfg *config.Config, ch models.Channel, text string) bool {
	if !customercases.EnabledFor(ch.Metadata) {
		return false
	}
	plan, err := agents.PlanTurn(ctx, ch.TenantID, ch.ID, agents.TierPublic)
	if err != nil || plan.Mode == agents.ModeSilent {
		return false
	}
	if plan.NeedsRouting() {
		plan.Route(ctx, ch.TenantID, agentRouterAsk(cfg, ch.TenantID), agents.RouterInput(text))
	}
	return plan.Allows(agents.ToolComplaintRecord)
}
