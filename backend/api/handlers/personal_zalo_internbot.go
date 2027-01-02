package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/gorm"
)

const personalZaloInternbotProtocol = "personal-zalo-internbot-v1"
const internbotDeliveryReserve = 6 * time.Second
const internbotERPReadPrefix = "internbot-erp:"
const personalZaloInternbotTagGuide = `Trong tin nhắn hiện tại, mỗi đoạn [tag Zalo: "…"] chứa tên hiển thị của một người được gắn thẻ. Hãy đọc tên đó như một tên riêng. Nếu khách dùng tag để gọi người đó, hãy trả lời phần họ hỏi sau lời gọi. Nếu câu hỏi nói về người được tag, hãy giữ tên đó làm ngữ cảnh.`

func redactPersonalZaloInternbotSecrets(text string) string {
	return engine.RedactPersonalZaloSecrets(redactPersonalZaloPairingCodes(text))
}

func personalZaloInternbotChannel(ctx context.Context, req personalZaloChatbotRequest) (models.Channel, personalZaloInternbotConfig, error) {
	var channel models.Channel
	err := db.DB.WithContext(ctx).Select("id", "tenant_id", "channel_type", "external_id", "metadata", "is_active", "personal_zalo_auto_reply_enabled").
		Where("id = ? AND tenant_id = ? AND channel_type = ?", req.ChannelID, req.TenantID, "personal_zalo_import").
		Take(&channel).Error
	if err != nil {
		return channel, personalZaloInternbotConfig{}, err
	}
	mode, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	return channel, mode, err
}

func (ai personalZaloAI) handleInternbotTurn(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest, currentText string) bool {
	channel, settings, err := personalZaloInternbotChannel(ctx, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.Status(http.StatusNoContent)
		return true
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "internbot_settings_unavailable"})
		return true
	}
	if settings.Mode != "internbot" {
		return false
	}
	// "chatbot" collection is the turn of a linked staff member 1:1, which
	// Internbot answers directly (replyInternbotStaff).
	if req.TurnCollectionMode != "" && req.TurnCollectionMode != "internbot" && req.TurnCollectionMode != "chatbot" {
		c.Status(http.StatusNoContent)
		return true
	}
	if status := ai.generateInternbotDelivery(c, ctx, req, currentText, channel, settings); !c.Writer.Written() {
		if status == http.StatusServiceUnavailable {
			// Nothing was drafted: a passing fault the gateway retries,
			// as it does for a collected Internbot turn.
			personalZaloRetryTurn(c, "internbot_unavailable")
		} else {
			c.Status(status)
		}
	}
	return true
}

func (ai personalZaloAI) generateInternbotDelivery(c *gin.Context, ctx context.Context, req personalZaloChatbotRequest, currentText string,
	channel models.Channel, mode personalZaloInternbotConfig) int {
	eligible, err := personalZaloInternbotEligible(ctx, channel, req, mode)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if !eligible {
		return http.StatusNoContent
	}
	if len(req.InternbotTurnMessages) > 0 && req.InternbotTurnMessages[0].SentAt.Before(mode.ActivatedAt) {
		return http.StatusNoContent
	}
	if _, verification := personalZaloVerificationCommand(req.Text); verification {
		return http.StatusNoContent
	}
	req.Text = strings.TrimSpace(redactPersonalZaloInternbotSecrets(req.Text))
	if req.Text == "" && !personalZaloTurnHasPhoto(req) && len(personalZaloWorkAttachments(req)) == 0 {
		return http.StatusNoContent
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, req.TenantID, ai.settingKeys...)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if !personalZaloChatbotMasterEnabled(settings) {
		return http.StatusNoContent
	}
	identity, staff, err := personalZaloInternbotIdentity(ctx, channel, req)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	req.staffSender = staff && req.ThreadType == personalZaloThreadUser
	req.sharedHistory = intake.ParseMode(settings[intake.HistorySetting].ValuePlain).For(staff)
	if staff {
		// Staff replying to a private work alert are noted and acknowledged
		// here too.
		if req.ThreadType == personalZaloThreadUser && !personalZaloReplyIsOperational(req, personalZaloSessionConfig{}) {
			reply, whole, err := answerPersonalZaloWorkAlert(ctx, &req, true)
			if err != nil {
				log.Printf("[internal-work-alert] reply on personal Zalo %s not noted: %v", channel.ID, err)
				return http.StatusServiceUnavailable
			}
			if reply != "" {
				sendPersonalZaloWorkAlertAck(ctx, channel, req, reply)
				req.Text = strings.TrimSpace(redactPersonalZaloInternbotSecrets(req.Text))
				currentText = req.Text
			}
			if whole {
				return http.StatusNoContent
			}
		}
		// The person in charge of a sales mission answering the bot: the
		// answer is taken and acknowledged here too.
		if req.ThreadType == personalZaloThreadUser {
			if reply := personalZaloSalesManagerReply(ctx, req, identity); reply.Handled {
				go func(ctx context.Context) {
					if reply.Ack != "" {
						if _, err := sendSalesPersonalZaloText(ctx, channel, "user", req.ThreadID, reply.Ack, time.Now().Add(-time.Second)); err != nil {
							log.Printf("[sales-missions] ack on personal Zalo %s not sent: %v", channel.ID, err)
						}
					}
					reply.FollowUp(ctx)
				}(context.WithoutCancel(ctx))
				return http.StatusNoContent
			}
			// A linked staff member chatting 1:1 gets the same draft,
			// answered to them directly (personal_zalo_internbot_staff.go).
			return ai.replyInternbotStaff(c, ctx, req, currentText, channel, mode, identity, settings)
		}
		// Staff in a group chat: Internbot stays silent.
		return http.StatusNoContent
	}
	if req.TurnCollectionMode == "chatbot" {
		// A staff turn collected for a direct reply; the sender is no
		// longer staff.
		return http.StatusNoContent
	}
	// Internbot previews have no confirmation command or write path.
	if personalZaloLegacyOrderCommand.MatchString(strings.TrimSpace(currentText)) {
		return http.StatusNoContent
	}
	rawText := req.Text
	req.WorkRawText = &rawText
	originalRequest := req
	hasTaggedPeople := req.ThreadType == personalZaloThreadGroup && req.InternbotText != ""
	if hasTaggedPeople {
		annotated := strings.TrimSpace(redactPersonalZaloInternbotSecrets(req.InternbotText))
		if len(req.InternbotTurnMessages) > 1 {
			parts := make([]string, 0, len(req.InternbotTurnMessages))
			for _, message := range req.InternbotTurnMessages[:len(req.InternbotTurnMessages)-1] {
				parts = append(parts, strings.TrimSpace(redactPersonalZaloInternbotSecrets(message.Text)))
			}
			parts = append(parts, annotated)
			req.Text = strings.Join(parts, "\n")
		} else {
			req.Text = annotated
		}
		if req.Text == "" && !personalZaloTurnHasPhoto(req) && len(personalZaloWorkAttachments(req)) == 0 {
			return http.StatusNoContent
		}
	}
	// Internbot drafts and collection decisions are customer AI usage.
	usage := engine.AIUsageScope{ChannelID: req.ChannelID, SenderExternalID: req.SenderID, SenderName: req.SenderName, AgentType: "public"}
	ctx = engine.WithLangflowUsageLog(engine.WithAIUsageScope(ctx, usage), req.TenantID, usage)
	if req.SupportsTurnCollection && len(req.InternbotTurnMessages) == 0 {
		holdInternbotCollection(ctx, req, mode)
		c.JSON(http.StatusAccepted, gin.H{"conversation_defer": gin.H{
			"mode": "internbot", "idle_ms": personalZaloCollectionWait(ctx, channel, req).Milliseconds(),
			"max_wait_ms": conversationturn.MaxWait.Milliseconds(),
		}})
		return http.StatusAccepted
	}
	defer leaveInternbotSession(ctx, req, mode)
	if handled, status := ai.handleInternbotProductDefect(c, ctx, originalRequest, mode, identity); handled {
		return status
	}
	var quotedWork []casework.Result
	if personalZaloHasQuotedWorkCandidate(req) {
		session, err := parsePersonalZaloSessionConfig(channel, ai.cfg)
		if err != nil {
			return http.StatusServiceUnavailable
		}
		if !personalZaloReplyIsOperational(req, session) {
			matched, outcomes, matchErr := personalZaloRecordQuotedWork(ctx, channel, &req, "internbot")
			quotedWork = outcomes
			if matchErr != nil {
				return http.StatusServiceUnavailable
			}
			if matched {
				note, events := internbotSavedWorkUpdates(quotedWork)
				if note == "" {
					return http.StatusNoContent
				}
				originalRequest.WorkAttachmentNotice = casework.AttachmentNotice(outcomes[0].Work, personalZaloWorkAttachments(originalRequest))
				text := formatPersonalZaloInternbotWorkNote(originalRequest, note)
				return writeInternbotWorkDelivery(c, ai.cfg.EncryptionKey, originalRequest, mode, identity, text, events)
			}
			if req.WorkMessageID != originalRequest.WorkMessageID {
				originalRequest = req
			}
		}
	}
	requestedHandover := personalZaloHandoverRequested(req.Text)

	resolvePersonalZaloQuoteSources(ctx, &req)
	readPersonalZaloTurnImages(ctx, ai.cfg, &req)
	originalRequest.CurrentVideoContext = req.CurrentVideoContext
	originalRequest.CurrentImageContext = req.CurrentImageContext
	// With complaint handling on, the draft runs the chatbot's complaint
	// flow (complaint_record and its guide), simulated: nothing is written
	// and the supervisors see what would have been recorded. A bot that
	// cannot record complaints hands the turn over, as before.
	plan := personalZaloAgentPlan(ctx, req, identity)
	complaints := customercases.EnabledFor(channel.Metadata) && plan.Allows(agents.ToolComplaintRecord)
	// Mark the collected customer turn even when it needs no draft.
	history := readPersonalZaloHistory(ctx, channel, req, identity)
	memory := personalZaloChatMemory(chatmemory.WithHistorySince(ctx, history.Since), ai.cfg, channel, req, identity, models.ChatSessionSourceInternbot)
	if req.ThreadType == personalZaloThreadGroup && personalZaloPhotoTurnClaimed(ctx, originalRequest) {
		// Uncaptioned photos that a complaint recorded from another
		// member's message already carries: that draft covered them.
		return http.StatusNoContent
	}
	lines := internbotConversationLines(ctx, channel, req)
	items, savedWork, previousWork, err := internbotTurnWork(ctx, req)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	var decision internbotWorkDecision
	if savedWork == nil {
		decision = decideInternbotWork(ctx, req, lines, items, previousWork)
	}
	var permissionAction string
	if savedWork != nil {
		permissionAction = savedWork.PermissionAction
	}
	linked := savedWork != nil && permissionAction != ""
	workContext := formatInternbotWorkContext(items, req.SenderID)
	classifyGroup := !linked && req.ThreadType == personalZaloThreadGroup && !req.BotMentioned && !requestedHandover
	label := ""
	if classifyGroup {
		classifierLines := append([]string(nil), lines...)
		if workContext != "" {
			classifierLines = append(classifierLines, workContext)
		}
		label = workers.ClassifyPersonalZaloGroupTurn(ctx, req.TenantID,
			internbotGroupClassifierInput(req, classifierLines))
	}
	// A 1:1 customer turn gets the OA's small-talk check, as a Chatbot reply
	// does: a long run of small talk is drafted with the short prompt, or
	// not drafted at all.
	var smallTalk workers.DirectSmallTalkResult
	if !linked && req.ThreadType == personalZaloThreadUser && !requestedHandover && identity.AgentType == agents.TierPublic &&
		!salesmissions.Negotiating(ctx, req.TenantID, personalZaloIdentityCodes(req, identity)) {
		session, err := parsePersonalZaloSessionConfig(channel, ai.cfg)
		if err != nil {
			return http.StatusServiceUnavailable
		}
		smallTalk = personalZaloDirectSmallTalk(ctx, channel, session, req, identity, "")
		if smallTalk.Quiet || smallTalk.Reply != "" {
			label = "CASUAL"
		}
	}
	if !linked && label != "CASUAL" {
		// The channel's coordinator picks the agent for the draft, as it
		// does for a Chatbot reply and on the OA.
		plan = ai.routeDraftAgent(ctx, channel, req, identity.AgentType, plan)
		complaints = customercases.EnabledFor(channel.Metadata) && plan.Allows(agents.ToolComplaintRecord)
	}
	handover := !linked && !complaints && (requestedHandover || label == "HANDOVER" || smallTalk.Label == "HANDOVER" && customercases.EnabledFor(channel.Metadata))
	if !linked && label == "" && smallTalk.Label == "" && !handover && !complaints && customercases.EnabledFor(channel.Metadata) {
		handover = workers.PersonalZaloComplaintNeedsHandover(ctx, req.TenantID, req.Text, "")
	}
	arrivalAnswered := false
	var result personalZaloAIResult
	var simulated []internbotSimulation
	var simulationErr error
	readSimulations := func() {
		simulated, simulationErr = takeInternbotSimulations(ctx, personalZaloComplaintTurnID(req))
		if simulationErr != nil {
			log.Printf("[internbot] read simulated complaints: %v", simulationErr)
		}
	}
	result.reply = smallTalk.Reply
	staffAction := permissionAction
	productRequest, modelStaffWork := false, false
	if permissionAction != "" {
		handover = true
		result.reply = engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotHandover)
	}
	if !linked && !handover && label != "CASUAL" {
		scope, settle, err := ai.internbotScope(ctx, channel, req, mode)
		if err != nil {
			return http.StatusServiceUnavailable
		}
		defer settle()
		recent := lines // enough to sort the turn by; the draft reads them whole
		if req.sharedHistory {
			recent = history.Lines
		}
		conversation := strings.TrimSpace(personalZaloReplyConversation(req, false, nil, nil) + "\n\n" + internbotConversation(req.TenantID, engine.PromptPZInternbotRecent, recent))
		if !req.SentAt.IsZero() {
			conversation += "\n\nNgày tin nhắn cần xử lý theo giờ Việt Nam: " + pkg.ToVN(req.SentAt).Format(time.DateOnly)
		}
		if workContext != "" {
			conversation = strings.TrimSpace(conversation + "\n\n" + workContext)
		}
		if req.ThreadType == personalZaloThreadGroup {
			conversation += "\n\n" + internbotGroupTurnGuide + internbotCollectedContext(req)
		}
		if hasTaggedPeople {
			conversation = strings.TrimSpace(personalZaloInternbotTagGuide + "\n\n" + conversation)
		}
		flowCtx := ctx
		if deadline, ok := ctx.Deadline(); ok {
			var cancelFlow context.CancelFunc
			flowCtx, cancelFlow = context.WithDeadline(ctx, deadline.Add(-internbotDeliveryReserve))
			defer cancelFlow()
		}
		result, err = ai.generate(ctx, flowCtx, channel, req, settings, personalZaloAIOptions{
			scope: scope, identity: identity, guest: identity.AgentType == "", draft: true,
			complaint: complaints, plan: plan, conversation: conversation, memory: memory,
			currentText: currentText, reconciliationMode: personalZaloReconciliationInternbot,
		})
		if errors.Is(err, errPersonalZaloReconciliationHandled) || errors.Is(err, errPersonalZaloGroupScopeChanged) {
			return http.StatusNoContent
		}
		lookupBlocked := engine.ZaloERPReadBlocked(ctx, result.grant.erpPermissions)
		if complaints && (!lookupBlocked || result.orderSummary != "") {
			readSimulations()
		}
		if result.orderSummary != "" {
			// A turn can simulate an order and a complaint: the supervisors
			// see both.
			text := result.orderSummary
			if complaint := formatInternbotSimulations(simulated); complaint != "" {
				text += "\n\n" + complaint
			}
			return replyPersonalZaloInternbotOrder(c, ai.cfg, originalRequest, mode, identity, result.grant, text)
		}
		if result.settingsError {
			return http.StatusServiceUnavailable
		}
		if err != nil {
			reportPersonalZaloAIFailure(ctx, req, result.agent, err)
			if !lookupBlocked && !engine.AIFailureHandoverEnabled(channel.Metadata) {
				return http.StatusBadGateway
			}
			// The supervisors are the people to hand to: they get the
			// customer's message with the handover sentence.
			result = personalZaloAIResult{handover: true}
			if ctx.Err() != nil {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancel()
			}
		}
		modelHandover, customerReply, action := parsePersonalZaloInternbotHandover(result.reply)
		handover = simulationErr != nil || result.handover || modelHandover
		staffAction = action
		modelStaffWork = modelHandover && action != ""
		if next, ok := engine.ZaloProductRequestAction(action); ok && modelHandover && !lookupBlocked && simulationErr == nil && len(simulated) == 0 {
			if engine.HasZaloProductLookupMiss(ctx, result.grant.erpPermissions) {
				staffAction, productRequest = next, true
			} else {
				staffAction, handover = "", result.handover
				customerReply, result.reply = engine.ZaloProductRequestUnconfirmed, engine.ZaloProductRequestUnconfirmed
			}
		}
		if lookupBlocked {
			handover = true
			customerReply = engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotHandover)
			_, staffAction = draftPersonalZaloInternbotHandover(ctx, req, lines, true)
			if staffAction == "" {
				staffAction = engine.ZaloERPPermissionHandoverAction
			} else {
				staffAction = "Tra cứu ERP bị chặn quyền. " + staffAction
			}
			permissionAction = staffAction
		}
		// As the chatbot does after its complaint flow: a complaint the bot
		// did not record, or a request for a person, is handed over.
		arrivalAnswered = !requestedHandover && !handover && len(simulated) == 0 && workers.ArrivalAnswered(ctx, result.grant.erpPermissions, result.reply)
		if complaints && !handover && len(simulated) == 0 &&
			(requestedHandover || label == "HANDOVER" || smallTalk.Label == "HANDOVER" || (!arrivalAnswered && workers.PersonalZaloComplaintNeedsHandover(ctx, req.TenantID, req.Text, ""))) {
			handover = true
		}
		if handover {
			result.reply = customerReply
		}
	}
	if handover && strings.TrimSpace(result.reply) == "" {
		reply, action := draftPersonalZaloInternbotHandover(ctx, req, lines, false)
		result.reply = reply
		if staffAction == "" {
			staffAction = action
		}
		if result.reply == "" {
			result.reply = engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotHandover)
		}
	}

	// Delivery authorization repeats these checks immediately before each send.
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
	eligible, err = personalZaloInternbotEligible(ctx, latest, req, latestMode)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	if !eligible {
		return http.StatusNoContent
	}
	if handover && !productRequest && permissionAction == "" && len(simulated) == 0 && savedWork == nil {
		var outcome orderactions.ZaloHandoverOutcome
		result.grant, outcome = personalZaloHandoverOrderAction(ctx, ai.cfg, req, identity, settings, plan, result.grant, true)
		if outcome.Handled {
			return replyPersonalZaloInternbotOrder(c, ai.cfg, originalRequest, mode, identity, result.grant, outcome.Reply)
		}
		staffAction = joinZaloHandoverOrderEvidence(staffAction, outcome.StaffEvidence)
	}

	if permissionAction != "" && savedWork == nil {
		// Retry an already evaluated permission handoff without repeating the
		// draft/tool call. This receipt does not create or link a work item.
		if _, _, err := internbotRecordWorkItem(ctx, originalRequest, internbotWorkDecision{}, false, "", permissionAction, ""); err != nil {
			return http.StatusServiceUnavailable
		}
	}
	requireWork := productRequest || (handover && modelStaffWork && len(simulated) == 0 && len(personalZaloTurnMentions(originalRequest)) > 0)
	provisionalRef := internbotWorkTurn(originalRequest, internbotWorkKey(originalRequest))[:12]
	var tracked casework.Result
	var workErr error
	if !arrivalAnswered || handover || savedWork != nil || decision.Ref != "" {
		tracked, workErr = recordPersonalZaloInternalWork(ctx, latest, originalRequest, "internbot", provisionalRef,
			strings.Join(lines, "\n"), staffAction, personalZaloInternalWorkOptions{
				handover:           handover && len(simulated) == 0,
				permissionFollowUp: permissionAction != "",
				requireWork:        requireWork,
			})
	}
	if errors.Is(workErr, engine.ErrInternalWorkPersistence) ||
		((requireWork || permissionAction != "") && tracked.Work.ID == "") {
		return http.StatusServiceUnavailable
	}
	if permissionAction != "" && complaints {
		// Keep queued simulations available if saving the work needs a retry.
		readSimulations()
	}

	var work internbotWorkNotice
	if savedWork != nil {
		work = savedWork.Notice
	} else if tracked.Event.Kind == "opened" || (tracked.Event.Kind == "followup" && decision.Ref == tracked.Work.WorkRef) {
		if tracked.Event.Kind == "opened" {
			decision = internbotWorkDecision{}
		}
		// Store a draft receipt only after CRM has committed the work. Cached
		// matches never suppress generation or update another work item's brief.
		savedRef := ""
		if tracked.Event.Kind == "opened" {
			savedRef = tracked.Work.WorkRef
		}
		work, _, err = internbotRecordWorkItem(ctx, originalRequest, decision, tracked.Event.Kind == "opened", staffAction, permissionAction, savedRef)
		if err != nil {
			log.Printf("[internbot] could not cache saved work %s: %v", tracked.Work.ID, err)
		}
	}
	work = work.withSavedWork(tracked)
	originalRequest.WorkAttachmentNotice = casework.AttachmentNotice(tracked.Work, personalZaloWorkAttachments(originalRequest))
	req.WorkAttachmentNotice = originalRequest.WorkAttachmentNotice
	updateNotes, updateEvents := internbotSavedWorkUpdates(quotedWork)
	if work.Text != "" && tracked.Event.Kind != "" {
		updateEvents = append(updateEvents, tracked.Event.ID)
	}

	var text string
	var images []personalZaloKnowledgeImage
	if work.Update {
		result.grant = personalZaloDirectGrant{}
		if work.CustomerReply == "" {
			text = formatPersonalZaloInternbotWorkNote(req, work.Text)
		} else {
			text = formatPersonalZaloInternbotDraft(originalRequest, work.CustomerReply, true, "", work.Text)
		}
	} else {
		var recentArrivalImagesRequested bool
		result.reply = strings.TrimSpace(redactPersonalZaloInternbotSecrets(
			customercases.StripRefs(personalZaloStripHandoverMarker(result.reply))))
		result.reply, recentArrivalImagesRequested = workers.ParseRecentArrivalImageRequest(result.reply)
		result.reply = channels.ZaloPlainText(result.reply)
		if result.reply == "" || engine.IsZaloQuietReply(result.reply) {
			note := strings.TrimSpace(strings.Join([]string{updateNotes, work.Text}, "\n"))
			if note == "" {
				return http.StatusNoContent
			}
			return writeInternbotWorkDelivery(c, ai.cfg.EncryptionKey, originalRequest, mode, identity,
				formatPersonalZaloInternbotWorkNote(originalRequest, note), updateEvents)
		}
		staffAction = work.draftStaffAction(req.Text, staffAction)
		if productRequest {
			result.reply = "Dạ, em đã ghi nhận nhu cầu và sẽ nhờ bộ phận phụ trách kiểm tra giúp anh/chị ạ."
			if req.ThreadType == personalZaloThreadUser {
				result.reply = engine.ZaloProductRequestReply(result.reply, tracked.Work)
			}
		}
		if !handover {
			images = personalZaloRecentArrivalReplyImages(ctx, result.grant.erpPermissions, recentArrivalImagesRequested)
			if len(images) == 0 && !recentArrivalImagesRequested {
				images = personalZaloProductReplyImages(ctx, result.grant.advicePermissions, result.images.products)
			}
			if len(images) == 0 && !recentArrivalImagesRequested {
				images = personalZaloKnowledgeReplyImages(ctx, req.TenantID, identity.AgentType, result.images.knowledgeIDs)
			}
		}
		text = formatPersonalZaloInternbotDraft(originalRequest, result.reply, handover || len(simulated) > 0, formatInternbotSimulations(simulated), staffAction)
	}
	if updateNotes != "" {
		text = updateNotes + "\n\n" + clipPersonalZaloInternbotText(text, personalZaloTextLimit-personalZaloUTF16Len(updateNotes)-2)
	}
	delivery, err := buildPersonalZaloInternbotDelivery(ai.cfg.EncryptionKey, req, mode, identity, result.grant, text, images, updateEvents...)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	c.JSON(http.StatusOK, gin.H{"internbot_delivery": delivery})
	return http.StatusOK
}

func internbotSavedWorkUpdates(outcomes []casework.Result) (string, []string) {
	seen := make(map[string]bool)
	var notes, events []string
	for _, outcome := range outcomes {
		if seen[outcome.Event.ID] || outcome.Event.StaffNotified {
			continue
		}
		if note := engine.InternalWorkNotice(outcome); note != "" {
			notes = append(notes, note)
			events = append(events, outcome.Event.ID)
			seen[outcome.Event.ID] = true
		}
	}
	if len(notes) == 0 {
		return "", nil
	}
	perNote := min(400, 1400/len(notes))
	for i := range notes {
		notes[i] = clipPersonalZaloInternbotText(notes[i], perNote)
	}
	return strings.Join(notes, "\n"), events
}

func writeInternbotWorkDelivery(c *gin.Context, key string, req personalZaloChatbotRequest, mode personalZaloInternbotConfig,
	identity personalZaloERPIdentity, text string, events []string) int {
	delivery, err := buildPersonalZaloInternbotDelivery(key, req, mode, identity, personalZaloDirectGrant{}, text, nil, events...)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	c.JSON(http.StatusOK, gin.H{"internbot_delivery": delivery})
	return http.StatusOK
}

func formatPersonalZaloInternbotWorkNote(req personalZaloChatbotRequest, note string) string {
	source := strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(req.SourceName)), " ")
	if source == "" {
		source = "Chat 1:1"
		if req.ThreadType == personalZaloThreadGroup {
			source = "Nhóm " + req.ThreadID
		}
	}
	sender := strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(req.SenderName)), " ")
	if sender == "" {
		sender = req.SenderID
	}
	at := req.SentAt.In(time.FixedZone("ICT", 7*60*60)).Format("15:04")
	prefix := fmt.Sprintf("Internbot · %s\nKhách: %s · %s\nCập nhật đầu việc:\n", source, sender, at)
	suffix := ""
	if req.WorkAttachmentNotice != "" {
		suffix = "\n" + req.WorkAttachmentNotice
	}
	text := prefix + strings.TrimSpace(redactPersonalZaloInternbotSecrets(note))
	return clipPersonalZaloInternbotText(text, personalZaloTextLimit-personalZaloUTF16Len(suffix)) + suffix
}

func personalZaloInternbotEligible(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest,
	mode personalZaloInternbotConfig) (bool, error) {
	if mode.Mode != "internbot" || !mode.Enabled || !channel.IsActive || channel.PersonalZaloAutoReplyEnabled ||
		channel.ExternalID != req.AccountExternalID || mode.SupervisorAccountID != req.AccountExternalID ||
		mode.Version == "" || mode.ActivatedAt.IsZero() || req.SentAt.Before(mode.ActivatedAt) ||
		!personalZaloUIDPattern.MatchString(mode.SupervisorGroupID) || mode.SupervisorGroupID == req.AccountExternalID ||
		(req.ThreadType == personalZaloThreadGroup && mode.SupervisorGroupID == req.ThreadID) {
		return false, nil
	}
	servesCustomer, err := personalZaloGroupServesAnyCustomer(db.DB.WithContext(ctx), channel, mode.SupervisorGroupID)
	if err != nil || servesCustomer {
		return false, err
	}
	return personalZaloInternbotGroupPresent(ctx, channel, mode.SupervisorGroupID)
}

func personalZaloInternbotIdentity(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) (personalZaloERPIdentity, bool, error) {
	if req.ThreadType == personalZaloThreadGroup {
		// The shared group policy decided the sender's role when the turn
		// arrived (or, on delivery, the signed hash proved it still holds).
		// Whoever is not staff in a CRM group with a mã KH writes as the
		// group's customer: the draft looks up data for the group's
		// customer, as a Zalo OA group chat does. Only staff read the draft.
		access, err := personalZaloArrivalAccess(req)
		if err != nil || access.Staff || !access.Allowed || access.Internal {
			return personalZaloERPIdentity{}, access.Staff, err
		}
		identity, err := personalZaloGroupIdentity(channel, req, access)
		return identity, false, err
	}
	identity, err := personalZaloOrderIdentity(ctx, channel, req)
	return identity, identity.AgentType == "private", err
}

// internbotSessionKey names the sender's session with the Internbot, which
// starts anew when the Internbot is switched on again.
func internbotSessionKey(req personalZaloChatbotRequest, mode personalZaloInternbotConfig) string {
	return "internbot:" + mode.Version + ":" + personalZaloSessionKey(req)
}

// internbotScope names the conversation that the Internbot answers in and holds
// the sender's session for it. The caller calls settle when the answer is done.
func (ai personalZaloAI) internbotScope(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest,
	mode personalZaloInternbotConfig) (scope string, settle func(), err error) {
	base := internbotSessionKey(req, mode)
	session, err := parsePersonalZaloSessionConfig(channel, ai.cfg)
	if err != nil {
		return "", nil, err
	}
	if db.RedisClient == nil {
		if session.Managed || req.ThreadType == personalZaloThreadGroup {
			return "", nil, errors.New("Redis is required for Internbot session expiration")
		}
		return personalZaloSessionFlowScope(req, base), func() {}, nil
	}
	ttl := time.Duration(session.SessionTimeoutMinutes) * time.Minute
	life, err := engine.HoldChatSession(ctx, base, "", personalZaloTurnHolder, ttl)
	if err == nil && life.ID == "" {
		if life.ID, err = replacePersonalZaloSession(ctx, base, ttl); err == nil {
			_, err = engine.HoldChatSession(ctx, base, life.ID, personalZaloTurnHolder, ttl)
		}
	}
	if err != nil {
		return "", nil, err
	}
	return personalZaloSessionFlowScope(req, base+":"+life.ID), func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), personalZaloSessionReleaseTimeout)
		defer cancel()
		if _, err := engine.SettleChatSession(ctx, base, life.ID, personalZaloTurnHolder, ttl); err != nil {
			log.Printf("[internbot] channel %s: cannot settle the session: %v", req.ChannelID, err)
		}
	}, nil
}

// formatPersonalZaloInternbotDraft fills the tenant's frame (edited in AI
// Engine) for the supervisor group.
func formatPersonalZaloInternbotDraft(req personalZaloChatbotRequest, reply string, handover bool, simulated, staffAction string) string {
	return fillPersonalZaloInternbotDraft(engine.TaskPromptText(req.TenantID, engine.PromptPZInternbotFrame), req, reply, handover, simulated, staffAction)
}

// fillPersonalZaloInternbotDraft adds internal notes to the supervisor frame
// and reserves room for them before clipping the customer-facing reply.
func fillPersonalZaloInternbotDraft(frame string, req personalZaloChatbotRequest, reply string, handover bool, simulated, staffAction string) string {
	simulated = strings.TrimSpace(simulated)
	if simulated != "" && !strings.Contains(frame, "{gia_lap}") {
		frame = strings.TrimRight(frame, "\n") + "\n\n{gia_lap}"
	}
	if staffAction != "" {
		frame = strings.TrimRight(frame, "\n") + "\n\nViệc cần làm: {viec_can_lam}"
	}
	suffix := ""
	if req.WorkAttachmentNotice != "" {
		suffix = "\n\n" + req.WorkAttachmentNotice
	}
	source := strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(req.SourceName)), " ")
	if source == "" {
		source = "Chat 1:1"
		if req.ThreadType == personalZaloThreadGroup {
			source = "Nhóm " + req.ThreadID
		}
	}
	sender := strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(req.SenderName)), " ")
	if sender == "" {
		sender = req.SenderID
	}
	location := time.FixedZone("ICT", 7*60*60)
	customerMessage := clipPersonalZaloInternbotText(req.Text, 400)
	if personalZaloTurnHasPhoto(req) {
		const photo = "[Ảnh đính kèm]"
		customerMessage = strings.TrimSpace(clipPersonalZaloInternbotText(req.Text, 399-personalZaloUTF16Len(photo)) + " " + photo)
	}
	// The reply gets the room the rest of the frame leaves under the Zalo
	// limit, shared when the frame repeats it.
	vars := map[string]string{
		"nhom": source, "khach": sender, "gio": req.SentAt.In(location).Format("15:04"),
		"tin_nhan": customerMessage, "viec_can_lam": channels.ZaloPlainText(staffAction),
	}
	show := map[string]bool{"neu_can_nhan_vien": handover}
	if simulated == "" {
		show["gia_lap"] = false
	} else {
		vars["gia_lap"] = clipPersonalZaloInternbotText(simulated, 600)
	}
	vars["phan_hoi"] = ""
	empty := engine.FillMessageTemplate(frame, vars, show)
	vars["phan_hoi"] = "x"
	slots := len(engine.FillMessageTemplate(frame, vars, show)) - len(empty)
	frameLimit := personalZaloTextLimit - personalZaloUTF16Len(suffix)
	room := frameLimit - personalZaloUTF16Len(empty)
	if slots > 1 {
		room /= slots
	}
	vars["phan_hoi"] = clipPersonalZaloInternbotText(reply, room)
	return clipPersonalZaloInternbotText(engine.FillMessageTemplate(frame, vars, show), frameLimit) + suffix
}

func personalZaloUTF16Len(value string) int {
	n := 0
	for _, r := range value {
		n += utf16.RuneLen(r)
	}
	return n
}

func clipPersonalZaloInternbotText(value string, limit int) string {
	if personalZaloTextBoundary(value, limit) == len(value) {
		return value
	}
	return strings.TrimSpace(value[:personalZaloTextBoundary(value, limit-1)]) + "…"
}
