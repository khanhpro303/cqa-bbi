package workers

import (
	"context"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

var prepareZaloOAHandoverWork = engine.PrepareZaloHandoverWork
var trackZaloOAWork = engine.TrackInternalWork

var zaloOAMentionMarker = regexp.MustCompile(`\[@([0-9]{5,32})\]`)

// zaloOANativeMentions accepts only exact GMF marker IDs which are already
// linked to an active staff identity for this tenant and OA channel. A typed
// display name or an unknown UID cannot assign work.
func zaloOANativeMentions(ctx context.Context, tenantID, channelID, text string, excludedIDs ...string) []engine.InternalWorkMention {
	if db.DB == nil {
		return nil
	}
	excluded := make(map[string]bool, len(excludedIDs))
	for _, id := range excludedIDs {
		if id = strings.TrimSpace(id); id != "" {
			excluded[id] = true
		}
	}
	var ids []string
	seen := map[string]bool{}
	for _, match := range zaloOAMentionMarker.FindAllStringSubmatch(text, -1) {
		id := match[1]
		if excluded[id] || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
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

func trackZaloOAInternalWork(ctx context.Context, channel models.Channel, groupID, senderID, turnID, reporterName,
	ref, text, history, staffAction string, mentions []engine.InternalWorkMention, attachments []models.WorkAttachmentSource,
	at time.Time, handover, evaluateNew bool) string {
	threadType, threadID := "user", strings.TrimSpace(senderID)
	if groupID = strings.TrimSpace(groupID); groupID != "" {
		threadType, threadID = "group", groupID
	}
	text = renderZaloOAInternalWorkText(text, mentions)
	if ctx.Err() != nil {
		return ""
	}
	workCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 16*time.Second)
	defer cancel()
	work, err := trackZaloOAWork(workCtx, engine.InternalWorkTurn{
		TenantID: channel.TenantID, ChannelID: channel.ID,
		ThreadType: threadType, ThreadID: threadID, SenderID: strings.TrimSpace(senderID), TurnID: strings.TrimSpace(turnID),
		Source: "zalo_oa", Ref: strings.TrimSpace(ref), Text: strings.TrimSpace(text), History: strings.TrimSpace(history),
		StaffAction: strings.TrimSpace(staffAction), ReporterName: strings.TrimSpace(reporterName), Mentions: mentions,
		Attachments: attachments, At: at, Handover: handover, EvaluateNew: evaluateNew,
	})
	if err != nil {
		// Work persistence must not suppress the existing customer reply or staff
		// alert. A retry uses the same turn id, so the write stays idempotent.
		log.Printf("[internal-work] cannot record Zalo OA turn %s: %v", turnID, err)
		return ""
	}
	return casework.AttachmentNotice(work, attachments)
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
