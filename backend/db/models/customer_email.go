package models

import "time"

// CustomerEmail is one email a staff member asked the bot, in their own Zalo
// chat, to write to a customer: drafted on one message, sent on a later one.
// The row stays as the record of what was sent, by whom and to which address;
// a draft that a newer one replaces is deleted. Status takes the values of
// InternalWorkNotice.Status. (An email drafted in a given task lives in the
// task: its question and its history.)
//
// A chat message they asked the bot to send or schedule, or a scheduled one to
// cancel, waits here the same way (Kind, the message_customer tool): what is
// shown in the chat, agreed to there and dropped there is one list, whatever it
// is. The message itself is then the Messages page's (InboxOutgoing).
type CustomerEmail struct {
	ID          string `gorm:"type:char(36);primaryKey"`
	TenantID    string `gorm:"type:char(36);not null;index:idx_customer_email_open,priority:1;index:idx_customer_email_customer,priority:1"`
	ActorUserID string `gorm:"type:char(36);not null"`
	// Kind is empty for an email, CustomerChatMessage for a message, and the tool
	// (app_do, give_agent_work) for what the app does for the person once they
	// agree: CustomerName is then the item, Subject the action, Args the card.
	Kind string `gorm:"type:varchar(20);not null;default:''"`
	// The private chat the email was asked for in.
	SourceChannelID string `gorm:"type:char(36);not null;index:idx_customer_email_open,priority:2"`
	SenderZaloID    string `gorm:"type:varchar(128);not null;index:idx_customer_email_open,priority:3"`
	// AgentKey is the agent that wrote it, which the person's yes goes to.
	AgentKey      string `gorm:"type:varchar(100);not null;default:''"`
	DraftTurnID   string `gorm:"type:varchar(128);not null"`
	ConfirmTurnID string `gorm:"type:varchar(128);not null;default:''"`
	// CustomerMA is the ERP's full code, Recipients its addresses as shown to
	// the person, separated by ", ".
	CustomerMA   string `gorm:"type:varchar(255);not null;index:idx_customer_email_customer,priority:2"`
	CustomerName string `gorm:"type:varchar(512);not null"`
	Recipients   string `gorm:"type:text;not null"`
	// Subject and Body are exactly what is sent, signature included.
	Subject string `gorm:"type:varchar(255);not null"`
	Body    string `gorm:"type:text;not null"`
	// Files (JSON, or empty) are the attached ones: what the person was told of
	// them, where they are and what they held.
	Files string `gorm:"type:text"`
	// Args (JSON) is what a message does once agreed to; of its other fields,
	// CustomerName is the conversation, Recipients its channel, Body the words.
	Args string `gorm:"type:text"`
	// ReadBack is the whole email as the app itself shows it to the person
	// under the bot's answer. ShownAt is when it did: nobody can agree to an
	// email before that.
	ReadBack    string     `gorm:"type:text"`
	ShownAt     *time.Time `gorm:"precision:3"`
	Status      string     `gorm:"type:varchar(20);not null;index:idx_customer_email_open,priority:4"`
	Reason      string     `gorm:"type:varchar(1000);not null;default:''"`
	ExpiresAt   time.Time  `gorm:"precision:3;not null"`
	AttemptedAt *time.Time `gorm:"precision:3"`
	CreatedAt   time.Time  `gorm:"precision:3;not null"`
	UpdatedAt   time.Time  `gorm:"precision:3;not null"`
	Tenant      Tenant     `gorm:"foreignKey:TenantID;constraint:OnDelete:CASCADE"`
}

// CustomerChatMessage is the Kind of a chat message.
const CustomerChatMessage = "message"

func (CustomerEmail) TableName() string { return "customer_emails" }

// CustomerEmailFile is what a file from Google Drive held when a waiting email
// was drafted with it: that is what goes out, whatever became of the file on
// Google Drive. It is deleted once the email is sent or dropped.
type CustomerEmailFile struct {
	EmailID   string        `gorm:"type:char(36);primaryKey"`
	SHA256    string        `gorm:"column:sha256;type:char(64);primaryKey"`
	Data      []byte        `gorm:"type:mediumblob;not null"`
	CreatedAt time.Time     `gorm:"not null;index"`
	Email     CustomerEmail `gorm:"foreignKey:EmailID;constraint:OnDelete:CASCADE"`
}

func (CustomerEmailFile) TableName() string { return "customer_email_files" }
