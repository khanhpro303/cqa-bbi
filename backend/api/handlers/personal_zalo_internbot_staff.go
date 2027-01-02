package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

// A staff member linked to the channel (personal_zalo_identity_links, or the
// account owner) who chats 1:1 with an Internbot account gets the Internbot
// draft as a direct reply, like an internal assistant. Everything else is the
// Internbot draft as it is: the same identity and ERP grant (the staff
// member's own, as in Chatbot mode), the same tools, the same wait for a turn
// written in several bubbles, and the same simulation: order and complaint
// writes are only simulated, cancel stays refused. Its prompts from AI Engine
// are written for a colleague who reads the answer, not for a customer
// (PromptPZInternbotStaffDraft, PromptPZInternbotStaffRecent,
// PromptPZInternbotStaffHandover). What they have their personal assistants do
// is real, and so is what the tools of internbotStaffTools do in their name and
// what they teach the AI (agentmemory). Staff in group chats stay silent.

// internbotStaffTools act for real in the name of the staff member an Internbot
// answers. Their turn is signed with who they are (engine.StaffMessage), as is
// that of anyone with a CQA account, for agents.ToolMessageCustomer
// and agents.StaffAppTools.
var internbotStaffTools = append([]string{agents.ToolEmailCustomer}, internbotWorkTools...)

// replyInternbotStaff runs the Internbot draft for a staff member's 1:1 turn
// and answers them in the same chat. The gateway sends it like a Chatbot
// reply, after checkPersonalZaloInternbotStaffDelivery.
func (ai personalZaloAI) replyInternbotStaff(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest, currentText string,
	channel models.Channel, mode personalZaloInternbotConfig, identity personalZaloERPIdentity, settings map[string]models.AppSetting) int {
	// A turn collected in Internbot mode only accepts a supervisor delivery,
	// and Internbot previews have no confirmation command.
	if req.TurnCollectionMode == "internbot" || identity.AgentType != agents.TierPrivate ||
		personalZaloLegacyOrderCommand.MatchString(strings.TrimSpace(currentText)) {
		return http.StatusNoContent
	}
	usage := engine.AIUsageScope{ChannelID: req.ChannelID, SenderExternalID: req.SenderID, SenderName: req.SenderName, AgentType: agents.TierPrivate}
	ctx = engine.WithLangflowUsageLog(engine.WithAIUsageScope(ctx, usage), req.TenantID, usage)
	if req.SupportsTurnCollection && len(req.InternbotTurnMessages) == 0 && !personalZaloSavesNoteNow(ctx, req, identity) {
		// Staff write in several bubbles like customers: wait for the turn
		// as Internbot does for a customer. The gateway collects it in
		// "chatbot" mode, whose collected turn may get a direct reply.
		holdInternbotCollection(ctx, req, mode)
		c.JSON(http.StatusAccepted, gin.H{"conversation_defer": gin.H{
			"mode": "chatbot", "idle_ms": personalZaloCollectionWait(ctx, channel, req).Milliseconds(),
			"max_wait_ms":        conversationturn.MaxWait.Milliseconds(),
			"immediate_keywords": agents.SaveOrders(ctx, req.TenantID, personalZaloSecondBrain(ctx, req, identity)),
		}})
		return http.StatusAccepted
	}
	defer leaveInternbotSession(ctx, req, mode)

	if err := notePersonalZaloSentFiles(ctx, req); err != nil {
		log.Printf("[my-assistants] channel %s: remember sent files: %v", req.ChannelID, err)
		return http.StatusServiceUnavailable
	}
	resolvePersonalZaloQuoteSources(ctx, &req)
	readPersonalZaloTurnImages(ctx, ai.cfg, &req)
	// Staff small talk costs and reads as it does with the OA bot.
	session, err := parsePersonalZaloSessionConfig(channel, ai.cfg)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	identity.SecondBrain = personalZaloSecondBrain(ctx, req, identity)
	notePersonalZaloTold(ctx, req, identity.SecondBrain)
	if smallTalk := personalZaloDirectSmallTalk(ctx, channel, session, req, identity, personalZaloSenderRule(ctx, req, identity)); smallTalk.Quiet {
		return http.StatusNoContent
	} else if smallTalk.Reply != "" {
		if status := recheckInternbotStaffReply(ctx, req, mode); status != http.StatusOK {
			return status
		}
		writePersonalZaloDirectReply(c, ai.cfg.EncryptionKey, req, gin.H{"reply": clipPersonalZaloInternbotText(smallTalk.Reply, personalZaloTextLimit)}, identity, personalZaloDirectGrant{})
		return c.Writer.Status()
	}
	plan := ai.routeDraftAgent(ctx, channel, req, identity.AgentType, personalZaloAgentPlan(ctx, req, identity))
	complaints := customercases.EnabledFor(channel.Metadata) && plan.Allows(agents.ToolComplaintRecord)
	history := readPersonalZaloHistory(ctx, channel, req, identity)
	memory := personalZaloChatMemory(chatmemory.WithHistorySince(ctx, history.Since), ai.cfg, channel, req, identity, models.ChatSessionSourceInternbot)
	lines := history.Lines
	if !req.sharedHistory {
		lines = internbotConversationLines(ctx, channel, req)
	}
	scope, settle, err := ai.internbotScope(ctx, channel, req, mode)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	defer settle()
	conversation := strings.TrimSpace(personalZaloReplyConversation(req, true, nil, nil) + "\n\n" + internbotConversation(req.TenantID, engine.PromptPZInternbotStaffRecent, lines))
	if !req.SentAt.IsZero() {
		conversation += "\n\nNgày tin nhắn cần xử lý theo giờ Việt Nam: " + pkg.ToVN(req.SentAt).Format(time.DateOnly)
	}
	flowCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancelFlow context.CancelFunc
		flowCtx, cancelFlow = context.WithDeadline(ctx, deadline.Add(-internbotDeliveryReserve))
		defer cancelFlow()
	}
	result, err := ai.generate(ctx, flowCtx, channel, req, settings, personalZaloAIOptions{
		scope: scope, identity: identity, draft: true, complaint: complaints, plan: plan,
		conversation: conversation, memory: memory, currentText: currentText,
		reconciliationMode: personalZaloReconciliationInternbot,
	})
	if errors.Is(err, errPersonalZaloReconciliationHandled) {
		return http.StatusNoContent
	}
	if result.settingsError {
		return http.StatusServiceUnavailable
	}
	if err != nil {
		reportPersonalZaloAIFailure(ctx, req, result.agent, err)
		if identity.SecondBrain == nil {
			return http.StatusBadGateway
		}
		// As in Chatbot mode: the draft that was made in time, or a word.
		result.reply, result.images, result.handover = "", personalZaloImageSelection{}, false
		if agents.NoteDraftText(ctx, req.TenantID, identity.SecondBrain) == "" {
			result.reply = agents.NoteTurnFailed(identity.SecondBrain)
		}
	}
	var simulated string
	if complaints {
		sims, simErr := takeInternbotSimulations(ctx, personalZaloComplaintTurnID(req))
		if simErr != nil {
			log.Printf("[internbot] read simulated complaints: %v", simErr)
		}
		simulated = formatInternbotSimulations(sims)
	}

	reply := result.orderSummary
	handover := false
	if reply == "" {
		modelHandover, handoverReply, staffAction := parsePersonalZaloInternbotHandover(result.reply)
		reply = result.reply
		if result.handover || modelHandover || engine.ZaloERPReadBlocked(ctx, result.grant.erpPermissions) {
			// What the supervisors would read: the handover line and the
			// work the model named.
			handover = true
			reply = handoverReply
			if reply == "" {
				reply = engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotStaffHandover)
			}
			if staffAction != "" {
				reply += "\n\nViệc cần làm: " + staffAction
			}
		}
	}
	reply = strings.TrimSpace(redactPersonalZaloInternbotSecrets(customercases.StripRefs(personalZaloStripHandoverMarker(reply))))
	reply, recentArrivalImagesRequested := workers.ParseRecentArrivalImageRequest(reply)
	if result.orderSummary == "" { // an order is confirmed as it was staged
		reply = channels.ZaloPlainText(reply)
	}
	if simulated != "" {
		reply = strings.TrimSpace(reply + "\n\n" + simulated)
	}
	if engine.IsZaloQuietReply(reply) {
		reply = ""
	}
	noteDraft := agents.NoteDraftText(ctx, req.TenantID, result.grant.secondBrain)
	var emailDrafts workers.CustomerEmailDrafts
	if noteDraft == "" { // else the email is shown under the next answer
		emailDrafts = personalZaloCustomerEmails(req).Drafted(ctx, dongNghiepTurnID(req))
	}
	if reply == "" && noteDraft == "" && emailDrafts.None() {
		return http.StatusNoContent
	}
	reply = agents.AddNoteDraft(clipPersonalZaloInternbotText(emailDrafts.Under(reply), personalZaloTextLimit), noteDraft)

	if status := recheckInternbotStaffReply(ctx, req, mode); status != http.StatusOK {
		return status
	}

	response := gin.H{"reply": reply}
	if !handover && result.orderSummary == "" {
		if len(result.images.sepayReportPNG) > 0 {
			if image, ok := personalZaloSePayImage(ctx, ai.cfg.EncryptionKey, req, identity.AgentType, plan.Selection.Agent.ID, result.images.sepayReportPNG); ok {
				response["images"] = []personalZaloKnowledgeImage{image}
			}
		} else {
			images := personalZaloRecentArrivalReplyImages(ctx, result.grant.erpPermissions, recentArrivalImagesRequested)
			if len(images) == 0 && !recentArrivalImagesRequested {
				images = personalZaloProductReplyImages(ctx, result.grant.advicePermissions, result.images.products)
			}
			if len(images) == 0 && !recentArrivalImagesRequested {
				images = personalZaloKnowledgeReplyImages(ctx, req.TenantID, identity.AgentType, result.images.knowledgeIDs)
			}
			if len(images) > 0 {
				response["images"] = images
			}
		}
	}
	if receipt := stageCustomerEmails(ctx, req, emailDrafts); receipt != "" {
		response["delivery_receipt"] = receipt
	}
	writePersonalZaloDirectReply(c, ai.cfg.EncryptionKey, req, response, identity, result.grant)
	return c.Writer.Status()
}

// recheckInternbotStaffReply repeats the Internbot checks right before
// answering: http.StatusOK when the reply may still go out.
func recheckInternbotStaffReply(ctx context.Context, req personalZaloChatbotRequest, mode personalZaloInternbotConfig) int {
	latest, latestMode, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return http.StatusNoContent
	}
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if latestMode.Version != mode.Version {
		return http.StatusNoContent
	}
	if eligible, err := personalZaloInternbotEligible(ctx, latest, req, latestMode); err != nil {
		return http.StatusServiceUnavailable
	} else if !eligible {
		return http.StatusNoContent
	}
	return http.StatusOK
}

// checkPersonalZaloInternbotStaffDelivery authorizes the gateway to send, on
// an Internbot channel, a reply that replyInternbotStaff wrote: the channel
// must still be in Internbot mode and the sender still linked staff. The
// signed delivery token is then checked as for a Chatbot reply.
func (ai personalZaloAI) checkPersonalZaloInternbotStaffDelivery(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest) {
	if req.ThreadType != personalZaloThreadUser {
		c.Status(http.StatusNoContent)
		return
	}
	channel, mode, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.Status(http.StatusNoContent)
		return
	}
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	eligible, err := personalZaloInternbotEligible(ctx, channel, req, mode)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if !eligible {
		c.Status(http.StatusNoContent)
		return
	}
	_, staff, err := personalZaloInternbotIdentity(ctx, channel, req)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if !staff {
		c.Status(http.StatusNoContent)
		return
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, ai.settingKeys...)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	if !personalZaloChatbotMasterEnabled(settings) {
		c.Status(http.StatusNoContent)
		return
	}
	checkPersonalZaloDelivery(c, ctx, ai.cfg.EncryptionKey, channel, req, settings)
}
