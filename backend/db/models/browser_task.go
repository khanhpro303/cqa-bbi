package models

import "time"

type BrowserTask struct {
	ID           string `gorm:"size:36;primaryKey"`
	TenantID     string `gorm:"size:36;not null;index:idx_browser_task_tenant"`
	AgentID      string `gorm:"size:36;not null"`
	CreatedBy    string `gorm:"size:36;not null"`
	Runtime      string `gorm:"size:32;not null"`
	Title        string `gorm:"size:255;not null;default:''"` // the AI's short name of Goal, empty until it has one
	Goal         string `gorm:"type:text;not null"`
	EntryURL     string `gorm:"type:text;not null"`
	Origins      []byte `gorm:"type:json"` // websites approved during the task
	Status       string `gorm:"size:32;not null;index:idx_browser_task_ready,priority:1"`
	Revision     int    `gorm:"not null"`
	Position     int    `gorm:"not null"`
	PlannedSteps int    `gorm:"not null"`
	TokenLimit   int
	TimeLimit    int
	Tokens       int `gorm:"not null"`
	DeadlineAt   *time.Time
	CapacityAt   *time.Time
	Lease        uint64     `gorm:"not null"`
	LeaseUntil   *time.Time `gorm:"index:idx_browser_task_ready,priority:2"`
	Approval     []byte     `gorm:"type:json"`
	ApprovalBy   string     `gorm:"size:36"`
	ApprovalAt   *time.Time `gorm:"index:idx_browser_task_ready,priority:3"`
	SnapshotURL  string     `gorm:"type:text"`
	Progress     string     `gorm:"type:text"`
	ErrorCode    string     `gorm:"size:64"`
	// The rented browser of the task, and the saved sign-in it was opened with.
	RemoteSession string     `gorm:"size:64;not null;default:''"`
	RemoteLogin   string     `gorm:"size:36;not null;default:''"`
	RemoteUntil   *time.Time `gorm:"index"`
	// RemoteParked keeps the browser's page for the person who approves.
	RemoteParked bool `gorm:"not null;default:false"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type BrowserTaskStep struct {
	TenantID   string `gorm:"size:36;not null;primaryKey"`
	TaskID     string `gorm:"size:36;not null;primaryKey"`
	Revision   int    `gorm:"primaryKey;autoIncrement:false"`
	Position   int    `gorm:"primaryKey;autoIncrement:false"`
	Definition []byte `gorm:"type:json;not null"`
	Status     string `gorm:"size:24;not null"`
	Attempts   int    `gorm:"not null"`
	Calls      int    `gorm:"not null"`
	Effects    int    `gorm:"not null;default:0"`
	Evidence   []byte `gorm:"type:json"`
	UpdatedAt  time.Time
}

type BrowserTaskLog struct {
	ID        uint64 `gorm:"primaryKey"`
	TenantID  string `gorm:"size:36;not null;index:idx_browser_logs,priority:1"`
	TaskID    string `gorm:"size:36;not null;index:idx_browser_logs,priority:2"`
	Revision  int
	Position  int
	Kind      string `gorm:"size:32;not null"`
	Detail    string `gorm:"size:250"`
	CreatedAt time.Time
}
