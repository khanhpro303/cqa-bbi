package models

import "time"

type SePayMCPConnection struct {
	TenantID          string    `gorm:"type:char(36);primaryKey" json:"-"`
	Revision          string    `gorm:"type:char(36);not null" json:"-"`
	Company           string    `gorm:"type:text;not null" json:"company,omitempty"`
	Credentials       []byte    `gorm:"type:blob" json:"-"`
	ExpiresAt         time.Time `gorm:"not null" json:"-"`
	Active            bool      `gorm:"not null;default:false" json:"-"`
	ReconnectRequired bool      `gorm:"not null;default:false" json:"reconnect_required,omitempty"`
	Tenant            *Tenant   `gorm:"foreignKey:TenantID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (SePayMCPConnection) TableName() string {
	return "sepay_mcp_connections"
}
