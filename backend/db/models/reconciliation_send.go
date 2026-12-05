package models

import "time"

// ReconciliationSend is one customer of one run of a "Gửi đối soát định kỳ"
// job (package reconciliationjob): whether the file went out, and if not
// why. Occurrence is the send day (YYYY-MM-DD, tenant time zone) for real
// sends, or "check:<run id>" for a check that sends nothing. A customer is
// sent at most once per occurrence: retries only pick rows not yet "sent".
type ReconciliationSend struct {
	ID           string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID     string `gorm:"type:char(36);not null;index" json:"tenant_id"`
	JobID        string `gorm:"type:char(36);not null;uniqueIndex:ux_recsend_occurrence,priority:1" json:"job_id"`
	JobRunID     string `gorm:"type:char(36);not null;index" json:"job_run_id"`
	Occurrence   string `gorm:"type:varchar(48);not null;uniqueIndex:ux_recsend_occurrence,priority:2" json:"occurrence"`
	RecipientKey string `gorm:"type:char(64);not null;uniqueIndex:ux_recsend_occurrence,priority:3" json:"recipient_key"`
	CustomerCode string `gorm:"type:varchar(50);not null" json:"customer_code"`
	CustomerName string `gorm:"type:varchar(255);not null;default:''" json:"customer_name"`
	Via          string `gorm:"type:varchar(10);not null" json:"via"`
	Destination  string `gorm:"type:varchar(255);not null;default:''" json:"destination"`
	Period       string `gorm:"type:varchar(7);not null;default:''" json:"period"`
	Filename     string `gorm:"type:varchar(255);not null;default:''" json:"filename"`
	// Status: sent | unconfirmed | failed | skipped (real sends);
	// ready | problem (checks).
	Status        string     `gorm:"type:varchar(12);not null" json:"status"`
	ReasonCode    string     `gorm:"type:varchar(40);not null;default:''" json:"reason_code"`
	Reason        string     `gorm:"type:varchar(500);not null;default:''" json:"reason"`
	Message       string     `gorm:"type:text" json:"message"`
	MessageSource string     `gorm:"type:varchar(10);not null;default:''" json:"message_source"`
	SentAt        *time.Time `json:"sent_at"`
	CreatedAt     time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt     time.Time  `gorm:"not null" json:"updated_at"`
}

func (ReconciliationSend) TableName() string { return "reconciliation_sends" }
