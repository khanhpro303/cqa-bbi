package models

import "time"

// DongNghiepSession is the revisioned, expiring task-assignment draft for one
// verified staff member on one Zalo channel. Creation consumes the
// draft in the same transaction as the internal-work batch.
type DongNghiepSession struct {
	ID                   string     `gorm:"type:char(64);primaryKey"`
	TenantID             string     `gorm:"type:char(36);not null;index:idx_dong_nghiep_expiry,priority:1"`
	ChannelID            string     `gorm:"type:char(36);not null"`
	AgentID              string     `gorm:"type:char(36);not null"`
	Binding              string     `gorm:"type:char(64);not null"`
	UserID               string     `gorm:"type:char(36);not null"`
	Revision             uint64     `gorm:"not null"`
	ExpiresAt            time.Time  `gorm:"precision:3;not null;index:idx_dong_nghiep_expiry,priority:2"`
	LastMessageID        string     `gorm:"type:varchar(128);not null"`
	LastSentAt           time.Time  `gorm:"precision:3;not null"`
	Draft                string     `gorm:"type:mediumtext;not null"`
	LastReply            string     `gorm:"type:text;not null"`
	OAPreviewDeliveredAt *time.Time `gorm:"precision:3"`
	OAReplyAttempted     bool       `gorm:"not null;default:false"`
	Tenant               Tenant     `gorm:"foreignKey:TenantID;constraint:OnDelete:CASCADE"`
}

func (DongNghiepSession) TableName() string { return "dong_nghiep_sessions" }
