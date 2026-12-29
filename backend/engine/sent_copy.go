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
// own ID is not known, or not for certain: the copy the sync brings later is the same
// message. Its value is when it was handed to the channel, in milliseconds. One
// copy settles one message, so what a colleague writes on the channel itself at
// the same moment stays a message of its own.
const AwaitsCopy = "cqa_awaits_copy"

// What a route gives as the value of AwaitsCopy.
const (
	// CopyUnlessNamed: the ID the route returns is the one the copy has.
	CopyUnlessNamed = 0
	// CopyEvenNamed: that is not certain, so the copy is known by its ID or by
	// what it says.
	CopyEvenNamed = 1
)

// CopyMargin is how far the channel's time of a message may be outside the time
// it took CQA to hand it over, which is less than copyReach.
const (
	CopyMargin = 5 * time.Second
	copyReach  = 3 * time.Minute
)

// SameSentMessage reports whether what was sent from CQA, a text or one file,
// is what the channel shows as msg.
func SameSentMessage(contentType, content string, msg channels.SyncedMessage) bool {
	if words := strings.Fields(msg.Content); len(words) > 0 {
		return contentType == "text" && strings.Join(words, " ") == strings.Join(strings.Fields(content), " ")
	}
	if contentType == "text" || msg.ContentType == "sticker" || len(msg.Attachments) == 0 {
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
		Where("sent_at BETWEEN ? AND ?", msg.SentAt.Add(-CopyMargin), msg.SentAt.Add(copyReach)).
		Where("CAST(JSON_EXTRACT(raw_data, ?) AS SIGNED) <= ?", "$."+AwaitsCopy, msg.SentAt.Add(CopyMargin).UnixMilli()).Find(&sent).Error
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

// settleSentMessage: the sync knows the message by its ID, so no other copy is
// it.
func settleSentMessage(tx *gorm.DB, message models.Message) error {
	if !strings.Contains(message.RawData, `"`+AwaitsCopy+`"`) {
		return nil
	}
	return tx.Model(&models.Message{}).Where("id = ?", message.ID).
		Update("raw_data", gorm.Expr("JSON_REMOVE(raw_data, ?)", "$."+AwaitsCopy)).Error
}
