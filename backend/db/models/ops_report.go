package models

import "time"

// OpsReport is one daily operations report (package opsreport): the day's
// Zalo chats and Messenger pages as JSON, kept so the report page can show
// past days and the sent messages can link to the full version.
type OpsReport struct {
	ID         string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID   string    `gorm:"type:char(36);not null;index:idx_opsreport_tenant_date,priority:1" json:"tenant_id"`
	JobID      string    `gorm:"type:char(36);not null;default:'';index" json:"job_id"`
	JobRunID   string    `gorm:"type:char(36);not null;default:''" json:"job_run_id"`
	ReportDate string    `gorm:"type:varchar(10);not null;index:idx_opsreport_tenant_date,priority:2" json:"report_date"`
	Data       string    `gorm:"type:longtext" json:"-"`
	CreatedAt  time.Time `gorm:"not null;index:idx_opsreport_tenant_date,priority:3" json:"created_at"`
}

func (OpsReport) TableName() string { return "ops_reports" }
