package models

import "time"

// CustomerCase is one customer problem staff must follow up until it is done
// (a complaint, a defective product, a wrong delivery, a payment mistake...).
// The chatbot opens it through the complaint_record MCP tool, the chat-memory
// summarizer opens it from a session issue the bot missed, and staff manage it
// on the Insights khách page. A new report about the same problem is added to
// the open case when the source identifies that case (see customercases.Report).
type CustomerCase struct {
	ID        string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID  string `gorm:"type:char(36);not null;index:idx_ccase_tenant_status,priority:1;index:idx_ccase_tenant_subject,priority:1;index:idx_ccase_tenant_code,priority:1;index:idx_ccase_tenant_opened_sess,priority:1;index:idx_ccase_tenant_kind_ref,priority:1;index:idx_ccase_work_assignee,priority:1;uniqueIndex:uidx_ccase_tenant_receipt,priority:1" json:"tenant_id"`
	ChannelID string `gorm:"type:char(36);not null;default:''" json:"channel_id"`
	// CaseKind keeps customer complaints and internal work in the same staff
	// workflow while preserving their separate queues and reports.
	CaseKind string `gorm:"type:varchar(20);not null;default:'complaint';index:idx_ccase_tenant_kind_ref,priority:2;index:idx_ccase_work_assignee,priority:2" json:"case_kind"`
	WorkRef  string `gorm:"type:varchar(64);not null;default:'';index:idx_ccase_tenant_kind_ref,priority:3" json:"work_ref,omitempty"`
	// ReceiptCode is the immutable CRM reference. Older rows keep their legacy references.
	ReceiptCode *string `gorm:"type:varchar(24);uniqueIndex:uidx_ccase_tenant_receipt,priority:2" json:"receipt_code,omitempty"`
	WorkSource  string  `gorm:"type:varchar(30);not null;default:''" json:"work_source,omitempty"`
	// SubjectType/SubjectID are the chat the case came from, as in
	// chat_sessions: "user" + Zalo user id, or "group" + Zalo group id.
	SubjectType  string `gorm:"type:varchar(10);not null;default:'';index:idx_ccase_tenant_subject,priority:2" json:"subject_type"`
	SubjectID    string `gorm:"type:varchar(255);not null;default:'';index:idx_ccase_tenant_subject,priority:3" json:"subject_id"`
	ZaloUserID   string `gorm:"type:varchar(64);not null;default:''" json:"zalo_user_id"`
	ZaloGroupID  string `gorm:"type:varchar(64);not null;default:''" json:"zalo_group_id"`
	ReporterName string `gorm:"type:varchar(255);not null;default:''" json:"reporter_name"`
	CustomerName string `gorm:"type:varchar(255);not null;default:''" json:"customer_name"`
	CustomerCode string `gorm:"type:varchar(64);not null;default:'';index:idx_ccase_tenant_code,priority:2" json:"customer_code"`
	// Private: kept for cases recorded before every non-staff sender in a
	// customer group wrote as the group's customer. Only that person's own
	// chat sees it; the customer code does not link it to other chats. New
	// cases are never private.
	Private bool `gorm:"not null;default:false" json:"private"`
	// Stream is the complaint stream key (channel setting complaint_streams)
	// the decision model filed the case under; staff can change it.
	Stream string `gorm:"type:varchar(40);not null;default:'';index" json:"stream"`

	// Type uses the chat-memory issue types: complaint, delivery,
	// product_defect, price, payment, staff_request, other.
	Type     string `gorm:"type:varchar(30);not null;default:'other'" json:"type"`
	Severity string `gorm:"type:varchar(10);not null;default:'medium'" json:"severity"`
	Title    string `gorm:"type:varchar(255);not null;default:''" json:"title"`
	Detail   string `gorm:"type:text" json:"detail"`
	Evidence string `gorm:"type:text" json:"evidence"`
	// Images is a JSON list of CaseImage: pictures the customer sent about
	// the problem, with what the AI read in them.
	Images string `gorm:"type:json" json:"images"`

	// Status: open | in_progress | resolved | cancelled.
	Status string `gorm:"type:varchar(20);not null;default:'open';index:idx_ccase_tenant_status,priority:2" json:"status"`
	// Source: bot | summary | staff (who opened it).
	Source              string `gorm:"type:varchar(20);not null;default:'bot'" json:"source"`
	OpenedSessionID     string `gorm:"type:varchar(100);not null;default:'';index:idx_ccase_tenant_opened_sess,priority:2" json:"opened_session_id"`
	AssigneeID          string `gorm:"type:char(36);not null;default:'';index:idx_ccase_work_assignee,priority:3" json:"assignee_id"`
	AssigneeWhitelistID string `gorm:"type:char(36);not null;default:'';index" json:"assignee_whitelist_id,omitempty"`
	AssigneeZaloID      string `gorm:"type:varchar(128);not null;default:''" json:"assignee_zalo_id,omitempty"`
	AssigneeName        string `gorm:"type:varchar(255);not null;default:''" json:"assignee_name"`
	// CustomerUpdate is what staff allow the bot to tell the customer about
	// progress. Internal notes go to case events instead.
	CustomerUpdate string `gorm:"type:text" json:"customer_update"`
	Resolution     string `gorm:"type:text" json:"resolution"`

	FollowupCount  int        `gorm:"not null;default:0" json:"followup_count"`
	LastFollowupAt *time.Time `json:"last_followup_at"`
	LastAlertAt    *time.Time `json:"last_alert_at"`
	ComplaintDueAt *time.Time `json:"complaint_due_at,omitempty"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	CreatedAt      time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt      time.Time  `gorm:"not null;index:idx_ccase_tenant_status,priority:3" json:"updated_at"`
}

func (CustomerCase) TableName() string { return "customer_cases" }

func (c CustomerCase) DisplayRef() string {
	if c.ReceiptCode != nil && *c.ReceiptCode != "" {
		return *c.ReceiptCode
	}
	if c.WorkRef != "" {
		return c.WorkRef
	}
	return c.ID
}

// CaseImage is one picture attached to a case.
type CaseImage struct {
	SourceMessageID string    `json:"-"`
	ImageID         string    `json:"image_id,omitempty"`
	URL             string    `json:"url,omitempty"`
	Description     string    `json:"description,omitempty"`
	At              time.Time `json:"at"`
}

// CustomerCaseEvent is one line of a case's history: opened, the customer
// asking again, a status change, a staff note.
type CustomerCaseEvent struct {
	ID       string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID string `gorm:"type:char(36);not null;index:idx_ccevent_tenant_sess,priority:1" json:"tenant_id"`
	CaseID   string `gorm:"type:char(36);not null;index:idx_ccevent_case_time,priority:1" json:"case_id"`
	// Kind: opened | followup | reopened | linked | status | update | note |
	// assign | edit.
	Kind string `gorm:"type:varchar(20);not null" json:"kind"`
	// Actor: bot | summary | staff.
	Actor     string `gorm:"type:varchar(20);not null" json:"actor"`
	ActorName string `gorm:"type:varchar(255);not null;default:''" json:"actor_name"`
	SessionID string `gorm:"type:varchar(100);not null;default:'';index:idx_ccevent_tenant_sess,priority:2" json:"session_id"`
	// ZaloUserID: who reported it (bot and summary events).
	ZaloUserID string `gorm:"type:varchar(100);not null;default:''" json:"zalo_user_id"`
	// TurnID: the chat turn that made this report (bot events).
	TurnID string `gorm:"type:varchar(36);not null;default:'';index" json:"-"`
	// MaterialUpdate distinguishes new information from a request for progress.
	MaterialUpdate bool `gorm:"not null;default:false" json:"material_update,omitempty"`
	// StaffNotified records successful delivery of this event or legacy alert coverage.
	StaffNotified bool      `gorm:"not null;default:false" json:"staff_notified"`
	Text          string    `gorm:"type:text" json:"text"`
	Images        string    `gorm:"type:json" json:"images"`
	CreatedAt     time.Time `gorm:"not null;index:idx_ccevent_case_time,priority:2" json:"created_at"`
}

func (CustomerCaseEvent) TableName() string { return "customer_case_events" }
