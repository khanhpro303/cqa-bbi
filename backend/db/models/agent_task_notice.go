package models

import "time"

// AgentTaskChat is the chat a person gave their assistants a work in, while
// the bot is to write to them there about it. The task engine knows nothing of
// it: what is news is read from the tasks (package agenttask, notices.go).
type AgentTaskChat struct {
	RootID   string `gorm:"type:varchar(36);primaryKey"`
	TenantID string `gorm:"type:varchar(36);not null"`
	// ChatID is the confirmed chat (AssistantChat): one Zalo account of one
	// person with one bot. News never goes to another account of theirs.
	ChatID    string    `gorm:"type:char(36);not null"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
}

// AgentTaskNotice is the bot's message about one piece of news of such a work:
// what the task's run number Runs asks, or how the work ended (Status).
type AgentTaskNotice struct {
	TaskID   string `gorm:"type:varchar(36);primaryKey"`
	Runs     int    `gorm:"primaryKey;autoIncrement:false"`
	Status   string `gorm:"size:32;primaryKey"`
	TenantID string `gorm:"type:varchar(36);not null"`
	ChatID   string `gorm:"type:char(36);not null;index:idx_agent_task_notice_chat,priority:1"`
	// NextAt is when it is tried again; nil once it went out or will not.
	NextAt *time.Time `gorm:"type:datetime(3)"`
	Tries  int        `gorm:"not null;default:0"`
	// SentAt is when the person got it, or may have.
	SentAt *time.Time `gorm:"type:datetime(3);index:idx_agent_task_notice_chat,priority:2"`
	// Note is what the task's page says became of it, since ClosedAt.
	Note      string     `gorm:"type:varchar(255);not null;default:''"`
	ClosedAt  *time.Time `gorm:"type:datetime(3)"`
	CreatedAt time.Time  `gorm:"type:datetime(3);not null"`
}
