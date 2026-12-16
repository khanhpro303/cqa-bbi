package models

import "time"

// SePayTransaction is one bank transaction SePay pushed to the tenant's
// webhook. SePayID is SePay's own transaction id: it stays the same across
// SePay's retries and manual replays, so (tenant_id, sepay_id) is unique and
// a repeated delivery never creates a second row. RawPayload is the audit
// copy of the exact body SePay signed; it is never written to logs.
type SePayTransaction struct {
	ID              string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID        string     `gorm:"type:char(36);not null;uniqueIndex:idx_sepay_tenant_txn;index:idx_sepay_tenant_date" json:"tenant_id"`
	SePayID         int64      `gorm:"column:sepay_id;not null;uniqueIndex:idx_sepay_tenant_txn" json:"sepay_id"`
	Gateway         string     `gorm:"type:varchar(100)" json:"gateway"`
	TransactionDate time.Time  `gorm:"not null;index:idx_sepay_tenant_date" json:"transaction_date"`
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
}

func (SePayTransaction) TableName() string { return "sepay_transactions" }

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
