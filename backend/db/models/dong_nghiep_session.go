package models

import "time"

// DongNghiepSession is the Đồng nghiệp state of one verified staff member on
// one Zalo channel: the files and tags they recently sent (Inbox), and the
// assignment plan the agent drafted with internal_work_plan (Draft), which
// expires and is consumed by internal_work_commit in the batch transaction.
type DongNghiepSession struct {
	ID            string    `gorm:"type:char(64);primaryKey"`
	TenantID      string    `gorm:"type:char(36);not null;index:idx_dong_nghiep_expiry,priority:1"`
	ChannelID     string    `gorm:"type:char(36);not null"`
	AgentID       string    `gorm:"type:char(36);not null"`
	Binding       string    `gorm:"type:char(64);not null"`
	UserID        string    `gorm:"type:char(36);not null"`
	Revision      uint64    `gorm:"not null"`
	ExpiresAt     time.Time `gorm:"precision:3;not null;index:idx_dong_nghiep_expiry,priority:2"`
	LastMessageID string    `gorm:"type:varchar(128);not null"`
	LastSentAt    time.Time `gorm:"precision:3;not null"`
	Draft         string    `gorm:"type:mediumtext;not null"`
	// Inbox is JSON: the files and Zalo tags of the sender's recent
	// messages, recorded before the agent runs so its tools can use them.
	Inbox string `gorm:"type:mediumtext;not null"`
	// LastReply, OAPreviewDeliveredAt and OAReplyAttempted belonged to the
	// scripted chat flow (before the agent ran Đồng nghiệp with tools). The
	// columns stay so the migration does not drop data.
	LastReply            string     `gorm:"type:text;not null"`
	OAPreviewDeliveredAt *time.Time `gorm:"precision:3"`
	OAReplyAttempted     bool       `gorm:"not null;default:false"`
	Tenant               Tenant     `gorm:"foreignKey:TenantID;constraint:OnDelete:CASCADE"`
}

func (DongNghiepSession) TableName() string { return "dong_nghiep_sessions" }
