package cloudifyorders

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func (r *FollowUpRunner) verifyOrder(ctx context.Context, job models.CampaignFollowUpDelivery, event models.CloudifyOrderEvent, now time.Time) (int64, string, error) {
	fetcher, err := r.newFetcher(job.TenantID)
	if err != nil {
		return 0, "", err
	}
	rows, err := fetcher.client.SearchWithFreshCloudifySession(ctx, fetcher.endpoint, map[string]any{"SO_DON_HANG": job.OrderCode})
	if err != nil {
		return 0, "", err
	}
	var order Order
	var raw map[string]any
	for _, row := range rows {
		candidate, ok := ParseOrder(row)
		if !ok || !strings.EqualFold(candidate.Code, job.OrderCode) {
			continue
		}
		if order.ID > 0 {
			return 0, "", errors.New("multiple Cloudify matches for follow-up order")
		}
		order, raw = candidate, row
	}
	if order.ID == 0 {
		return 0, "order_missing", nil
	}
	if (job.OrderID > 0 && job.OrderID != order.ID) || (job.CustomerERPID > 0 && job.CustomerERPID != order.CustomerERPID) {
		return 0, "order_identity_changed", nil
	}
	ma, err := exactOrderCustomerMA(ctx, r.db, models.CloudifyOrderEvent{TenantID: job.TenantID, CustomerERPID: order.CustomerERPID, CustomerERPLabel: order.CustomerERPLabel})
	if err != nil || ma == "" {
		return 0, "", errors.New("exact Cloudify customer could not be verified")
	}
	if job.CustomerMA != ma {
		return 0, "order_customer_changed", nil
	}
	if NormalizeStatus(order.Status) == "3" && !(event.Kind == KindStatusChanged && NormalizeStatus(event.Status) == "3") {
		return 0, "order_cancelled", nil
	}
	if job.Trigger == KindOrderApproved {
		if order.ApprovalStatus == "" {
			order.ApprovalStatus = readMissingApprovalStatuses(ctx, fetcher, job.TenantID, []map[string]any{raw})[order.ID]
		}
		if order.ApprovalStatus == "" {
			return 0, "", errors.New("Cloudify approval status could not be verified")
		}
		if order.ApprovalStatus != approvalApproved {
			return 0, "order_approval_changed", nil
		}
	}
	if job.Trigger == KindDeliveryCompleted {
		ready, err := r.verifyDeliveryCompletion(ctx, fetcher, job, event, order, now)
		if err != nil {
			return 0, "", err
		}
		if !ready {
			return 0, "delivery_unverified", nil
		}
	}
	return order.ID, "", nil
}

func (r *FollowUpRunner) verifyDeliveryCompletion(ctx context.Context, fetcher *cloudifyFetcher, job models.CampaignFollowUpDelivery, event models.CloudifyOrderEvent, order Order, now time.Time) (bool, error) {
	settings, err := LoadSettings(r.db.WithContext(ctx), job.TenantID)
	if err != nil {
		return false, err
	}
	since, ok := ListTime(order.Date)
	if !ok {
		var parseErr error
		since, parseErr = time.ParseInLocation(time.DateOnly, strings.TrimSpace(order.Date), vietnamTime)
		if parseErr != nil {
			since = event.CreatedAt.Add(-deliveryWindow)
		}
	}
	filter := pkg.DeliveryListFilter{Since: since}
	if order.CustomerERPID > 0 {
		filter.PartnerIDs = []int64{order.CustomerERPID}
	}
	rows, err := FetchDeliveryLists(ctx, fetcher.client, filter, now, settings.Delivery.Endpoint)
	if err != nil {
		return false, err
	}
	lines := ParseDeliveryLists(rows)
	if len(lines) >= pkg.MaxDeliveryListLines {
		return false, errors.New("delivery verification reached Cloudify's result limit")
	}
	return confirmationDeliveryReady(lines, job.OrderCode, job.CustomerMA, order.CustomerERPID, event.OrderID), nil
}

func confirmationDeliveryReady(lines []DeliveryLine, code, ma string, customerID, sourceListID int64) bool {
	seenSource := false
	latest := make(map[string]DeliveryLine)
	for _, line := range lines {
		if !strings.EqualFold(line.OrderCode, code) {
			continue
		}
		if (customerID > 0 && line.CustomerID > 0 && line.CustomerID != customerID) ||
			((customerID == 0 || line.CustomerID == 0) && line.Customer != ma) {
			continue
		}
		if line.SlipCode == "" {
			return false
		}
		if line.ListID == sourceListID && followUpStatusCode(KindDeliveryStatus, line.ListStatus) == deliveryListCompleted {
			if deliveryLineFailed(line) {
				return false
			}
			seenSource = true
		}
		if before := latest[line.SlipCode]; before.ID < line.ID {
			latest[line.SlipCode] = line
		}
	}
	for _, line := range latest {
		if deliveryLineFailed(line) || (followUpStatusCode(KindDeliveryStatus, line.ListStatus) != deliveryListCompleted &&
			followUpStatusCode(KindDeliveryStatus, line.Status) != "DA_GIAO") {
			return false
		}
	}
	return seenSource
}
