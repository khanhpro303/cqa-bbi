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
	TenantID string `gorm:"type:char(36);primaryKey" json:"tenant_id"`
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
	// RFM (layer 1.2): days since the last order, order days and net sales
	// over the last 12 months, their 1-5 quintile scores across the
	// tenant's customers ("R4F5M3") and the segment name they give.
	RecencyDays int       `gorm:"not null;default:0" json:"recency_days"`
	Frequency   int       `gorm:"not null;default:0" json:"frequency"`
	Monetary    float64   `gorm:"type:decimal(18,2);not null;default:0" json:"monetary"`
	RFM         string    `gorm:"column:rfm;type:varchar(12);not null;default:''" json:"rfm"`
	RFMSegment  string    `gorm:"column:rfm_segment;type:varchar(60);not null;default:''" json:"rfm_segment"`
	UpdatedAt   time.Time `gorm:"not null" json:"updated_at"`
}

func (CustomerTasteProfile) TableName() string { return "customer_taste_profiles" }

// CustomerRepurchase is a customer's buying cycle for one product line
// (layer 1.2): how many days apart they order it on average, how much per
// order, and whether the next order is due. Rebuilt by every refresh and
// read only for the run in recommend_active_run, like customer_purchases.
type CustomerRepurchase struct {
	ID           uint64 `gorm:"primaryKey;autoIncrement" json:"-"`
	TenantID     string `gorm:"type:char(36);not null;index:idx_crep_run_customer,priority:1;index:idx_crep_run_status,priority:1;index:idx_crep_run_urgency,priority:1" json:"-"`
	RunID        string `gorm:"type:char(36);not null;default:'';index:idx_crep_run_customer,priority:2;index:idx_crep_run_status,priority:2;index:idx_crep_run_urgency,priority:2" json:"-"`
	CustomerCode string `gorm:"type:varchar(100) COLLATE utf8mb4_bin;not null;index:idx_crep_run_customer,priority:3" json:"customer_code"`
	LineKey      string `gorm:"type:varchar(255);not null" json:"line"`
	OrderDays    int    `gorm:"not null;default:0" json:"orders"`
	// IntervalDays is the mean inter-purchase time in calendar days.
	IntervalDays float64 `gorm:"type:decimal(10,2);not null;default:0" json:"interval_days"`
	// Variation is the coefficient of variation of the gaps (0 = regular).
	Variation   float64   `gorm:"type:decimal(8,3);not null;default:0" json:"variation"`
	AvgQty      float64   `gorm:"type:decimal(15,3);not null;default:0" json:"avg_qty"`
	LastOrderAt time.Time `gorm:"not null" json:"last_order_at"`
	NextDueAt   time.Time `gorm:"not null" json:"next_due_at"`
	// Status as of the refresh: not_due, due_soon, overdue or lapsed.
	Status    string    `gorm:"type:varchar(20);not null;default:'';index:idx_crep_run_status,priority:3" json:"status"`
	Urgency   float64   `gorm:"type:decimal(6,3);not null;default:0;index:idx_crep_run_urgency,priority:3" json:"urgency"`
	CreatedAt time.Time `gorm:"not null" json:"-"`
}

func (CustomerRepurchase) TableName() string { return "customer_repurchase_cycles" }

// RecCobuy is one "bought together" rule A → B from multi-line orders of the
// last months (layer 1.3): Confidence = P(B|A), Lift = P(B|A) / P(B). A
// basket is one customer's order day. Rows of one run, like
// customer_purchases.
type RecCobuy struct {
	ID          uint64    `gorm:"primaryKey;autoIncrement" json:"-"`
	TenantID    string    `gorm:"type:char(36);not null;index:idx_rcob_run_line,priority:1;index:idx_rcob_run_pairs,priority:1" json:"-"`
	RunID       string    `gorm:"type:char(36);not null;default:'';index:idx_rcob_run_line,priority:2;index:idx_rcob_run_pairs,priority:2" json:"-"`
	LineA       string    `gorm:"type:varchar(255);not null;index:idx_rcob_run_line,priority:3" json:"line_a"`
	LineB       string    `gorm:"type:varchar(255);not null" json:"line_b"`
	PairBaskets int       `gorm:"not null;default:0;index:idx_rcob_run_pairs,priority:3" json:"pair_baskets"`
	ABaskets    int       `gorm:"not null;default:0" json:"a_baskets"`
	BBaskets    int       `gorm:"not null;default:0" json:"b_baskets"`
	Confidence  float64   `gorm:"type:decimal(7,4);not null;default:0" json:"confidence"`
	Lift        float64   `gorm:"type:decimal(12,3);not null;default:0" json:"lift"`
	AvgQtyB     float64   `gorm:"type:decimal(15,3);not null;default:0" json:"avg_qty_b"`
	CreatedAt   time.Time `gorm:"not null" json:"-"`
}

func (RecCobuy) TableName() string { return "rec_cobuy" }

// RecLineStat is how a product line sells across all customers over the
// history window: order days, customers and the usual quantity per order
// (the suggested quantity for a customer who never bought it).
type RecLineStat struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement" json:"-"`
	TenantID  string    `gorm:"type:char(36);not null;index:idx_rlst_run,priority:1" json:"-"`
	RunID     string    `gorm:"type:char(36);not null;default:'';index:idx_rlst_run,priority:2" json:"-"`
	LineKey   string    `gorm:"type:varchar(255);not null" json:"line"`
	Baskets   int       `gorm:"not null;default:0" json:"baskets"`
	Customers int       `gorm:"not null;default:0" json:"customers"`
	AvgQty    float64   `gorm:"type:decimal(15,3);not null;default:0" json:"avg_qty"`
	MedianQty float64   `gorm:"type:decimal(15,3);not null;default:0" json:"median_qty"`
	CreatedAt time.Time `gorm:"not null" json:"-"`
}

func (RecLineStat) TableName() string { return "rec_line_stats" }

// CustomerAISummary is a short AI-written profile of a customer for sales
// (what they buy, how often, what is due, what to suggest), written by the
// product-recommendation refresh for customers with an open sales mission,
// or when a mission is created. It is built from the customer-facing view
// of the data (no amounts, all products, no stock) of one run, and read
// only while that run is active. One row per customer code.
type CustomerAISummary struct {
	ID           uint64    `gorm:"primaryKey;autoIncrement" json:"-"`
	TenantID     string    `gorm:"type:char(36);not null;uniqueIndex:idx_cais_customer,priority:1" json:"-"`
	CustomerCode string    `gorm:"type:varchar(100) COLLATE utf8mb4_bin;not null;uniqueIndex:idx_cais_customer,priority:2" json:"customer_code"`
	RunID        string    `gorm:"type:char(36);not null;default:''" json:"run_id"`
	Summary      string    `gorm:"type:text;not null" json:"summary"`
	Model        string    `gorm:"type:varchar(120);not null;default:''" json:"model"`
	UpdatedAt    time.Time `gorm:"not null" json:"updated_at"`
}

func (CustomerAISummary) TableName() string { return "customer_ai_summaries" }
