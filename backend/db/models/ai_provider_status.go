package models

import "time"

// AIProviderStatus is how the last calls of one AI model ended, whoever made
// them: a bot, a page or a background job. It holds the kind and the short
// code of an error, never the provider's own words.
type AIProviderStatus struct {
	TenantID string `gorm:"type:char(36);primaryKey" json:"-"`
	Provider string `gorm:"type:varchar(32);primaryKey" json:"provider"`
	Model    string `gorm:"type:varchar(128);primaryKey" json:"model"`
	// Failures counts the failed calls since the last answer.
	Failures int `gorm:"not null;default:0" json:"failures"`
	// Kind (plainerr.Kind.Key), Code and Task are of the last failed call.
	Kind string `gorm:"type:varchar(16);not null;default:''" json:"kind"`
	Code string `gorm:"type:varchar(120);not null;default:''" json:"code"`
	Task string `gorm:"type:varchar(64);not null;default:''" json:"task"`

	FailingSince *time.Time `gorm:"type:datetime(3)" json:"failing_since"`
	LastErrorAt  *time.Time `gorm:"type:datetime(3)" json:"last_error_at"`
	LastOKAt     *time.Time `gorm:"column:last_ok_at;type:datetime(3)" json:"last_ok_at"`
}

// TableName overrides gorm's "a_iprovider_statuses".
func (AIProviderStatus) TableName() string { return "ai_provider_statuses" }
