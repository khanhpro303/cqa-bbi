package models

import "time"

// CustomerEmail is one email a staff member asked the bot, in their own Zalo
// chat, to write to a customer: drafted on one message, sent on a later one.
// The row stays as the record of what was sent, by whom and to which address;
// a draft that a newer one replaces is deleted. Status takes the values of
// InternalWorkNotice.Status. (An email drafted in a given task lives in the
// task: its question and its history.)
type CustomerEmail struct {
	ID          string `gorm:"type:char(36);primaryKey"`
	TenantID    string `gorm:"type:char(36);not null;index:idx_customer_email_open,priority:1;index:idx_customer_email_customer,priority:1"`
	ActorUserID string `gorm:"type:char(36);not null"`
	// The private chat the email was asked for in.
	SourceChannelID string `gorm:"type:char(36);not null;index:idx_customer_email_open,priority:2"`
	SenderZaloID    string `gorm:"type:varchar(128);not null;index:idx_customer_email_open,priority:3"`
	DraftTurnID     string `gorm:"type:varchar(128);not null"`
	ConfirmTurnID   string `gorm:"type:varchar(128);not null;default:''"`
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
	Files       string     `gorm:"type:text"`
	Status      string     `gorm:"type:varchar(20);not null;index:idx_customer_email_open,priority:4"`
	Reason      string     `gorm:"type:varchar(1000);not null;default:''"`
	ExpiresAt   time.Time  `gorm:"precision:3;not null"`
	AttemptedAt *time.Time `gorm:"precision:3"`
	CreatedAt   time.Time  `gorm:"precision:3;not null"`
	UpdatedAt   time.Time  `gorm:"precision:3;not null"`
	Tenant      Tenant     `gorm:"foreignKey:TenantID;constraint:OnDelete:CASCADE"`
}

func (CustomerEmail) TableName() string { return "customer_emails" }
