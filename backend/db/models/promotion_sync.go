package models

import "time"

// PromotionSync stores the last validated Mini App snapshot and CQA approvals.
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
	SourceNotReady    bool `gorm:"not null;default:false"`
	DiscoveryLimited  bool `gorm:"not null;default:false"`
	UpdatedAt         time.Time
}

// WebDealerPromotionSync keeps WordPress refreshes and leases separate from CDP.
type WebDealerPromotionSync PromotionSync

func (WebDealerPromotionSync) TableName() string { return "web_dealer_promotion_syncs" }
