package models

import "time"

// InternalWorkAlertMessage remembers which work a private alert was about, so
// a native Zalo reply to that alert reaches the work. The chat it was sent in
// is not the chat the work came from; InternalWorkMessageLink covers that one.
// ID is a case-sensitive digest of the private chat and MessageID.
type InternalWorkAlertMessage struct {
	ID          string       `gorm:"type:char(64);primaryKey" json:"-"`
	TenantID    string       `gorm:"type:char(36);not null;index:idx_work_alert_case,priority:1" json:"-"`
	CaseID      string       `gorm:"type:char(36);not null;index:idx_work_alert_case,priority:2" json:"-"`
	ChannelID   string       `gorm:"type:char(36);not null" json:"-"` // the account that sent the alert
	RecipientID string       `gorm:"type:varchar(255);not null" json:"-"`
	MessageID   string       `gorm:"type:varchar(255);not null" json:"-"`
	CreatedAt   time.Time    `gorm:"not null" json:"-"`
	Case        CustomerCase `gorm:"foreignKey:CaseID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

func (InternalWorkAlertMessage) TableName() string { return "internal_work_alert_messages" }
