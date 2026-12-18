package db

import (
	"errors"
	"strings"

	"gorm.io/gorm"
)

// The channel binding belongs to the selected CRM row, but the same Zalo
// group can also appear under a customer-linked CRM or Personal Zalo alias.
func CheckInternalZaloGroup(database *gorm.DB, tenantID, zaloID string) error {
	zaloID = strings.TrimSpace(zaloID)
	if tenantID == "" || zaloID == "" {
		return errors.New("missing internal group")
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
	if linked == 0 {
		err = database.Table("conversations AS mapped").
			Joins("JOIN channels AS binding ON binding.id = mapped.channel_id AND binding.tenant_id = mapped.tenant_id AND binding.channel_type = ?", "personal_zalo_import").
			Where("mapped.tenant_id = ? AND mapped.external_conversation_id = CONCAT('group:', ?)", tenantID, zaloID).
			Where(`COALESCE(TRIM(JSON_UNQUOTE(JSON_EXTRACT(binding.metadata, CONCAT('$.complaint_group_customers.', JSON_QUOTE(mapped.id))))), '') <> ''`).
			Count(&linked).Error
		if err != nil {
			return err
		}
	}
	if linked != 0 {
		return errors.New("configured Zalo group is also linked to a customer or archived group")
	}
	return nil
}
