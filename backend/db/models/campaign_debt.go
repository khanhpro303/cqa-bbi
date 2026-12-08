package models

import "time"

// CampaignDebtConfig turns a CRM campaign into scheduled debt notices
// ("Nhắc công nợ"). Each run reads the customers' receivables and sends at
// most one notice per customer: overdue first, then due today, then upcoming.
// Empty templates use the built-in wording of customerdebt.
type CampaignDebtConfig struct {
	UpcomingEnabled bool `json:"upcomingEnabled"`
	// UpcomingDays: announce a due date this many days ahead (1-90).
	UpcomingDays int  `json:"upcomingDays"`
	DueEnabled   bool `json:"dueEnabled"`
	// Overdue reminders: at most OverdueMaxReminders in any OverdueWindowDays,
	// spread evenly, until the customer pays.
	OverdueEnabled      bool   `json:"overdueEnabled"`
	OverdueMaxReminders int    `json:"overdueMaxReminders"`
	OverdueWindowDays   int    `json:"overdueWindowDays"`
	UpcomingTemplate    string `json:"upcomingTemplate"`
	DueTemplate         string `json:"dueTemplate"`
	OverdueTemplate     string `json:"overdueTemplate"`
}

// CampaignDebtDelivery reserves one debt notice. DueKey is the due date for
// upcoming notices and the send date (tenant time) for due and overdue
// notices, so each is sent at most once per key and customer.
type CampaignDebtDelivery struct {
	ID           string     `gorm:"type:char(36);primaryKey"`
	TenantID     string     `gorm:"type:char(36);not null;uniqueIndex:uq_campaign_debt_delivery,priority:1"`
	CampaignID   string     `gorm:"type:char(36);not null;uniqueIndex:uq_campaign_debt_delivery,priority:2"`
	CustomerCode string     `gorm:"type:varchar(100);not null;uniqueIndex:uq_campaign_debt_delivery,priority:3"`
	Kind         string     `gorm:"type:varchar(20);not null;uniqueIndex:uq_campaign_debt_delivery,priority:4"`
	DueKey       string     `gorm:"type:varchar(10);not null;uniqueIndex:uq_campaign_debt_delivery,priority:5"`
	GroupID      string     `gorm:"type:char(36);not null"`
	ZaloGroupID  string     `gorm:"type:varchar(255);not null"`
	DeliveredAt  *time.Time // NULL means the outcome is still unknown.
	CreatedAt    time.Time  `gorm:"not null"`
}
