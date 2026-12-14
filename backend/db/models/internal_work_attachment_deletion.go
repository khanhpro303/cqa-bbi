package models

import "time"

// InternalWorkAttachmentDeletion keeps filesystem cleanup retryable after a case is deleted.
type InternalWorkAttachmentDeletion struct {
	ID        string    `gorm:"type:char(36);primaryKey"`
	TenantID  string    `gorm:"type:char(36);not null"`
	LocalPath string    `gorm:"type:varchar(512);not null"`
	RetryAt   time.Time `gorm:"not null;index"`
}
