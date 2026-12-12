package models

import "time"

// WorkAttachmentSource identifies one original attachment from an inbound Zalo message.
type WorkAttachmentSource struct {
	MessageID string `json:"message_id"`
	Type      string `json:"type"`
	URL       string `json:"url"`
	Name      string `json:"name,omitempty"`
}

type InternalWorkAttachment struct {
	ID           string     `gorm:"type:char(32);primaryKey" json:"id"`
	TenantID     string     `gorm:"type:char(36);not null;index:idx_work_media_case,priority:1" json:"-"`
	CaseID       string     `gorm:"type:char(36);not null;index:idx_work_media_case,priority:2" json:"-"`
	MessageID    string     `gorm:"type:varchar(255);not null" json:"-"`
	BatchPartID  string     `gorm:"type:char(32);not null;default:''" json:"-"`
	Type         string     `gorm:"type:varchar(10);not null" json:"type"`
	Name         string     `gorm:"type:varchar(255);not null" json:"name"`
	SourceURL    string     `gorm:"type:text;not null" json:"-"`
	LocalPath    string     `gorm:"type:varchar(512);not null;default:''" json:"-"`
	ArchiveAfter *time.Time `gorm:"index" json:"-"`
	CreatedAt    time.Time  `gorm:"not null" json:"-"`
}
