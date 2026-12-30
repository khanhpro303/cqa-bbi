package models

import "time"

// AgentTask is work given to an AI agent (package agenttask): by a person
// on the app, or by another agent as part of a bigger task. Tasks form a
// tree under the task a person gave (RootID); each run of the agent on the
// task is an agent session.
type AgentTask struct {
	ID       string `gorm:"type:varchar(36);primaryKey"`
	TenantID string `gorm:"type:varchar(36);not null;index:idx_agent_task_list,priority:1;index:idx_agent_task_ready,priority:2"`
	RootID   string `gorm:"type:varchar(36);not null;index:idx_agent_task_root"`
	ParentID string `gorm:"type:varchar(36);index:idx_agent_task_parent"`
	Depth    int    `gorm:"not null;default:0"`
	// Who gave the task: "user" (a person) or "agent" (the parent's agent).
	AssignerKind string `gorm:"size:16;not null"`
	AssignerID   string `gorm:"size:64;not null"`
	// CreatedBy is the person behind the whole tree (the root's assigner).
	CreatedBy string `gorm:"type:varchar(36);not null"`
	// OwnerUserID is set on every task of a tree given to a personal
	// assistant: its owner (also CreatedBy). Empty on the company's trees.
	OwnerUserID string `gorm:"type:varchar(36);not null;default:''"`
	AgentID     string `gorm:"type:varchar(36);not null;index:idx_agent_task_agent"`
	// ConversationID is the customer conversation the task is about: its agent
	// reads that one, and drafts answers to it, without holding the tools for
	// all of them. A part of a task is about the same one unless it says so.
	ConversationID string `gorm:"type:varchar(36);not null;default:''"`
	Title          string `gorm:"size:200;not null"`
	Goal           string `gorm:"type:text;not null"`
	Expected       string `gorm:"type:text"`
	Inputs         []byte `gorm:"type:json"`
	// GoalHash finds the same work given again down one branch (a loop).
	GoalHash string `gorm:"size:64;not null"`
	Status   string `gorm:"size:32;not null;index:idx_agent_task_ready,priority:1"`
	Result   string `gorm:"type:mediumtext"`
	Error    string `gorm:"size:600"`
	// Question is what the task waits for from a person (a question, an
	// approval of a gated action, a higher budget).
	Question []byte `gorm:"type:json"`
	Runs     int    `gorm:"not null;default:0"`
	// BudgetUSD bounds the model cost of the whole tree (root only);
	// SpentUSD is what this task's runs cost (the root sums its tree).
	BudgetUSD float64 `gorm:"not null;default:0"`
	SpentUSD  float64 `gorm:"not null;default:0"`
	// DataPermissions lists (comma separated, on the root) the workspace
	// permissions of the customer data the tree's runs read: a colleague
	// without them follows the tree but does not see what it holds. A mark
	// among them (agenttask.GivenFiles) says the tree holds files its giver
	// sent, or notes not everyone may read: colleagues do not see it either.
	// A mark that does not fit refuses the read, so there is room for all.
	DataPermissions string     `gorm:"size:255;not null;default:''"`
	LeaseUntil      *time.Time `gorm:"type:datetime(3);index:idx_agent_task_ready,priority:3"`
	WaitUntil       *time.Time `gorm:"type:datetime(3)"`
	CreatedAt       time.Time  `gorm:"type:datetime(3);not null"`
	UpdatedAt       time.Time  `gorm:"type:datetime(3);not null;index:idx_agent_task_list,priority:2"`
	EndedAt         *time.Time `gorm:"type:datetime(3)"`
}

// AgentTaskEvent is one step of a task's history: given, run, delegated,
// asked, answered, finished... The agent reads it back on its next run.
type AgentTaskEvent struct {
	ID       uint64    `gorm:"primaryKey;autoIncrement"`
	TenantID string    `gorm:"type:varchar(36);not null;index:idx_agent_task_event,priority:1"`
	TaskID   string    `gorm:"type:varchar(36);not null;index:idx_agent_task_event,priority:2"`
	Kind     string    `gorm:"size:32;not null"`
	Actor    string    `gorm:"size:80;not null"`
	Text     string    `gorm:"type:text"`
	Data     []byte    `gorm:"type:json"`
	At       time.Time `gorm:"type:datetime(3);not null"`
}

// AgentTaskFile is a file of a task: one an agent made (a report, a sheet),
// or one the person who gave the task sent with it (UploadedBy).
type AgentTaskFile struct {
	ID          string    `gorm:"type:varchar(36);primaryKey"`
	TenantID    string    `gorm:"type:varchar(36);not null;index:idx_agent_task_file,priority:1"`
	TaskID      string    `gorm:"type:varchar(36);not null;index:idx_agent_task_file,priority:2"`
	Name        string    `gorm:"size:160;not null"`
	ContentType string    `gorm:"size:120;not null"`
	Size        int       `gorm:"not null"`
	Data        []byte    `gorm:"type:longblob"`
	UploadedBy  string    `gorm:"type:varchar(36);not null;default:''"`
	CreatedAt   time.Time `gorm:"type:datetime(3);not null"`
}

// AgentTaskFileReading is what a model that sees read on a page of a file, kept
// so that the page is paid for once. It goes with the file's task.
type AgentTaskFileReading struct {
	FileID    string    `gorm:"type:varchar(36);primaryKey"`
	Page      int       `gorm:"primaryKey;autoIncrement:false"`
	TenantID  string    `gorm:"type:varchar(36);not null;index:idx_agent_task_file_reading,priority:1"`
	TaskID    string    `gorm:"type:varchar(36);not null;index:idx_agent_task_file_reading,priority:2"`
	Text      string    `gorm:"type:mediumtext;not null"`
	Cut       bool      `gorm:"not null"`
	CreatedAt time.Time `gorm:"type:datetime(3);not null"`
}
