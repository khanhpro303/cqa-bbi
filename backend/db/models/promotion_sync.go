package models

import "time"

// PromotionSync is CQA's approved audience and last validated CDP snapshot.
// Only the holder of RefreshToken can publish a claimed refresh.
type PromotionSync struct {
	TenantID          string `gorm:"type:char(36);primaryKey"`
	ApprovalsJSON     string `gorm:"type:json;not null"`
	ApprovalsRevision uint64 `gorm:"not null"`
	SnapshotJSON      string `gorm:"type:json;not null"`
	SnapshotRevision  uint64 `gorm:"not null"`
	RefreshToken      string `gorm:"type:char(36);not null"`
	RefreshLeaseUntil *time.Time
	LastAttemptAt     *time.Time
	LastSuccessAt     *time.Time
	LastSyncFailed    bool `gorm:"not null"`
	DiscoveryLimited  bool `gorm:"not null;default:false"`
	UpdatedAt         time.Time
}
