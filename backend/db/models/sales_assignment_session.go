package models

import "time"

// SalesAssignmentSession holds the current intake draft and last reply for
// one tenant, personal Zalo account and direct sender. The revision protects
// concurrent turns and is consumed transactionally when a mission is created.
type SalesAssignmentSession struct {
	ID            string    `gorm:"type:char(64);primaryKey"`
	TenantID      string    `gorm:"type:char(36);not null;index:idx_sales_assignment_expiry,priority:1"`
	Binding       string    `gorm:"type:char(64);not null"`
	UserID        string    `gorm:"type:char(36);not null"`
	Revision      uint64    `gorm:"not null"`
	ExpiresAt     time.Time `gorm:"precision:3;not null;index:idx_sales_assignment_expiry,priority:2"`
	LastMessageID string    `gorm:"type:varchar(128);not null"`
	LastSentAt    time.Time `gorm:"precision:3;not null"`
	Draft         string    `gorm:"type:mediumtext;not null"`
	LastReply     string    `gorm:"type:text;not null"`
	Tenant        Tenant    `gorm:"foreignKey:TenantID;constraint:OnDelete:CASCADE"`
}

func (SalesAssignmentSession) TableName() string { return "sales_assignment_sessions" }
