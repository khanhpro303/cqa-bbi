package models

import (
	"time"

	"gorm.io/gorm"
)

type CRMGroup struct {
	ID          string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID    string `gorm:"type:char(36);not null;index" json:"tenant_id"`
	Name        string `gorm:"type:varchar(255);not null" json:"name"`
	Description string `gorm:"type:text" json:"description"`
	ZaloGroupID string `gorm:"type:varchar(255)" json:"zalo_group_id,omitempty"`
	// ZaloGlobalID is the group's ID that every personal Zalo account shares.
	// ZaloGroupID is the number the channel's own account knows it by. "" on
	// Zalo OA, and until the account's roster has told it.
	ZaloGlobalID  string `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;not null;default:'';index" json:"-"`
	ZaloGroupLink string `gorm:"type:text" json:"zalo_group_link,omitempty"`
	ZaloAssetID   string `gorm:"type:varchar(255)" json:"zalo_asset_id,omitempty"`
	ChannelID     string `gorm:"type:char(36);index" json:"channel_id,omitempty"`
	CustomerCode  string `gorm:"type:varchar(50);index" json:"customer_code,omitempty"`
	// BotInternal explicitly classifies this as a staff-only chatbot group.
	// It is mutually exclusive with customer codes.
	BotInternal bool `gorm:"not null;default:false" json:"bot_internal"`
	// BotWorkUpdates lets staff update the group's internal work by talking to
	// the bot in the group: replying to its work messages, or calling it with a
	// work code. Only an internal group has it, off until an owner or admin
	// turns it on (casework.OpenWorkGroup).
	BotWorkUpdates bool `gorm:"not null;default:false" json:"bot_work_updates"`
	// NeedsManagementExplicit is the operator-controlled source of truth for
	// group-level management. NeedsManagement is the effective value returned
	// by list APIs after also considering manually managed customers.
	NeedsManagementExplicit bool       `gorm:"column:needs_management;not null;default:false" json:"needs_management_explicit"`
	NeedsManagement         bool       `gorm:"-" json:"needs_management"`
	ManagementRosterAt      *time.Time `gorm:"type:datetime(3)" json:"-"`
	CreatedAt               time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt               time.Time  `gorm:"not null" json:"updated_at"`

	// ArchivedAt is GORM's soft-delete column: archiving a group sets it, and
	// every normal GORM query then skips the group, so the bot, campaigns,
	// alerts, ERP scopes and order notifications treat it as gone while its
	// links and history stay in place. Unscoped() sees archived groups
	// (archive list, restore, permanent delete). Raw SQL does NOT filter it.
	ArchivedAt gorm.DeletedAt `gorm:"column:archived_at;index" json:"archived_at,omitempty"`

	// CustomerCodes is the full mã KH set the group serves (a group can serve
	// several shops), populated by list handlers from crm_group_customer_codes.
	// Not a DB column.
	CustomerCodes []string `gorm:"-" json:"customer_codes,omitempty"`
	// OwnerCount is how many verified owners (crm_group_owners) the group
	// has; such a group gets orders without prices. Not a DB column.
	OwnerCount int `gorm:"-" json:"owner_count"`

	Employees []ZaloWhitelist `gorm:"many2many:crm_group_employees;joinForeignKey:GroupID;joinReferences:ZaloWhitelistID" json:"employees,omitempty"`
	Customers []ZaloCustomer  `gorm:"many2many:crm_group_customers;joinForeignKey:GroupID;joinReferences:ZaloCustomerID" json:"customers,omitempty"`
	Channel   *Channel        `gorm:"foreignKey:ChannelID" json:"channel,omitempty"`
}

func (CRMGroup) TableName() string {
	return "crm_groups"
}

type CRMGroupEmployee struct {
	GroupID         string `gorm:"type:char(36);primaryKey" json:"group_id"`
	ZaloWhitelistID string `gorm:"type:char(36);primaryKey" json:"zalo_whitelist_id"`
}

func (CRMGroupEmployee) TableName() string {
	return "crm_group_employees"
}

type CRMGroupCustomer struct {
	GroupID        string `gorm:"type:char(36);primaryKey" json:"group_id"`
	ZaloCustomerID string `gorm:"type:char(36);primaryKey" json:"zalo_customer_id"`
}

func (CRMGroupCustomer) TableName() string {
	return "crm_group_customers"
}
