package models

// ChatOrderFamily assigns one Cloudify parent code to an ERP account per Vietnam day.
type ChatOrderFamily struct {
	TenantID      string `gorm:"type:char(36);primaryKey;uniqueIndex:idx_chat_order_family_parent"`
	CustomerERPID int64  `gorm:"primaryKey;autoIncrement:false"`
	OrderDay      string `gorm:"type:char(10);primaryKey"`
	ParentCode    string `gorm:"type:varchar(64);not null;uniqueIndex:idx_chat_order_family_parent"`
}

// ChatOrderNumber serializes allocation of new parent codes for a tenant.
type ChatOrderNumber struct {
	TenantID   string `gorm:"type:char(36);primaryKey"`
	LastNumber uint64 `gorm:"not null"`
}
