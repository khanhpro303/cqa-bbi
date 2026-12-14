package cloudifyorders

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

type orderProgressGroupContextKey struct{}

func orderProgressEventGroups(events []models.CloudifyOrderEvent, now time.Time, includeStatusChanges bool) [][]models.CloudifyOrderEvent {
	groups := make([][]models.CloudifyOrderEvent, 0, len(events))
	indexes := make(map[string]int)
	for _, event := range events {
		parent, _, family := SplitOrderCode(event.OrderCode)
		groupable := IsOrderProgressKind(event.Kind) || includeStatusChanges && event.Kind == KindStatusChanged
		if !family || !groupable || now.Sub(event.CreatedAt) > staleAfter {
			groups = append(groups, []models.CloudifyOrderEvent{event})
			continue
		}
		key := event.Kind + "\x00" + strings.ToUpper(parent) + "\x00" + orderProgressCustomerKey(event)
		if event.Kind == KindStatusChanged {
			key += "\x00" + NormalizeStatus(event.PrevStatus) + "\x00" + NormalizeStatus(event.Status)
		}
		if index, ok := indexes[key]; ok {
			groups[index] = append(groups[index], event)
			continue
		}
		indexes[key] = len(groups)
		groups = append(groups, []models.CloudifyOrderEvent{event})
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		sort.SliceStable(group, func(i, j int) bool {
			_, left, _ := SplitOrderCode(group[i].OrderCode)
			_, right, _ := SplitOrderCode(group[j].OrderCode)
			return left < right
		})
	}
	return groups
}

func stableInternbotProgressGroups(ctx context.Context, database *gorm.DB, events []models.CloudifyOrderEvent, now time.Time) ([][]models.CloudifyOrderEvent, error) {
	queue := orderProgressEventGroups(events, now, true)
	groups := make([][]models.CloudifyOrderEvent, 0, len(queue))
	seen := make(map[string]bool, len(events))
	for len(queue) > 0 {
		group := queue[0]
		queue = queue[1:]
		remaining := group[:0]
		for _, event := range group {
			if !seen[event.ID] {
				remaining = append(remaining, event)
			}
		}
		if len(remaining) == 0 {
			continue
		}
		var frozenIDs []string
		isolated := -1
		for i, event := range remaining {
			if event.InternbotDraftProgress == "" {
				continue
			}
			var progress internbotDraftProgress
			if err := json.Unmarshal([]byte(event.InternbotDraftProgress), &progress); err != nil {
				isolated = i
				break
			}
			if len(progress.GroupEventIDs) > 1 {
				frozenIDs = progress.GroupEventIDs
				break
			}
			// A checkpoint created for one standalone event cannot be reused by
			// siblings that became due later.
			isolated = i
			break
		}
		if isolated >= 0 {
			event := remaining[isolated]
			groups = append(groups, []models.CloudifyOrderEvent{event})
			seen[event.ID] = true
			extras := append(remaining[:isolated:isolated], remaining[isolated+1:]...)
			queue = append(orderProgressEventGroups(extras, now, true), queue...)
			continue
		}
		if len(frozenIDs) == 0 {
			groups = append(groups, remaining)
			for _, event := range remaining {
				seen[event.ID] = true
			}
			continue
		}
		var frozen []models.CloudifyOrderEvent
		if err := database.WithContext(ctx).
			Where("tenant_id = ? AND id IN ? AND internbot_draft_status = ?", remaining[0].TenantID, frozenIDs, DeliveryPending).
			Find(&frozen).Error; err != nil {
			return nil, err
		}
		if len(frozen) != len(frozenIDs) {
			// A prior version may have checkpointed only part of a group. Do not
			// replay a differently shaped notice or block the tenant's queue.
			if err := database.WithContext(ctx).Model(&models.CloudifyOrderEvent{}).
				Where("tenant_id = ? AND id IN ? AND internbot_draft_status = ?", remaining[0].TenantID, frozenIDs, DeliveryPending).
				Updates(map[string]any{"internbot_draft_status": DeliverySkipped, "internbot_draft_skip_reason": "incomplete_notice_group", "internbot_draft_next_attempt_at": nil}).Error; err != nil {
				return nil, err
			}
			for _, id := range frozenIDs {
				seen[id] = true
			}
			var extras []models.CloudifyOrderEvent
			for _, event := range remaining {
				if !seen[event.ID] {
					extras = append(extras, event)
				}
			}
			queue = append(orderProgressEventGroups(extras, now, true), queue...)
			continue
		}
		// Preserve the original lead event ID used by the gateway's idempotency
		// key, even when multiple transitions share the same order code.
		byID := make(map[string]models.CloudifyOrderEvent, len(frozen))
		for _, event := range frozen {
			byID[event.ID] = event
		}
		for i, id := range frozenIDs {
			frozen[i] = byID[id]
			seen[id] = true
		}
		groups = append(groups, frozen)
		var extras []models.CloudifyOrderEvent
		for _, event := range remaining {
			if !seen[event.ID] {
				extras = append(extras, event)
			}
		}
		queue = append(orderProgressEventGroups(extras, now, true), queue...)
	}
	return groups, nil
}

func orderProgressCustomerKey(event models.CloudifyOrderEvent) string {
	if event.CustomerERPID > 0 {
		return "id:" + strconv.FormatInt(event.CustomerERPID, 10)
	}
	if event.CustomerERPLabel != "" {
		return "ma:" + event.CustomerERPLabel
	}
	return "code:" + strings.ToUpper(strings.TrimSpace(event.CustomerCode))
}

func orderNoticeGroupReady(ctx context.Context, database *gorm.DB, group []models.CloudifyOrderEvent) bool {
	for _, event := range group {
		if skip, err := checkOrderNoticeCurrentSnapshot(ctx, database, event.TenantID, event); err != nil || skip != "" {
			return false
		}
	}
	return true
}

func hasFrozenInternbotProgress(group []models.CloudifyOrderEvent) bool {
	for _, event := range group {
		if event.InternbotDraftProgress == "" {
			continue
		}
		var progress internbotDraftProgress
		if json.Unmarshal([]byte(event.InternbotDraftProgress), &progress) == nil && len(progress.GroupEventIDs) > 1 {
			return true
		}
	}
	return false
}

func withOrderProgressGroup(ctx context.Context, group []models.CloudifyOrderEvent) context.Context {
	return context.WithValue(ctx, orderProgressGroupContextKey{}, group)
}

func checkOrderNoticeSnapshot(ctx context.Context, database *gorm.DB, tenantID string, event models.CloudifyOrderEvent) (string, error) {
	group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent)
	if len(group) == 0 {
		return checkOrderNoticeCurrentSnapshot(ctx, database, tenantID, event)
	}
	for _, child := range group {
		skip, err := checkOrderNoticeCurrentSnapshot(ctx, database, tenantID, child)
		if err != nil || skip != "" {
			return skip, err
		}
	}
	return "", nil
}

func aggregateOrderProgress(group []models.CloudifyOrderEvent, settings Settings) (models.CloudifyOrderEvent, Settings) {
	event := group[0]
	parent, _, _ := SplitOrderCode(event.OrderCode)
	event.OrderCode = parent
	event.Total = 0
	event.ExportSlipCodes = ""
	var slips []string
	seenCodes := make(map[string]bool)
	seenSlips := make(map[string]bool)
	for _, child := range group {
		// A combined notice uses the latest approval and the largest route allowance.
		if settings.DeliveryGeography.eventExtraDays(child) > settings.DeliveryGeography.eventExtraDays(event) {
			event.DeliveryProvinceCode, event.DeliveryProvinceSource = child.DeliveryProvinceCode, child.DeliveryProvinceSource
		}
		code := strings.ToUpper(strings.TrimSpace(child.OrderCode))
		if !seenCodes[code] {
			seenCodes[code] = true
			event.Total += child.Total
		}
		if child.CreatedAt.Before(event.CreatedAt) {
			event.CreatedAt = child.CreatedAt
		}
		approvedAt := child.ApprovalConfirmedAt
		if event.Kind == KindOrderApproved && approvedAt == nil {
			observedAt := child.CreatedAt
			approvedAt = &observedAt
		}
		if approvedAt != nil && (event.ApprovalConfirmedAt == nil || approvedAt.After(*event.ApprovalConfirmedAt)) {
			latestApproval := *approvedAt
			event.ApprovalConfirmedAt = &latestApproval
		}
		for _, slip := range strings.Split(child.ExportSlipCodes, ",") {
			slip = strings.TrimSpace(slip)
			if slip != "" && !seenSlips[slip] {
				seenSlips[slip] = true
				slips = append(slips, slip)
			}
		}
	}
	event.ExportSlipCodes = strings.Join(slips, ", ")
	return event, settings
}

func appendOrderGroupCodes(ctx context.Context, text string) string {
	group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent)
	if len(group) < 2 || strings.TrimSpace(text) == "" {
		return text
	}
	codes, _ := orderProgressChildCodes(group)
	if len(codes) == 0 {
		return text
	}
	return strings.TrimSpace(text) + "\nCác đơn con: " + strings.Join(codes, ", ")
}

func orderProgressChildCodes(group []models.CloudifyOrderEvent) ([]string, bool) {
	seen := make(map[string]bool)
	var codes []string
	var includesParent bool
	for _, event := range group {
		code := strings.ToUpper(strings.TrimSpace(event.OrderCode))
		_, suffix, ok := SplitOrderCode(code)
		if !ok {
			continue
		}
		if suffix == 0 {
			includesParent = true
		} else if !seen[code] {
			seen[code] = true
			codes = append(codes, code)
		}
	}
	return codes, includesParent
}
