package models

// CRMGroupZaloMember is the latest observed Zalo roster for a linked CRM group.
// It deliberately stores no CRM placeholder identity: SenderID is
// only associated with a customer after an exact, verified identity-link join.
type CRMGroupZaloMember struct {
	GroupID           string `gorm:"type:char(36);primaryKey" json:"group_id"`
	SenderID          string `gorm:"type:varchar(64);primaryKey" json:"sender_id"`
	ZaloGroupID       string `gorm:"type:varchar(255);not null;index" json:"-"`
	AccountExternalID string `gorm:"type:varchar(64);not null;index:idx_crm_group_zalo_member_scope,priority:2" json:"-"`
	ChannelID         string `gorm:"type:char(36);not null;index:idx_crm_group_zalo_member_scope,priority:1" json:"-"`
	Name              string `gorm:"type:varchar(255);not null;default:''" json:"name"`
	Avatar            string `gorm:"type:text" json:"avatar,omitempty"`

	Group CRMGroup `gorm:"foreignKey:GroupID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (CRMGroupZaloMember) TableName() string {
	return "crm_group_zalo_members"
}
