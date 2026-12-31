package servicequality

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Settled tells which of the conversations need no answer although the customer
// wrote last (db.WaitingConversations): somebody marked them as handled, or it
// was a colleague who wrote last in a customer's group, or all the customer said
// soon after the reply was a sticker or a thank-you, or they never sent anything
// but stickers. It follows Calculate for the lists of every
// channel without reading whole histories, and goes further in one case: an "ok"
// to what the company wrote first needs no answer either.
func Settled(conn *gorm.DB, tenantID string, ids []string) (map[string]bool, error) {
	settled := map[string]bool{}
	if len(ids) == 0 {
		return settled, nil
	}
	last, err := lastMessages(conn, tenantID, ids)
	if err != nil {
		return nil, err
	}
	var handled []models.ServiceResolution
	if err := conn.Select("conversation_id", "through_message_id", "through_at").
		Where("tenant_id = ? AND conversation_id IN ?", tenantID, ids).Find(&handled).Error; err != nil {
		return nil, fmt.Errorf("read what is marked as handled: %w", err)
	}
	for _, mark := range handled {
		m, ok := last[mark.ConversationID]
		if ok && (m.SentAt.Before(mark.ThroughAt) || m.SentAt.Equal(mark.ThroughAt) && m.ID == mark.ThroughMessageID) {
			settled[m.ConversationID] = true
		}
	}
	chats, err := db.LoadInternalChats(conn, tenantID)
	if err != nil {
		return nil, err
	}
	for id, m := range last {
		// Among colleagues it is a question of one to another, which may wait.
		if chats.Zalos.Wrote(m.channelID, m.Message) && !chats.Conversation(m.channelID, m.externalID) {
			settled[id] = true
		}
	}

	var closing []string
	for id, m := range last {
		if !settled[id] && IsClosing(m.Message) {
			closing = append(closing, id)
		}
	}
	replies, err := lastReplies(conn, tenantID, closing)
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(replies, func(id string, reply time.Time) bool {
		return last[id].SentAt.After(reply.Add(closingWindow))
	})
	asked, err := askedSince(conn, replies)
	if err != nil {
		return nil, err
	}
	for id := range replies {
		if !asked[id] {
			settled[id] = true
		}
	}

	// Nothing but stickers ever came: there was nothing to answer.
	var stickers, worded []string
	for _, id := range closing {
		if _, soon := replies[id]; !soon && last[id].ContentType == "sticker" {
			stickers = append(stickers, id)
		}
	}
	if len(stickers) > 0 {
		if err := conn.Model(&models.Message{}).Distinct("conversation_id").
			Where("conversation_id IN ? AND sender_type = 'customer' AND (content_type IS NULL OR content_type <> 'sticker')", stickers).
			Pluck("conversation_id", &worded).Error; err != nil {
			return nil, fmt.Errorf("read chats of stickers only: %w", err)
		}
	}
	spoken := map[string]bool{}
	for _, id := range worded {
		spoken[id] = true
	}
	for _, id := range stickers {
		if !spoken[id] {
			settled[id] = true
		}
	}
	return settled, nil
}

type lastMessage struct {
	models.Message
	channelID, externalID string // of its conversation
}

func lastMessages(conn *gorm.DB, tenantID string, ids []string) (map[string]lastMessage, error) {
	var found []struct{ ID, ChannelID, ExternalID, LastID string }
	if err := conn.Model(&models.Conversation{}).Where("conversations.tenant_id = ? AND conversations.id IN ?", tenantID, ids).
		Select("conversations.id, conversations.channel_id, conversations.external_conversation_id AS external_id, COALESCE((SELECT m.id" + db.LastMessage + "), '') AS last_id").Scan(&found).Error; err != nil {
		return nil, fmt.Errorf("find last messages: %w", err)
	}
	last, lastIDs := make(map[string]lastMessage, len(found)), make([]string, len(found))
	for i, row := range found {
		last[row.ID], lastIDs[i] = lastMessage{channelID: row.ChannelID, externalID: row.ExternalID}, row.LastID
	}
	var messages []models.Message
	if err := conn.Select("id", "conversation_id", "sent_at", "content_type", "content", "sender_type", "sender_external_id", "raw_data").
		Where("id IN ?", lastIDs).Find(&messages).Error; err != nil {
		return nil, fmt.Errorf("read last messages: %w", err)
	}
	for _, m := range messages {
		one := last[m.ConversationID]
		one.Message = m
		last[m.ConversationID] = one
	}
	maps.DeleteFunc(last, func(_ string, m lastMessage) bool { return m.ID == "" }) // nobody wrote there
	return last, nil
}

// lastReplies is when each of the conversations was last answered; one that
// never was is left out.
func lastReplies(conn *gorm.DB, tenantID string, ids []string) (map[string]time.Time, error) {
	replies := map[string]time.Time{}
	if len(ids) == 0 {
		return replies, nil
	}
	var rows []struct {
		ID        string
		RepliedAt *time.Time
	}
	if err := conn.Model(&models.Conversation{}).
		Select("conversations.id, (SELECT m.sent_at FROM messages m WHERE m.conversation_id = conversations.id AND m.sender_type = 'agent'"+db.NewestMessage+") AS replied_at").
		Where("conversations.tenant_id = ? AND conversations.id IN ?", tenantID, ids).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("find last replies: %w", err)
	}
	for _, row := range rows {
		if row.RepliedAt != nil {
			replies[row.ID] = *row.RepliedAt
		}
	}
	return replies, nil
}

// askedSince tells in which conversations the customer said more than a closing
// word in the closingWindow after the reply.
func askedSince(conn *gorm.DB, replies map[string]time.Time) (map[string]bool, error) {
	asked := map[string]bool{}
	if len(replies) == 0 {
		return asked, nil
	}
	var since []string
	var values []any
	for id, reply := range replies {
		since = append(since, "(conversation_id = ? AND sent_at > ? AND sent_at <= ?)")
		values = append(values, id, reply, reply.Add(closingWindow))
	}
	var messages []models.Message
	if err := conn.Select("conversation_id", "content_type", "content").
		Where("sender_type = 'customer'").Where("("+strings.Join(since, " OR ")+")", values...).Find(&messages).Error; err != nil {
		return nil, fmt.Errorf("read what came after the replies: %w", err)
	}
	for _, m := range messages {
		if !IsClosing(m) {
			asked[m.ConversationID] = true
		}
	}
	return asked, nil
}
