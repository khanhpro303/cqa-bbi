package models

import "time"

// CampaignFollowUpConfig schedules a message relative to an observed Cloudify event.
type CampaignFollowUpConfig struct {
	Trigger                string     `json:"trigger"`
	Days                   int        `json:"days"`
	Time                   string     `json:"time"`
	FromStatus             string     `json:"fromStatus,omitempty"`
	ToStatus               string     `json:"toStatus,omitempty"`
	ActiveSince            *time.Time `json:"activeSince,omitempty"`
	InternalGroupID        string     `json:"internalGroupId,omitempty"`
	InternalGroupConfirmed bool       `json:"internalGroupConfirmed,omitempty"`
}

// CampaignFollowUpEvent records that an event was expanded for this campaign.
type CampaignFollowUpEvent struct {
	TenantID   string `gorm:"type:char(36);primaryKey"`
	CampaignID string `gorm:"type:char(36);primaryKey;index"`
	EventID    string `gorm:"type:char(36);primaryKey"`
	RetryAt    *time.Time
}

// CampaignFollowUpDelivery is a durable, independently claimed send to one CRM group.
type CampaignFollowUpDelivery struct {
	ID               string `gorm:"type:char(36);primaryKey"`
	TenantID         string `gorm:"type:char(36);not null;uniqueIndex:uidx_follow_up_order_group,priority:1;index:idx_follow_up_reply,priority:1"`
	CampaignID       string `gorm:"type:char(36);not null;uniqueIndex:uidx_follow_up_order_group,priority:2;index:idx_follow_up_campaign_due,priority:1"`
	EventID          string `gorm:"type:char(36);not null;index"`
	Trigger          string `gorm:"type:varchar(20);not null"`
	OrderID          int64
	OrderCode        string `gorm:"type:varchar(64);not null;uniqueIndex:uidx_follow_up_order_group,priority:3"`
	DeliveryListCode string `gorm:"type:varchar(64);not null;default:''"`
	CustomerMA       string `gorm:"type:varchar(255);not null"`
	CustomerERPID    int64
	GroupID          string    `gorm:"type:char(36);not null;uniqueIndex:uidx_follow_up_order_group,priority:4"`
	ChannelID        string    `gorm:"type:char(36);not null;index:idx_follow_up_reply,priority:2"`
	ZaloGroupID      string    `gorm:"type:varchar(80);not null;index:idx_follow_up_reply,priority:3"`
	DueAt            time.Time `gorm:"not null;index:idx_follow_up_campaign_due,priority:3"`
	NextAttemptAt    *time.Time
	ClaimedAt        *time.Time
	// TransportKey reserves the actual Zalo thread before calling the provider.
	TransportKey        *string `gorm:"type:char(64);uniqueIndex"`
	Status              string  `gorm:"type:varchar(16);not null;index:idx_follow_up_campaign_due,priority:2"`
	Reason              string  `gorm:"type:varchar(64);not null;default:''"`
	DeliveredAt         *time.Time
	OutboundMessageID   string `gorm:"type:varchar(255);index:idx_follow_up_reply,priority:4"`
	MessageText         string `gorm:"type:text"`
	ReplyStatus         string `gorm:"type:varchar(16)"`
	RepliedAt           *time.Time
	ReplySenderID       string  `gorm:"type:varchar(128)"`
	ReplySenderName     string  `gorm:"type:varchar(255)"`
	ReplyMessageID      string  `gorm:"type:varchar(128)"`
	ReplyQuoteMessageID string  `gorm:"type:varchar(255)"`
	ReplyText           string  `gorm:"type:text"`
	ReplyKey            *string `gorm:"type:char(64);uniqueIndex"`
}
