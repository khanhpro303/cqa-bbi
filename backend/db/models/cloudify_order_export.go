package models

import "time"

// CloudifyOrderExportSnapshot stores the last successful export-slip lookup for one order.
type CloudifyOrderExportSnapshot struct {
	TenantID         string    `gorm:"type:char(36);primaryKey"`
	OrderID          int64     `gorm:"primaryKey;autoIncrement:false"`
	OrderCode        string    `gorm:"type:varchar(64);not null"`
	CustomerCode     string    `gorm:"type:varchar(64);not null"`
	CustomerERPLabel string    `gorm:"type:text;not null"`
	CustomerERPID    int64     `gorm:"not null"`
	ExportSlips      string    `gorm:"type:longtext;not null"`
	CheckedAt        time.Time `gorm:"precision:6;not null"`
	// PackedObserved is set only by the watcher. A CRM lookup can refresh
	// ExportSlips without consuming a customer notification.
	PackedObserved *bool
}
