package models

import "time"

// What became of a notice (InternalWorkNotice.Status).
const (
	WorkNoticeDraft       = "draft"
	WorkNoticeSending     = "sending"
	WorkNoticeSent        = "sent"
	WorkNoticeFailed      = "failed"      // certainly not in the group
	WorkNoticeUnconfirmed = "unconfirmed" // may be in the group: never sent again
)

// InternalWorkNotice is one message a person asked the bot to post to a whole
// internal Zalo group: drafted in one chat message, sent in a later one. The
// row stays as the record of what was posted, by whom and where. A draft that
// a newer one replaces is deleted.
type InternalWorkNotice struct {
	ID          string `gorm:"type:char(36);primaryKey"`
	TenantID    string `gorm:"type:char(36);not null;index:idx_work_notice_open,priority:1"`
	ActorUserID string `gorm:"type:char(36);not null"`
	// The private chat the notice was asked for in.
	SourceChannelID string `gorm:"type:char(36);not null;index:idx_work_notice_open,priority:2"`
	SenderZaloID    string `gorm:"type:varchar(128);not null;index:idx_work_notice_open,priority:3"`
	DraftTurnID     string `gorm:"type:varchar(128);not null"`
	ConfirmTurnID   string `gorm:"type:varchar(128);not null;default:''"`
	// The group, and the Zalo account and group ID the person was shown.
	CRMGroupID  string `gorm:"type:char(36);not null"`
	GroupName   string `gorm:"type:varchar(255);not null"`
	ChannelID   string `gorm:"type:char(36);not null"`
	ChannelName string `gorm:"type:varchar(255);not null"`
	ZaloGroupID string `gorm:"type:varchar(255);not null"`
	// Text is the exact message, sender's name included.
	Text              string     `gorm:"type:text;not null"`
	Status            string     `gorm:"type:varchar(20);not null;index:idx_work_notice_open,priority:4"`
	Reason            string     `gorm:"type:varchar(1000);not null;default:''"`
	ProviderMessageID string     `gorm:"type:varchar(255);not null;default:''"`
	ExpiresAt         time.Time  `gorm:"precision:3;not null"`
	AttemptedAt       *time.Time `gorm:"precision:3"`
	CreatedAt         time.Time  `gorm:"precision:3;not null"`
	UpdatedAt         time.Time  `gorm:"precision:3;not null"`
	Tenant            Tenant     `gorm:"foreignKey:TenantID;constraint:OnDelete:CASCADE"`
}

func (InternalWorkNotice) TableName() string { return "internal_work_notices" }
