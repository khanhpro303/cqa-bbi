package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"golang.org/x/text/unicode/norm"
)

const personalZaloHandoverUnavailable = "Dạ, em chưa chuyển được tin này. Anh/chị vui lòng nhắn trực tiếp cho nhân viên phụ trách giúp em ạ."

var preparePersonalZaloHandoverWork = engine.PrepareZaloHandoverWork

func personalZaloHandoverRequested(text string) bool {
	return conversationturn.HumanRequested(text)
}

type personalZaloHandoverDestination struct {
	channel models.Channel
	id      string
	isGroup bool
}

func resolvePersonalZaloHandoverDestination(ctx context.Context, tenantID, groupID, staffID string) (personalZaloHandoverDestination, error) {
	var target personalZaloHandoverDestination
	if groupID != "" && staffID != "" {
		return target, errors.New("choose one handover recipient")
	}
	if groupID == "" && staffID == "" {
		return target, errors.New("handover recipient missing")
	}

	var oaID string
	if groupID != "" {
		var group models.CRMGroup
		err := db.DB.WithContext(ctx).
			Where("id = ? AND tenant_id = ? AND COALESCE(TRIM(channel_id), '') <> ''", groupID, tenantID).
			Where("COALESCE(TRIM(zalo_group_id), '') <> '' AND COALESCE(TRIM(customer_code), '') = ''").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)").
			Where("NOT EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)").
			Take(&group).Error
		if err != nil {
			return target, errors.New("choose an active internal CRM group linked to a Zalo OA")
		}
		oaID, target.id, target.isGroup = group.ChannelID, strings.TrimSpace(group.ZaloGroupID), true
	} else {
		var staff models.ZaloWhitelist
		err := db.DB.WithContext(ctx).
			Where("id = ? AND tenant_id = ? AND status = ?", staffID, tenantID, "active").
			Where("COALESCE(TRIM(zalo_user_id), '') <> ''").
			Take(&staff).Error
		if err != nil {
			return target, errors.New("choose an active Zalo whitelist employee")
		}
		oaID, target.id = staff.ChannelID, strings.TrimSpace(staff.ZaloUserID)
	}

	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true)
	if oaID != "" {
		query = query.Where("id = ?", oaID)
	}
	var oaChannels []models.Channel
	if err := query.Limit(2).Find(&oaChannels).Error; err != nil || len(oaChannels) != 1 {
		return target, errors.New("handover recipient must resolve to one active Zalo OA")
	}
	target.channel = oaChannels[0]
	return target, nil
}

// personalZaloAIFailureReason is the reason staff read when a turn reaches
// them because the bot failed to answer it.
const personalZaloAIFailureReason = "Bot gặp lỗi kỹ thuật nên chưa trả lời được."

// personalZaloAIFailureHandover reports whether a turn the bot failed to
// answer can go to staff: the channel hands such turns over and names a
// recipient.
func personalZaloAIFailureHandover(metadata string) bool {
	return engine.AIFailureHandoverEnabled(metadata) && personalZaloHasHandoverDestination(models.Channel{Metadata: metadata})
}

// reportPersonalZaloAIFailure reports a failed customer turn of a personal
// Zalo channel (bot or Internbot draft) to staff.
func reportPersonalZaloAIFailure(ctx context.Context, req personalZaloChatbotRequest, err error) {
	customer := strings.TrimSpace(req.SenderName)
	if customer == "" {
		customer = req.SenderID
	}
	sourceGroupID := ""
	if req.ThreadType == personalZaloThreadGroup {
		sourceGroupID = req.ThreadID
	}
	engine.ReportAIFailure(ctx, engine.AIFailure{
		TenantID: req.TenantID, ChannelID: req.ChannelID, Task: engine.AIFailureBotTask, Provider: "langflow",
		Err: err, Urgent: true, Customer: customer,
		SourceGroupID: sourceGroupID,
	})
}

// Keep the flow's own system prompt when no override is configured.
func addPersonalZaloHandoverGuide(input, prompt, guide string) (string, string) {
	if guide == "" {
		return input, prompt
	}
	if prompt == "" {
		return guide + "\n\nTin nhắn hiện tại:\n" + input, prompt
	}
	return input, prompt + "\n\n" + guide
}

func parsePersonalZaloHandover(reply string) (bool, string) {
	first, rest, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	if strings.Trim(strings.TrimSpace(first), "*`") != engine.HumanReviewMarker {
		// A malformed handover must not expose its internal note as a customer-facing reply.
		return strings.Contains(reply, engine.HumanReviewMarker), ""
	}
	action, _, _ := strings.Cut(strings.TrimSpace(rest), "\n")
	action = strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(
		customercases.StripRefs(personalZaloStripHandoverMarker(action)))), " ")
	return true, clipPersonalZaloInternbotText(action, 240)
}

func personalZaloHandoverScope(channel models.Channel, req personalZaloChatbotRequest) engine.ZaloHandoverScope {
	return engine.ZaloHandoverScope{
		TenantID: req.TenantID, ChannelID: channel.ID, ThreadType: req.ThreadType, ThreadID: req.ThreadID,
		SenderID: req.SenderID, TurnID: req.MessageID, Route: "normal",
	}
}

func personalZaloHandoverHistory(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) string {
	history := strings.Join(internbotConversationLines(ctx, channel, req), "\n")
	if len(req.ResolvedQuoteSources) > 0 {
		history += req.ImageContext
	}
	return history + personalZaloQuotedContext(req)
}

func preparePersonalZaloExistingHandover(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest) engine.ZaloHandoverWork {
	return preparePersonalZaloHandoverWork(ctx, personalZaloHandoverScope(channel, req), req.Text,
		personalZaloHandoverHistory(ctx, channel, req), "", false)
}

// sendPersonalZaloHandover alerts the channel's handover recipient; reason,
// when set, says why the turn reached staff.
func sendPersonalZaloHandover(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest,
	saved models.CustomerCase, reason, staffAction string, permissionFollowUp bool) string {
	// Permission handoffs already have a durable work item. Use turn-level
	// delivery deduplication without matching it to an earlier draft.
	return sendPersonalZaloHandoverWork(ctx, cfg, channel, req, reason, staffAction, nil, saved, !permissionFollowUp)
}

// sendPersonalZaloComplaintHandover keeps the structured customer-case as the
// source of truth. It adds contextual wording but does not open a second,
// generic work reference for the same complaint.
func sendPersonalZaloComplaintHandover(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest, reason, staffAction string, observers ...engine.HandoverDeliveryObserver) string {
	return sendPersonalZaloHandoverWork(ctx, cfg, channel, req, reason, staffAction, nil, models.CustomerCase{}, false, observers...)
}

func sendPersonalZaloPreparedHandover(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest,
	work engine.ZaloHandoverWork, saved models.CustomerCase) string {
	if !work.NeedsAlert {
		return customercases.StripRefs(work.CustomerReply)
	}
	reply := sendPersonalZaloHandoverWork(ctx, cfg, channel, req, "", "", &work, saved, false)
	if work.CustomerReply == "" {
		return ""
	}
	return customercases.StripRefs(reply)
}

// notifyPersonalZaloWorkEvent uses the existing staff route for a durable
// work update, even when the chatbot has no customer reply to send.
func notifyPersonalZaloWorkEvent(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest, result casework.Result) {
	if engine.InternalWorkNotice(result) == "" {
		return
	}
	settings := engine.ParseInternalWorkAlertSettings(channel.Metadata)
	if settings.Enabled {
		if result.Event.Kind == "followup" {
			engine.NotifyInternalWorkFollowup(ctx, channel, settings, result)
		} else {
			engine.NotifyNewInternalWork(ctx, channel, settings, result.Work)
		}
		return
	}
	req.WorkEvent = &result
	req.Text = result.Event.Text
	prepared := engine.ZaloHandoverWork{NeedsAlert: true}
	sendPersonalZaloHandoverWork(ctx, cfg, channel, req, "", "", &prepared, result.Work, false)
}

func sendPersonalZaloHandoverWork(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest,
	reason, staffAction string, prepared *engine.ZaloHandoverWork, saved models.CustomerCase, openWork bool,
	observers ...engine.HandoverDeliveryObserver) string {
	return sendPersonalZaloHandoverWorkTo(ctx, cfg, channel, req, reason, staffAction, prepared, saved, openWork, nil, observers...)
}

func notifyPersonalZaloConfiguredHandover(ctx context.Context, cfg *config.Config, channel models.Channel,
	req personalZaloChatbotRequest, alert engine.HandoverAlert, deliveryID string, recipient *engine.ZaloStaffRecipient,
	observers ...engine.HandoverDeliveryObserver,
) (confirmed, configured bool) {
	var metadata struct {
		GroupID         string `json:"handover_alert_group_id"`
		StaffID         string `json:"personal_zalo_handover_staff_id"`
		PersonalGroupID string `json:"personal_zalo_handover_group_id"`
	}
	groupID, kind, zaloGroupID := "", "fallback", ""
	trace := func(status, errorCode string) {
		for _, observe := range observers {
			if observe != nil {
				observe(groupID, zaloGroupID, kind, status, errorCode)
			}
		}
	}

	selection := engine.ZaloStaffRecipient{}
	personalGroupID := ""
	if recipient != nil {
		selection = *recipient
		if selection.Kind == "none" {
			return false, false
		}
		configured = selection.Kind != ""
	} else {
		if err := json.Unmarshal([]byte(channel.Metadata), &metadata); err != nil {
			trace("failed", "destination_unavailable")
			return false, true
		}
		groupID = strings.TrimSpace(metadata.GroupID)
		staffID := strings.TrimSpace(metadata.StaffID)
		personalGroupID = strings.TrimSpace(metadata.PersonalGroupID)
		switch {
		case personalGroupID != "":
			configured = true
			if groupID != "" || staffID != "" {
				trace("failed", "destination_unavailable")
				return false, true
			}
		case groupID != "" && staffID == "":
			selection = engine.ZaloStaffRecipient{Kind: "group", ID: groupID}
			configured = true
		case staffID != "" && groupID == "":
			selection = engine.ZaloStaffRecipient{Kind: "staff", ID: staffID}
			configured = true
		case groupID != "" && staffID != "":
			trace("failed", "destination_unavailable")
			return false, true
		default:
			trace("failed", "alert_group_not_configured")
			return false, false
		}
	}

	if personalGroupID != "" {
		zaloGroupID = personalGroupID
		if req.ThreadType == personalZaloThreadGroup && personalGroupID == req.ThreadID {
			trace("failed", "alert_group_is_source_chat")
			return false, true
		}
		if _, err := personalzaloalerts.ValidateGroup(ctx, channel, personalGroupID, nil); err != nil {
			trace("failed", "destination_unavailable")
			return false, true
		}
		var sendErr error
		confirmed = engine.NotifyPersonalZaloGroupHandover(ctx, cfg, alert, personalGroupID, deliveryID, func(err error) {
			sendErr = err
		})
		if confirmed {
			trace("sent", "")
		} else {
			code := "delivery_failed"
			if errors.Is(sendErr, personalzaloalerts.ErrUnconfirmed) {
				code = "delivery_unconfirmed"
			}
			trace("failed", code)
		}
		return confirmed, true
	}

	return engine.NotifyConfiguredZaloStaffHandover(ctx, cfg, alert, selection, req.ThreadID, deliveryID, observers...)
}

func sendPersonalZaloHandoverWorkTo(ctx context.Context, cfg *config.Config, channel models.Channel, req personalZaloChatbotRequest,
	reason, staffAction string, prepared *engine.ZaloHandoverWork, saved models.CustomerCase, openWork bool,
	recipient *engine.ZaloStaffRecipient, observers ...engine.HandoverDeliveryObserver) string {
	if prepared != nil && prepared.Matched && !prepared.NeedsAlert {
		return ""
	}
	work := engine.ZaloHandoverWork{}
	deadline, limited := ctx.Deadline()
	if prepared != nil {
		work = *prepared
	} else if !limited || time.Until(deadline) > 7*time.Second {
		summaryCtx := ctx
		if limited {
			// The summary may take up to 12 seconds. Keep time to alert the recipient.
			var stopSummary context.CancelFunc
			summaryCtx, stopSummary = context.WithDeadline(ctx, deadline.Add(-5*time.Second))
			defer stopSummary()
		}
		if openWork {
			work = preparePersonalZaloHandoverWork(summaryCtx, personalZaloHandoverScope(channel, req), req.Text,
				personalZaloHandoverHistory(summaryCtx, channel, req), staffAction, true)
		} else {
			work.Context = engine.DescribeZaloHandover(summaryCtx, channel.TenantID, req.Text,
				personalZaloHandoverHistory(summaryCtx, channel, req))
		}
	}
	if work.Matched && !work.NeedsAlert && req.WorkAttachmentNotice == "" {
		return ""
	}

	if staffAction == engine.ZaloERPPermissionHandoverAction && work.Context.StaffAction != "" && work.Context.StaffAction != staffAction {
		staffAction += " " + work.Context.StaffAction
	}
	alert := work.Apply(engine.HandoverAlert{
		TenantID: channel.TenantID, Channel: channel, ZaloUserID: req.SenderID, Message: req.Text, Reason: reason, StaffAction: staffAction,
		WorkAttachmentNotice: req.WorkAttachmentNotice,
	}, saved)
	if req.ThreadType == "group" {
		alert.ChatGroup = req.ThreadID
	}
	turnHash := sha256.Sum256([]byte(strings.Join([]string{req.AccountExternalID, req.ThreadType, req.ThreadID, req.MessageID}, "\x00")))
	turnID := hex.EncodeToString(turnHash[:])
	deliveryID := work.DeliveryID(turnID)
	if req.ComplaintDeliveryKey != "" {
		deliveryID = req.ComplaintDeliveryKey
	} else if req.WorkAttachmentNotice != "" {
		deliveryID = "work-attachment:" + hex.EncodeToString(turnHash[:])
	}
	sendConfigured := func(sendCtx context.Context, key string) (bool, bool) {
		return notifyPersonalZaloConfiguredHandover(sendCtx, cfg, channel, req, alert, key, recipient, observers...)
	}
	confirmed := false
	if req.WorkEvent != nil {
		alert = alert.WithInternalWorkNotice(*req.WorkEvent)
		confirmed = engine.DeliverInternalWorkNotice(ctx, *req.WorkEvent, func() bool {
			sent, _ := sendConfigured(ctx, alert.DedupeKey)
			return sent
		})
	} else {
		var mentions []engine.InternalWorkMention
		if req.taggedHandoverEligible && reason != personalZaloAIFailureReason && staffAction != engine.ZaloERPPermissionHandoverAction && !work.Matched {
			mentions = personalZaloTurnMentions(req)
			if len(mentions) > 0 && recipient == nil {
				if selected, ok := engine.ReadZaloStaffRecipient(channel.Metadata, engine.MetaStaffRequestZaloRecipient); ok {
					recipient = &selected
				}
			}
		}
		confirmed, _ = engine.DeliverTaggedZaloHandover(ctx, cfg, alert, turnID,
			mentions, func(fallbackCtx context.Context) (bool, bool) {
				return sendConfigured(fallbackCtx, deliveryID)
			}, observers...)
	}
	work.Complete(ctx, confirmed)
	if !confirmed && prepared == nil && !openWork {
		return personalZaloHandoverUnavailable
	}
	fallback := personalZaloHandoverUnavailable
	if confirmed {
		fallback = "Dạ, em đã chuyển tin này cho nhân viên phụ trách hỗ trợ anh/chị ạ."
	}
	return work.Reply(confirmed, fallback)
}

func validatePersonalZaloChatbotMetadata(ctx context.Context, channel models.Channel, metadata map[string]interface{}) error {
	tenantID := channel.TenantID
	textLimits := map[string]int{
		"session_keyword": 255, "session_end_keyword": 255, "group_bot_names": 255,
		"session_welcome_message": personalZaloTextLimit, "session_goodbye_message": personalZaloTextLimit,
		"session_timeout_message": personalZaloTextLimit,
		"handover_alert_group_id": 36, "personal_zalo_handover_staff_id": 36, personalzaloalerts.HandoverGroupKey: 64,
	}
	for key, limit := range textLimits {
		if value, exists := metadata[key]; exists {
			text, ok := value.(string)
			if !ok || personalZaloTextBoundary(text, limit) != len(text) {
				return fmt.Errorf("%s must be text up to %d characters", key, limit)
			}
		}
	}
	if value, exists := metadata["session_timeout_minutes"]; exists {
		minutes, ok := value.(float64)
		if !ok || minutes < 0 || minutes > 1440 || minutes != float64(int(minutes)) {
			return errors.New("session_timeout_minutes must be a whole number from 0 to 1440")
		}
	}
	for _, key := range []string{"personal_zalo_group_reply_enabled", "group_assistant_mode", "group_staff_call_only", "session_timeout_notice", customercases.MetaEnabled, engine.MetaAIFailureAlerts, engine.MetaAIFailureHandover, chatmemory.MetaProfileInPrompt} {
		if value, exists := metadata[key]; exists {
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s must be true or false", key)
			}
		}
	}
	open, _ := metadata["session_keyword"].(string)
	close, _ := metadata["session_end_keyword"].(string)
	for _, a := range strings.Split(open, ";") {
		a = strings.TrimSpace(norm.NFC.String(a))
		for _, b := range strings.Split(close, ";") {
			if a != "" && strings.EqualFold(a, strings.TrimSpace(norm.NFC.String(b))) {
				return errors.New("opening and closing session keywords must differ")
			}
		}
	}
	groupID, _ := metadata["handover_alert_group_id"].(string)
	staffID, _ := metadata["personal_zalo_handover_staff_id"].(string)
	groupID, staffID = strings.TrimSpace(groupID), strings.TrimSpace(staffID)
	personalGroupID, _ := metadata[personalzaloalerts.HandoverGroupKey].(string)
	personalGroupID = strings.TrimSpace(personalGroupID)
	if personalGroupID != "" {
		if groupID != "" || staffID != "" {
			return errors.New("choose one handover recipient")
		}
		if _, err := personalzaloalerts.ValidateGroup(ctx, channel, personalGroupID, metadata); err != nil {
			return err
		}
	}
	if groupID != "" || staffID != "" {
		if _, err := resolvePersonalZaloHandoverDestination(ctx, tenantID, groupID, staffID); err != nil {
			return err
		}
	}
	if errKey, err := normalizeComplaintSettings(tenantID, metadata, true); err != nil {
		return fmt.Errorf("%s: %w", errKey, err)
	}
	complaints, _ := metadata[customercases.MetaEnabled].(bool)
	// If classification or stream delivery fails, complaints still need a group.
	if complaints && groupID == "" && personalGroupID == "" {
		return errors.New("complaint cases require an internal handover alert group")
	}
	streams, _ := metadata[customercases.MetaStreams].([]customercases.Stream)
	for _, stream := range streams {
		if stream.PersonalZaloGroupID != "" {
			if _, err := personalzaloalerts.ValidateGroup(ctx, channel, stream.PersonalZaloGroupID, metadata); err != nil {
				return fmt.Errorf("complaint stream %s: %w", stream.Name, err)
			}
		}
		if stream.AlertGroupID == "" {
			continue
		}
		if _, err := resolvePersonalZaloHandoverDestination(ctx, tenantID, stream.AlertGroupID, ""); err != nil {
			return fmt.Errorf("complaint stream %s: %w", stream.Name, err)
		}
	}
	return nil
}
