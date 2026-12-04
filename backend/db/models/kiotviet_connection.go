package models

import "time"

// KiotVietConnection stores the verified Retail API connection for one tenant.
type KiotVietConnection struct {
	TenantID              string    `gorm:"type:char(36);primaryKey" json:"-"`
	Retailer              string    `gorm:"type:varchar(100);not null" json:"retailer"`
	RetailerID            int64     `gorm:"not null" json:"-"`
	ClientID              string    `gorm:"type:varchar(255);not null" json:"client_id"`
	ClientSecretEncrypted []byte    `gorm:"type:varbinary(2048);not null" json:"-"`
	Revision              string    `gorm:"type:char(36);not null" json:"-"`
	VerifiedAt            time.Time `gorm:"not null" json:"verified_at"`
	Tenant                Tenant    `gorm:"foreignKey:TenantID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}
