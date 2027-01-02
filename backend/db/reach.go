package db

import (
	"fmt"
	"maps"
	"slices"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Reach is which chats an AI may read that looks through the app by itself
// (package worksuggest): those with customers. What colleagues write to each
// other, to a bot or from a Zalo of their own is not for it, nor is a Zalo group
// nobody has sorted in CRM, which may be either. Records that staff made of a
// chat (a complaint) are no chat: who has their page reads them. The zero Reach hides nothing: a
// person who asks, or an AI they ask, reads all that their rights open.
type Reach struct {
	on       bool
	chats    InternalChats
	channels map[string]bool   // staff members' own Zalos
	kinds    map[string]string // channel to its type
	hidden   []string          // conversations
	unsorted int
}

// LoadReach reads what the company says of its chats now.
func LoadReach(tx *gorm.DB, tenantID string) (Reach, error) {
	tx = tx.Session(&gorm.Session{NewDB: true})
	r := Reach{on: true, channels: map[string]bool{}, kinds: map[string]string{}}
	var err error
	if r.chats, err = LoadInternalChats(tx, tenantID); err != nil {
		return r, err
	}
	var channels []models.Channel
	if err := tx.Select("id", "channel_type", "metadata").Where("tenant_id = ?", tenantID).Find(&channels).Error; err != nil {
		return r, fmt.Errorf("list channels: %w", err)
	}
	oa, personal := []string{""}, []string{""}
	for _, channel := range channels {
		r.kinds[channel.ID] = channel.ChannelType
		switch {
		case channel.StaffZalo():
			r.channels[channel.ID] = true
		case channel.ChannelType == "zalo_oa":
			oa = append(oa, channel.ID)
		case channel.ChannelType == "personal_zalo_import":
			personal = append(personal, channel.ID)
		}
	}
	if r.hidden, err = r.chats.Conversations(tx, tenantID); err != nil {
		return r, err
	}
	var groups []models.Conversation
	if err := tx.Select("id", "channel_id", "external_conversation_id", "external_user_id").
		Where("tenant_id = ?", tenantID).Where("(channel_id IN ? AND external_conversation_id LIKE 'group:%') OR (channel_id IN ? AND external_conversation_id <> external_user_id)", personal, oa).
		Find(&groups).Error; err != nil {
		return r, fmt.Errorf("list Zalo groups: %w", err)
	}
	for _, group := range groups {
		if number := r.group(group); number != "" && !r.customers(group.ChannelID, number) && !r.chats.Group(group.ChannelID, number) {
			r.hidden = append(r.hidden, group.ID)
			r.unsorted++
		}
	}
	return r, nil
}

// group is the number of a conversation's Zalo group, "" when it is with one
// person.
func (r Reach) group(c models.Conversation) string {
	if r.kinds[c.ChannelID] != "zalo_oa" {
		if number, ok := cutPersonalGroup(c.ExternalConversationID); ok {
			return number
		}
		return ""
	}
	if c.ExternalConversationID == c.ExternalUserID {
		return ""
	}
	return c.ExternalConversationID
}

// customers reports whether CRM has a customer for a group.
func (r Reach) customers(channelID, number string) bool {
	for _, record := range r.chats.Groups.Of(ZaloPlace{channelID, number}, r.chats.personal[channelID]) {
		if len(record.Codes) > 0 {
			return true
		}
	}
	return false
}

// Narrows reports whether the reach hides anything at all.
func (r Reach) Narrows() bool { return r.on }

// Unsorted is how many Zalo groups it leaves out because CRM does not say whose
// they are.
func (r Reach) Unsorted() int { return r.unsorted }

// Chats leaves out of a query the chats that are not to be read. conversation
// and channel are its columns of both. A row about a chat that is gone goes
// too: nobody can tell any more whose it was.
func (r Reach) Chats(query *gorm.DB, conversation, channel string) *gorm.DB {
	if where, args := r.Where(conversation, channel); where != "" {
		return query.Where(where, args...)
	}
	return query
}

// Where is the condition of Chats, "" when nothing is left out.
func (r Reach) Where(conversation, channel string) (where string, args []any) {
	if !r.on {
		return "", nil
	}
	// The empty ID keeps the lists from being empty; no row has it.
	return channel + " NOT IN ? AND " + conversation + " NOT IN ?", []any{append(slices.Sorted(maps.Keys(r.channels)), ""), append(slices.Clone(r.hidden), "")}
}

// Open reports whether a conversation, read with its channel and its external
// IDs, may be read.
func (r Reach) Open(c models.Conversation) bool {
	if !r.on {
		return true
	}
	if r.channels[c.ChannelID] || r.chats.Conversation(c.ChannelID, c.ExternalConversationID) {
		return false
	}
	number := r.group(c)
	return number == "" || r.customers(c.ChannelID, number)
}

// Subject reports it of a chat with one person or in a group by their own ID,
// as a chat session or a case names it.
func (r Reach) Subject(channelID, kind, id string) bool {
	if !r.on {
		return true
	}
	if r.channels[channelID] || r.chats.Subject(channelID, kind, id) {
		return false
	}
	return kind != "group" || r.customers(channelID, id)
}
