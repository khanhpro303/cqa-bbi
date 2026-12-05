package models

import "time"

// TaskPromptRuleRevision stores an earlier rule configuration independently of
// the general activity log, which can be read without prompt write permission.
type TaskPromptRuleRevision struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement"`
	TenantID  string    `gorm:"type:char(36);not null;index:idx_task_rule_revision,priority:1"`
	RuleID    string    `gorm:"type:char(36);not null;index:idx_task_rule_revision,priority:2"`
	Snapshot  string    `gorm:"type:text;not null"`
	CreatedAt time.Time `gorm:"not null"`
}
