package handlers

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/workers"
)

const personalZaloCaseRecorded = "Dạ, em đã ghi nhận vấn đề anh/chị báo ạ."

func personalZaloComplaintTurnID(req personalZaloChatbotRequest) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(strings.Join([]string{"personal-zalo-case",
		req.TenantID, req.ChannelID, req.AccountExternalID, req.ThreadType, req.ThreadID, req.SenderID, req.MessageID,
	}, "\x00"))).String()
}

func attachPersonalZaloComplaintGrant(ctx context.Context, p *engine.GroupPermissionContext, req personalZaloChatbotRequest) {
	p.Complaints = true
	p.ComplaintTurnID = personalZaloComplaintTurnID(req)
	// complaint_record gets only the token: it finds the turn's photos here.
	stashPersonalZaloCasePhotos(ctx, req, p.ComplaintTurnID)
	p.ComplaintMentions = personalZaloComplaintMentions(req)
	if evidence := personalZaloCaseEvidence(req).ForPermissionToken(); len(evidence.Messages) > 0 {
		p.ComplaintEvidence = &evidence
	}
	if req.ThreadType == personalZaloThreadGroup {
		// complaint_record reads the sender's role in the group live.
		p.ZaloGroupID = req.ThreadID
	}
}

func personalZaloComplaintGuide(ctx context.Context, req personalZaloChatbotRequest, customerCode string) string {
	subjectID := req.SenderID
	if req.ThreadType == personalZaloThreadGroup {
		// Personal groups cannot establish CRM membership through the OA.
		// The reply is public, so never include the sender's existing cases.
		subjectID = ""
	}
	guide := customercases.BotContext(ctx, req.TenantID, req.ChannelID, "user", subjectID, customerCode, func(cases string) string {
		return engine.BuildTaskPrompt(req.TenantID, engine.PromptComplaintBot, map[string]string{"cases": cases})
	})
	guide += "\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZComplaintRules)
	if req.ThreadType == personalZaloThreadGroup {
		guide += "\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZComplaintGroup)
	}
	return guide
}

// personalZaloCRMGroupComplaintGuide is the complaint guide of a chat linked
// to a CRM group: the open cases listed are the group's own, as the OA lists
// them for the group's members (the reply goes to that customer's group).
func personalZaloCRMGroupComplaintGuide(ctx context.Context, req personalZaloChatbotRequest, customerCode string) string {
	guide := customercases.BotContext(ctx, req.TenantID, req.ChannelID, "group", req.ThreadID, customerCode, func(cases string) string {
		return engine.BuildTaskPrompt(req.TenantID, engine.PromptComplaintBot, map[string]string{"cases": cases})
	})
	guide += "\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZComplaintRules)
	return guide + "\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZComplaintGroup)
}

func (g *personalZaloDirectGrant) allowComplaints(ctx context.Context, key string, req personalZaloChatbotRequest, identity personalZaloERPIdentity, target personalZaloComplaintTarget, staffGroupComplaint bool) error {
	// A native agent records complaints in process, as on the OA; a
	// Langflow flow needs the tenant's own flow and key.
	_, source := g.flow.FlowFor(identity.AgentType)
	native := g.flowID == agents.RuntimeNative
	if g.flowID == "" || key == "" ||
		(!native && (source != engine.LangflowSourceTenant || g.flow.APIKeySource != engine.LangflowSourceTenant)) {
		return nil
	}
	p := engine.GroupPermissionContext{
		TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID,
		AgentType: identity.AgentType, PersonalZalo: true, CustomerCode: identity.Customer.CustomerCode,
	}
	if g.permission != "" {
		current, err := engine.VerifyPermissionToken(g.permission, key)
		if err != nil {
			return err
		}
		p = *current
		if len(p.Groups) == 0 && p.CustomerCode == "" {
			// No ERP grant: the case still belongs to the verified customer.
			p.CustomerCode = identity.Customer.CustomerCode
		}
	}
	attachPersonalZaloComplaintGrant(ctx, &p, req)
	p.Simulate = g.simulate
	// A chat linked to a CRM group files its complaints under the group and
	// its primary mã KH, whoever reports them, as the OA does. Chatbot
	// replies and Internbot simulations alike. The token pins the group and
	// the primary from the access the turn arrived with, so a turn whose
	// group was relinked or got a new primary meanwhile files nothing.
	if identity.CRMGroupID != "" && req.ThreadType == personalZaloThreadGroup {
		a := req.groupAccess
		if a == nil || !a.Allowed || a.Internal || a.CRMGroupID != identity.CRMGroupID || len(a.CustomerCodes) == 0 {
			// A group without a mã KH files no customer complaint.
			return nil
		}
		p.ComplaintCRMGroupID, p.ComplaintCustomerCode = a.CRMGroupID, a.CustomerCodes[0]
		g.complaintCRMCode = a.CustomerCodes[0]
	}
	if identity.AgentType == "private" && req.ThreadType == personalZaloThreadUser {
		p.ComplaintStaffID = identity.ID
		p.ComplaintCustomerCode = target.code
		if target.raw != "" {
			p.ComplaintTurnID = target.pending.TurnID
			// The customer-code confirmation is a later message and cannot
			// supply evidence for the original complaint.
			p.ComplaintEvidence = target.pending.Evidence
		}
	}
	permission, err := engine.SignPermissionToken(p, key)
	if err != nil {
		return err
	}
	g.permission = permission
	if p.ComplaintStaffID != "" {
		// A staff chat covers multiple customers. Omit the sender's case history.
		guideReq := req
		guideReq.SenderID = ""
		g.complaintGuide = personalZaloComplaintGuide(ctx, guideReq, "")
		if target.code == "" {
			g.complaintGuide += "\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZStaffNoCode)
		} else {
			// target.code passed complaintCodeFormat, so it is a plain code.
			g.complaintGuide += "\n" + engine.BuildTaskPrompt(req.TenantID, engine.PromptPZStaffCode, map[string]string{"customer_code": target.code})
		}
	} else if p.ComplaintCRMGroupID != "" {
		g.complaintGuide = personalZaloCRMGroupComplaintGuide(ctx, req, p.ComplaintCustomerCode)
		if staffGroupComplaint {
			// Staff who call the bot in a customer group report for the
			// group's customer (see applyZaloGroupComplaintSource).
			g.complaintGuide += "\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZStaffGroup)
		}
	} else {
		g.complaintGuide = personalZaloComplaintGuide(ctx, req, p.CustomerCode)
	}
	return nil
}

func restrictPersonalZaloGuestTools(p *engine.GroupPermissionContext) {
	complaints := p.Complaints && p.ToolAllowed(agents.ToolComplaintRecord)
	p.RestrictToKnowledge()
	if complaints {
		p.AgentTools = append(p.AgentTools, agents.ToolComplaintRecord)
	}
}

func runPersonalZaloGuest(ctx context.Context, client engine.FlowRunner, cfg *config.Config, flow engine.LangflowConfig, req personalZaloChatbotRequest, scope string, complaints bool, plan agents.Plan, memory, handoverGuide string) (engine.LangflowResult, error) {
	rules := plan.GuestKnowledgeRules()
	if !complaints && !rules.Knowledge {
		return engine.RunPersonalZaloGuestKnowledge(ctx, client, flow, cfg.EncryptionKey, req.TenantID, scope, req.Text, "", "", memory, handoverGuide, false, rules)
	}
	p := engine.GroupPermissionContext{
		TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID, AgentType: "public", PersonalZalo: true,
	}
	guide := ""
	if complaints {
		attachPersonalZaloComplaintGrant(ctx, &p, req)
		guide = personalZaloComplaintGuide(ctx, req, "")
	} else {
		// A knowledge-only guest turn may carry a specialist scope, but it
		// must never gain a write tool from that agent.
		p.DryRun = true
	}
	plan.Sign(&p)
	restrictPersonalZaloGuestTools(&p)
	permission, err := engine.SignPermissionToken(p, cfg.EncryptionKey)
	if err != nil {
		return engine.LangflowResult{}, err
	}
	return engine.RunPersonalZaloGuestKnowledge(ctx, client, flow, cfg.EncryptionKey, req.TenantID, scope,
		req.Text, permission, guide, memory, handoverGuide, complaints, rules)
}

func finishPersonalZaloComplaint(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest, state customercases.ComplaintTurn, reply, staffAction string, forceHandover, staffGroup, arrivalAnswered bool,
	orderAction func(context.Context) (personalZaloDirectGrant, orderactions.ZaloHandoverOutcome),
) (string, bool, personalZaloDirectGrant, bool) {
	cleaned := customercases.StripRefs(personalZaloStripHandoverMarker(reply))
	if state.Notified {
		if cleaned == "" {
			return personalZaloCaseRecorded, true, personalZaloDirectGrant{}, false
		}
		return cleaned, false, personalZaloDirectGrant{}, false
	}
	if state.Recorded {
		// The shared case pipeline owns all notification attempts.
		return personalZaloCaseRecorded, true, personalZaloDirectGrant{}, false
	}
	if !forceHandover && (arrivalAnswered || !workers.PersonalZaloComplaintNeedsHandover(ctx, req.TenantID, req.Text)) {
		return cleaned, false, personalZaloDirectGrant{}, false
	}
	if staffGroup {
		return "Dạ, em chưa ghi nhận được khiếu nại thay khách. Anh/chị kiểm tra giúp liên kết và mã khách của nhóm trong CRM → Nhóm Zalo.", true, personalZaloDirectGrant{}, false
	}
	alertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if orderAction != nil {
		grant, outcome := orderAction(alertCtx)
		if outcome.Handled {
			return strings.TrimSpace(outcome.Reply), true, grant, outcome.OrderDraft
		}
		staffAction = joinZaloHandoverOrderEvidence(staffAction, outcome.StaffEvidence)
	}
	handoverReply := sendPersonalZaloComplaintHandover(alertCtx, cfg, channel, req, "", staffAction)
	return handoverReply, true, personalZaloDirectGrant{}, false
}
