package workers

import (
	"context"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
)

var prepareZaloOAHandoverWork = engine.PrepareZaloHandoverWork
var trackZaloOAWork = engine.TrackInternalWorkOutcome
var recordZaloOAReplyWork = engine.RecordInternalWorkReplyOutcome
var lookupZaloOAReplyWork = casework.FindReplyTarget
var notifyZaloOAInternalWork = engine.NotifyNewInternalWork

var zaloOAMentionMarker = regexp.MustCompile(`\[@([0-9]{5,32})\]`)

// zaloOARawMentions extracts only native OA mention markers. Verification is
// deliberately deferred to the delivery boundary so an unknown or stale tag
// can still trigger the configured fallback instead of disappearing here.
func zaloOARawMentions(text string, excludedIDs ...string) []engine.InternalWorkMention {
	excluded := make(map[string]bool, len(excludedIDs))
	for _, id := range excludedIDs {
		if id = strings.TrimSpace(id); id != "" {
			excluded[id] = true
		}
	}
	mentions := make([]engine.InternalWorkMention, 0)
	seen := map[string]bool{}
	for _, match := range zaloOAMentionMarker.FindAllStringSubmatch(text, -1) {
		id := match[1]
		if excluded[id] || seen[id] {
			continue
		}
		seen[id] = true
		mentions = append(mentions, engine.InternalWorkMention{UserID: id})
	}
	return mentions
}

// zaloOANativeMentions accepts only exact GMF marker IDs which are already
// linked to an active staff identity for this tenant and OA channel. A typed
// display name or an unknown UID cannot assign work.
func zaloOANativeMentions(ctx context.Context, tenantID, channelID, text string, excludedIDs ...string) []engine.InternalWorkMention {
	if db.DB == nil {
		return nil
	}
	raw := zaloOARawMentions(text, excludedIDs...)
	ids := make([]string, 0, len(raw))
	for _, mention := range raw {
		ids = append(ids, mention.UserID)
	}
	if len(ids) == 0 {
		return nil
	}

	var staff []models.ZaloWhitelist
	if err := db.DB.WithContext(ctx).Select("zalo_user_id, name").
		Where("tenant_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL) AND zalo_user_id IN ? AND status = ?",
			tenantID, channelID, ids, "active").Find(&staff).Error; err != nil {
		return nil
	}
	linked := make(map[string]string, len(staff))
	for _, member := range staff {
		linked[strings.TrimSpace(member.ZaloUserID)] = strings.TrimSpace(member.Name)
	}
	mentions := make([]engine.InternalWorkMention, 0, len(linked))
	for _, id := range ids {
		if name, ok := linked[id]; ok {
			mentions = append(mentions, engine.InternalWorkMention{UserID: id, DisplayName: name})
		}
	}
	return mentions
}

func renderZaloOAInternalWorkText(text string, mentions []engine.InternalWorkMention) string {
	for _, mention := range mentions {
		marker := "[@" + mention.UserID + "]"
		if strings.Contains(text, marker) {
			text = strings.ReplaceAll(text, marker, `[tag Zalo: "`+mention.DisplayName+`"]`)
		}
	}
	return text
}

func zaloOAStaffWorkReply(work models.CustomerCase, notified bool) string {
	ref := strings.TrimSpace(work.WorkRef)
	if ref == "" {
		return ""
	}
	if notified {
		return "Dạ, em đã lưu việc trong CQA và báo người phụ trách ạ."
	}
	return "Dạ, em đã lưu việc trong CQA nhưng chưa gửi được thông báo cho người phụ trách ạ."
}

type zaloOAInternalWorkOptions struct {
	handover, evaluateNew, permissionFollowUp, requireWork, suppressAlert bool
}

func trackZaloOAInternalWork(ctx context.Context, channel models.Channel, groupID, senderID, turnID, reporterName,
	ref, text, history, replyContext, staffAction string, mentions []engine.InternalWorkMention, attachments []models.WorkAttachmentSource,
	messageIDs []string,
	at time.Time, options zaloOAInternalWorkOptions, evidence caselink.Evidence) (casework.Result, error) {
	if ctx.Err() != nil {
		return casework.Result{}, ctx.Err()
	}
	workParent := context.WithoutCancel(ctx)
	if options.permissionFollowUp || options.requireWork || options.suppressAlert {
		workParent = ctx
	}
	workCtx, cancel := context.WithTimeout(workParent, 16*time.Second)
	defer cancel()
	turn := newZaloOAInternalWorkTurn(channel, groupID, senderID, turnID, reporterName, ref, text, history,
		replyContext, staffAction, mentions, attachments, messageIDs, at)
	turn.Handover, turn.EvaluateNew = options.handover || options.permissionFollowUp, options.evaluateNew
	turn.LinkEvidence = evidence
	turn.PermissionFollowUp = options.permissionFollowUp
	turn.RequireWork, turn.SuppressAlert = options.requireWork, options.suppressAlert
	work, err := trackZaloOAWork(workCtx, turn)
	if err != nil {
		// The caller can continue ordinary handoffs or retry a mandatory save
		// with the same turn ID.
		log.Printf("[internal-work] cannot record Zalo OA turn %s: %v", turnID, err)
		return casework.Result{}, err
	}
	return work, nil
}

// zaloOAPhotoChat is the chat whose photos a complaint can take: the group,
// or the 1:1 chat with the sender (the same thread an internal work of the
// chat is filed under).
func zaloOAPhotoChat(channel models.Channel, groupID, senderID string) customercases.PhotoChat {
	if groupID = strings.TrimSpace(groupID); groupID != "" {
		return customercases.PhotoChat{TenantID: channel.TenantID, ChannelID: channel.ID, ThreadType: "group", ThreadID: groupID}
	}
	return customercases.PhotoChat{TenantID: channel.TenantID, ChannelID: channel.ID, ThreadType: "user", ThreadID: strings.TrimSpace(senderID)}
}

// zaloOAPhotoTurnClaimed reports an uncaptioned group photo turn whose
// photos were all claimed by a complaint another turn recorded (typically
// another member's caption written while this turn was collected).
func zaloOAPhotoTurnClaimed(ctx context.Context, chat customercases.PhotoChat, payload ZaloWebhookPayload,
	media []models.WorkAttachmentSource, turnID string) bool {
	if chat.ThreadType != "group" || strings.TrimSpace(payload.Message.Text) != "" || len(media) == 0 {
		return false
	}
	ids := make([]string, 0, len(media))
	for _, item := range media {
		if item.Type != "image" || item.MessageID == "" {
			return false
		}
		ids = append(ids, item.MessageID)
	}
	return customercases.PhotoTurnClaimed(ctx, chat, turnID, ids)
}

func newZaloOAInternalWorkTurn(channel models.Channel, groupID, senderID, turnID, reporterName,
	ref, text, history, replyContext, staffAction string, mentions []engine.InternalWorkMention,
	attachments []models.WorkAttachmentSource, messageIDs []string, at time.Time) engine.InternalWorkTurn {
	threadType, threadID := "user", strings.TrimSpace(senderID)
	if groupID = strings.TrimSpace(groupID); groupID != "" {
		threadType, threadID = "group", groupID
	}
	return engine.InternalWorkTurn{
		TenantID: channel.TenantID, ChannelID: channel.ID,
		ThreadType: threadType, ThreadID: threadID, SenderID: strings.TrimSpace(senderID), TurnID: strings.TrimSpace(turnID),
		Source: "zalo_oa", Ref: strings.TrimSpace(ref), Text: strings.TrimSpace(renderZaloOAInternalWorkText(text, mentions)),
		History: strings.TrimSpace(strings.TrimSuffix(history, replyContext)), ReplyContext: replyContext,
		StaffAction: strings.TrimSpace(staffAction), ReporterName: strings.TrimSpace(reporterName), Mentions: mentions,
		Attachments: attachments, MessageIDs: messageIDs, At: at,
	}
}

// recordZaloOADurableReplyWork uses the native quoted message ID to update the
// durable work item that was opened by that exact message. It is independent
// of the six-hour live handover cache. staff: the sender is staff, whose photos
// without words are not a customer's.
func recordZaloOADurableReplyWork(ctx context.Context, channel models.Channel, groupID, reporterName string, staff bool,
	payload ZaloWebhookPayload, mentions []engine.InternalWorkMention, attachments []models.WorkAttachmentSource, history func() string) (bool, []casework.Result, error) {
	if len(payload.ResolvedReplies) == 0 {
		return false, nil, nil
	}
	resolved := make(map[string]engine.ZaloReply, len(payload.ResolvedReplies))
	for _, reply := range payload.ResolvedReplies {
		resolved[reply.ReplyMessageID+"\x00"+reply.MessageID] = reply
	}
	references := payload.CollectedReplyRefs
	if !payload.CollectedTurn {
		replyMessageID := strings.TrimSpace(payload.Message.MsgID)
		if replyMessageID == "" {
			replyMessageID = strings.TrimSpace(payload.Message.AlternateID)
		}
		references = []zaloOAReplyReference{{
			OriginalMessageID: payload.Message.QuoteMsgID,
			ReplyMessageID:    replyMessageID,
			ReplyTimestamp:    payload.Timestamp,
			ReplyText:         payload.Message.Text,
		}}
	} else {
		replyIDs := make(map[string]bool, len(references))
		for _, reference := range references {
			replyIDs[strings.TrimSpace(reference.ReplyMessageID)] = true
		}
		for _, messageID := range payload.CollectedMsgIDs {
			if !replyIDs[strings.TrimSpace(messageID)] {
				// Legacy/in-flight mixed batches stay on the ordinary path. New
				// trusted replies are excluded from collection at the caller.
				return false, nil, nil
			}
		}
	}
	if len(references) > 1 {
		// The ordinary route still processes the whole collected turn.
		// Verify every actionable reply before making any writes.
		thread := zaloOAHandoverScope(channel, groupID, payload.Sender.ID, "", "")
		for _, reference := range references {
			originalID := strings.TrimSpace(reference.OriginalMessageID)
			replyID := strings.TrimSpace(reference.ReplyMessageID)
			if _, trusted := resolved[replyID+"\x00"+originalID]; !trusted || originalID == "" || replyID == "" {
				return false, nil, nil
			}
			original := payload
			original.Message.MsgID, original.Message.AlternateID = originalID, ""
			target, err := lookupZaloOAReplyWork(ctx, casework.ReplyInput{
				TenantID: channel.TenantID, ChannelID: channel.ID, ThreadType: thread.ThreadType, ThreadID: thread.ThreadID,
				SenderID: payload.Sender.ID, TurnID: replyID, Source: "zalo_oa", Text: "Kiểm tra liên kết",
				OriginalMessageID: originalID, OriginalTurnID: complaintTurnID(channel.ID, original),
			})
			if err != nil || target.ID == "" {
				return false, nil, err
			}
		}
	}
	processed, matchedCount := 0, 0
	var outcomes []casework.Result
	for _, reference := range references {
		originalID, replyID := strings.TrimSpace(reference.OriginalMessageID), strings.TrimSpace(reference.ReplyMessageID)
		reply, ok := resolved[replyID+"\x00"+originalID]
		if !ok || originalID == "" || replyID == "" {
			continue
		}
		text := strings.TrimSpace(reference.ReplyText)
		if text == "" && len(references) == 1 {
			text = strings.TrimSpace(payload.Message.Text)
		}
		var sourceAttachments []models.WorkAttachmentSource
		for _, attachment := range attachments {
			if attachment.MessageID == replyID {
				sourceAttachments = append(sourceAttachments, attachment)
			}
		}
		if text == "" && len(sourceAttachments) == 0 {
			continue
		}
		processed++
		source := payload
		source.Message.MsgID, source.Message.Text, source.Timestamp = replyID, text, reference.ReplyTimestamp
		turnID := complaintTurnID(channel.ID, source)
		replyContext := engine.FormatZaloReplyContext(reply)
		words := text
		if words == "" && staff {
			words = "Nhân viên gửi ảnh hoặc tệp đính kèm."
		}
		turn := newZaloOAInternalWorkTurn(channel, groupID, payload.Sender.ID, turnID, reporterName, "", words, "",
			replyContext, "", mentions, sourceAttachments, []string{replyID}, webhookTime(reference.ReplyTimestamp))
		original := payload
		original.Message.MsgID, original.Message.AlternateID = originalID, ""
		turn.LinkEvidence = caselink.Evidence{Messages: []caselink.Message{{ID: replyID, Text: text, QuoteID: originalID}}}
		if history != nil {
			turn.LoadContext = func() (string, string) { return history(), replyContext }
		}
		out, err := recordZaloOAReplyWork(ctx, turn, originalID, complaintTurnID(channel.ID, original))
		if err != nil {
			return false, outcomes, err
		}
		if out.Matched {
			matchedCount++
		}
		if out.Event.ID != "" {
			outcomes = append(outcomes, casework.Result{Work: out.Work, Event: out.Event, Repeated: out.Repeated})
		}
	}
	return processed > 0 && matchedCount == processed, outcomes, nil
}

func zaloOAWorkMessageIDs(payload ZaloWebhookPayload) []string {
	ids := append([]string(nil), payload.CollectedMsgIDs...)
	if !payload.CollectedTurn {
		ids = nil
		anchor := strings.TrimSpace(payload.Message.MsgID)
		if anchor == "" {
			anchor = strings.TrimSpace(payload.Message.AlternateID)
		}
		if anchor != "" {
			ids = append(ids, anchor)
		}
	}
	seen := make(map[string]bool, len(ids))
	result := ids[:0]
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, id)
	}
	return result
}

func zaloOAWorkAttachments(payload ZaloWebhookPayload) []models.WorkAttachmentSource {
	if payload.CollectedTurn {
		return casework.NormalizeAttachments(payload.CollectedWorkMedia)
	}
	messageID := strings.TrimSpace(payload.Message.MsgID)
	if messageID == "" {
		messageID = strings.TrimSpace(payload.Message.AlternateID)
	}
	attachments := make([]models.WorkAttachmentSource, 0, len(payload.Message.Attachments))
	for _, attachment := range payload.Message.Attachments {
		source := models.WorkAttachmentSource{MessageID: messageID, Type: attachment.Type, URL: strings.TrimSpace(attachment.Payload.URL)}
		switch attachment.Type {
		case "image":
			// Prefer the original image. The thumbnail is source evidence only
			// when Zalo omitted the full-size URL.
			if source.URL == "" {
				source.URL = strings.TrimSpace(attachment.Payload.Thumbnail)
			}
		case "file":
			source.Name = strings.TrimSpace(attachment.Payload.Name)
			kind := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(attachment.Payload.Type), "."))
			name := strings.ToLower(source.Name)
			if kind == "mp4" || kind == "mov" || kind == "webm" || strings.HasSuffix(name, ".mp4") ||
				strings.HasSuffix(name, ".mov") || strings.HasSuffix(name, ".webm") {
				source.Type = "video"
			}
		case "video":
		default:
			continue
		}
		attachments = append(attachments, source)
	}
	return casework.NormalizeAttachments(attachments)
}

func zaloOALiveWorkEligible(signed, isCustomer, isWhitelisted bool, groupID string, groupMember bool) bool {
	return signed && isCustomer && !isWhitelisted && (strings.TrimSpace(groupID) == "" || groupMember)
}

// zaloOAStaffTalksToGroup reports whether a signed staff message in a group is
// for the people there: it does not call the bot, which is not listening to the
// group (botListening) or listens to staff only when they call it (staffGated),
// and the sender is not in the middle of a conversation with it.
func zaloOAStaffTalksToGroup(ctx context.Context, payload ZaloWebhookPayload, meta ChannelMetadata, sessionKey, groupID, text string,
	isWhitelisted, botMentioned, botListening, staffGated bool) bool {
	if !payload.SignatureVerified || !isWhitelisted || strings.TrimSpace(groupID) == "" || botMentioned ||
		intake.Is(text, meta.SessionKeyword) || intake.CallsBot(text, meta.GroupBotNames) {
		return false
	}
	return !botListening || (staffGated && !staffEngaged(ctx, sessionKey, payload.Sender.ID))
}

func zaloOAStaffHandoverEligible(signed, isWhitelisted bool, groupID string, addressed bool) bool {
	return signed && isWhitelisted && strings.TrimSpace(groupID) != "" && addressed
}

func zaloOAHandoverScope(channel models.Channel, groupID, senderID, turnID, route string) engine.ZaloHandoverScope {
	threadType := "user"
	threadID := strings.TrimSpace(senderID)
	if groupID = strings.TrimSpace(groupID); groupID != "" {
		threadType = "group"
		threadID = groupID
	}
	return engine.ZaloHandoverScope{
		TenantID:   channel.TenantID,
		ChannelID:  channel.ID,
		ThreadType: threadType,
		ThreadID:   threadID,
		SenderID:   strings.TrimSpace(senderID),
		TurnID:     strings.TrimSpace(turnID),
		Route:      strings.TrimSpace(route),
	}
}
