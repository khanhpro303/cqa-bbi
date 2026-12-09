package cloudifyorders

import (
	"context"
	"errors"
	"math"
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
		ready, err := r.verifyDeliveryCompletion(ctx, fetcher, job, event, order, raw, now)
		if err != nil {
			return 0, "", err
		}
		if !ready {
			return 0, "delivery_unverified", nil
		}
	}
	return order.ID, "", nil
}

func (r *FollowUpRunner) verifyDeliveryCompletion(ctx context.Context, fetcher *cloudifyFetcher, job models.CampaignFollowUpDelivery, event models.CloudifyOrderEvent, order Order, raw map[string]any, now time.Time) (bool, error) {
	target, ok := parseExportTarget(raw)
	if !ok || target.from.IsZero() {
		return false, errors.New("Cloudify sales order has no verifiable export lookup date")
	}
	required := orderedFollowUpQuantities(raw)
	if len(required) == 0 {
		return false, errors.New("Cloudify sales order has no verifiable item quantities")
	}
	lookup, cancel := context.WithTimeout(ctx, exportSlipLookupTimeout)
	byOrder, err := syncOrderExportSlips(lookup, nil, fetcher.client, job.TenantID, []exportTarget{target}, now)
	cancel()
	if err != nil {
		return false, err
	}
	slips := byOrder[order.ID]
	if len(slips) == 0 {
		return false, nil
	}

	settings, err := LoadSettings(r.db.WithContext(ctx), job.TenantID)
	if err != nil {
		return false, err
	}
	filter := pkg.DeliveryListFilter{Since: target.from}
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
	proof := confirmedShipmentLines(lines, slips, required, job.CustomerMA, order.CustomerERPID, event)
	if len(proof) == 0 {
		return false, nil
	}
	return r.followUpCompletionObserved(ctx, job, event, proof, order.CustomerERPID)
}

type followUpItem struct {
	sku  string
	unit string
}

func followUpItemKey(sku, unit string) followUpItem {
	return followUpItem{strings.ToUpper(strings.TrimSpace(sku)), strings.ToUpper(strings.TrimSpace(unit))}
}

func orderedFollowUpQuantities(raw map[string]any) map[followUpItem]float64 {
	items, _ := raw["DON_DAT_HANG_CHI_TIET"].([]any)
	quantities := make(map[followUpItem]float64, len(items))
	for _, item := range items {
		line, _ := item.(map[string]any)
		quantity, ok := asFloat(line["SO_LUONG"])
		key := followUpItemKey(customerCode(line["MA_HANG"]), receiptRelationLabel(line["DVT"]))
		if !ok || math.IsNaN(quantity) || math.IsInf(quantity, 0) || quantity < 0 || (quantity > 0 && key.sku == "") {
			return nil
		}
		if quantity > 0 {
			quantities[key] += quantity
		}
	}
	return quantities
}

// confirmedShipmentLines treats a completed manifest as a shipment milestone. Confirming the full order
// requires fresh posted export slips covering its quantities, each with a
// completed manifest and no explicit pending or failed status.
func confirmedShipmentLines(lines []DeliveryLine, slips []ExportSlip, required map[followUpItem]float64, ma string, customerID int64, event models.CloudifyOrderEvent) []DeliveryLine {
	latest := make(map[int64]DeliveryLine)
	for _, line := range lines {
		if line.SlipID <= 0 || !followUpDeliveryCustomerMatches(line, ma, customerID) {
			continue
		}
		if latest[line.SlipID].ID < line.ID {
			latest[line.SlipID] = line
		}
	}

	seenSource := false
	var proof []DeliveryLine
	delivered := make(map[followUpItem]float64)
	counted := make(map[int64]bool)
	for _, slip := range slips {
		if slip.Type != "" && !strings.EqualFold(slip.Type, "BAN_HANG") {
			continue
		}
		if counted[slip.ID] {
			continue
		}
		counted[slip.ID] = true
		if len(completedExportCodes([]ExportSlip{slip})) == 0 {
			return nil
		}
		line, exists := latest[slip.ID]
		if !exists || followUpStatusCode(KindDeliveryStatus, line.ListStatus) != deliveryListCompleted {
			return nil
		}
		// Empty or completed line status can follow the authoritative list;
		// an explicitly pending or failed status overrides it.
		status := followUpStatusCode(KindDeliveryStatus, line.Status)
		if deliveryLineFailed(line) || (status != "" && status != "DA_GIAO" && status != deliveryListCompleted) {
			return nil
		}
		if line.ListID == event.OrderID {
			seenSource = true
		} else if completedAt, ok := followUpCompletionTime(line.ListCompletedAt); ok && completedAt.After(event.CreatedAt) {
			// The watcher may be between polls. Wait for the later manifest's
			// event to replace the old due time and source before sending.
			return nil
		}
		proof = append(proof, line)
		for _, item := range slip.Lines {
			delivered[followUpItemKey(item.SKU, item.Unit)] += item.Quantity
		}
	}
	if !seenSource {
		return nil
	}
	for item, quantity := range required {
		if delivered[item]+1e-9 < quantity {
			return nil
		}
	}
	return proof
}

func followUpCompletionTime(raw string) (time.Time, bool) {
	if completed, ok := ListTime(raw); ok {
		return completed, true
	}
	completed, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(raw), vietnamTime)
	return completed, err == nil
}

// The direct ERP check may see the last shipment before the watcher does, or
// while the campaign still has a backlog. A pending newer completion must win
// over the previous due time regardless of worker order.
func (r *FollowUpRunner) followUpCompletionObserved(ctx context.Context, job models.CampaignFollowUpDelivery, event models.CloudifyOrderEvent, proof []DeliveryLine, customerID int64) (bool, error) {
	lineIDs := make([]int64, 0, len(proof))
	listIDs := make([]int64, 0, len(proof))
	slipIDs := make(map[int64]bool, len(proof))
	for _, line := range proof {
		lineIDs = append(lineIDs, line.ID)
		listIDs = append(listIDs, line.ListID)
		slipIDs[line.SlipID] = true
	}
	query := r.db.WithContext(ctx)
	var watchedLines []models.CloudifyDeliverySnapshot
	if err := query.Where("tenant_id = ? AND line_id IN ?", job.TenantID, lineIDs).Find(&watchedLines).Error; err != nil {
		return false, err
	}
	var watchedLists []models.CloudifyDeliveryListSnapshot
	if err := query.Where("tenant_id = ? AND list_id IN ? AND status = ?", job.TenantID, listIDs, deliveryListCompleted).Find(&watchedLists).Error; err != nil {
		return false, err
	}
	closed := make(map[int64]bool, len(watchedLists))
	for _, list := range watchedLists {
		closed[list.ListID] = true
	}
	byLine := make(map[int64]models.CloudifyDeliverySnapshot, len(watchedLines))
	for _, line := range watchedLines {
		byLine[line.LineID] = line
	}
	for _, line := range proof {
		stored := byLine[line.ID]
		if !closed[line.ListID] || stored.ListID != line.ListID ||
			followUpStatusCode(KindDeliveryStatus, stored.Status) != followUpStatusCode(KindDeliveryStatus, line.Status) {
			return false, nil
		}
	}

	var newer []models.CloudifyOrderEvent
	if err := query.Where("tenant_id = ? AND kind = ? AND created_at > ? AND order_id IN ?",
		job.TenantID, KindDeliveryCompleted, event.CreatedAt, listIDs).
		Find(&newer).Error; err != nil {
		return false, err
	}
	for _, newerEvent := range newer {
		for _, line := range DeliveryEventLines(newerEvent) {
			// The outbox stores the common ERP customer ID once on the event.
			line.CustomerID = newerEvent.CustomerERPID
			if followUpDeliveryCustomerMatches(line, job.CustomerMA, customerID) &&
				(slipIDs[line.SlipID] || strings.EqualFold(line.OrderCode, job.OrderCode)) {
				return false, nil
			}
		}
	}
	return true, nil
}

func followUpDeliveryCustomerMatches(line DeliveryLine, ma string, customerID int64) bool {
	if customerID > 0 && line.CustomerID > 0 {
		return line.CustomerID == customerID
	}
	if line.CustomerMA != "" {
		return line.CustomerMA == ma
	}
	return line.Customer == ma
}
