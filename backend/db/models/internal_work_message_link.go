package models

import "time"

// InternalWorkMessageLink keeps the native Zalo message-to-work relationship.
// ID is a case-sensitive digest of the full conversation scope and MessageID.
type InternalWorkMessageLink struct {
	ID         string       `gorm:"type:char(64);primaryKey" json:"-"`
	TenantID   string       `gorm:"type:char(36);not null;index:idx_work_message_case,priority:1" json:"-"`
	CaseID     string       `gorm:"type:char(36);not null;index:idx_work_message_case,priority:2" json:"-"`
	ChannelID  string       `gorm:"type:char(36);not null" json:"-"`
	ThreadType string       `gorm:"type:varchar(10);not null" json:"-"`
	ThreadID   string       `gorm:"type:varchar(255);not null" json:"-"`
	MessageID  string       `gorm:"type:varchar(255);not null" json:"-"`
	CreatedAt  time.Time    `gorm:"not null" json:"-"`
	Case       CustomerCase `gorm:"foreignKey:CaseID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}
