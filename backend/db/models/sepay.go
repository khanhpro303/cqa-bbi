package models

import "time"

// SePayTransaction is one bank transaction SePay pushed to the tenant's
// webhook. SePayID is SePay's own transaction id: it stays the same across
// SePay's retries and manual replays, so (tenant_id, sepay_id) is unique and
// a repeated delivery never creates a second row. RawPayload is the audit
// copy of the exact body SePay signed; it is never written to logs.
type SePayTransaction struct {
	ID              string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID        string     `gorm:"type:char(36);not null;uniqueIndex:idx_sepay_tenant_txn;index:idx_sepay_tenant_date;index:idx_sepay_tenant_customer,priority:1" json:"tenant_id"`
	SePayID         int64      `gorm:"column:sepay_id;not null;uniqueIndex:idx_sepay_tenant_txn" json:"sepay_id"`
	Gateway         string     `gorm:"type:varchar(100)" json:"gateway"`
	TransactionDate time.Time  `gorm:"not null;index:idx_sepay_tenant_date;index:idx_sepay_tenant_customer,priority:3" json:"transaction_date"`
	AccountNumber   string     `gorm:"type:varchar(50)" json:"account_number"`
	SubAccount      string     `gorm:"type:varchar(100)" json:"sub_account"`
	Code            string     `gorm:"type:varchar(100)" json:"code"`
	Content         string     `gorm:"type:text" json:"content"`
	Description     string     `gorm:"type:text" json:"description"`
	TransferType    string     `gorm:"type:varchar(10);not null" json:"transfer_type"` // in | out
	TransferAmount  int64      `gorm:"not null" json:"transfer_amount"`
	Accumulated     int64      `json:"accumulated"`
	ReferenceCode   string     `gorm:"type:varchar(100)" json:"reference_code"`
	RawPayload      string     `gorm:"type:text" json:"-"`
	Status          string     `gorm:"type:varchar(20);not null;default:'received';index:idx_sepay_status" json:"status"` // received | processed
	ProcessedAt     *time.Time `json:"processed_at"`
	CreatedAt       time.Time  `gorm:"not null;index:idx_sepay_status" json:"created_at"`

	// The customer a person confirmed the money belongs to: the full ERP code
	// (cached_customers.ma), "" until someone confirms. Debt and reconciliation
	// read these columns only, never the suggestion below.
	CustomerCode        string     `gorm:"type:varchar(100);not null;default:'';index:idx_sepay_tenant_customer,priority:2" json:"customer_code"`
	CustomerName        string     `gorm:"type:varchar(255);not null;default:''" json:"customer_name"`
	CustomerSource      string     `gorm:"type:varchar(20);not null;default:''" json:"customer_source"` // staff_reply | manual
	CustomerConfirmedAt *time.Time `json:"customer_confirmed_at"`
	CustomerConfirmedBy string     `gorm:"type:varchar(255);not null;default:''" json:"customer_confirmed_by"`
	// CustomerConfirmedRef identifies the person: a staff key
	// (engine.ZaloStaffID) for a reply, a CQA user id for a manual choice.
	CustomerConfirmedRef string `gorm:"type:varchar(100);not null;default:''" json:"-"`
	CustomerMessageID    string `gorm:"type:varchar(255);not null;default:''" json:"-"` // the Zalo reply it came from
	// NotCustomerReason says what the money is when a person confirmed that it is
	// no customer's (a refund to the company, an internal transfer...). It is ""
	// otherwise; when set, CustomerCode is "" and the confirmed columns say who
	// said so.
	NotCustomerReason string `gorm:"type:varchar(255);not null;default:''" json:"not_customer_reason"`
	// CustomerDecidedAt is when the person last decided, taking the customer
	// off included: the time their message was sent, not when it was read.
	CustomerDecidedAt *time.Time `json:"-"`
	// SuggestedCustomerCode is the only customer whose code the transfer
	// carries, found when it arrived. A guess, not a confirmation.
	SuggestedCustomerCode string `gorm:"type:varchar(100);not null;default:''" json:"suggested_customer_code"`
	SuggestedCustomerName string `gorm:"type:varchar(255);not null;default:''" json:"suggested_customer_name"`
}

func (SePayTransaction) TableName() string { return "sepay_transactions" }

// Kinds of SePayNoticeMessage.
const (
	SePayMessageNotice = "notice" // the bot's transfer notice
	SePayMessageAnswer = "answer" // the bot's receipt or question about a reply
	SePayMessageReply  = "reply"  // a staff reply that was read
)

// SePayNoticeMessage links a Zalo message to the transaction it is about, so
// a staff reply quoting the bot's notice (or its answer) finds the
// transaction. A reply row also makes each reply count once.
type SePayNoticeMessage struct {
	ID            string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID      string `gorm:"type:char(36);not null" json:"tenant_id"`
	TransactionID string `gorm:"type:char(36);not null;index" json:"transaction_id"`
	ChannelID     string `gorm:"type:char(36);not null;uniqueIndex:idx_sepay_msg,priority:1;index:idx_sepay_msg_thread,priority:1" json:"channel_id"`
	ThreadID      string `gorm:"type:varchar(100);not null;index:idx_sepay_msg_thread,priority:2" json:"thread_id"` // Zalo group id
	OutputGroupID string `gorm:"type:varchar(100);not null" json:"-"`                                               // the job output's group_id
	// MessageID is nil when Zalo did not return one; the row then only says
	// that the group was told about the transaction.
	MessageID *string `gorm:"type:varchar(255);uniqueIndex:idx_sepay_msg,priority:2" json:"message_id"`
	Kind      string  `gorm:"type:varchar(20);not null" json:"kind"`
	SenderID  string  `gorm:"type:varchar(100);not null;default:''" json:"sender_id"`
	Body      string  `gorm:"type:text" json:"body"` // replies and answers; a notice's text holds the memo, so it is not kept
	// ParentID is the row this message responds to: the quoted message for a
	// reply, the reply for an answer.
	ParentID string `gorm:"type:char(36);not null;default:''" json:"-"`
	// About is what the message says, as JSON (sepay.messageAbout).
	About string `gorm:"type:text" json:"-"`
	// A reply being read holds LeaseUntil; it is nil once the reply is dealt
	// with. A lease that ran out was abandoned (the app stopped) and the reply
	// is read again, at most a few times (Attempts).
	LeaseUntil *time.Time `gorm:"index" json:"-"`
	Attempts   int        `gorm:"not null;default:0" json:"-"`
	// CreatedAt of a reply is when the staff member sent it.
	CreatedAt time.Time `gorm:"not null;index:idx_sepay_msg_thread,priority:3" json:"created_at"`
}

func (SePayNoticeMessage) TableName() string { return "sepay_notice_messages" }

// SePayTransactionDeletion remembers the external identity of a transaction
// that an owner permanently deleted. It prevents a later SePay webhook replay
// from recreating the deleted journal entry without retaining bank details.
type SePayTransactionDeletion struct {
	ID            string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID      string    `gorm:"type:char(36);not null;uniqueIndex:idx_sepay_deleted_txn" json:"tenant_id"`
	SePayID       int64     `gorm:"column:sepay_id;not null;uniqueIndex:idx_sepay_deleted_txn" json:"sepay_id"`
	TransactionID string    `gorm:"type:char(36);not null" json:"transaction_id"`
	DeletedAt     time.Time `gorm:"not null;index" json:"deleted_at"`
}

func (SePayTransactionDeletion) TableName() string { return "sepay_transaction_deletions" }

// JobEventDelivery records that an event-triggered job ("Tác vụ AI" whose
// schedule is "khi có sự kiện") handled one event. The unique key (job, event
// type, event key) makes each event notify each job at most once, however
// many times the event arrives. A row left in "sending" may or may not have
// reached its outputs, so it is never sent again automatically.
type JobEventDelivery struct {
	ID            string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID      string     `gorm:"type:char(36);not null;index:idx_jed_tenant_job" json:"tenant_id"`
	JobID         string     `gorm:"type:char(36);not null;uniqueIndex:idx_jed_job_event;index:idx_jed_tenant_job" json:"job_id"`
	EventType     string     `gorm:"type:varchar(50);not null;uniqueIndex:idx_jed_job_event" json:"event_type"`
	EventKey      string     `gorm:"type:varchar(100);not null;uniqueIndex:idx_jed_job_event" json:"event_key"`
	Status        string     `gorm:"type:varchar(20);not null" json:"status"` // sending | sent | partial | failed
	Outputs       int        `json:"outputs"`
	Sent          int        `json:"sent"`
	FailedOutputs string     `gorm:"type:varchar(255)" json:"-"` // JSON array of output indexes that failed last time
	Error         string     `gorm:"type:text" json:"error,omitempty"`
	Attempts      int        `gorm:"not null;default:1" json:"attempts"`
	SentAt        *time.Time `json:"sent_at"`
	CreatedAt     time.Time  `gorm:"not null;index:idx_jed_tenant_job" json:"created_at"`
	UpdatedAt     time.Time  `gorm:"not null" json:"updated_at"`
}

func (JobEventDelivery) TableName() string { return "job_event_deliveries" }
