package workers

import (
	"context"
	"encoding/json"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func zaloOACartReplyModel(ctx context.Context, channel models.Channel, credentials channels.ZaloOACredentials, groupID, text string, payload ZaloWebhookPayload) string {
	oaID := firstNonBlank(credentials.OAId, channel.ExternalID)
	if !engine.CartReplyNeedsProduct(text) || !payload.SignatureVerified || !validZaloOAReplyScope(credentials, oaID, groupID, payload) {
		return ""
	}
	id := firstNonBlank(payload.Message.MsgID, payload.Message.AlternateID)
	for _, source := range payload.ResolvedReplies {
		if source.ReplyMessageID == id {
			return engine.CartReplyModel(text, &source, "")
		}
	}
	if payload.Message.QuoteMsgID != "" {
		return ""
	}

	at, ok := strictZaloWebhookTime(payload.Timestamp)
	if !ok || db.DB == nil || payload.Sender.ID == "" {
		return ""
	}
	conversationID := firstNonBlank(groupID, payload.Sender.ID)
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var messages []models.Message
	err := db.DB.WithContext(ctx).Model(&models.Message{}).
		Select("messages.external_message_id, messages.sender_external_id, messages.sender_type, messages.content, messages.content_type, messages.sent_at, messages.raw_data").
		Joins("JOIN conversations ON conversations.id = messages.conversation_id").
		Where("messages.tenant_id = ? AND conversations.tenant_id = ? AND conversations.channel_id = ?", channel.TenantID, channel.TenantID, channel.ID).
		Where("conversations.external_conversation_id = ? AND BINARY conversations.external_conversation_id = ?", conversationID, conversationID).
		Where("messages.sent_at >= ? AND messages.sent_at < ? AND messages.external_message_id <> ?", at.Add(-engine.CartReplyWindow), at, id).
		Order("messages.sent_at DESC, messages.created_at DESC").Limit(12).Find(&messages).Error
	if err != nil {
		return ""
	}
	for _, m := range messages {
		if m.SenderExternalID == payload.Sender.ID {
			return ""
		}
		// The archive marks staff from an authenticated OA send or whitelist.
		// In a group require its native reply to point back to this customer.
		if m.SenderType != "agent" || (m.ContentType != "" && m.ContentType != "text") {
			continue
		}
		var origin struct {
			Live   bool   `json:"cqa_live"`
			Source string `json:"cqa_source"`
			Target string `json:"cqa_reply_to_user"`
		}
		if json.Unmarshal([]byte(m.RawData), &origin) != nil || !origin.Live ||
			(origin.Source != "staff" && origin.Source != "oa_outbound" && origin.Source != "chatbot") {
			continue
		}
		if groupID != "" && (origin.Source != "chatbot" || origin.Target != payload.Sender.ID) {
			parentID := engine.ZaloReplyFromRaw(m.RawData)
			if parentID == "" {
				continue
			}
			parent, found, usable := archivedZaloOAReply(ctx, channel, conversationID, parentID, m.ExternalMessageID, m.SentAt, true)
			if !found || !usable || parent.SenderExternalID != payload.Sender.ID {
				continue
			}
		}
		if zaloOAArchivedMessageDeleted(m) {
			return ""
		}
		return engine.CartReplyModel(text, nil, m.Content)
	}
	return ""
}
