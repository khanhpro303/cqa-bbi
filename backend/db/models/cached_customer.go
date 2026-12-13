package models

import "time"

// CachedCustomer stores the cached list of customers (khách hàng) pulled from
// Cloudify ERP (khach_hang/search) into local MySQL for fast lookup.
type CachedCustomer struct {
	ID         string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID   string `gorm:"type:char(36);not null;index:idx_cc_tenant_ma" json:"tenant_id"`
	ERP_ID     int64  `gorm:"type:bigint" json:"erp_id"`
	MA         string `gorm:"type:varchar(100);not null;index:idx_cc_tenant_ma;index:idx_cc_ma" json:"ma"`
	HO_VA_TEN  string `gorm:"type:varchar(255);index:idx_cc_name" json:"ho_va_ten"`
	EMAIL      string `gorm:"type:varchar(255)" json:"email"`
	DIA_CHI    string `gorm:"type:varchar(500)" json:"dia_chi"`
	DIEN_THOAI string `gorm:"type:varchar(50);index:idx_cc_phone" json:"dien_thoai"`
	// REGION (Miền) is derived from Province by the national directory; it is
	// empty while the address waits for AI or when no province was found.
	REGION string `gorm:"type:varchar(255);index:idx_cc_region" json:"region"`
	// Province is nil until AI processes the address, and empty when AI could not identify a province.
	Province *string `gorm:"type:varchar(100)" json:"province"`
	// ProvinceCode is the two-digit national code ("79") of Province.
	ProvinceCode string   `gorm:"type:varchar(4)" json:"province_code"`
	Lat          *float64 `json:"lat"`
	Long         *float64 `json:"long"`
	// LocationPrecision says what Lat/Long point at: street, ward, district,
	// or province (the province's representative point). Empty without coordinates.
	LocationPrecision string `gorm:"type:varchar(20)" json:"location_precision"`
	// LocationVersion fingerprints the prompt and model that decided the
	// location, so an edited prompt or a new model retries weak decisions.
	LocationVersion string    `gorm:"type:varchar(32)" json:"location_version"`
	ERP_CREATE_DATE string    `gorm:"type:varchar(50)" json:"erp_create_date"`
	CreatedAt       time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt       time.Time `gorm:"not null" json:"updated_at"`
}

func (CachedCustomer) TableName() string {
	return "cached_customers"
}
