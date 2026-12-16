package models

import "time"

// CloudifyOwnerNoticeMessage stores only the delivery reference needed to
// recognize replies to an automated direct notice.
type CloudifyOwnerNoticeMessage struct {
	ID        string    `gorm:"type:char(64);primaryKey"`
	PeerKey   string    `gorm:"type:char(64);not null;index:idx_owner_message_peer,priority:1"`
	MessageID string    `gorm:"type:varchar(255);not null;default:'';index:idx_owner_message_peer,priority:2"`
	SentAt    time.Time `gorm:"type:datetime(3);not null"`
}
