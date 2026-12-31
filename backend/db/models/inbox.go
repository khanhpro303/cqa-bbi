package models

import "time"

// InboxOutgoing is a message a member sends to a customer from the inbox
// (package inbox): the text, or one file. It is here from the moment they press
// send. Once the message is in the conversation the row only remembers that it
// was sent, so that the same request is not sent again.
type InboxOutgoing struct {
	ID       string `gorm:"type:varchar(36);primaryKey"`
	TenantID string `gorm:"type:varchar(36);not null;uniqueIndex:uq_inbox_outgoing_request,priority:1"`
	UserID   string `gorm:"type:varchar(36);not null;uniqueIndex:uq_inbox_outgoing_request,priority:2"`
	// ClientID names one press of send, Seq the messages it became.
	ClientID       string `gorm:"type:varchar(64);not null;uniqueIndex:uq_inbox_outgoing_request,priority:3"`
	Seq            int    `gorm:"not null;uniqueIndex:uq_inbox_outgoing_request,priority:4"`
	ConversationID string `gorm:"type:varchar(36);not null;index:idx_inbox_outgoing_conversation"`
	ChannelID      string `gorm:"type:varchar(36);not null;index:idx_inbox_outgoing_queue,priority:2"`
	SenderName     string `gorm:"size:255;not null;default:''"`
	// ThreadID is the member's chat with the assistant the text came from.
	ThreadID string `gorm:"type:varchar(36);not null;default:'';index:idx_inbox_outgoing_thread"`

	Kind     string `gorm:"size:16;not null"` // text | image | file
	Text     string `gorm:"type:text"`
	FileName string `gorm:"size:255;not null;default:''"`
	FilePath string `gorm:"size:255;not null;default:''"` // as Attachment.LocalPath
	FileSize int64  `gorm:"not null;default:0"`

	Status string `gorm:"size:16;not null;index:idx_inbox_outgoing_queue,priority:1"`
	Error  string `gorm:"size:32;not null;default:''"`
	// Attempt counts the times a person asked to send it. The channel takes
	// one attempt once, however often it is handed over.
	Attempt int `gorm:"not null;default:1"`
	// Tried: this attempt was handed to the channel and nobody knows what
	// came of it, so it can no longer be called not sent.
	Tried bool `gorm:"not null;default:false"`
	// SendAt is when the member wants it sent; nil for at once. Told: they
	// were told in their chat with the assistant that it did not go out.
	SendAt    *time.Time `gorm:"type:datetime(3)"`
	Told      bool       `gorm:"not null;default:false"`
	NextAt    time.Time  `gorm:"type:datetime(3);not null"`
	QueuedAt  time.Time  `gorm:"type:datetime(3);not null"`
	CreatedAt time.Time  `gorm:"type:datetime(3);not null"`
	UpdatedAt time.Time  `gorm:"type:datetime(3);not null"`
}

// InboxRead is how far a member has read a conversation. The row without a
// conversation is when they first opened the inbox: what is older is read.
type InboxRead struct {
	TenantID       string    `gorm:"type:varchar(36);primaryKey"`
	UserID         string    `gorm:"type:varchar(36);primaryKey"`
	ConversationID string    `gorm:"type:varchar(36);primaryKey;index:idx_inbox_read_conversation"`
	ReadAt         time.Time `gorm:"type:datetime(3);not null"`
}
