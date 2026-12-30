package models

import "time"

// InternalWorkAlertMessage remembers which work a message of the bot (an alert,
// an assignment, a reminder) was about, so a native Zalo reply to it reaches
// the work. The chat it was sent in, private or a group, is not the chat the
// work came from; InternalWorkMessageLink covers that one. ID is a
// case-sensitive digest of the chat and MessageID.
type InternalWorkAlertMessage struct {
	ID          string       `gorm:"type:char(64);primaryKey" json:"-"`
	TenantID    string       `gorm:"type:char(36);not null;index:idx_work_alert_case,priority:1" json:"-"`
	CaseID      string       `gorm:"type:char(36);not null;index:idx_work_alert_case,priority:2" json:"-"`
	ChannelID   string       `gorm:"type:char(36);not null" json:"-"`     // the account that sent the alert
	RecipientID string       `gorm:"type:varchar(255);not null" json:"-"` // the person, or the group
	MessageID   string       `gorm:"type:varchar(255);not null" json:"-"`
	CreatedAt   time.Time    `gorm:"not null" json:"-"`
	Case        CustomerCase `gorm:"foreignKey:CaseID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

func (InternalWorkAlertMessage) TableName() string { return "internal_work_alert_messages" }
