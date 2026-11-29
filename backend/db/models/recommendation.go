package models

import "time"

// RecSKUVector is the local copy of one SKU's product vector, read from the
// Astra product embedding collection by the nightly recommendation job
// (package recommend). Rows stay after a SKU leaves the catalog so what a
// customer bought long ago still counts in their taste vector. LineKey,
// Groups and Brand are the SKU's product line, product groups and brand as
// last seen in cached_products.
type RecSKUVector struct {
	TenantID string `gorm:"type:char(36);primaryKey" json:"tenant_id"`
	MA       string `gorm:"type:varchar(100);primaryKey" json:"ma"`
	MaCha    string `gorm:"type:varchar(100);not null;default:''" json:"ma_cha"`
	LineKey  string `gorm:"type:varchar(255);not null;default:''" json:"line_key"`
	Groups   string `gorm:"column:product_groups;type:varchar(500);not null;default:''" json:"groups"`
	Brand    string `gorm:"type:varchar(255);not null;default:''" json:"brand"`
	// Lifecycle is the SKU's age bucket from the sales warehouse
	// (cloudify_sku_lifecycle), e.g. "Mới (1-6 tháng)".
	Lifecycle  string    `gorm:"type:varchar(60);not null;default:''" json:"lifecycle"`
	Dims       int       `gorm:"not null;default:0" json:"dims"`
	Vector     []byte    `gorm:"type:mediumblob" json:"-"`
	LabelHash  string    `gorm:"type:varchar(32);not null;default:''" json:"label_hash"`
	LastSeenAt time.Time `gorm:"not null" json:"last_seen_at"`
	UpdatedAt  time.Time `gorm:"not null" json:"updated_at"`
}

func (RecSKUVector) TableName() string { return "rec_sku_vectors" }

// CustomerPurchase is one order line of a customer's sales history, pulled
// read-only from the company sales database by the nightly recommendation
// job. Each run writes the whole window again, so cancelled or edited orders
// drop out.
type CustomerPurchase struct {
	ID       uint64 `gorm:"primaryKey;autoIncrement" json:"id"`
	TenantID string `gorm:"type:char(36);not null;index:idx_cpur_run_customer,priority:1" json:"tenant_id"`
	// RunID is the refresh that wrote the row. Readers only see the run in
	// the app_settings pointer recommend_active_run, so a refresh swaps its
	// rows in at once and a failed one leaves the previous data in place.
	RunID string `gorm:"type:char(36);not null;default:'';index:idx_cpur_run_customer,priority:2" json:"run_id"`
	// Binary collation: the profile build pages and groups by exact code.
	CustomerCode string    `gorm:"type:varchar(100) COLLATE utf8mb4_bin;not null;index:idx_cpur_run_customer,priority:3" json:"customer_code"`
	OrderRef     string    `gorm:"type:varchar(100);not null;default:''" json:"order_ref"`
	OrderDate    time.Time `gorm:"not null" json:"order_date"`
	SKU          string    `gorm:"type:varchar(100);not null" json:"sku"`
	ProductName  string    `gorm:"type:varchar(255);not null;default:''" json:"product_name"`
	Quantity     float64   `gorm:"type:decimal(15,3);not null;default:0" json:"quantity"`
	Amount       float64   `gorm:"type:decimal(18,2);not null;default:0" json:"amount"`
	SyncedAt     time.Time `gorm:"not null" json:"synced_at"`
}

func (CustomerPurchase) TableName() string { return "customer_purchases" }

// CustomerTasteProfile is a customer's time-decay taste vector (layer 1.1 of
// the recommender) plus the product groups they buy most, rebuilt nightly.
type CustomerTasteProfile struct {
	TenantID     string `gorm:"type:char(36);primaryKey" json:"tenant_id"`
	// Binary collation, like customer_purchases: codes match exactly.
	CustomerCode string `gorm:"type:varchar(100) COLLATE utf8mb4_bin;primaryKey" json:"customer_code"`
	// RunID is the purchases run the profile was built from; a refresh
	// deletes profiles of other runs when it publishes.
	RunID       string     `gorm:"type:char(36);not null;default:''" json:"run_id"`
	Dims        int        `gorm:"not null;default:0" json:"dims"`
	Vector      []byte     `gorm:"type:mediumblob" json:"-"`
	Orders      int        `gorm:"not null;default:0" json:"orders"`
	Lines       int        `gorm:"not null;default:0" json:"lines"`
	VectorSKUs  int        `gorm:"not null;default:0" json:"vector_skus"`
	LastOrderAt *time.Time `json:"last_order_at"`
	Segments    string     `gorm:"type:text" json:"-"`
	UpdatedAt   time.Time  `gorm:"not null" json:"updated_at"`
}

func (CustomerTasteProfile) TableName() string { return "customer_taste_profiles" }
