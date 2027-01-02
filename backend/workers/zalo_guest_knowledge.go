package workers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
)

func zaloOAGuestSessionKey(channelID, zaloUserID string) string {
	return "zalo_oa_guest_session:" + channelID + ":" + zaloUserID
}

// zaloOAGuestCollected reports whether the payload is a turn collected in the
// guest session this person still has open. It is answered there, also when they
// were linked to a customer or to staff while it waited.
func zaloOAGuestCollected(ctx context.Context, channelID string, payload ZaloWebhookPayload) (bool, error) {
	if !payload.CollectedTurn || payload.CollectedSessionID == "" || db.RedisClient == nil {
		return false, nil
	}
	sessionID, _, err := readZaloOAGuestSession(ctx, zaloOAGuestSessionKey(channelID, payload.Sender.ID))
	return sessionID == payload.CollectedSessionID, err
}

// A session stores the opening event time. A closed session keeps just the
// closing event time, so older jobs cannot answer or reopen it out of order.
func readZaloOAGuestSession(ctx context.Context, key string) (string, int64, error) {
	value, err := db.RedisClient.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, fmt.Errorf("read Zalo OA guest session: %w", err)
	}
	id, rawChangedAt, _ := strings.Cut(value, ":")
	changedAt, err := strconv.ParseInt(rawChangedAt, 10, 64)
	if err != nil || changedAt <= 0 {
		return "", 0, nil
	}
	return id, changedAt, nil
}

func handleZaloOAGuestKnowledge(
	ctx context.Context,
	cfg *config.Config,
	queue *asynq.Client,
	langflow *engine.LangflowClient,
	adapter *channels.ZaloOAAdapter,
	channel models.Channel,
	creds channels.ZaloOACredentials,
	payload ZaloWebhookPayload,
	flow engine.LangflowConfig,
	meta ChannelMetadata,
	text string,
) (turnErr error) {
	sentAt, validTime := strictZaloWebhookTime(payload.Timestamp)
	if db.RedisClient == nil || !validTime || !validZaloOAReplyScope(creds, firstNonBlank(creds.OAId, channel.ExternalID), "", payload) {
		return nil
	}
	key := zaloOAGuestSessionKey(channel.ID, payload.Sender.ID)
	lockKey := key + ":lock"
	lockToken, err := waitForZaloTurnLock(ctx, lockKey)
	if err != nil {
		return err
	}
	defer engine.ReleaseSessionLock(context.WithoutCancel(ctx), lockKey, lockToken)
	sessionID, changedAt, err := readZaloOAGuestSession(ctx, key)
	if err != nil {
		return err
	}
	if payload.CollectedTurn && payload.CollectedSessionID != sessionID {
		return nil // the session it was collected in has ended
	}
	rules := meta.sessionRules(false)
	rules.KeywordInSession, rules.OpensFirst = intake.KeywordIgnored, false
	decision := intake.Decide(intake.Turn{Text: payload.Message.Text, SessionOpen: sessionID != ""}, rules)
	ending := decision.Reason == intake.ReasonEndKeyword
	sentAtMS := sentAt.UnixMilli()
	if sentAtMS < changedAt || (sessionID == "" && sentAtMS == changedAt) {
		return nil
	}
	if !ending && decision.Action == intake.Silent {
		log.Printf("[zalo-drop] reason=%s sender=%s channel=%s guest", decision.Reason, payload.Sender.ID, channel.ID)
		return nil
	}
	minutes := meta.SessionTimeout
	if minutes <= 0 {
		minutes = 30
	}
	ttl := time.Duration(minutes) * time.Minute
	if sessionID == "" && time.Since(sentAt) >= ttl {
		return nil
	}
	if ending {
		if err := db.RedisClient.Set(ctx, key, ":"+strconv.FormatInt(sentAtMS, 10), ttl).Err(); err != nil {
			return fmt.Errorf("close Zalo OA guest session: %w", err)
		}
		if sessionID == "" {
			return nil
		}
	}
	plan, err := agents.PlanTurn(ctx, channel.TenantID, channel.ID, agents.TierPublic)
	if err != nil {
		log.Printf("[agents] OA guest channel %s: %v; staying silent (%s)", channel.ID, err, plan.LogFields())
		return nil
	}
	if plan.Mode == agents.ModeSilent {
		return nil
	}
	if decision.Opens {
		sessionID, changedAt = uuid.NewString(), sentAtMS
		value := sessionID + ":" + strconv.FormatInt(changedAt, 10)
		if err := db.RedisClient.Set(ctx, key, value, ttl).Err(); err != nil {
			return fmt.Errorf("open Zalo OA guest session: %w", err)
		}
		log.Printf("[intake] guest session %s opened on channel %s: %s", sessionID, channel.ID, decision.Reason)
	}
	collecting := false
	colleague := intake.Speak
	if decision.Action == intake.Answer {
		// The session stays open while the bot works on the answer; its
		// silence starts after that, or after the last try.
		value := sessionID + ":" + strconv.FormatInt(changedAt, 10)
		life, err := engine.HoldChatSession(ctx, key, value, payload.Sender.ID, ttl)
		if err != nil || life.ID != value {
			return err
		}
		defer func() {
			if collecting || turnRunsAgain(ctx, turnErr) || zaloTurnCollecting(ctx, channel, "", payload.Sender.ID, sessionID) {
				return
			}
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), zaloSessionReleaseTimeout)
			defer cancel()
			if _, err := engine.SettleChatSession(releaseCtx, key, value, payload.Sender.ID, ttl); err != nil {
				log.Printf("[worker] cannot settle guest session %s: %v", sessionID, err)
			}
		}()
		attachZaloOAReplyContext(ctx, channel, creds, "", &payload)
		payload.WholeQuotes = meta.IntakeHistory.For(false)
		colleague = zaloColleague(ctx, channel, creds, "", meta, payload).Yield()
		if !payload.CollectedTurn && colleague == intake.Speak && zaloTurnCollecting(ctx, channel, "", payload.Sender.ID, sessionID) {
			colleague = intake.Wait // the rest of a turn that already waits
		}
		if colleague == intake.Speak {
			describeZaloOAReplyMedia(ctx, channel.TenantID, channel.ID, &payload, false)
		}
	}
	ctx, memTurn, memoryEnabled := startZaloOAGuestMemory(ctx, cfg, channel, payload, sessionID, text)
	switch colleague {
	case intake.Wait, intake.Now:
		if collecting, err = collectZaloTextTurn(ctx, queue, payload, channel.TenantID, channel.ID, "", sessionID,
			func() time.Duration { return conversationturn.ContinuationWait }, func() bool { return colleague == intake.Now }); err != nil {
			return fmt.Errorf("collect a guest's Zalo OA turn: %w", err)
		}
		if collecting {
			return nil
		}
		describeZaloOAReplyMedia(ctx, channel.TenantID, channel.ID, &payload, false)
	case intake.Leave:
		log.Printf("[intake] channel %s stays silent on a guest's message %s: staff answered it", channel.ID, payload.Message.MsgID)
		return nil
	}
	if decision.Action != intake.Answer {
		message := meta.SessionWelcomeMessage
		if ending {
			message = meta.SessionGoodbyeMessage
		}
		if strings.TrimSpace(message) != "" {
			return adapter.SendMessage(ctx, payload.Sender.ID, message)
		}
		return nil
	}
	replyContext := zaloOAReplyContext(payload)
	// A guest is answered from documents only: an agent without
	// search_knowledge could not answer them at all.
	canAnswer := plan.KeepGuestCandidates(false)
	if !canAnswer {
		log.Printf("[agents] OA guest channel %s: no agent of team %s can search documents", channel.ID, plan.Selection.Team.ID)
	}
	if canAnswer && plan.NeedsRouting() {
		// Same coordinator as the main turn: the guest's question goes to
		// the customer agent whose knowledge it is.
		chatKey := key + ":" + sessionID
		plan.Stick(ctx, chatKey)
		from := plan.Selection.Agent.Key
		reason := plan.Route(ctx, channel.TenantID, agentRouterAsk(cfg, channel.TenantID), agents.RouterInput(text)+replyContext)
		log.Printf("[agents] OA guest channel %s: coordinator %s -> %s (%s) %s", channel.ID, from, plan.Selection.Agent.Key, plan.Selection.Reason, reason)
		plan.Remember(ctx, chatKey, ttl)
	}
	handoverGroupID := engine.ParseHandoverAlertGroupID(channel.Metadata)
	guestHandoverEnabled := canAnswer && payload.SignatureVerified && meta.UnansweredHandoverEnabled && handoverGroupID != ""
	turnID := complaintTurnID(channel.ID, payload)
	var permission string
	var scope engine.GroupPermissionContext
	var guest agents.GuestTurn
	if canAnswer {
		scope = engine.GroupPermissionContext{TenantID: channel.TenantID, ChannelID: channel.ID, AgentType: agents.TierPublic, DryRun: true}
		if guestHandoverEnabled {
			scope.ZaloUserID, scope.TurnID, scope.UnansweredLookupID = payload.Sender.ID, turnID, uuid.NewString()
		}
		plan.Sign(&scope)
		scope.RestrictToKnowledge()
		permission, err = engine.SignPermissionToken(scope, cfg.EncryptionKey)
		if err != nil {
			return fmt.Errorf("sign OA guest agent scope: %w", err)
		}
		guest = plan.GuestTurn(&scope, false)
		ctx = agents.WithSetup(ctx, guest.Setup)
	}
	// The channel's own rules below (handover, waiting for staff) come after
	// the shared reply rules, so they have the last word.
	prompt := guest.Prompt
	// Only advertise the mandatory unresolved-question marker when this
	// channel has both the capability and a concrete staff destination.
	if guestHandoverEnabled {
		prompt = strings.TrimSpace(prompt + "\n\n" + engine.TaskPromptText(channel.TenantID, engine.PromptUnansweredHandover) +
			"\n\nPhiên khách OA: nếu câu hỏi rõ nhưng tài liệu không đủ căn cứ, trả marker " + engine.HumanReviewMarker + " đúng định dạng bàn giao ở trên; không tự suy đoán.")
	} else if canAnswer {
		prompt = strings.TrimSpace(prompt + "\n\n" + engine.GuestNoHandoverGuide)
	}
	scopeWait, canWaitForStaff := zaloScopeWaitForEvent(queue, channel, creds, models.CRMGroup{}, engine.ZaloGroupAccess{}, payload)
	if canWaitForStaff {
		scopeWait.GuestSessionID = sessionID
		prompt = strings.TrimSpace(prompt + "\n\n" + engine.ZaloScopeWaitGuide)
	}
	sessionScope := strings.Join([]string{"zalo-oa", channel.ID, payload.Sender.ID, sessionID}, "\x00")
	if replyContext != "" {
		prompt = strings.TrimSpace(prompt + "\n\n" + replyContext)
	}
	if canAnswer && meta.GuestFileReadingEnabled {
		if files := zaloOAChatFiles(ctx, cfg, channel, "", 0, payload, false); files != "" {
			prompt = strings.TrimSpace(prompt + "\n\n" + files)
			if held, err := engine.ExtendSessionLock(ctx, lockKey, lockToken); !held {
				return fmt.Errorf("guest session lock not renewed after reading files (sender=%s): %v", payload.Sender.ID, err)
			}
		}
	}
	// A native agent answers the guest itself, with the same prompt and
	// knowledge-only tokens; it keeps the guest's conversation per session.
	var runner engine.FlowRunner = langflow
	provider, model := "langflow", flow.FlowID
	memoryCtx := ctx
	if rt, ok := plan.NativeRuntime(); ok && canAnswer {
		turn := agents.NativeTurn{Runtime: rt, Agent: plan.Selection.Agent, Tier: agents.TierPublic, UserText: text, MessageID: payload.Message.MsgID}
		if memoryEnabled && meta.IntakeHistory.For(false) {
			var since time.Time
			turn.History, since = chatmemory.OAHistory(ctx, chatmemory.OAChat{Turn: memTurn, Guest: true, MessageIDs: append([]string{payload.Message.MsgID}, payload.CollectedMsgIDs...)})
			memoryCtx = chatmemory.WithHistorySince(ctx, since)
		}
		runner = turn
		provider, model = plan.Selection.Agent.Provider, plan.Selection.Agent.Model
	}
	// The guest's own chat has memory across days, as a personal Zalo guest
	// does: this message and the reply are kept in the chat's session, and
	// with "Bot dùng hồ sơ khách" on the bot reads what earlier sessions of
	// this same chat taught. Nothing is read by mã KH.
	var memory string
	if memoryEnabled && canAnswer {
		memory = zaloOAGuestMemoryContext(memoryCtx, channel.Metadata, memTurn)
	}
	keepLock := func() {}
	if engine.RunsWithoutLangflow(runner) {
		// The run may outlast the lock's lease (native.DefaultTurnTimeout).
		var lockErr error
		keepLock, lockErr = engine.KeepSessionLock(ctx, lockKey, lockToken)
		if lockErr != nil && !isLastAttempt(ctx) {
			return fmt.Errorf("guest session lock not renewed before the agent's run (sender=%s): %w", payload.Sender.ID, lockErr)
		}
	}
	defer keepLock()
	result, err := engine.RunGuestKnowledgeWithMemory(ctx, runner, flow, cfg.EncryptionKey, channel.TenantID, sessionScope, text, permission, prompt, memory, guest.Rules)
	keepLock()
	currentSession, _, sessionErr := readZaloOAGuestSession(ctx, key)
	if sessionErr != nil || currentSession != sessionID {
		return sessionErr
	}
	// AI Agents may have been turned off while the agent was writing.
	stillOn := func(ctx context.Context) (bool, error) { return agents.Enabled(ctx, channel.TenantID) }
	if on, switchErr := stillOn(ctx); switchErr != nil || !on {
		return switchErr
	}
	ctx = channels.WithSendRecheck(ctx, stillOn)
	if errors.Is(err, engine.ErrGuestKnowledgeNotConfigured) {
		return adapter.SendTextMessage(ctx, payload.Sender.ID, engine.GuestKnowledgeUnavailableReply)
	}
	if err != nil {
		if isLastAttempt(ctx) || engine.IsPermanentLangflowError(err) || errors.Is(err, agents.ErrPermanent) {
			engine.ReportAIFailure(ctx, engine.AIFailure{
				TenantID: channel.TenantID, ChannelID: channel.ID, Task: engine.PromptGuestKnowledge,
				Provider: provider, Model: model, Err: err, Urgent: true, Customer: payload.Sender.ID,
			})
			if !zaloColleague(ctx, channel, creds, "", meta, payload).Answered() {
				if sendErr := adapter.SendMessage(ctx, payload.Sender.ID, botUnavailableMessage); sendErr != nil {
					log.Printf("[worker] failed to send guest knowledge fallback: %v", sendErr)
				}
			}
			return fmt.Errorf("guest knowledge error: %w: %w", err, asynq.SkipRetry)
		}
		return fmt.Errorf("guest knowledge error: %w", err)
	}

	clean, _ := ParseRecentArrivalImageRequest(result.Text)
	reply, imageIDs := engine.ParseKnowledgeImageReply(clean, engine.MaxKnowledgeReplyImages)
	reply = strings.TrimSpace(normalizeLangflowReply(reply))
	// A configured guest handover is an explicit channel capability. Consume
	// the model marker here so it becomes a staff alert and never leaks to the
	// customer as an internal control token.
	staffAction, wantsHandover := guestHandoverRequest(reply)
	if wantsHandover && guestHandoverEnabled && engine.HasUnansweredLookup(ctx, &scope) {
		alert := engine.HandoverAlert{
			TenantID:    channel.TenantID,
			Channel:     channel,
			ZaloUserID:  payload.Sender.ID,
			Message:     text,
			Reason:      "Bot đã tra cứu và chưa xác nhận được câu trả lời.",
			StaffAction: staffAction,
		}
		staffAdapter := zalotoken.NewAdapter(channel.ID, creds, cfg.EncryptionKey)
		staffAdapter.SetSentObserver(nil)
		delivered, hasDestination := engine.NotifyUnansweredHandover(ctx, staffAdapter, channel,
			handoverGroupID, "", turnID, alert)
		reply, imageIDs = unansweredCustomerReply(delivered, hasDestination), nil
	} else if strings.Contains(reply, engine.HumanReviewMarker) || strings.Contains(reply, engine.ZaloProductRequestPrefix) || isUnansweredHandoverAction(reply) {
		// Malformed or unverified handovers must never expose the internal
		// marker or the goods line written for staff.
		reply, imageIDs = engine.GuestKnowledgeUnavailableReply, nil
	}
	waitForStaff := engine.IsZaloScopeWaitReply(reply)
	if canWaitForStaff && !canAnswer && reply == engine.GuestKnowledgeUnavailableReply {
		waitForStaff = GuestScopeWaitNeedsStaff(ctx, channel.TenantID, text, replyContext)
	}
	if waitForStaff {
		if canWaitForStaff {
			return enqueueZaloScopeWait(ctx, queue, scopeWait, turnID)
		}
		reply = engine.GuestKnowledgeUnavailableReply
	}
	if engine.IsZaloQuietReply(reply) {
		return nil
	}
	reply = channels.ZaloPlainText(reply)
	if reply == "" {
		reply = botEmptyAnswerMessage
		imageIDs = nil
	}
	if on, err := stillOn(ctx); err != nil || !on {
		return err
	}
	if !wantsHandover && zaloColleague(ctx, channel, creds, "", meta, payload).Answered() {
		log.Printf("[intake] channel %s keeps its answer to a guest's message %s back: staff answered it", channel.ID, payload.Message.MsgID)
		return nil
	}
	if err := adapter.SendTextMessage(ctx, payload.Sender.ID, reply); errors.Is(err, channels.ErrSendNoLongerAllowed) {
		return nil
	} else if err != nil {
		return fmt.Errorf("send guest knowledge reply: %w", err)
	}
	if reply != botEmptyAnswerMessage && len(imageIDs) > 0 {
		if _, err := sendKnowledgeImage(ctx, adapter, channel.TenantID, "public", payload.Sender.ID, "", imageIDs); err != nil {
			log.Printf("[knowledge] guest image delivery failed for channel %s: %v", channel.ID, err)
		}
	}

	if canAnswer && (reply != engine.GuestKnowledgeVerificationReply || result.HasUsage) {
		if runner == langflow {
			result = langflow.ResolveRunUsage(context.WithoutCancel(ctx), flow.APIURL, flow.APIKey, flow.PublicFlowID, result)
		}
		logChatbotAIUsage(channel.TenantID, channel.ID, payload.Sender.ID, "", "public", "", plan.AgentKey(), "", result, text, result.Text)
	}
	return nil
}

// guestHandoverRequest reads the two handover formats the prompt teaches: the
// marker alone, or the marker and one line with the goods the guest needs
// (engine.ZaloProductRequestPrefix), which only staff see.
func guestHandoverRequest(reply string) (staffAction string, ok bool) {
	marker, action, more := strings.Cut(reply, "\n")
	if strings.TrimSpace(marker) != engine.HumanReviewMarker {
		return "", false
	}
	if !more {
		return "", true
	}
	if strings.Contains(strings.TrimSpace(action), "\n") {
		return "", false
	}
	return engine.ZaloProductRequestAction(action)
}

// GuestScopeWaitNeedsStaff distinguishes a request from small talk when the
// channel has no guest agent with a knowledge grant.
func GuestScopeWaitNeedsStaff(ctx context.Context, tenantID, text, replyContext string) bool {
	label, err := classifyWithTaskPrompt(ctx, tenantID, engine.PromptIntentClassifier,
		intentClassifierInput(nil, text)+replyContext, true)
	if err != nil {
		return false
	}
	intent := parseGroupIntent(label)
	return intent == "IN_SCOPE" || intent == "OUT_OF_SCOPE"
}
