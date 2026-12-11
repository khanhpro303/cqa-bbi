package cloudifyorders

import (
	"context"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const approvalNoticeWait = time.Minute

// A sibling that cannot use the grouped notice must wait for its own deadline.
func approvalNoticeWaiting(event models.CloudifyOrderEvent, now time.Time) bool {
	if event.Kind != KindOrderApproved || now.Sub(event.CreatedAt) > staleAfter {
		return false
	}
	observedAt := event.CreatedAt
	if event.ApprovalConfirmedAt != nil {
		observedAt = *event.ApprovalConfirmedAt
	}
	return now.Before(observedAt.Add(approvalNoticeWait))
}

// pendingOrderNotices holds a new approval until it can start a family notice.
// Once a family is due, it also loads siblings still inside their own wait,
// including siblings beyond the normal batch limit.
func pendingOrderNotices(ctx context.Context, database *gorm.DB, tenantID, statusColumn, retryColumn string, now time.Time) ([]models.CloudifyOrderEvent, error) {
	cutoff := now.Add(-approvalNoticeWait)
	freshSince := now.Add(-staleAfter)
	pending := database.WithContext(ctx).Model(&models.CloudifyOrderEvent{}).
		Where("tenant_id = ? AND "+statusColumn+" = ?", tenantID, DeliveryPending).
		Where("("+retryColumn+" IS NULL OR "+retryColumn+" <= ?)", now).
		Session(&gorm.Session{})

	// Keep packing behind an approval that is still collecting for this order.
	waitingApproval := database.Model(&models.CloudifyOrderEvent{}).Table("cloudify_order_events AS approval").Select("1").
		Where("approval.tenant_id = cloudify_order_events.tenant_id AND approval.order_id = cloudify_order_events.order_id").
		Where("approval.kind = ? AND approval."+statusColumn+" = ?", KindOrderApproved, DeliveryPending).
		Where("approval.created_at >= ? AND COALESCE(approval.approval_confirmed_at, approval.created_at) > ?", freshSince, cutoff)

	var events []models.CloudifyOrderEvent
	if err := pending.
		Where("(kind <> ? OR COALESCE(approval_confirmed_at, created_at) <= ? OR created_at < ?)", KindOrderApproved, cutoff, freshSince).
		Where("(kind <> ? OR NOT EXISTS (?))", KindOrderPacked, waitingApproval).
		Order("created_at ASC").Order(milestoneDeliveryOrder).Order("id ASC").
		Limit(deliveryBatch).Find(&events).Error; err != nil {
		return nil, err
	}

	families := make(map[string]map[string]bool)
	seen := make(map[string]bool, len(events))
	var filters []string
	var codes []any
	for _, event := range events {
		seen[event.ID] = true
		parent, _, valid := SplitOrderCode(event.OrderCode)
		if !valid || event.Kind != KindOrderApproved || event.CreatedAt.Before(freshSince) {
			continue
		}
		if families[parent] == nil {
			families[parent] = make(map[string]bool)
			filters = append(filters, "(UPPER(TRIM(order_code)) = ? OR UPPER(TRIM(order_code)) LIKE ?)")
			codes = append(codes, parent, parent+"-%")
		}
		families[parent][orderProgressCustomerKey(event)] = true
	}
	if len(filters) == 0 {
		return events, nil
	}

	var siblings []models.CloudifyOrderEvent
	if err := pending.Where("kind = ? AND created_at >= ? AND COALESCE(approval_confirmed_at, created_at) <= ?", KindOrderApproved, freshSince, now).
		Where("("+strings.Join(filters, " OR ")+")", codes...).
		Order("created_at ASC").Order("id ASC").Find(&siblings).Error; err != nil {
		return nil, err
	}
	for _, sibling := range siblings {
		parent, _, valid := SplitOrderCode(sibling.OrderCode)
		if valid && !seen[sibling.ID] && families[parent][orderProgressCustomerKey(sibling)] {
			events = append(events, sibling)
		}
	}
	return events, nil
}
