package db

import (
	"errors"
	"strings"

	"gorm.io/gorm"
)

// ErrZaloGroupNotInternal says the group is a customer's, archived or unset,
// as opposed to a check that could not run.
var ErrZaloGroupNotInternal = errors.New("configured Zalo group is also linked to a customer or archived group")

// The channel binding belongs to the selected CRM row, but the same Zalo
// group can also appear under another CRM row that is customer-linked or archived.
func CheckInternalZaloGroup(database *gorm.DB, tenantID, zaloID string) error {
	zaloID = strings.TrimSpace(zaloID)
	if tenantID == "" || zaloID == "" {
		return ErrZaloGroupNotInternal
	}
	var linked int64
	err := database.Table("crm_groups AS other").
		Where("other.tenant_id = ? AND TRIM(other.zalo_group_id) = ?", tenantID, zaloID).
		Where(`other.archived_at IS NOT NULL OR COALESCE(TRIM(other.customer_code), '') <> ''
			OR EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = other.id)
			OR EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = other.id)
			OR EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = other.id AND tenant_id = other.tenant_id)`).
		Count(&linked).Error
	if err != nil {
		return err
	}
	if linked != 0 {
		return ErrZaloGroupNotInternal
	}
	return nil
}
