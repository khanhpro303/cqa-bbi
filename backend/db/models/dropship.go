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
	// WebhookRef is the id of the webhook subscription CQA registered at
	// the source (Goship), so it can be listed or removed later.
	WebhookRef string `gorm:"size:64"`
	// LastWebhookAt is when an authenticated webhook last arrived.
	LastWebhookAt *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type DropshipShipment struct {
	Origin           string     `gorm:"size:12;not null;default:cqa" json:"origin"`
	CarrierKey       *string    `gorm:"size:64;uniqueIndex" json:"-"`
	CarrierReference string     `gorm:"size:100" json:"carrier_reference,omitempty"`
	AssignedAt       *time.Time `json:"assigned_at,omitempty"`
	AssignedBy       string     `gorm:"type:char(36)" json:"-"`
	AccountingBranch string     `gorm:"size:160" json:"-"`
	AccountingScope  string     `gorm:"size:64" json:"-"`
	BillShipping     bool       `gorm:"not null;default:false" json:"bill_shipping"`
	ID               string     `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID         string     `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_reference;uniqueIndex:uq_dropship_request" json:"-"`
	ConnectionID     string     `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_connection_ref;index:idx_dropship_connection_code" json:"-"`
	RequestID        string     `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_request" json:"-"`
	ClientRef        string     `gorm:"size:36;not null;uniqueIndex:uq_dropship_connection_ref" json:"client_ref"`
	Provider         string     `gorm:"size:24;not null" json:"provider"`
	Sandbox          bool       `gorm:"not null;uniqueIndex:uq_dropship_reference" json:"sandbox"`
	OrderReference   string     `gorm:"size:80;not null;uniqueIndex:uq_dropship_reference" json:"order_reference"`
	// OrderCode is the Cloudify order the parcel carries, once CQA has read
	// that order (staff linked it, or the carrier's reference names it).
	// Several parcels may carry one order.
	OrderCode     string `gorm:"size:64;index:idx_dropship_order_code" json:"order_code,omitempty"`
	CRMGroupID    string `gorm:"type:char(36);not null" json:"crm_group_id"`
	ChannelID     string `gorm:"type:char(36);not null" json:"-"`
	ZaloGroupID   string `gorm:"size:255;not null" json:"-"`
	CustomerCode  string `gorm:"size:50;not null" json:"customer_code"`
	CreatedBy     string `gorm:"type:char(36);not null" json:"-"`
	State         string `gorm:"size:24;not null" json:"state"`
	CarrierCode   string `gorm:"size:100;index:idx_dropship_connection_code" json:"carrier_code"`
	CarrierStatus string `gorm:"size:100" json:"carrier_status"`
	// Carrier is the brand moving the parcel (an aggregator's sub-carrier);
	// TrackingCode is that carrier's own code, when it differs from
	// CarrierCode (the source's code).
	Carrier      string `gorm:"size:32" json:"carrier"`
	TrackingCode string `gorm:"size:100;index:idx_dropship_tracking_code" json:"tracking_code,omitempty"`
	TrackingURL  string `gorm:"size:500" json:"tracking_url,omitempty"`
	// StatusLabel is the source's own wording of CarrierStatus.
	StatusLabel string `gorm:"size:160" json:"status_label_source,omitempty"`
	// Details holds display fields keyed by the dropship detail catalog.
	Details              []byte     `gorm:"type:json" json:"-"`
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

// DropshipShipmentEvent is one status change on a shipment's timeline.
// Key deduplicates the same change delivered by a webhook and a read-back.
type DropshipShipmentEvent struct {
	ID          string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID    string    `gorm:"type:char(36);not null;index:idx_dropship_event_tenant" json:"-"`
	ShipmentID  string    `gorm:"type:char(36);not null;uniqueIndex:uq_dropship_event;index:idx_dropship_event_shipment" json:"-"`
	Key         string    `gorm:"size:64;not null;uniqueIndex:uq_dropship_event" json:"-"`
	At          time.Time `gorm:"not null;index:idx_dropship_event_shipment" json:"at"`
	Code        string    `gorm:"size:100" json:"code"`
	Label       string    `gorm:"size:160" json:"label"`
	Phase       string    `gorm:"size:24" json:"phase"`
	Description string    `gorm:"size:500" json:"description,omitempty"`
	Source      string    `gorm:"size:16;not null" json:"source"`
	CreatedAt   time.Time `json:"received_at"`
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
	// UnreachableSince is when the group last stopped being reachable; a
	// notice gives up after waiting a day from it.
	UnreachableSince *time.Time
	// StaffApproved: a person chose to send this notice after the AI held it
	// (debt state qr_held), so it is not asked again.
	StaffApproved bool `gorm:"not null;default:false"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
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
	// Memo is the voucher's description, fixed when the job is queued so
	// later edits to the shipment cannot break the match with the ERP.
	// Empty on jobs queued before it existed (the memo is then derived).
	Memo       string `gorm:"size:500"`
	ExternalID int64
	Version    uint64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
