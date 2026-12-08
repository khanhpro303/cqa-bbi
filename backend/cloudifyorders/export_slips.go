package cloudifyorders

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const exportSlipLookupTimeout = 5 * time.Second

type ExportSlip struct {
	ID            int64            `json:"id"`
	Code          string           `json:"code"`
	Date          string           `json:"date"`
	Type          string           `json:"type,omitempty"`
	PostingStatus string           `json:"posting_status"`
	Warehouse     string           `json:"warehouse"`
	Lines         []ExportSlipLine `json:"lines"`
}

type ExportSlipLine struct {
	SKU       string  `json:"sku"`
	Name      string  `json:"name"`
	Unit      string  `json:"unit"`
	Warehouse string  `json:"warehouse"`
	Quantity  float64 `json:"quantity"`
}

type exportTarget struct {
	order         Order
	customerLabel string
	codes         []string
	from          time.Time
}

type exportOrderKey struct {
	orderCode    string
	customerCode string
}

func parseExportTarget(row map[string]any) (exportTarget, bool) {
	order, ok := ParseOrder(row)
	if !ok || order.Code == "" || order.CustomerCode == "" {
		return exportTarget{}, false
	}
	codes := []string{strings.ToUpper(order.Code)}
	if code := strings.ToUpper(firstString(row, "SO_DON_HANG")); code != "" && code != codes[0] {
		codes = append(codes, code)
	}
	var from time.Time
	for _, field := range []string{"NGAY_LAP", "THOI_GIAN_TAO"} {
		date, err := time.ParseInLocation("02/01/2006", FormatDate(firstString(row, field)), vietnamTime)
		if err == nil && (from.IsZero() || date.Before(from)) {
			from = date
		}
	}
	label, _ := customerERPReference(row["MA_KHACH_HANG"])
	return exportTarget{order: order, customerLabel: label, codes: codes, from: from}, true
}

// LookupOrderExportSlips refreshes the slips after the caller has verified the order.
// The boolean reports a fresh successful lookup. Saved data is returned on a refresh failure.
func LookupOrderExportSlips(ctx context.Context, database *gorm.DB, client *pkg.CloudifyClient, tenantID string, row map[string]any, candidates []map[string]any) ([]ExportSlip, bool) {
	empty := []ExportSlip{}
	target, ok := parseExportTarget(row)
	if !ok {
		return empty, false
	}
	// The REST line can identify the order by code alone. Duplicate codes for
	// the same customer are ambiguous unless Cloudify returns only one ERP ID.
	for _, candidate := range candidates {
		other, ok := parseExportTarget(candidate)
		if !ok || other.order.ID == target.order.ID || !strings.EqualFold(other.order.CustomerCode, target.order.CustomerCode) {
			continue
		}
		if slices.ContainsFunc(other.codes, func(code string) bool { return slices.Contains(target.codes, code) }) {
			return empty, false
		}
	}

	lookupCtx, cancel := context.WithTimeout(ctx, exportSlipLookupTimeout)
	results, err := syncOrderExportSlips(lookupCtx, database, client, tenantID, []exportTarget{target}, time.Now())
	cancel()
	if err != nil {
		log.Printf("[cloudify-export-slips] tenant=%s order_id=%d refresh failed: %v", tenantID, target.order.ID, err)
	}
	if slips, ok := results[target.order.ID]; ok {
		return slips, true
	}
	if database == nil {
		return empty, false
	}
	var snapshot models.CloudifyOrderExportSnapshot
	err = database.WithContext(ctx).Take(&snapshot, "tenant_id = ? AND order_id = ?", tenantID, target.order.ID).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("[cloudify-export-slips] tenant=%s order_id=%d saved lookup failed: %v", tenantID, target.order.ID, err)
		}
		return empty, false
	}
	if snapshot.OrderCode != target.order.Code || snapshot.CustomerCode != target.order.CustomerCode ||
		snapshot.CustomerERPLabel != target.order.CustomerERPLabel || snapshot.CustomerERPID != target.order.CustomerERPID {
		return empty, false
	}
	var saved []ExportSlip
	if err := json.Unmarshal([]byte(snapshot.ExportSlips), &saved); err != nil || saved == nil {
		return empty, false
	}
	return saved, false
}

func syncOrderExportSlips(ctx context.Context, database *gorm.DB, client *pkg.CloudifyClient, tenantID string, targets []exportTarget, now time.Time) (map[int64][]ExportSlip, error) {
	orders := make(map[int64]exportTarget, len(targets))
	keys := make(map[exportOrderKey]int64, len(targets))
	ambiguous := make(map[int64]bool)
	var from time.Time
	to := now.In(vietnamTime)
	for _, target := range targets {
		order := target.order
		for _, code := range target.codes {
			key := exportOrderKey{code, strings.ToUpper(order.CustomerCode)}
			if previous, exists := keys[key]; exists && previous != order.ID {
				ambiguous[previous] = true
				ambiguous[order.ID] = true
				continue
			}
			keys[key] = order.ID
		}
	}
	for _, target := range targets {
		if ambiguous[target.order.ID] || target.from.IsZero() || target.from.After(to) {
			continue
		}
		orders[target.order.ID] = target
		if from.IsZero() || target.from.Before(from) {
			from = target.from
		}
	}
	if len(orders) == 0 {
		return nil, nil
	}
	rows, err := client.SearchCustomEndpointWithBodyContext(ctx, pkg.CloudifyExportSlipEndpoint, map[string]string{
		"TU_NGAY":  from.Format(time.DateOnly),
		"DEN_NGAY": to.Format(time.DateOnly),
	})
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, errors.New("Cloudify returned no export slip dataset")
	}
	slips, matchErr := matchOrderExportSlips(rows, orders, keys)
	if len(slips) == 0 || database == nil {
		return slips, matchErr
	}
	snapshots := make([]models.CloudifyOrderExportSnapshot, 0, len(slips))
	for id, documents := range slips {
		order := orders[id].order
		data, err := json.Marshal(documents)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, models.CloudifyOrderExportSnapshot{
			TenantID: tenantID, OrderID: id, OrderCode: order.Code,
			CustomerCode: order.CustomerCode, CustomerERPLabel: order.CustomerERPLabel, CustomerERPID: order.CustomerERPID,
			ExportSlips: string(data), CheckedAt: now.UTC(),
		})
	}
	sort.Slice(snapshots, func(i, j int) bool { return snapshots[i].OrderID < snapshots[j].OrderID })
	// An older refresh may complete after a newer request or poll.
	columns := []string{"order_code", "customer_code", "customer_erp_label", "customer_erp_id", "export_slips", "checked_at"}
	updates := make(clause.Set, 0, len(columns))
	for _, column := range columns {
		updates = append(updates, clause.Assignment{Column: clause.Column{Name: column},
			Value: gorm.Expr("IF(checked_at <= VALUES(checked_at), VALUES(" + column + "), " + column + ")")})
	}
	err = database.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: updates}).
		CreateInBatches(&snapshots, 200).Error
	if err != nil {
		return nil, errors.Join(matchErr, err)
	}
	return slips, matchErr
}

func matchOrderExportSlips(rows []map[string]any, orders map[int64]exportTarget, keys map[exportOrderKey]int64) (map[int64][]ExportSlip, error) {
	matched := make(map[int64][]ExportSlip, len(orders))
	for id := range orders {
		matched[id] = []ExportSlip{}
	}
	customers := make(map[string]bool, len(orders))
	for _, target := range orders {
		customers[strings.ToUpper(target.order.CustomerCode)] = true
	}
	invalidCustomers := map[string]bool{}
	invalidOrders := map[int64]bool{}
	for _, row := range rows {
		kind := firstString(row, "LOAI_XUAT_KHO")
		customer, hasCustomer := row["MA_DOI_TUONG"]
		if !hasCustomer && strings.EqualFold(kind, "BAN_HANG") {
			return nil, errors.New("Cloudify sales export slip has no customer field")
		}
		customerLabel, customerID := customerERPReference(customer)
		code := strings.ToUpper(customerCode(customerLabel))
		if !customers[code] {
			continue
		}
		lines, ok := row["XUAT_KHO_CHI_TIET"].([]any)
		if !ok {
			invalidCustomers[code] = true
			continue
		}
		byOrder := make(map[int64][]ExportSlipLine)
		for _, item := range lines {
			line, ok := item.(map[string]any)
			if !ok {
				invalidCustomers[code] = true
				break
			}
			link, linkedID := customerERPReference(line["DON_DAT_HANG"])
			target, ok := orders[keys[exportOrderKey{strings.ToUpper(link), code}]]
			order := target.order
			if !ok || (linkedID != 0 && linkedID != order.ID) {
				continue
			}
			if customerID != 0 && order.CustomerERPID != 0 {
				if customerID != order.CustomerERPID {
					continue
				}
			} else if strings.Contains(customerLabel, " - ") && strings.Contains(target.customerLabel, " - ") &&
				!strings.EqualFold(customerLabel, target.customerLabel) {
				continue
			}
			qty, ok := asFloat(line["SO_LUONG"])
			if !ok || math.IsNaN(qty) || math.IsInf(qty, 0) {
				invalidOrders[order.ID] = true
				continue
			}
			byOrder[order.ID] = append(byOrder[order.ID], ExportSlipLine{
				SKU: customerCode(line["MA_HANG"]), Name: firstString(line, "TEN_HANG"),
				Unit: receiptRelationLabel(line["DVT"]), Warehouse: receiptRelationLabel(line["KHO"]), Quantity: qty,
			})
		}
		if len(byOrder) == 0 {
			continue
		}
		id, _ := asInt64(row["id"])
		slipCode := firstString(row, "SO_CHUNG_TU")
		for orderID, lines := range byOrder {
			if id <= 0 || slipCode == "" {
				invalidOrders[orderID] = true
				continue
			}
			matched[orderID] = append(matched[orderID], ExportSlip{
				ID: id, Code: slipCode, Date: firstString(row, "NGAY_CHUNG_TU"), Type: kind,
				PostingStatus: firstString(row, "TRANG_THAI_GHI_SO"), Warehouse: firstString(row, "XUAT_TAI_KHO"), Lines: lines,
			})
		}
	}
	for id, slips := range matched {
		if invalidOrders[id] || invalidCustomers[strings.ToUpper(orders[id].order.CustomerCode)] {
			delete(matched, id)
			continue
		}
		sort.Slice(slips, func(i, j int) bool { return slips[i].ID < slips[j].ID })
	}
	if len(invalidOrders) > 0 || len(invalidCustomers) > 0 {
		return matched, errors.New("Cloudify returned incomplete export slip details")
	}
	return matched, nil
}
