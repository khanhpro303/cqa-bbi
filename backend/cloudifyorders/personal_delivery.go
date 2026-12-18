package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// PersonalNoticeSender sends a text notice through personal Zalo: to a
// customer group served by a Chatbot-mode account, or as a draft to an
// Internbot supervisor group. The delivery id makes each send happen once.
type PersonalNoticeSender interface {
	SendNotice(ctx context.Context, tenantID, customerCode string, detectedAt time.Time, recipient InternbotDraftRecipient, deliveryID, text string) error
}

// deliverPersonalDeliveryNotice uses the same settings as OA for customer
// notices. Internbot makes supervisor drafts for order and delivery milestones.
func deliverPersonalDeliveryNotice(ctx context.Context, database *gorm.DB, settings Settings, sender InternbotDraftSender, event models.CloudifyOrderEvent, now time.Time) (status, reason string, advanced bool, err error) {
	notices, ok := sender.(PersonalNoticeSender)
	if !ok {
		return DeliverySkipped, "personal_notice_unavailable", false, nil
	}
	if reason := customerNoticeSkipReason(settings, event, now); reason != "" {
		return DeliverySkipped, reason, false, nil
	}
	if reason, err := carrierPickupSkipReason(ctx, database, event, now); err != nil || reason != "" {
		return DeliverySkipped, reason, false, err
	}
	if needsCurrentOrderSnapshot(event.Kind) {
		skip, err := checkOrderNoticeSnapshot(ctx, database, event.TenantID, event)
		if err != nil || skip != "" {
			return DeliverySkipped, skip, false, err
		}
	}
	ma, err := exactOrderCustomerMA(ctx, database, event)
	if err != nil || ma == "" {
		return DeliverySkipped, "missing_exact_customer_ma", false, err
	}
	var progress internbotDraftProgress
	if event.InternbotDraftProgress == "" {
		recipients, err := sender.Recipients(ctx, event.TenantID, ma, event.CreatedAt)
		if err != nil {
			return "", "", false, err
		}
		seen := map[string]bool{}
		for _, recipient := range recipients {
			// Generic order changes are customer notifications. Existing
			// supervisor drafts still cover milestones and the delivery list.
			if !recipient.CustomerDelivery && (event.Kind == KindStatusChanged || event.Kind == KindUpdated) {
				continue
			}
			if !seen[recipient.GroupID] {
				progress.Targets = append(progress.Targets, internbotDraftTarget{Recipient: recipient})
				seen[recipient.GroupID] = true
			}
		}
		if len(progress.Targets) == 0 {
			return DeliverySkipped, "no_personal_recipient", false, nil
		}
		if group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent); len(group) > 1 {
			for _, child := range group {
				progress.GroupEventIDs = append(progress.GroupEventIDs, child.ID)
			}
		}
		if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
			return "", "", false, err
		}
	} else if err := json.Unmarshal([]byte(event.InternbotDraftProgress), &progress); err != nil {
		return "", "", false, fmt.Errorf("read personal Zalo delivery notice progress: %w", err)
	}
	if len(progress.GroupEventIDs) == 0 {
		if group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent); len(group) > 1 {
			for _, child := range group {
				progress.GroupEventIDs = append(progress.GroupEventIDs, child.ID)
			}
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", "", false, err
			}
		}
	}
	var sent, uncertain bool
	var retryErr error
	for i := range progress.Targets {
		target := &progress.Targets[i]
		if target.Stopped != "" || target.NextPage > 0 {
			sent = sent || target.NextPage > 0
			uncertain = uncertain || target.Stopped == DeliveryFailed
			continue
		}
		current, err := LoadSettings(database.WithContext(ctx), event.TenantID)
		if err != nil {
			return "", "", advanced, err
		}
		if reason := customerNoticeSkipReason(current, event, now); reason != "" {
			return DeliverySkipped, reason, advanced, nil
		}
		if needsCurrentOrderSnapshot(event.Kind) {
			skip, err := checkOrderNoticeSnapshot(ctx, database, event.TenantID, event)
			if err != nil {
				return "", "", advanced, err
			}
			if skip != "" {
				return DeliverySkipped, skip, advanced, nil
			}
		}
		noticeEvent := event
		var heading string
		if !target.Recipient.CustomerDelivery {
			var subject string
			noticeEvent.OrderCode, subject = personalApprovalDraftOrder(ctx, event)
			heading = personalDeliveryDraftHeading(event, ma, subject)
		}
		body, err := renderCustomerGroupNotice(ctx, current, noticeEvent, now, target.Recipient.HidePrices)
		if err != nil {
			return "", "", advanced, err
		}
		if body == "" {
			target.Stopped, target.SkipReason = DeliverySkipped, "empty_template"
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", "", advanced, err
			}
			continue
		}
		if noticeEvent.OrderCode == event.OrderCode {
			body = appendOrderGroupCodes(ctx, body)
		}
		if heading != "" {
			body = heading + "\n" + body
		}
		if event.Kind == KindDeliveryCarrier {
			if reason, err := carrierPickupSkipReason(ctx, database, event, now); err != nil {
				return "", "", advanced, err
			} else if reason != "" {
				if sent {
					return DeliverySent, reason, advanced, nil
				}
				return DeliverySkipped, reason, advanced, nil
			}
		}
		deliveryID := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:notice", event.ID, target.Recipient.GroupID))))
		err = notices.SendNotice(ctx, event.TenantID, ma, event.CreatedAt, target.Recipient, deliveryID, body)
		switch {
		case err == nil:
			target.NextPage = 1
			target.Completed = true
			advanced, sent = true, true
		case errors.Is(err, ErrInternbotDraftTargetChanged):
			target.Stopped, target.SkipReason = DeliverySkipped, "personal_target_changed"
		case errors.Is(err, ErrInternbotDraftDeliveryUnknown):
			target.Stopped = DeliveryFailed
			uncertain = true
		default:
			target.RetryFailed = true
			retryErr = err
		}
		if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
			return "", "", advanced, err
		}
	}
	switch {
	case retryErr != nil:
		return "", "", advanced, retryErr
	case uncertain:
		return DeliveryFailed, "", advanced, nil
	case sent:
		return DeliverySent, "", advanced, nil
	default:
		return DeliverySkipped, "", advanced, nil
	}
}

// personalApprovalDraftOrder labels the orders that actually entered picking.
func personalApprovalDraftOrder(ctx context.Context, event models.CloudifyOrderEvent) (code, subject string) {
	if event.Kind != KindOrderApproved {
		return event.OrderCode, ""
	}
	group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent)
	if len(group) == 0 {
		group = []models.CloudifyOrderEvent{event}
	}
	children, includesParent := orderProgressChildCodes(group)
	if len(children) == 0 {
		return event.OrderCode, ""
	}
	codes := strings.Join(children, ", ")
	subject = "ĐƠN CON " + codes
	if includesParent {
		return event.OrderCode, "ĐƠN CHA " + event.OrderCode + " · " + subject
	}
	return codes, subject
}

func personalDeliveryDraftHeading(event models.CloudifyOrderEvent, customerMA, orderSubject string) string {
	label := "BÁO GIAO HÀNG"
	switch event.Kind {
	case KindOrderApproved:
		label = "BÁO ĐƠN BẮT ĐẦU SOẠN"
	case KindOrderPacked:
		label = "BÁO HOÀN TẤT ĐÓNG GÓI"
	case KindDeliveryCompleted:
		label = "BÁO ĐÃ GIAO HÀNG"
	case KindDeliveryCarrier:
		label = "BÁO GIAO QUA ĐƠN VỊ VẬN CHUYỂN"
	}
	heading := "[Internbot] BẢN NHÁP " + label
	if orderSubject != "" {
		heading += " · " + orderSubject
	}
	heading += " · KH " + customerMA
	if event.DeliveryListCode != "" {
		heading += " · " + event.DeliveryListCode
	}
	return heading
}
