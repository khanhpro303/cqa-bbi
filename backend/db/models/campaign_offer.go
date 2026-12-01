package models

import "time"

// CampaignOfferConfig turns an existing CRM campaign into a personalized offer.
type CampaignOfferConfig struct {
	SKU              string `json:"sku"`
	HistoryMonths    int    `json:"historyMonths"`
	GreetingTemplate string `json:"greetingTemplate"`
	Prompt           string `json:"prompt"`
	SourceType       string `json:"sourceType"`
	ProductMarkdown  string `json:"productMarkdown,omitempty"`
	DocumentID       string `json:"documentId,omitempty"`
	WebsiteURL       string `json:"websiteUrl,omitempty"`
	SourceFilename   string `json:"sourceFilename,omitempty"`
	ReminderPrompt   string `json:"reminderPrompt,omitempty"`
	MaxReminders     int    `json:"maxReminders"`
}

// CampaignOfferDelivery reserves one initial offer (step zero) or reminder per
// customer and SKU. The unique key coordinates overlapping sends and survives
// changes to the campaign's segment IDs.
type CampaignOfferDelivery struct {
	ID           string     `gorm:"type:char(36);primaryKey"`
	TenantID     string     `gorm:"type:char(36);not null;uniqueIndex:uq_campaign_offer_delivery,priority:1"`
	CampaignID   string     `gorm:"type:char(36);not null;uniqueIndex:uq_campaign_offer_delivery,priority:2"`
	SKU          string     `gorm:"type:varchar(150);not null;uniqueIndex:uq_campaign_offer_delivery,priority:3"`
	CustomerCode string     `gorm:"type:varchar(100);not null;uniqueIndex:uq_campaign_offer_delivery,priority:4"`
	Step         int        `gorm:"not null;uniqueIndex:uq_campaign_offer_delivery,priority:5"`
	GroupID      string     `gorm:"type:char(36);not null"`
	ZaloGroupID  string     `gorm:"type:varchar(255);not null"`
	DeliveredAt  *time.Time // NULL means the outcome is still unknown.
	CreatedAt    time.Time  `gorm:"not null"`
}
