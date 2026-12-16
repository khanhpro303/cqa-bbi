package models

import "time"

// CRMGroupOwner directs priced notices to an approved customer or an explicitly
// selected Zalo group member. For a member, ZaloCustomerID holds the stable
// recipient key in the existing primary key; it does not reference a CRM identity.
type CRMGroupOwner struct {
	GroupID        string          `gorm:"type:char(36);primaryKey" json:"group_id"`
	ZaloCustomerID string          `gorm:"type:char(36);primaryKey;index" json:"zalo_customer_id"`
	TenantID       string          `gorm:"type:char(36);not null;index" json:"tenant_id"`
	CreatedBy      string          `gorm:"type:char(36);not null;default:''" json:"created_by,omitempty"`
	CreatedAt      time.Time       `gorm:"not null" json:"created_at"`
	Guest          GroupOwnerGuest `gorm:"embedded;embeddedPrefix:guest_" json:"-"`

	Group CRMGroup `gorm:"foreignKey:GroupID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

// GroupOwnerGuest pins a private destination to the selected group's Zalo account.
type GroupOwnerGuest struct {
	ChannelID         string `gorm:"type:char(36);not null;default:''"`
	AccountExternalID string `gorm:"type:varchar(64);not null;default:''"`
	ZaloGroupID       string `gorm:"type:varchar(255);not null;default:''"`
	SenderID          string `gorm:"type:varchar(64);not null;default:''"`
	Name              string `gorm:"type:varchar(255);not null;default:''"`
}

func (CRMGroupOwner) TableName() string { return "crm_group_owners" }
