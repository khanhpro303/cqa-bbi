package models

import "time"

type ZaloCustomer struct {
	ID           string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID     string    `gorm:"type:char(36);not null;index;index:idx_zalo_customer_kiotviet_branch,priority:1" json:"tenant_id"`
	ZaloUserID   string    `gorm:"type:varchar(255);index" json:"zalo_user_id"`
	Name         string    `gorm:"type:varchar(255);not null" json:"name"`
	PhoneNumber  string    `gorm:"type:varchar(20)" json:"phone_number"`
	Avatar       string    `gorm:"type:text" json:"avatar"`
	VerifyToken  string    `gorm:"type:varchar(50);index" json:"verify_token"`
	Status       string    `gorm:"type:varchar(30);default:'pending_verify';not null" json:"status"` // pending_verify | pending_approval | approved | rejected
	CustomerCode string    `gorm:"type:varchar(50);index" json:"customer_code"`
	CreatedAt    time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt    time.Time `gorm:"not null" json:"updated_at"`
	// These fields scope new OA verifications to the account that received the code.
	ZaloOAChannelID string `gorm:"type:char(36);not null;default:''" json:"-"`
	ZaloOAAccountID string `gorm:"type:varchar(64);not null;default:''" json:"-"`

	// Legacy customer bindings stay available for rollback. Branch access uses its own retailer ID.
	NeedsManagement          bool   `gorm:"not null;default:false" json:"needs_management"`
	ManagedViaGroup          bool   `gorm:"-" json:"managed_via_group"`
	KiotVietCustomerCode     string `gorm:"column:kiotviet_customer_code;type:varchar(100);not null;default:''" json:"kiotviet_customer_code,omitempty"`
	KiotVietCustomerID       int64  `gorm:"column:kiotviet_customer_id;not null;default:0" json:"-"`
	KiotVietRetailerID       int64  `gorm:"column:kiotviet_retailer_id;not null;default:0" json:"-"`
	KiotVietBranchID         int64  `gorm:"column:kiotviet_branch_id;not null;default:0;index:idx_zalo_customer_kiotviet_branch,priority:3" json:"kiotviet_branch_id"`
	KiotVietBranchRetailerID int64  `gorm:"column:kiotviet_branch_retailer_id;not null;default:0;index:idx_zalo_customer_kiotviet_branch,priority:2" json:"-"`
	KiotVietBranchName       string `gorm:"column:kiotviet_branch_name;type:varchar(255);not null;default:''" json:"kiotviet_branch_name"`
	KiotVietBranchCode       string `gorm:"column:kiotviet_branch_code;type:varchar(100);not null;default:''" json:"kiotviet_branch_code"`

	// CustomerCodes is the full mã KH set (owners of multiple shops), populated
	// by list handlers from zalo_customer_codes. Not a DB column.
	CustomerCodes []string `gorm:"-" json:"customer_codes,omitempty"`
}

func (ZaloCustomer) TableName() string {
	return "zalo_customers"
}
