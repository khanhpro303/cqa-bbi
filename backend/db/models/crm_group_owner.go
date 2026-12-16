package models

import "time"

// CRMGroupOwner marks a verified customer as an owner of a CRM group. When a
// group has owners, the bot keeps order prices out of the group chat and sends
// the priced order with the payment QR to each owner privately instead. A
// group can have several owners; any approved customer can be one, whichever
// channel (Zalo OA or personal Zalo) they verified on.
type CRMGroupOwner struct {
	GroupID        string    `gorm:"type:char(36);primaryKey" json:"group_id"`
	ZaloCustomerID string    `gorm:"type:char(36);primaryKey;index" json:"zalo_customer_id"`
	TenantID       string    `gorm:"type:char(36);not null;index" json:"tenant_id"`
	CreatedBy      string    `gorm:"type:char(36);not null;default:''" json:"created_by,omitempty"`
	CreatedAt      time.Time `gorm:"not null" json:"created_at"`

	Group CRMGroup `gorm:"foreignKey:GroupID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (CRMGroupOwner) TableName() string { return "crm_group_owners" }
