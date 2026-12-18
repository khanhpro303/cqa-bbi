package models

import "time"

// CloudifyOrderWatch is the per-tenant state of the Cloudify order watcher.
// Cloudify's REST API has no webhooks and no "modified at" field, so CQA
// notices new and changed orders by comparing what saorders/search returns
// with the last snapshot it stored. A database lease makes sure only one
// replica polls a tenant at a time.
type CloudifyOrderWatch struct {
	TenantID string `gorm:"type:char(36);primaryKey"`
	// SeededAt is when the first full snapshot was taken. Orders seen during
	// seeding never produce events, so turning the watcher on does not message
	// every customer about their old orders.
	SeededAt       *time.Time
	LastPollAt     *time.Time
	LastOKAt       *time.Time
	LastError      string `gorm:"type:varchar(255);not null;default:''"`
	LastCount      int    `gorm:"not null;default:0"`
	ExportSeededAt *time.Time
	// NudgedAt is set by the webhook (or an admin) to ask the owner replica to
	// poll right away instead of waiting for the next interval.
	NudgedAt   *time.Time
	LeaseOwner string `gorm:"type:char(36);not null;default:''"`
	LeaseUntil *time.Time
	UpdatedAt  time.Time

	// Delivery lists (Bảng kê giao hàng) are polled by the same loop with
	// their own seeding and status: an order and the list it ships on are
	// separate Cloudify records.
	DeliverySeededAt   *time.Time
	DeliveryLastPollAt *time.Time
	DeliveryLastOKAt   *time.Time
	DeliveryLastError  string `gorm:"type:varchar(255);not null;default:''"`
	DeliveryLastCount  int    `gorm:"not null;default:0"`
	// DeliveryCreationLastOKAt tracks successful CRM header scans separately from customer lookups.
	DeliveryCreationLastOKAt *time.Time
}

func (CloudifyOrderWatch) TableName() string { return "cloudify_order_watches" }

// CloudifyOrderSnapshot is the last observed state of one Cloudify order.
// Fingerprint is a hash of the whole order row, so any edit (status, lines,
// note, discount) changes it.
type CloudifyOrderSnapshot struct {
	TenantID       string `gorm:"type:char(36);primaryKey"`
	OrderID        int64  `gorm:"primaryKey;autoIncrement:false"`
	OrderCode      string `gorm:"type:varchar(64);not null;default:'';index"`
	CustomerCode   string `gorm:"type:varchar(64);not null;default:''"`
	Status         string `gorm:"type:varchar(16);not null;default:''"`
	ApprovalStatus string `gorm:"type:varchar(16);not null;default:''"`
	OrderDate      string `gorm:"type:varchar(32);not null;default:''"`
	Total          float64
	Fingerprint    string `gorm:"type:char(64);not null"`
	FirstSeenAt    time.Time
	UpdatedAt      time.Time

	CustomerERPLabel string `gorm:"column:customer_erp_label;type:text" json:"-"`
	CustomerERPID    int64  `gorm:"column:customer_erp_id;not null;default:0" json:"-"`
}

func (CloudifyOrderSnapshot) TableName() string { return "cloudify_order_snapshots" }

// CloudifyOrderEvent is one detected change (an outbox row). DedupKey makes
// detection idempotent: the poller and the webhook can both see the same
// change, but only one event row is stored and delivered.
type CloudifyOrderEvent struct {
	ID           string `gorm:"type:char(36);primaryKey"`
	TenantID     string `gorm:"type:char(36);not null;index:idx_coe_tenant_status,priority:1;index:idx_coe_internbot_drafts,priority:1;index:idx_coe_owner_notices,priority:1"`
	DedupKey     string `gorm:"type:char(64);not null;uniqueIndex"`
	Kind         string `gorm:"type:varchar(20);not null"` // created | status_changed | updated | order_approved | order_packed | delivery_started | delivery_completed | delivery_status
	Source       string `gorm:"type:varchar(20);not null"` // poll | webhook
	OrderID      int64  `gorm:"not null"`
	OrderCode    string `gorm:"type:varchar(64);not null;default:''"`
	CustomerCode string `gorm:"type:varchar(64);not null;default:'';index"`
	CustomerName string `gorm:"type:varchar(255);not null;default:''"`
	PrevStatus   string `gorm:"type:varchar(16);not null;default:''"`
	Status       string `gorm:"type:varchar(16);not null;default:''"`
	OrderDate    string `gorm:"type:varchar(32);not null;default:''"`
	Total        float64

	// Capture the order's exact ERP customer reference for personal Zalo routing.
	CustomerERPLabel string `gorm:"column:customer_erp_label;type:text" json:"-"`
	CustomerERPID    int64  `gorm:"column:customer_erp_id;not null;default:0" json:"-"`

	// ReceiptData holds the created event's line items and discount at detection time.
	ReceiptData string `gorm:"type:longtext" json:"-"`
	// DeliveryListCode is the Bảng kê giao hàng (e.g. BKGH01212) of a
	// delivery_* event; DeliveryData its lines for that customer as JSON.
	DeliveryListCode string `gorm:"type:varchar(64);not null;default:''"`
	DeliveryData     string `gorm:"type:text" json:"-"`
	ExportSlipCodes  string `gorm:"type:text"`
	// ApprovalConfirmedAt records when CQA read the approved state from Cloudify.
	ApprovalConfirmedAt  *time.Time `json:"-"`
	DeliveryProvinceCode string     `gorm:"type:char(2);not null;default:''" json:"DeliveryProvinceCode,omitempty"`
	// DeliveryProvinceSource says where an approval's province came from:
	// order (AI read the order's shipping province/address), customer (the
	// customer's AI-located address), unknown (none: the longest zone allowance
	// is added). Empty on other kinds and on events from before it existed.
	DeliveryProvinceSource string `gorm:"type:varchar(16);not null;default:''" json:"DeliveryProvinceSource,omitempty"`
	// DeliveryStatus: pending | sent | skipped | failed.
	DeliveryStatus string `gorm:"type:varchar(16);not null;default:'pending';index:idx_coe_tenant_status,priority:2"`
	DeliveryNote   string `gorm:"type:varchar(255);not null;default:''"`
	Attempts       int    `gorm:"not null;default:0"`
	NextAttemptAt  *time.Time
	DeliveredAt    *time.Time
	CreatedAt      time.Time `gorm:"index"`
	// Internbot receipts have their own outbox state, including a checkpoint for each supervisor group.
	InternbotDraftStatus        string     `gorm:"type:varchar(16);not null;default:'';index:idx_coe_internbot_drafts,priority:2" json:"-"`
	InternbotDraftAttempts      int        `gorm:"not null;default:0" json:"-"`
	InternbotDraftNextAttemptAt *time.Time `json:"-"`
	// NULL marks historical results written before personal Zalo recorded a reason.
	InternbotDraftSkipReason *string `gorm:"type:varchar(64)" json:"-"`
	InternbotDraftProgress   string  `gorm:"type:text" json:"-"`
	// Owner notices: the priced order and the payment QR sent privately to
	// the owners of the customer's CRM groups. Own outbox state, with a
	// checkpoint for each owner.
	OwnerNoticeStatus        string     `gorm:"type:varchar(16);not null;default:'';index:idx_coe_owner_notices,priority:2" json:"-"`
	OwnerNoticeAttempts      int        `gorm:"not null;default:0" json:"-"`
	OwnerNoticeNextAttemptAt *time.Time `json:"-"`
	OwnerNoticeProgress      string     `gorm:"type:text" json:"-"`
	OwnerNoticeNote          string     `gorm:"type:varchar(255);not null;default:''" json:"-"`
}

func (CloudifyOrderEvent) TableName() string { return "cloudify_order_events" }

// DeliveryAddressProvince caches the province AI read from an order's
// shipping province and address, keyed by a hash of that text so the
// address itself (personal data) is not kept. ProvinceCode is "" when AI
// found no province; Version is the prompt and model that decided it.
type DeliveryAddressProvince struct {
	TenantID     string    `gorm:"type:char(36);primaryKey"`
	AddressHash  string    `gorm:"type:char(64);primaryKey"`
	ProvinceCode string    `gorm:"type:varchar(4);not null;default:''"`
	Version      string    `gorm:"type:varchar(32);not null;default:''"`
	CreatedAt    time.Time `gorm:"not null"`
}

func (DeliveryAddressProvince) TableName() string { return "delivery_address_provinces" }

// CloudifyDeliverySnapshot is the last observed state of one line of a
// Cloudify delivery list (Bảng kê giao hàng): one export slip of one
// customer. A line that appears means the goods left for delivery.
type CloudifyDeliverySnapshot struct {
	TenantID      string `gorm:"type:char(36);primaryKey"`
	LineID        int64  `gorm:"primaryKey;autoIncrement:false"`
	ListID        int64  `gorm:"not null;default:0"`
	ListCode      string `gorm:"type:varchar(64);not null;default:''"`
	OrderCode     string `gorm:"type:varchar(64);not null;default:'';index"`
	SlipCode      string `gorm:"type:varchar(64);not null;default:'';index"`
	CustomerCode  string `gorm:"type:varchar(64);not null;default:''"`
	CustomerERPID int64  `gorm:"column:customer_erp_id;not null;default:0"`
	Status        string `gorm:"type:varchar(32);not null;default:''"`
	Fingerprint   string `gorm:"type:char(64);not null"`
	FirstSeenAt   time.Time
	UpdatedAt     time.Time
}

func (CloudifyDeliverySnapshot) TableName() string { return "cloudify_delivery_snapshots" }

// CloudifyDeliveryListSnapshot tracks the list status independently of its lines.
type CloudifyDeliveryListSnapshot struct {
	TenantID string `gorm:"type:char(36);primaryKey"`
	ListID   int64  `gorm:"primaryKey;autoIncrement:false"`
	Status   string `gorm:"type:varchar(32);not null"`
	SeenAt   time.Time
}

func (CloudifyDeliveryListSnapshot) TableName() string { return "cloudify_delivery_list_snapshots" }
