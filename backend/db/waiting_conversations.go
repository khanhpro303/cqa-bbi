package db

import (
	"time"

	"gorm.io/gorm"
)

const (
	// RecentConversations is how far back the unread and waiting views look.
	RecentConversations = 30 * 24 * time.Hour

	// NewestMessage sorts the messages m of one conversation. Naming the
	// conversation too has MySQL walk idx_msg_conv_time back from its end and
	// stop at the first match; without it every message of the conversation is
	// read and sorted.
	NewestMessage = ` ORDER BY m.conversation_id DESC, m.sent_at DESC, m.id DESC LIMIT 1`

	// LastMessage picks a conversation's last message; a notice of the channel
	// is none.
	LastMessage = ` FROM messages m WHERE m.conversation_id = conversations.id AND m.sender_type <> 'system'` + NewestMessage
)

// WaitingConversations narrows a list of conversations to those the customer
// wrote in last. The Messages page and the AI's list mean the same by waiting:
// both leave out what servicequality.Settled says needs no answer.
func WaitingConversations(query *gorm.DB) *gorm.DB {
	return query.Where("conversations.last_message_at > ?", time.Now().UTC().Add(-RecentConversations)).
		Where("(SELECT m.sender_type" + LastMessage + ") = 'customer'")
}
