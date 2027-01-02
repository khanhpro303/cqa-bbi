package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/workers"
)

type personalZaloAI struct {
	cfg         *config.Config
	scoped      *engine.LangflowClient
	settingKeys []string
	// queue takes what is due in a chat later: the idle check of its session
	// and the word that staff will answer. nil without Redis, and in previews,
	// which are no chat.
	queue *asynq.Client
}

func newPersonalZaloAI(cfg *config.Config) personalZaloAI {
	keys := append([]string{
		agentswitch.SettingKey, intake.SessionSetting, intake.HistorySetting,
		"ai_agent_erp_token_public", "ai_agent_erp_token_private", "ai_agent_erp_token",
	}, engine.LangflowSettingKeys...)
	return personalZaloAI{
		cfg: cfg, scoped: engine.NewLangflowPreviewClient(cfg),
		settingKeys: append(keys, erpActivationKeys...),
	}
}

type personalZaloAIOptions struct {
	scope               string
	identity            personalZaloERPIdentity
	senderRule          string // personalZaloSenderRule
	guest               bool
	complaint           bool
	staffGroupComplaint bool
	staffRequest        bool
	canHandover         bool
	draft               bool
	// conversation is the recent thread as seen by the sender.
	conversation string
	// history is a 1:1 chat as the conversation of a native agent
	// (personalZaloHistory.Turns).
	history []chatmemory.RecentTurn
	// memory is what earlier sessions taught about this chat
	// (personalZaloChatMemory), added to the prompt.
	memory string
	// plan is who answers (see personalZaloAgentPlan); zero means decide here.
	plan agents.Plan
	// currentText is the authenticated newest bubble before collected history
	// is added. Reconciliation intent may be decided from this value only.
	currentText        string
	reconciliationMode string
	// scopeWait lets a live public chatbot return the strict delayed-reply
	// marker when the customer's request is outside its business or tool scope.
	scopeWait bool
}

// personalZaloAgentPlan decides who answers a personal Zalo turn. Staff in a
// 1:1 chat are the private tier; everyone else (customers, guests, groups) is
// the public tier, as on the OA.
func personalZaloAgentPlan(ctx context.Context, req personalZaloChatbotRequest, identity personalZaloERPIdentity) agents.Plan {
	tier := agents.TierPublic
	if identity.AgentType == "private" && req.ThreadType == personalZaloThreadUser {
		tier = agents.TierPrivate
	}
	plan, err := agents.PlanTurn(ctx, req.TenantID, req.ChannelID, tier)
	if err != nil {
		log.Printf("[agents] personal Zalo channel %s: %v; staying silent until routing recovers", req.ChannelID, err)
	}
	// A verified customer with an open sales mission: the mission's sales
	// agent joins the agents the channel's coordinator picks from.
	if err == nil && tier == agents.TierPublic && identity.AgentType == "public" {
		group := req.ThreadType == personalZaloThreadGroup
		if salesPlan, ok := salesmissions.PlanForCustomer(ctx, req.TenantID, personalZaloIdentityCodes(req, identity), group, plan); ok {
			log.Printf("[sales-missions] personal Zalo channel %s: sales agent joins (%s)", req.ChannelID, salesPlan.LogFields())
			plan = salesPlan
		}
	}
	return plan
}

// runner is what answers a personal Zalo turn: an agent on the native
// runtime calls its own model and MCP tools, as on the OA (the gateway's
// recent messages are in the prompt and the session's exchanges are kept by
// agents.NativeTurn); every other turn runs on the tenant's Langflow flow.
// An Internbot draft (draft) never reaches the customer, so it is left out
// of the session's transcript. history, in a 1:1 chat where the shared history
// is on, is what the agent reads instead of that transcript.
func (ai personalZaloAI) runner(req personalZaloChatbotRequest, identity personalZaloERPIdentity, plan agents.Plan, draft bool, history []chatmemory.RecentTurn) engine.FlowRunner {
	rt, ok := plan.NativeRuntime()
	if !ok {
		return ai.scoped
	}
	tier := agents.TierPublic
	if identity.AgentType == agents.TierPrivate && req.ThreadType == personalZaloThreadUser {
		tier = agents.TierPrivate
	}
	log.Printf("[agents] personal Zalo channel %s: native agent %s answers", req.ChannelID, plan.Selection.Agent.Key)
	return agents.NativeTurn{
		Runtime: rt, Agent: plan.Selection.Agent, Tier: tier,
		UserText: req.Text, MessageID: req.MessageID, Forget: draft, History: history,
	}
}

// personalZaloIdentityCodes are the mã KH a verified personal Zalo turn acts
// for: in a linked group chat, the codes the shared group policy gave the
// turn when it arrived (req.groupAccess, as its ERP grant), never a read of
// its own; else the customer's.
func personalZaloIdentityCodes(req personalZaloChatbotRequest, identity personalZaloERPIdentity) []string {
	if identity.CRMGroupID != "" {
		if a := req.groupAccess; a != nil && a.CRMGroupID == identity.CRMGroupID {
			return slices.Clone(a.CustomerCodes)
		}
		return nil
	}
	if identity.Customer.ID == "" {
		return nil
	}
	return db.GetZaloCustomerCodes(req.TenantID, identity.Customer.ID, identity.Customer.CustomerCode)
}

// routePersonalZaloAgent lets the channel's coordinator pick the agent for a
// personal Zalo message addressed to the bot when the team has more than one
// for the sender, leaning towards the agent already in the chat. The
// coordinator sees the message and its native reply context. A turn without
// text stays with the current agent.
func routePersonalZaloAgent(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest, tier string, plan agents.Plan, sessionMinutes int) agents.Plan {
	if !plan.NeedsRouting() {
		return plan
	}
	chatKey := personalZaloSessionKey(req)
	plan.Stick(ctx, chatKey)
	// A turn that only replies about works is for the agent that keeps them.
	onlyWorks := req.onlyQuotesWorks() && plan.TakeTurn(agents.ToolInternalWorkCommit)
	if tier == agents.TierPrivate && !onlyWorks { // no email waits for anyone else's yes
		personalZaloCustomerEmails(req).Keep(ctx, &plan)
	}
	if text := strings.TrimSpace(req.Text); text != "" && !onlyWorks {
		from := plan.Selection.Agent.Key
		reason := plan.Route(ctx, req.TenantID, agentRouterAsk(cfg, req.TenantID), agents.RouterInput(text)+personalZaloQuotedContext(req))
		log.Printf("[agents] personal Zalo channel %s: coordinator %s -> %s (%s) %s",
			req.ChannelID, from, plan.Selection.Agent.Key, plan.Selection.Reason, reason)
	}
	plan.Remember(ctx, chatKey, time.Duration(sessionMinutes)*time.Minute)
	return plan
}

// routeDraftAgent is routePersonalZaloAgent for an Internbot turn: the
// coordinator picks the agent of a draft by the same rule and stickiness as
// for a Chatbot reply, with the channel's session timeout.
func (ai personalZaloAI) routeDraftAgent(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, tier string, plan agents.Plan) agents.Plan {
	if !plan.NeedsRouting() {
		return plan
	}
	minutes := 30
	if ai.cfg != nil {
		if session, err := parsePersonalZaloSessionConfig(channel, ai.cfg); err == nil {
			minutes = session.SessionTimeoutMinutes
		}
	}
	return routePersonalZaloAgent(ctx, ai.cfg, req, tier, plan, minutes)
}

// personalZaloDocumentGrant is the selected specialist's document grant for
// guest and fallback turns without a verified ERP identity.
func personalZaloDocumentGrant(req personalZaloChatbotRequest, agentType string, plan agents.Plan, dryRun bool) engine.GroupPermissionContext {
	p := engine.GroupPermissionContext{
		TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID,
		AgentType: agentType, PersonalZalo: true, DryRun: dryRun,
	}
	plan.Sign(&p)
	if req.ThreadType == personalZaloThreadGroup {
		p.GroupChat, p.ZaloGroupID = true, req.ThreadID
	}
	p.RestrictToKnowledge()
	return p
}

// personalZaloAgentScope signs personalZaloDocumentGrant with the agent token
// that goes with it. p is the grant as signed, for the prompt to follow
// (agents.Plan.ForGrant).
func personalZaloAgentScope(cfg *config.Config, req personalZaloChatbotRequest, agentType string, plan agents.Plan, dryRun bool) (p engine.GroupPermissionContext, permission, agentToken string, err error) {
	if cfg == nil || cfg.EncryptionKey == "" {
		return p, "", "", errors.New("specialist permission signing is unavailable")
	}
	p = personalZaloDocumentGrant(req, agentType, plan, dryRun)
	permission, err = engine.SignPermissionToken(p, cfg.EncryptionKey)
	if err != nil {
		return p, "", "", err
	}
	agentToken, err = signKnowledgePreviewToken(cfg.EncryptionKey, req.TenantID, agentType)
	if err != nil {
		return p, "", "", err
	}
	return p, permission, agentToken, nil
}

// joinPersonalZaloPrompt joins the blocks of a prompt that are not blank.
func joinPersonalZaloPrompt(blocks ...string) string {
	return strings.TrimSpace(strings.Join(slices.DeleteFunc(blocks, func(block string) bool {
		return strings.TrimSpace(block) == ""
	}), "\n\n"))
}

type personalZaloAIResult struct {
	reply         string
	images        personalZaloImageSelection
	grant         personalZaloDirectGrant
	handover      bool
	complaint     bool
	settingsError bool
	caseTurnID    string
	caseText      string
	orderSummary  string
	// aboutWorks: the agent was given the works that the turn replies to.
	aboutWorks bool
	// agent is who the turn went to, to name its model when it fails.
	agent agents.Agent
}

func personalZaloAIHandoverGuide(channel models.Channel, staffRequest bool) string {
	guide := personalZaloHandoverPrompt(channel)
	if guide == "" && staffRequest {
		return engine.TaskPromptText(channel.TenantID, engine.PromptPZHandover)
	}
	return guide
}

func personalZaloAIHandoverGuideEligible(req personalZaloChatbotRequest, staffRequest bool) bool {
	return staffRequest || (req.taggedHandoverEligible && len(personalZaloTurnMentions(req)) > 0)
}

func (ai personalZaloAI) generate(ctx, flowCtx context.Context, channel models.Channel, req personalZaloChatbotRequest,
	settings map[string]models.AppSetting, options personalZaloAIOptions) (personalZaloAIResult, error) {
	result := personalZaloAIResult{complaint: options.complaint}
	flow := engine.ResolveTenantLangflowConfig(settings, ai.cfg)
	plan := options.plan
	if plan.Mode == "" {
		plan = personalZaloAgentPlan(ctx, req, options.identity)
	}
	if plan.Mode == agents.ModeSilent {
		// No agent of this channel's team serves the sender: people answer.
		return personalZaloAIResult{}, nil
	}
	complaints := options.complaint
	if options.guest && options.draft {
		// The chatbot narrows a guest's agents before its coordinator picks
		// one; a draft's agent was picked among all of them.
		complaints = complaints && plan.KeepGuestCandidates(true) && plan.Allows(agents.ToolComplaintRecord)
		if !complaints {
			plan.KeepGuestCandidates(false)
		}
	}
	// The cost of the turn goes to the agent that answers it, also after the
	// coordinator or a sales mission picked another one.
	ctx = engine.WithUsageAgentKey(ctx, plan.AgentKey())
	flowCtx = engine.WithUsageAgentKey(flowCtx, plan.AgentKey())
	result.agent = plan.Selection.Agent
	runner := ai.runner(req, options.identity, plan, options.draft, options.history)
	native := engine.RunsWithoutLangflow(runner)

	handoverGuide := ""
	if !options.draft && options.canHandover {
		handoverGuide = personalZaloAIHandoverGuide(channel, personalZaloAIHandoverGuideEligible(req, options.staffRequest))
	}
	allowQuiet := options.draft || req.ThreadType == personalZaloThreadGroup
	// turnGuide follows the shared reply rules on every path below.
	turnGuide := options.conversation
	if options.scopeWait && !options.draft {
		turnGuide = joinPersonalZaloPrompt(turnGuide, engine.ZaloScopeWaitGuide)
	}
	// Customer and guest turns answered from documents follow the same
	// evidence rules as on the OA (AI Engine "Trả lời dựa trên tài liệu").
	if !options.staffRequest && options.identity.AgentType != agents.TierPrivate &&
		plan.UsesRule(engine.PromptGuestKnowledge) {
		turnGuide = joinPersonalZaloPrompt(turnGuide, engine.KnowledgeGrounding(req.TenantID))
	}
	if req.Text == "" {
		who := "Khách"
		if req.fromStaff() {
			who = "Nhân viên"
		}
		if personalZaloTurnHasPhoto(req) {
			req.Text = who + " gửi ảnh đính kèm."
		} else if personalZaloHasVideo(personalZaloWorkAttachments(req)) {
			req.Text = who + " gửi video đính kèm."
		} else if slices.ContainsFunc(personalZaloWorkAttachments(req), personalZaloFileAttachment) {
			req.Text = who + " gửi tệp đính kèm."
		}
	}
	turnGuide = joinPersonalZaloPrompt(turnGuide, personalZaloChatFiles(flowCtx, ai.cfg, req))
	flowCtx = agentsession.WithAsk(flowCtx, req.Text, "")

	switch {
	case options.guest:
		// flowCtx: what this turn reads before the model answers must not use
		// up the time kept for telling staff.
		signed := personalZaloGuestGrant(flowCtx, req, plan, complaints, options.draft)
		permission, err := engine.SignPermissionToken(signed, ai.cfg.EncryptionKey)
		if err != nil {
			result.settingsError = true
			return result, err
		}
		complaintGuide := ""
		if complaints {
			complaintGuide = personalZaloComplaintGuide(flowCtx, req, "")
		}
		channelGuide := handoverGuide
		if options.draft {
			channelGuide = engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotDraft)
		}
		guest := plan.GuestTurn(&signed, allowQuiet)
		if !options.draft {
			flowCtx = agents.WithSetup(flowCtx, guest.Setup)
		}
		// The channel's own rules come after the shared ones, so they have
		// the last word, as on the OA.
		prompt := joinPersonalZaloPrompt(guest.Prompt, channelGuide, turnGuide)
		response, err := engine.RunPersonalZaloGuest(flowCtx, runner, flow, ai.cfg.EncryptionKey, req.TenantID, options.scope,
			req.Text, permission, prompt, complaintGuide, options.memory, complaints, options.draft, guest.Rules)
		if errors.Is(err, engine.ErrGuestKnowledgeNotConfigured) {
			result.reply = engine.GuestKnowledgeUnavailableReply
			return result, nil
		}
		if plan.UsesRule(engine.PromptPZKnowledgeImages) {
			result.reply, result.images.knowledgeIDs = engine.ParsePersonalZaloKnowledgeImageReply(response.Text)
		} else {
			result.reply, _ = engine.ParseKnowledgeImageReply(response.Text, 0)
		}
		return result, err
	case options.identity.AgentType != "":
		// A greeting reaches the agent like any other message, as on the
		// OA: how to answer it is in the prompt (personal_zalo_direct_turn),
		// not a word list here.
		var target personalZaloComplaintTarget
		staffChat := options.identity.AgentType == agents.TierPrivate && req.ThreadType == personalZaloThreadUser
		staffComplaint := options.complaint && !options.draft && staffChat
		if staffComplaint {
			target = resolvePersonalZaloComplaintTarget(flowCtx, req, options.identity.ID, options.scope)
			if target.recorded {
				return personalZaloAIResult{reply: personalZaloCaseRecorded}, nil
			}
			if target.reply != "" && target.raw != "" {
				return personalZaloAIResult{reply: target.ask(ctx)}, nil
			}
			if target.raw == "" && target.reply == personalZaloComplaintNeedCode && personalZaloHandoverRequested(req.Text) &&
				!explicitComplaintProblem.MatchString(foldDebtSearch(req.Text)) {
				return personalZaloAIResult{handover: true}, nil
			}
		}
		grant, err := preparePersonalZaloDirectGrant(ctx, ai.cfg, req, options.identity, flow, options.scope, settings, plan, options.draft)
		if err == nil && grant.erpPermissions != nil && grant.erpPermissions.PersonalZaloOrderScope != "" {
			p := grant.erpPermissions
			if plan.Allows("order_cart_update") {
				p.CartReplyModel = personalZaloCartReplyModel(ctx, channel, req)
			}
			if plan.Allows("order_cart_checkout") {
				p.CartTurn = engine.NewCartTurn(ctx, req.MessageID, redactPersonalZaloInternbotSecrets(options.currentText))
			}
			if p.CartTurn != nil || p.CartReplyModel != "" {
				grant.permission, err = engine.SignPermissionToken(*p, ai.cfg.EncryptionKey)
			}
		}
		if err == nil && options.complaint {
			// An Internbot draft simulates the complaint write.
			grant.simulate = options.draft
			err = grant.allowComplaints(ctx, ai.cfg.EncryptionKey, req, options.identity, target, options.staffGroupComplaint)
		}
		if err == nil && grant.agentToken != "" {
			var guide string
			grant.reconciliationID, grant.permission, guide, err = personalZaloReconciliationGuide(
				ctx, ai.cfg, req, options.currentText, options.reconciliationMode, plan, grant.permission)
			grant.reconciliationGuide = guide
			if grant.reconciliationID != "" {
				current, _ := json.Marshal(redactPersonalZaloPairingCodes(options.currentText))
				grant.reconciliationCurrent = string(current)
			}
			grant.reconciliationConfig = ai.cfg
		}
		if errors.Is(err, errPersonalZaloGroupScopeChanged) {
			return result, err
		}
		if err != nil {
			result.settingsError = true
			return result, err
		}
		if options.draft {
			draftGuide := engine.PromptPZInternbotDraft
			if staffChat {
				draftGuide = engine.PromptPZInternbotStaffDraft
			}
			grant.draftGuide = engine.TaskPromptText(req.TenantID, draftGuide)
			if options.memory != "" {
				grant.draftGuide += "\n\n" + options.memory
			}
		}
		conversationKey := strings.Join([]string{req.AccountExternalID, req.ThreadType, req.ThreadID}, "\x00")
		catalogGuide, cleanup := catalogimage.PrepareTurn(flowCtx, ai.cfg, grant.advicePermissions, conversationKey, catalogImageMessages(req))
		defer cleanup()
		replyParts := plan.ReplyGuideParts(req.TenantID, allowQuiet, true)
		if !options.draft {
			flowCtx = agents.WithSetup(flowCtx, plan.Setup(options.identity.AgentType, allowQuiet, true, replyParts))
		}
		grant.replyGuide = joinPersonalZaloPrompt(agents.JoinReplyGuide(replyParts), turnGuide) + catalogGuide
		if p := grant.erpPermissions; p != nil && p.PersonalZaloOrderScope != "" && plan.UsesRule(engine.PromptOrderCart) {
			grant.replyGuide = workers.AppendOrderCartContext(flowCtx, req.TenantID, chatOrderWorkKey(p), p, grant.replyGuide)
		}
		// Đồng nghiệp: a verified staff member chatting 1:1 with the agent
		// that holds the internal work tools.
		if staffChat && plan.UsesRule(engine.PromptInternalWorkGuide) {
			appendGuide := engine.AppendInternalWorkGuide
			if options.draft {
				appendGuide = engine.AppendInternbotWorkGuide
			}
			// The guide comes with the tools it is about, never without them.
			switch served, linked := personalZaloInternalWorkServed(ctx, channel, req, plan, options.draft); {
			case served:
				grant.replyGuide = appendGuide(grant.replyGuide, req.TenantID,
					dongNghiepStaffName(ctx, req.TenantID, options.identity.ID), time.Now())
				if !options.draft { // An Internbot assigns nothing.
					grant.replyGuide = engine.AppendProposedDueGuide(ctx, grant.replyGuide, req.TenantID, channel.ID)
				}
			case !linked:
				grant.replyGuide = engine.AppendInternalWorkUnlinked(grant.replyGuide, req.TenantID)
			}
			grant.replyGuide = engine.AppendQuotedWorkGuide(grant.replyGuide, req.TenantID, req.quotedWorks)
			result.aboutWorks = len(req.quotedWorks) > 0
		} else if len(req.quotedWorks) > 0 {
			// The rest of the turn went to an agent without those tools.
			notePersonalZaloQuotedWorks(ctx, channel, req)
		}
		// What this staff member taught the AI (long-term memory), and the
		// assistants they run from this chat.
		for _, block := range []string{grant.staffMemory, grant.assistants} {
			if block != "" {
				grant.replyGuide = strings.TrimSpace(grant.replyGuide + "\n\n" + block)
			}
		}
		// Sales missions: same guide and brief as the OA bot (no floor price).
		if p := grant.erpPermissions; p != nil && plan.UsesRule(engine.PromptSalesMissionGuide) {
			grant.replyGuide = salesmissions.AppendPrompt(flowCtx, req.TenantID, p, grant.replyGuide)
		}
		if !options.draft {
			grant.memory = options.memory
			grant.handoverGuide = handoverGuide
		}
		if target.raw != "" {
			result.caseTurnID = target.pending.TurnID
			result.caseText = target.pending.Text
			grant.complaintGuide += "\n" + engine.TaskPromptText(req.TenantID, engine.PromptPZStaffConfirmed)
			req.Text = target.pending.Text + "\n\nMã khách đã xác nhận: " + target.code
			flowCtx = agentsession.WithAsk(flowCtx, req.Text, "")
		}
		result.grant = grant
		result.reply, result.images, err = grant.run(flowCtx, runner, channel, req)
		// Read with the turn's own context: the flow's may have run out
		// together with the model.
		summary, readErr := personalZaloPreparedOrder(ctx, grant.erpPermissions)
		if readErr == nil && summary != "" {
			result.orderSummary = summary
			return result, nil
		}
		if readErr != nil {
			// The turn prepared a draft that cannot be read now: no
			// confirmation goes out, and the model's own text must not stand
			// in for one. The model's error, if any, is kept as it is.
			log.Printf("[personal-zalo-order] %v", readErr)
			result.reply, result.images = personalZaloOrderDeliveryUnavailable, personalZaloImageSelection{}
		}
		if staffComplaint {
			turnID := personalZaloComplaintTurnID(req)
			if result.caseTurnID != "" {
				turnID = result.caseTurnID
			}
			var refusal string
			if db.RedisClient != nil {
				refusal, _ = db.RedisClient.GetDel(ctx, personalZaloComplaintRefusalKey(turnID)).Result()
			}
			if target.reply != "" {
				if refusal != "" || strings.Contains(result.reply, personalZaloComplaintCodeMarker) ||
					workers.PersonalZaloComplaintNeedsHandover(flowCtx, req.TenantID, req.Text, options.senderRule) {
					return personalZaloAIResult{reply: target.ask(ctx)}, nil
				}
				result.complaint = false
			} else if refusal != "" {
				if recorded, _ := customercases.TurnCaseState(ctx, req.TenantID, turnID); !recorded {
					return personalZaloAIResult{reply: refusal}, nil
				}
			}
		}
		if target.raw != "" {
			if recorded, _ := customercases.TurnCaseState(ctx, req.TenantID, result.caseTurnID); recorded {
				_ = completePersonalZaloComplaintConfirmation.Run(ctx, db.RedisClient, []string{target.key, target.receiptKey},
					target.raw, target.code, personalZaloComplaintConfirmTTL.Milliseconds()).Err()
			} else {
				return personalZaloAIResult{reply: "Dạ, em chưa ghi nhận được khiếu nại. Anh/chị thử nhắn lại mã khách đã xác nhận giúp em ạ."}, nil
			}
		}
		return result, err
	default:
		flowID, _ := plan.Flow(flow.PublicFlowID)
		if !native && (flow.APIURL == "" || flow.PublicFlowID == "" || canonicalAIFlowID(flow.PublicFlowID) == canonicalAIFlowID(flow.FlowID) ||
			canonicalAIFlowID(flowID) == canonicalAIFlowID(flow.FlowID)) {
			return result, nil
		}
		signed, permission, agentToken, err := personalZaloAgentScope(ai.cfg, req, "public", plan, false)
		if err != nil {
			result.settingsError = true
			return result, err
		}
		prompt := strings.TrimSpace(plan.BasePrompt())
		if prompt != "" {
			// Never the whole prompt: an empty one keeps the flow's own.
			if options.memory != "" {
				prompt += "\n\n" + options.memory
			}
		}
		input, prompt := addPersonalZaloHandoverGuide(req.Text, prompt, handoverGuide)
		input, prompt = engine.AddZaloReplyGuide(input, prompt,
			joinPersonalZaloPrompt(plan.ForGrant(&signed).ReplyGuide(req.TenantID, allowQuiet, true), turnGuide))
		if plan.UsesRule(engine.PromptProductAdvice) && !plan.GuidesOnDemand() {
			input, prompt = engine.AddProductAdviceInstruction(req.TenantID, input, prompt)
		}
		input, prompt = (engine.PromotionTurnGuidance{}).AddFallback(req.TenantID, input, prompt)
		response, err := runner.RunFlowWithCustomerUsage(flowCtx, options.scope, options.scope,
			input, flow.APIURL, flow.APIKey, flowID, "", permission, agentToken, prompt)
		result.reply, _ = engine.ParseKnowledgeImageReply(response.Text, 0)
		return result, err
	}
}
