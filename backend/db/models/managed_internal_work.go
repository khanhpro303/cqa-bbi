package models

import "time"

type InternalWorkStaffProfile struct {
	TenantID      string    `gorm:"type:char(36);primaryKey" json:"tenant_id"`
	UserID        string    `gorm:"type:char(36);primaryKey" json:"user_id"`
	JobTitle      string    `gorm:"type:varchar(120);not null;default:''" json:"job_title"`
	Department    string    `gorm:"type:varchar(120);not null;default:''" json:"department"`
	ManagerUserID string    `gorm:"type:char(36);not null;default:'';index" json:"manager_user_id"`
	CanAssignAll  bool      `gorm:"not null;default:false" json:"can_assign_all"`
	CreatedAt     time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt     time.Time `gorm:"not null" json:"updated_at"`
}

type InternalWorkAssignmentGrant struct {
	TenantID       string    `gorm:"type:char(36);primaryKey" json:"tenant_id"`
	GrantorUserID  string    `gorm:"type:char(36);primaryKey" json:"grantor_user_id"`
	AssigneeUserID string    `gorm:"type:char(36);primaryKey" json:"assignee_user_id"`
	CreatedAt      time.Time `gorm:"not null" json:"created_at"`
}

// ManagedWorkDeliveryTarget is the confirmed private destination for a managed
// message. The recipient is scoped to both the channel and the bot account.
type ManagedWorkDeliveryTarget struct {
	ChannelID         string `json:"channel_id"`
	ChannelType       string `json:"channel_type"`
	AccountExternalID string `json:"account_external_id"`
	RecipientID       string `json:"recipient_id"`
	IdentityKind      string `json:"identity_kind"`
	IdentityID        string `json:"identity_id"`
	WhitelistID       string `json:"whitelist_id"`
}

type InternalWorkBatch struct {
	ID              string                     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID        string                     `gorm:"type:char(36);not null;uniqueIndex:uidx_managed_work_batch_key,priority:1;index" json:"tenant_id"`
	IdempotencyKey  string                     `gorm:"type:varchar(160);not null;uniqueIndex:uidx_managed_work_batch_key,priority:2" json:"-"`
	CreatorUserID   string                     `gorm:"type:char(36);not null;index" json:"creator_user_id"`
	SourceChannelID string                     `gorm:"type:char(36)" json:"-"`
	SourceThreadID  string                     `gorm:"type:varchar(255)" json:"-"`
	SourceMessageID string                     `gorm:"type:varchar(128)" json:"-"`
	ReportTarget    *ManagedWorkDeliveryTarget `gorm:"serializer:json;type:text" json:"-"`
	Title           string                     `gorm:"type:varchar(255);not null" json:"title"`
	Detail          string                     `gorm:"type:text" json:"detail"`
	DueAt           *time.Time                 `gorm:"index" json:"due_at,omitempty"`
	CreatedAt       time.Time                  `gorm:"not null" json:"created_at"`
}

type ManagedInternalWork struct {
	DeliveryGroupAccount string                     `gorm:"type:varchar(128)" json:"-"`
	CaseID               string                     `gorm:"type:char(36);primaryKey" json:"case_id"`
	TenantID             string                     `gorm:"type:char(36);not null;index:idx_managed_work_board,priority:1" json:"tenant_id"`
	BatchID              string                     `gorm:"type:char(36);not null;index" json:"batch_id"`
	CreatorUserID        string                     `gorm:"type:char(36);not null;index" json:"creator_user_id"`
	DeliveryGroupID      string                     `gorm:"type:char(36);not null;default:'';index" json:"delivery_group_id,omitempty"`
	DeliveryGroupZaloID  string                     `gorm:"type:varchar(255);not null;default:''" json:"-"`
	DeliveryGroupOAID    string                     `gorm:"type:char(36);not null;default:''" json:"-"`
	AssignmentTarget     *ManagedWorkDeliveryTarget `gorm:"serializer:json;type:text" json:"-"`
	ReminderTarget       *ManagedWorkDeliveryTarget `gorm:"serializer:json;type:text" json:"-"`
	DueAt                *time.Time                 `gorm:"index" json:"due_at,omitempty"`
	// DueSource says where DueAt comes from (workdeadline.Source...); empty
	// for work without a due time and for work from before it was kept.
	DueSource string     `gorm:"type:varchar(10);not null;default:''" json:"due_source,omitempty"`
	DueLevel  string     `gorm:"type:varchar(12);not null;default:''" json:"due_level,omitempty"`
	DueReason string     `gorm:"type:varchar(300);not null;default:''" json:"due_reason,omitempty"`
	ETA       *time.Time `json:"eta,omitempty"`
	Position  int64      `gorm:"not null;default:0" json:"position"`
	Version   uint64     `gorm:"not null;default:1" json:"version"`
	CreatedAt time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt time.Time  `gorm:"not null" json:"updated_at"`
}

// InternalWorkDeadline is the due time of work a bot recorded from a chat.
// Such work has no ManagedInternalWork row, and must not get one: the board,
// its versions and the permissions tell the two kinds apart by that row. A row
// without DueAt says that the work was looked at and has no due time.
type InternalWorkDeadline struct {
	CaseID   string     `gorm:"type:char(36);primaryKey" json:"case_id"`
	TenantID string     `gorm:"type:char(36);not null;index" json:"tenant_id"`
	DueAt    *time.Time `gorm:"index" json:"due_at,omitempty"`
	Source   string     `gorm:"type:varchar(10);not null;default:''" json:"source"`
	Level    string     `gorm:"type:varchar(12);not null;default:''" json:"level"`
	Reason   string     `gorm:"type:varchar(300);not null;default:''" json:"reason"`
	// ByStaff marks a time stated by verified staff; a customer cannot move it.
	ByStaff bool `gorm:"not null;default:false" json:"by_staff"`
	// Remind is off for work whose channel does not announce it to staff.
	Remind bool `gorm:"not null;default:false" json:"remind"`
	// Handover marks work from a handover to staff, which has its own switch.
	Handover bool `gorm:"not null;default:false" json:"-"`
	// AlertStream is the stream picked once for this work's alerts, among the
	// streams of AlertChannelID. An empty channel means none was picked yet.
	AlertStream    string    `gorm:"type:varchar(40);not null;default:''" json:"-"`
	AlertChannelID string    `gorm:"type:varchar(36);not null;default:''" json:"-"`
	CreatedAt      time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt      time.Time `gorm:"not null" json:"updated_at"`
}

type InternalWorkReminderSchedule struct {
	ID              string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID        string     `gorm:"type:char(36);not null;uniqueIndex:uidx_work_reminder_case,priority:1;index" json:"tenant_id"`
	CaseID          string     `gorm:"type:char(36);not null;uniqueIndex:uidx_work_reminder_case,priority:2" json:"case_id"`
	Kind            string     `gorm:"type:varchar(12);not null;uniqueIndex:uidx_work_reminder_case,priority:3" json:"kind"`
	NextRunAt       *time.Time `gorm:"index:idx_work_reminder_due,priority:2" json:"next_run_at,omitempty"`
	IntervalMinutes int        `gorm:"not null;default:0" json:"interval_minutes"`
	MaxRuns         int        `gorm:"not null;default:1" json:"max_runs"`
	RunCount        int        `gorm:"not null;default:0" json:"run_count"`
	IsActive        bool       `gorm:"not null;default:true;index:idx_work_reminder_due,priority:1" json:"is_active"`
	Version         uint64     `gorm:"not null;default:1" json:"version"`
	ClaimToken      string     `gorm:"type:char(36);not null;default:'';index" json:"-"`
	ClaimedUntil    *time.Time `gorm:"index" json:"-"`
	CreatedAt       time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt       time.Time  `gorm:"not null" json:"updated_at"`
}

type InternalWorkReminderDelivery struct {
	ID                 string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID           string     `gorm:"type:char(36);not null;uniqueIndex:uidx_work_reminder_occurrence,priority:1;index" json:"tenant_id"`
	ScheduleID         string     `gorm:"type:char(36);not null;index" json:"schedule_id"`
	CaseID             string     `gorm:"type:char(36);not null;index" json:"case_id"`
	OccurrenceKey      string     `gorm:"type:varchar(160);not null;uniqueIndex:uidx_work_reminder_occurrence,priority:2" json:"occurrence_key"`
	AttachmentName     string     `gorm:"type:varchar(255);not null;default:''" json:"attachment_name,omitempty"`
	RecipientChannelID string     `gorm:"type:char(36);not null;default:''" json:"recipient_channel_id"`
	RecipientZaloID    string     `gorm:"type:varchar(128);not null;default:''" json:"recipient_zalo_id"`
	Status             string     `gorm:"type:varchar(20);not null;default:'pending';index" json:"status"`
	AttemptCount       int        `gorm:"not null;default:0" json:"-"`
	MessageID          string     `gorm:"type:varchar(255);not null;default:''" json:"message_id,omitempty"`
	Error              string     `gorm:"type:varchar(1000);not null;default:''" json:"error,omitempty"`
	AttemptedAt        *time.Time `json:"attempted_at,omitempty"`
	SentAt             *time.Time `json:"sent_at,omitempty"`
	CreatedAt          time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt          time.Time  `gorm:"not null" json:"updated_at"`
}

// InternalWorkManagerReport is a message Đồng nghiệp owes the person who
// assigned a batch, so they need not ask: "progress" collects assignee
// updates for a minute and sends one summary; "due" sends who is not done
// when the deadline comes. One row per batch and kind; NextRunAt nil means
// nothing is owed now.
type InternalWorkManagerReport struct {
	ID            string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID      string     `gorm:"type:char(36);not null;uniqueIndex:uidx_work_manager_report,priority:1;index" json:"tenant_id"`
	BatchID       string     `gorm:"type:char(36);not null;uniqueIndex:uidx_work_manager_report,priority:2" json:"batch_id"`
	Kind          string     `gorm:"type:varchar(12);not null;uniqueIndex:uidx_work_manager_report,priority:3" json:"kind"`
	CreatorUserID string     `gorm:"type:char(36);not null" json:"creator_user_id"`
	NextRunAt     *time.Time `gorm:"index" json:"next_run_at,omitempty"`
	// Changes is JSON: the cards updated since the last progress report,
	// with who updated them and their note.
	Changes      string     `gorm:"type:text;not null" json:"-"`
	Version      uint64     `gorm:"not null;default:1" json:"version"`
	AttemptCount int        `gorm:"not null;default:0" json:"-"`
	LastStatus   string     `gorm:"type:varchar(20);not null;default:''" json:"last_status"`
	LastError    string     `gorm:"type:varchar(500);not null;default:''" json:"last_error,omitempty"`
	LastSentAt   *time.Time `json:"last_sent_at,omitempty"`
	ClaimToken   string     `gorm:"type:char(36);not null;default:''" json:"-"`
	ClaimedUntil *time.Time `json:"-"`
	CreatedAt    time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt    time.Time  `gorm:"not null" json:"updated_at"`
}
