package workers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// attachZaloOAReplyContext resolves quote references only for signed events
// scoped to the exact app, OA and direct/group thread of the webhook.
func attachZaloOAReplyContext(ctx context.Context, channel models.Channel, credentials channels.ZaloOACredentials, groupID string, payload *ZaloWebhookPayload) {
	oaID := firstNonBlank(credentials.OAId, channel.ExternalID)
	if payload == nil || !payload.SignatureVerified || !validZaloOAReplyScope(credentials, oaID, groupID, *payload) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	payload.ResolvedReplies = nil
	references := payload.CollectedReplyRefs
	if !payload.CollectedTurn {
		replyMessageID := firstNonBlank(payload.Message.MsgID, payload.Message.AlternateID)
		references = []zaloOAReplyReference{{
			OriginalMessageID: payload.Message.QuoteMsgID,
			ReplyMessageID:    replyMessageID,
			ReplyTimestamp:    payload.Timestamp,
			ReplyText:         payload.Message.Text,
		}}
	}
	conversationID := strings.TrimSpace(groupID)
	if conversationID == "" {
		conversationID = strings.TrimSpace(payload.Sender.ID)
	}
	for _, reference := range references {
		originalID, replyID := strings.TrimSpace(reference.OriginalMessageID), strings.TrimSpace(reference.ReplyMessageID)
		if !engine.ValidZaloReplyID(originalID) || !engine.ValidZaloReplyID(replyID) || originalID == replyID {
			continue
		}
		reply := engine.ZaloReply{MessageID: originalID, ReplyMessageID: replyID}
		replyAt, timeOK := strictZaloWebhookTime(reference.ReplyTimestamp)
		archived, found, safe := archivedZaloOAReply(ctx, channel, conversationID, originalID, replyID, replyAt, timeOK)
		switch {
		case found && safe:
			reply.Text, reply.SenderName = archived.Content, archived.SenderName
		case !found:
			if cached, ok := cachedZaloOAReply(ctx, credentials, oaID, groupID, *payload, originalID, replyAt, timeOK); ok {
				reply.Text, reply.SenderName = cached.Text, "OA"
				if cached.Staff {
					reply.SenderName = "Nhân viên qua OA Manager"
				}
			}
		}
		payload.ResolvedReplies = append(payload.ResolvedReplies, reply)
	}
}

func validZaloOAReplyScope(credentials channels.ZaloOACredentials, oaID, groupID string, payload ZaloWebhookPayload) bool {
	if credentials.AppID == "" || payload.AppID != credentials.AppID || oaID == "" {
		return false
	}
	if groupID != "" {
		return strings.HasPrefix(payload.EventName, "user_send_group_") && payload.Recipient.ID == groupID && payload.OAID == oaID
	}
	switch payload.EventName {
	case "user_send_text", "user_send_image", "user_send_file":
		return payload.Recipient.ID == oaID && (payload.OAID == "" || payload.OAID == oaID)
	default:
		return false
	}
}

func archivedZaloOAReply(ctx context.Context, channel models.Channel, conversationID, originalID, replyID string, replyAt time.Time, timeOK bool) (models.Message, bool, bool) {
	if db.DB == nil || !timeOK || conversationID == "" {
		return models.Message{}, false, false
	}
	var original models.Message
	err := db.DB.WithContext(ctx).Model(&models.Message{}).
		Select("messages.content, messages.content_type, messages.sender_name, messages.raw_data").
		Joins("JOIN conversations ON conversations.id = messages.conversation_id").
		Where("messages.tenant_id = ? AND conversations.tenant_id = ? AND conversations.channel_id = ?", channel.TenantID, channel.TenantID, channel.ID).
		Where("conversations.external_conversation_id = ? AND BINARY conversations.external_conversation_id = ?", conversationID, conversationID).
		Where("messages.external_message_id = ? AND BINARY messages.external_message_id = ?", originalID, originalID).
		Where("messages.external_message_id <> ? AND messages.sent_at <= ?", replyID, replyAt).
		Order("messages.sent_at DESC, messages.created_at DESC").Take(&original).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.Message{}, false, false
	}
	if err != nil {
		return models.Message{}, false, false
	}
	var metadata struct {
		Deleted bool `json:"deleted"`
	}
	if json.Unmarshal([]byte(original.RawData), &metadata) == nil && metadata.Deleted {
		return original, true, false
	}
	return original, true, original.ContentType == "" || original.ContentType == "text"
}

func cachedZaloOAReply(ctx context.Context, credentials channels.ZaloOACredentials, oaID, groupID string, payload ZaloWebhookPayload, originalID string, replyAt time.Time, timeOK bool) (zaloOAOutboundText, bool) {
	if db.RedisClient == nil || !timeOK || oaID == "" {
		return zaloOAOutboundText{}, false
	}
	threadType, recipient := "direct", payload.Sender.ID
	if groupID != "" {
		threadType, recipient = "group", groupID
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	rows, err := db.RedisClient.ZRangeByScore(ctx, zaloOAOutboundKey(credentials.AppID, oaID, threadType, recipient), &redis.ZRangeBy{
		Min: "-inf", Max: strconv.FormatInt(replyAt.UnixMilli(), 10),
	}).Result()
	if err != nil {
		return zaloOAOutboundText{}, false
	}
	for i := len(rows) - 1; i >= 0; i-- {
		var message zaloOAOutboundText
		if json.Unmarshal([]byte(rows[i]), &message) == nil && message.ID == originalID && message.SentAtMS <= replyAt.UnixMilli() {
			return message, true
		}
	}
	return zaloOAOutboundText{}, false
}

func strictZaloWebhookTime(raw string) (time.Time, bool) {
	milliseconds, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return time.UnixMilli(milliseconds), err == nil && milliseconds > 0
}

func zaloOAReplyContext(payload ZaloWebhookPayload) string {
	return engine.FormatZaloReplyContext(payload.ResolvedReplies...)
}
