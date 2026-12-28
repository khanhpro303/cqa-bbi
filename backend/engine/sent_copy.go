package engine

import (
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// AwaitsCopy marks, in raw_data, a message sent from CQA of which the channel's
// own ID is not known for certain: the copy the sync brings later is the same
// message. One copy settles one message, so the same words written twice, in
// CQA and on the channel, stay two.
const AwaitsCopy = "cqa_awaits_copy"

// SameSentMessage reports whether what was sent from CQA, a text or one file,
// is what the channel shows as msg.
func SameSentMessage(contentType, content string, msg channels.SyncedMessage) bool {
	if words := strings.Fields(msg.Content); len(words) > 0 {
		return contentType == "text" && strings.Join(words, " ") == strings.Join(strings.Fields(content), " ")
	}
	if contentType == "text" || len(msg.Attachments) == 0 {
		return false
	}
	picture := strings.HasPrefix(msg.Attachments[0].Type, "image")
	return picture == (contentType == "image")
}

// NearestSent returns which of the rows, messages of one conversation, is msg:
// the one closest to it in time, or nil.
func NearestSent(rows []models.Message, same func(models.Message) bool, at time.Time) *models.Message {
	var best *models.Message
	for i := range rows {
		if same(rows[i]) && (best == nil || rows[i].SentAt.Sub(at).Abs() < best.SentAt.Sub(at).Abs()) {
			best = &rows[i]
		}
	}
	return best
}

// adoptSentMessage gives the message sent from CQA that msg is the channel's
// copy of the channel's ID, and what else the channel says of it.
func adoptSentMessage(tx *gorm.DB, tenantID, conversationID string, msg channels.SyncedMessage) (bool, error) {
	if msg.SenderType != "agent" || msg.ExternalID == "" || msg.SentAt.IsZero() {
		return false, nil
	}
	var sent []models.Message
	err := tx.Select("id", "external_message_id", "content", "content_type", "sent_at", "raw_data").
		Where("tenant_id = ? AND conversation_id = ? AND sender_type = 'agent'", tenantID, conversationID).
		Where("sent_at BETWEEN ? AND ?", msg.SentAt.Add(-LiveTwinWindow), msg.SentAt.Add(LiveTwinWindow)).
		Where("JSON_CONTAINS_PATH(raw_data, 'one', '$." + AwaitsCopy + "')").Find(&sent).Error
	if err != nil {
		return false, err
	}
	mine := NearestSent(sent, func(m models.Message) bool { return SameSentMessage(m.ContentType, m.Content, msg) }, msg.SentAt)
	if mine == nil {
		return false, nil
	}
	raw := map[string]any{}
	for key, value := range msg.RawData {
		raw[key] = value
	}
	var known map[string]any
	if err := json.Unmarshal([]byte(mine.RawData), &known); err != nil {
		return false, err
	}
	for key, value := range known {
		raw[key] = value
	}
	delete(raw, AwaitsCopy)
	rawJSON, err := json.Marshal(raw)
	if err != nil {
		return false, err
	}
	done := tx.Model(&models.Message{}).Where("id = ? AND external_message_id = ?", mine.ID, mine.ExternalMessageID).
		Updates(map[string]any{"external_message_id": msg.ExternalID, "raw_data": string(rawJSON)})
	return done.RowsAffected > 0, done.Error
}
