package cloudifyorders

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var ErrTrackedOrderNotFound = errors.New("tracked order was not found in Cloudify")

type TrackedOrderLine struct {
	SKU       string  `json:"sku"`
	Name      string  `json:"name"`
	Unit      string  `json:"unit"`
	Quantity  float64 `json:"quantity"`
	UnitPrice float64 `json:"unit_price"`
	Total     float64 `json:"total"`
}

type TrackedOrderDetails struct {
	Status                 string             `json:"status"`
	StatusName             string             `json:"status_name"`
	Total                  float64            `json:"total"`
	Discount               float64            `json:"discount"`
	Note                   string             `json:"note"`
	Lines                  []TrackedOrderLine `json:"lines"`
	ExportSlips            []ExportSlip       `json:"export_slips"`
	ExportSlipsUnavailable bool               `json:"export_slips_unavailable,omitempty"`
}

// LookupTrackedOrder asks Cloudify for the recorded order code and accepts
// a result only if ID, order code and customer code all match the delivered order.
func LookupTrackedOrder(ctx context.Context, database *gorm.DB, tracked models.CloudifyOrderConfirmation, encryptionKey string) (TrackedOrderDetails, error) {
	fetcher, rows, err := readTrackedOrderRows(ctx, database, tracked, encryptionKey)
	if err != nil {
		return TrackedOrderDetails{}, err
	}
	details, matched, err := trackedOrderDetails(rows, tracked)
	if err != nil {
		return TrackedOrderDetails{}, err
	}
	slips, fresh := LookupOrderExportSlips(ctx, database, fetcher.client, tracked.TenantID, matched, rows)
	details.ExportSlips = slips
	details.ExportSlipsUnavailable = !fresh
	return details, nil
}

// PendingTrackedOrderCustomerMA returns the exact customer account for a
// tracked order Cloudify currently reports as awaiting approval. An empty MA
// means the order is outside this state or the account cannot be proven.
func PendingTrackedOrderCustomerMA(ctx context.Context, database *gorm.DB, tracked models.CloudifyOrderConfirmation, encryptionKey string) (string, error) {
	fetcher, rows, err := readTrackedOrderRows(ctx, database, tracked, encryptionKey)
	if err != nil {
		return "", err
	}
	order, matched, err := matchTrackedOrder(rows, tracked)
	if err != nil {
		return "", err
	}
	if NormalizeStatus(order.Status) == "3" {
		return "", nil
	}
	status := order.ApprovalStatus
	if status == "" {
		status = readMissingApprovalStatuses(ctx, fetcher, tracked.TenantID, []map[string]any{matched})[order.ID]
	}
	if status != approvalPending {
		return "", nil
	}
	ma, err := exactOrderCustomerMA(ctx, database, models.CloudifyOrderEvent{
		TenantID: tracked.TenantID, CustomerERPID: order.CustomerERPID, CustomerERPLabel: order.CustomerERPLabel,
	})
	if err != nil || (tracked.CustomerMA != "" && tracked.CustomerMA != ma) {
		return "", err
	}
	return ma, nil
}

func readTrackedOrderRows(ctx context.Context, database *gorm.DB, tracked models.CloudifyOrderConfirmation, encryptionKey string) (*cloudifyFetcher, []map[string]any, error) {
	if tracked.OrderID <= 0 || tracked.OrderCode == "" || (tracked.CustomerCode == "" && tracked.CustomerMA == "") {
		return nil, nil, ErrTrackedOrderNotFound
	}
	fetcher, err := newCloudifyFetcher(database.WithContext(ctx), tracked.TenantID, encryptionKey)
	if err != nil {
		return nil, nil, err
	}
	rows, err := fetcher.client.SearchWithFreshCloudifySession(ctx, fetcher.endpoint, map[string]any{"SO_DON_HANG": tracked.OrderCode})
	return fetcher, rows, err
}

func matchTrackedOrder(rows []map[string]any, tracked models.CloudifyOrderConfirmation) (Order, map[string]any, error) {
	var match map[string]any
	var order Order
	for _, row := range rows {
		parsed, ok := ParseOrder(row)
		if !ok || parsed.ID != tracked.OrderID || !strings.EqualFold(parsed.Code, tracked.OrderCode) ||
			!MatchesConfirmationCustomer(tracked, parsed.CustomerCode, parsed.CustomerERPLabel, parsed.CustomerERPID) {
			continue
		}
		if match != nil {
			return Order{}, nil, errors.New("Cloudify returned multiple matches for the tracked order")
		}
		match, order = row, parsed
	}
	if match == nil {
		return Order{}, nil, ErrTrackedOrderNotFound
	}

	return order, match, nil
}

func trackedOrderDetails(rows []map[string]any, tracked models.CloudifyOrderConfirmation) (TrackedOrderDetails, map[string]any, error) {
	order, match, err := matchTrackedOrder(rows, tracked)
	if err != nil {
		return TrackedOrderDetails{}, nil, err
	}

	receipt, ok := readReceiptDetails(match)
	if !ok || math.IsInf(order.Total, 0) || math.IsNaN(order.Total) {
		return TrackedOrderDetails{}, nil, errors.New("malformed Cloudify order details")
	}
	status := NormalizeStatus(order.Status)
	details := TrackedOrderDetails{
		Status: status, StatusName: StatusName(status), Total: order.Total, Discount: receipt.Discount,
		Note: firstString(match, "GHI_CHU"), Lines: make([]TrackedOrderLine, 0, len(receipt.Lines)),
	}
	for _, item := range receipt.Lines {
		lineTotal := item.Quantity * item.UnitPrice
		if math.IsInf(lineTotal, 0) || math.IsNaN(lineTotal) {
			return TrackedOrderDetails{}, nil, errors.New("invalid Cloudify order line total")
		}
		details.Lines = append(details.Lines, TrackedOrderLine{
			SKU: item.SKU, Name: item.Name, Unit: item.Unit, Quantity: item.Quantity,
			UnitPrice: item.UnitPrice, Total: lineTotal,
		})
	}
	return details, match, nil
}
