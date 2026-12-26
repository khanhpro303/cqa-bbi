package models

import "time"

// AssistantSchedule has a personal assistant do a piece of work at set times.
// Each time gives the assistant a task, as if its owner had pressed Send
// (agenttask/schedules.go says when, handlers.RunAssistantSchedules gives it).
type AssistantSchedule struct {
	ID        string  `gorm:"type:char(36);primaryKey"`
	TenantID  string  `gorm:"type:char(36);not null;index:idx_assistant_schedule_owner,priority:1"`
	UserID    string  `gorm:"type:char(36);not null;index:idx_assistant_schedule_owner,priority:2"`
	AgentID   string  `gorm:"type:char(36);not null;index"`
	Title     string  `gorm:"type:varchar(255);not null;default:''"`
	Goal      string  `gorm:"type:text;not null"`
	Expected  string  `gorm:"type:text"`
	BudgetUSD float64 `gorm:"not null;default:0"`
	// Rule is when it runs (agenttask.ScheduleRule).
	Rule []byte `gorm:"type:json;not null"`
	// ChatID is the confirmed chat (AssistantChat) the bot reports the work
	// in; "" = the person follows it on the page.
	ChatID string `gorm:"type:char(36);not null;default:''"`
	// NextRunAt is when it runs next; nil while it is off, and once a single
	// time has passed.
	NextRunAt  *time.Time `gorm:"type:datetime(3);index"`
	LastRunAt  *time.Time `gorm:"type:datetime(3)"`
	LastTaskID string     `gorm:"type:varchar(36);not null;default:''"`
	// Note is why the last time did not run, or what a due time waits for.
	Note      string    `gorm:"type:varchar(500);not null;default:''"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
	UpdatedAt time.Time `gorm:"type:datetime(3);not null"`
}
