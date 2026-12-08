package handlers

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"gorm.io/gorm"
)

func decorateCRMTrackedOrderDebt(ctx context.Context, database *gorm.DB, tenantID string, rows []crmTrackedOrder) bool {
	clearHold := false
	var ids []int64
	var candidates []*crmTrackedOrder
	for i := range rows {
		row := &rows[i]
		switch cloudifyorders.NormalizeStatus(row.Status) {
		case "2", "3", "4", "5":
			row.DebtHold = &clearHold
			continue
		}
		if row.ApprovalStatus == orderactions.ApprovalStatusApproved {
			row.DebtHold = &clearHold
			continue
		}
		if row.OrderID > 0 {
			candidates = append(candidates, row)
			if row.ApprovalStatus == "" {
				ids = append(ids, row.OrderID)
			}
		}
	}
	if len(candidates) == 0 {
		return false
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	settings, err := customerdebt.LoadHoldSettings(ctx, database, tenantID)
	if err != nil || settings.Mode != customerdebt.HoldModeOn {
		return false
	}
	encryptionKey := os.Getenv("ENCRYPTION_KEY")
	if len(ids) > 0 {
		// Reserve time for the receivables report if the order read stalls.
		approvalCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		statuses := cloudifyorders.LookupOrderApprovalStatuses(approvalCtx, database, tenantID, encryptionKey, ids)
		stop()
		for _, row := range candidates {
			if row.ApprovalStatus == "" {
				row.ApprovalStatus = statuses[row.OrderID]
				if row.ApprovalStatus == orderactions.ApprovalStatusApproved {
					row.DebtHold = &clearHold
				}
			}
		}
	}

	codesByRow := crmPendingOrderCustomerMAs(ctx, database, tenantID, candidates)
	codes := make([]string, 0, len(codesByRow))
	for _, code := range codesByRow {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	codes = slices.Compact(codes)
	if len(codes) == 0 {
		return true
	}
	cfg, err := customerdebt.LoadJobConfig(ctx, database, tenantID)
	if err != nil {
		return true
	}
	// Fetch a fresh, scoped report for the visible page. The confirmation
	// snapshot and the reminder cache are historical and cannot clear this label.
	report, err := customerdebt.Fetch(ctx, database, tenantID, encryptionKey, cfg, codes, time.Now())
	if err != nil {
		return true
	}
	for row, code := range codesByRow {
		customer, found := report.Customer(code)
		if found && (customer.Totals.OverdueAmount > 0 || customer.Totals.UnknownDueAmount == 0) {
			held := customer.Totals.OverdueAmount > 0
			row.DebtHold = &held
		}
	}
	return true
}

func crmPendingOrderCustomerMAs(ctx context.Context, database *gorm.DB, tenantID string, candidates []*crmTrackedOrder) map[*crmTrackedOrder]string {
	codes := make(map[*crmTrackedOrder]string, len(candidates))
	var ids []int64
	var prefixes []string
	for _, row := range candidates {
		if row.ApprovalStatus != orderactions.ApprovalStatusPending {
			continue
		}
		if exact := firstNonEmpty(row.CustomerMA, row.DebtCustomerMA); exact != "" {
			codes[row] = exact
		} else if row.CustomerERPID > 0 {
			ids = append(ids, row.CustomerERPID)
		} else if row.CustomerCode != "" {
			prefixes = append(prefixes, row.CustomerCode)
		}
	}
	if len(ids) == 0 && len(prefixes) == 0 {
		return codes
	}

	var customers []models.CachedCustomer
	err := database.WithContext(ctx).Select("erp_id", "ma").Where("tenant_id = ?", tenantID).
		Where("(erp_id IN ? OR BINARY SUBSTRING_INDEX(TRIM(ma), ' - ', 1) IN ?)", ids, prefixes).Find(&customers).Error
	if err != nil {
		return codes
	}
	for _, row := range candidates {
		if row.ApprovalStatus != orderactions.ApprovalStatusPending || codes[row] != "" {
			continue
		}
		var exact string
		for _, customer := range customers {
			ma := strings.TrimSpace(customer.MA)
			prefix, _, _ := strings.Cut(ma, " - ")
			if ma == "" || (row.CustomerERPID > 0 && customer.ERP_ID != row.CustomerERPID) ||
				(row.CustomerERPID == 0 && prefix != row.CustomerCode) {
				continue
			}
			if exact != "" && exact != ma {
				exact = ""
				break
			}
			exact = ma
		}
		if exact != "" {
			codes[row] = exact
		}
	}
	return codes
}
