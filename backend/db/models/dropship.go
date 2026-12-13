package models

import "time"

type DropshipConnection struct {
	ID            string `gorm:"type:char(36);primaryKey"`
	TenantID      string `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_connection"`
	Provider      string `gorm:"size:24;not null;uniqueIndex:uq_dropship_connection"`
	Token         []byte `gorm:"type:varbinary(4096)" json:"-"`
	ShopID        string `gorm:"size:40"`
	PartnerCode   []byte `gorm:"type:varbinary(512)" json:"-"`
	WebhookSecret []byte `gorm:"type:varbinary(512)" json:"-"`
	Sandbox       bool   `gorm:"not null;uniqueIndex:uq_dropship_connection"`
	Enabled       bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type DropshipShipment struct {
	Origin               string     `gorm:"size:12;not null;default:cqa" json:"origin"`
	CarrierKey           *string    `gorm:"size:64;uniqueIndex" json:"-"`
	CarrierReference     string     `gorm:"size:100" json:"carrier_reference,omitempty"`
	AssignedAt           *time.Time `json:"assigned_at,omitempty"`
	AssignedBy           string     `gorm:"type:char(36)" json:"-"`
	AccountingBranch     string     `gorm:"size:160" json:"-"`
	AccountingScope      string     `gorm:"size:64" json:"-"`
	BillShipping         bool       `gorm:"not null;default:false" json:"bill_shipping"`
	ID                   string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID             string     `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_reference;uniqueIndex:uq_dropship_request" json:"-"`
	ConnectionID         string     `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_connection_ref;index:idx_dropship_connection_code" json:"-"`
	RequestID            string     `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_request" json:"-"`
	ClientRef            string     `gorm:"size:36;not null;uniqueIndex:uq_dropship_connection_ref" json:"client_ref"`
	Provider             string     `gorm:"size:24;not null" json:"provider"`
	Sandbox              bool       `gorm:"not null;uniqueIndex:uq_dropship_reference" json:"sandbox"`
	OrderReference       string     `gorm:"size:80;not null;uniqueIndex:uq_dropship_reference" json:"order_reference"`
	CRMGroupID           string     `gorm:"type:char(36);not null" json:"crm_group_id"`
	ChannelID            string     `gorm:"type:char(36);not null" json:"-"`
	ZaloGroupID          string     `gorm:"size:255;not null" json:"-"`
	CustomerCode         string     `gorm:"size:50;not null" json:"customer_code"`
	CreatedBy            string     `gorm:"type:char(36);not null" json:"-"`
	State                string     `gorm:"size:24;not null" json:"state"`
	CarrierCode          string     `gorm:"size:100;index:idx_dropship_connection_code" json:"carrier_code"`
	CarrierStatus        string     `gorm:"size:100" json:"carrier_status"`
	FeeReview            bool       `gorm:"not null;default:false" json:"-"`
	PaymentAccountSuffix string     `gorm:"size:4" json:"payment_account_suffix,omitempty"`
	CarrierFee           *int64     `json:"carrier_fee"`
	CarrierUpdatedAt     *time.Time `json:"-"`
	Version              uint64     `json:"-"`
	TrackingNotice       string     `gorm:"size:24" json:"tracking_notice"`
	DebtState            string     `gorm:"size:24;not null" json:"debt_state"`
	DebtAmount           int64      `json:"debt_amount"`
	ReceiptRef           *string    `gorm:"size:80" json:"receipt_ref,omitempty"`
	ExpenseRef           *string    `gorm:"size:80" json:"expense_ref,omitempty"`
	PaymentRef           *string    `gorm:"size:80" json:"payment_ref,omitempty"`
	DebtERPModel         string     `gorm:"size:50" json:"-"`
	DebtERPID            int64      `json:"-"`
	AccountingBy         string     `gorm:"type:char(36)" json:"-"`
	PaidBy               string     `gorm:"type:char(36)" json:"-"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// DropshipDocument prevents applying the same posted document to multiple shipments.
type DropshipDocument struct {
	TenantID   string `gorm:"type:char(36);primaryKey"`
	Kind       string `gorm:"size:12;primaryKey"`
	Reference  string `gorm:"size:80;primaryKey"`
	ShipmentID string `gorm:"type:char(36);not null"`
}

type DropshipNotice struct {
	ID          string    `gorm:"type:char(36);primaryKey"`
	ShipmentID  string    `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_notice"`
	Kind        string    `gorm:"size:60;not null;uniqueIndex:uq_dropship_notice"`
	State       string    `gorm:"size:24;not null;index:idx_dropship_due"`
	NextAttempt time.Time `gorm:"not null;index:idx_dropship_due"`
	MessageID   string    `gorm:"size:150"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// DropshipVoucherJob keeps the original amount and durable submission state for
// each ERP document. Reconciliation reuses the assigned document number.
type DropshipVoucherJob struct {
	ShipmentID   string    `gorm:"type:char(36);primaryKey"`
	Kind         string    `gorm:"size:12;primaryKey"`
	Phase        string    `gorm:"size:16;not null;index:idx_dropship_voucher_due"`
	NextAttempt  time.Time `gorm:"not null;index:idx_dropship_voucher_due"`
	Number       string    `gorm:"size:80;not null"`
	Date         string    `gorm:"size:10;not null"`
	Amount       int64     `gorm:"not null"`
	BankAccount  string    `gorm:"size:25"`
	BankBIN      string    `gorm:"size:6"`
	PayReference string    `gorm:"size:80"`
	ExternalID   int64
	Version      uint64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}
