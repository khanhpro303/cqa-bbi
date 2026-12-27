package chatfiles

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// maxArchived is how many of the sender's messages with a file are looked at:
// more than a turn reads, as some hold a file of a kind that is not read.
const maxArchived = 10

// Sender is a person in a chat of a channel, as the message archive knows them.
type Sender struct {
	TenantID, ChannelID string
	// ConversationID is the chat's external id: personal Zalo writes it with
	// the kind of chat in front ("group:123").
	ConversationID string
	ID             string
}

// Archived lists the messages with a file the person sent in the chat within
// Window before now, and not before since, the last first. Recalled and deleted
// ones are left out, and so are those whose ids are in skip.
func Archived(ctx context.Context, from Sender, since, now time.Time, skip []string) ([]models.Message, error) {
	if db.DB == nil || from.ID == "" || from.ConversationID == "" {
		return nil, nil
	}
	if start := now.Add(-Window); since.Before(start) {
		since = start
	}
	threadID := from.ConversationID
	if _, id, ok := strings.Cut(threadID, ":"); ok {
		threadID = id
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	query := db.DB.WithContext(ctx).Model(&models.Message{}).
		Select("messages.conversation_id, messages.external_message_id, messages.content_type, messages.attachments, messages.raw_data, messages.sent_at").
		Joins("JOIN conversations ON conversations.id = messages.conversation_id").
		Where("messages.tenant_id = ? AND conversations.tenant_id = ? AND conversations.channel_id = ?", from.TenantID, from.TenantID, from.ChannelID).
		Where("conversations.external_conversation_id = ? AND BINARY conversations.external_conversation_id = ?", from.ConversationID, from.ConversationID).
		Where("messages.sent_at >= ? AND messages.sent_at <= ?", since, now).
		// A live OA message has its sender in a column, a personal Zalo one in
		// what the gateway sent.
		Where("(messages.sender_external_id = ? OR (COALESCE(messages.sender_external_id, '') = '' AND JSON_UNQUOTE(JSON_EXTRACT(messages.raw_data, '$.sender_uid')) = ?))", from.ID, from.ID).
		// An OA message answered in a session keeps its file in the webhook.
		Where(`(CAST(messages.attachments AS CHAR) LIKE '%"file"%' OR CAST(JSON_EXTRACT(messages.raw_data, '$.webhook.message.attachments') AS CHAR) LIKE '%"file"%')`).
		Where("COALESCE(CAST(JSON_EXTRACT(messages.raw_data, '$.deleted') AS CHAR), '') <> 'true'").
		Where("messages.external_message_id NOT LIKE 'recall:%'").
		Where("NOT EXISTS (SELECT 1 FROM messages recalled WHERE recalled.tenant_id = messages.tenant_id AND recalled.conversation_id = messages.conversation_id AND recalled.external_message_id = CONCAT('recall:', ?, ':', messages.external_message_id))", threadID)
	if len(skip) > 0 {
		query = query.Where("messages.external_message_id NOT IN ?", skip)
	}
	var messages []models.Message
	err := query.Order("messages.sent_at DESC, messages.created_at DESC").Limit(maxArchived).Find(&messages).Error
	return messages, err
}
