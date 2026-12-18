package cloudifyorders

import (
	"context"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// exactOrderCustomerMA resolves the same customer identifier for every sender.
// errCustomerMAUnresolved: the CRM cache holds no single MA for the
// order's ERP customer ID (as opposed to a failed read).
var errCustomerMAUnresolved = errors.New("cannot resolve an exact MA for the Cloudify customer ID")

func exactOrderCustomerMA(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent) (string, error) {
	if event.CustomerERPID == 0 {
		return event.CustomerERPLabel, nil
	}
	// A many-to-one label is display text. The ERP ID identifies the exact
	// MA stored in CRM even when several accounts share a leading code.
	var codes []string
	err := database.WithContext(ctx).Model(&models.CachedCustomer{}).
		Where("tenant_id = ? AND erp_id = ? AND TRIM(ma) <> ''", event.TenantID, event.CustomerERPID).
		Distinct("CAST(TRIM(ma) AS BINARY)").Limit(2).Scan(&codes).Error
	if err != nil {
		return "", err
	}
	if len(codes) != 1 {
		return "", errCustomerMAUnresolved
	}
	return codes[0], nil
}

// OrderCustomerGroups scopes delivery to active CRM groups assigned the full
// ERP code, including secondary codes. Ignore outer whitespace only.
func OrderCustomerGroups(database *gorm.DB, tenantID, ma string) *gorm.DB {
	linked := database.Model(&models.CRMGroupCustomerCode{}).Select("group_id").
		Where("tenant_id = ? AND CAST(TRIM(customer_code) AS BINARY) = CAST(TRIM(?) AS BINARY)", tenantID, ma)
	return database.Model(&models.CRMGroup{}).Where("tenant_id = ? AND TRIM(zalo_group_id) <> ''", tenantID).
		Where("CAST(TRIM(customer_code) AS BINARY) = CAST(TRIM(?) AS BINARY) OR id IN (?)", ma, linked)
}

// MatchesConfirmationCustomer uses the persisted identity for current receipts
// and the original comparison when opening confirmations saved by older builds.
func MatchesConfirmationCustomer(tracked models.CloudifyOrderConfirmation, code, exactMA string, erpID int64) bool {
	if tracked.CustomerERPID != 0 {
		return tracked.CustomerERPID == erpID
	}
	if tracked.CustomerMA != "" {
		return erpID == 0 && tracked.CustomerMA == exactMA
	}
	return strings.EqualFold(tracked.CustomerCode, code)
}
