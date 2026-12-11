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

// deliverPersonalDeliveryNotice tells a customer on personal Zalo about an
// order or delivery milestone with the same text, switches and recipients as
// the OA notice. Internbot accounts get the text as a draft for staff.
func deliverPersonalDeliveryNotice(ctx context.Context, database *gorm.DB, settings Settings, sender InternbotDraftSender, event models.CloudifyOrderEvent, now time.Time) (string, bool, error) {
	notices, ok := sender.(PersonalNoticeSender)
	if !ok || now.Sub(event.CreatedAt) > staleAfter || !personalNoticeEnabled(settings, event.Kind) {
		return DeliverySkipped, false, nil
	}
	if IsOrderProgressKind(event.Kind) {
		skip, err := checkOrderProgressGroupSnapshot(ctx, database, event.TenantID, event)
		if err != nil || skip != "" {
			return DeliverySkipped, false, err
		}
	}
	if strings.TrimSpace(settings.Templates[event.Kind]) == "" {
		return DeliverySkipped, false, nil
	}
	ma, err := exactOrderCustomerMA(ctx, database, event)
	if err != nil || ma == "" {
		return DeliverySkipped, false, err
	}
	var progress internbotDraftProgress
	if event.InternbotDraftProgress == "" {
		recipients, err := sender.Recipients(ctx, event.TenantID, ma, event.CreatedAt)
		if err != nil {
			return "", false, err
		}
		seen := map[string]bool{}
		for _, recipient := range recipients {
			if !seen[recipient.GroupID] {
				progress.Targets = append(progress.Targets, internbotDraftTarget{Recipient: recipient})
				seen[recipient.GroupID] = true
			}
		}
		if len(progress.Targets) == 0 {
			return DeliverySkipped, false, nil
		}
		if group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent); len(group) > 1 {
			for _, child := range group {
				progress.GroupEventIDs = append(progress.GroupEventIDs, child.ID)
			}
		}
		if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
			return "", false, err
		}
	} else if err := json.Unmarshal([]byte(event.InternbotDraftProgress), &progress); err != nil {
		return "", false, fmt.Errorf("read personal Zalo delivery notice progress: %w", err)
	}
	if len(progress.GroupEventIDs) == 0 {
		if group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent); len(group) > 1 {
			for _, child := range group {
				progress.GroupEventIDs = append(progress.GroupEventIDs, child.ID)
			}
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", false, err
			}
		}
	}
	var advanced, sent, uncertain bool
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
			return "", advanced, err
		}
		if !personalNoticeEnabled(current, event.Kind) {
			return DeliverySkipped, advanced, nil
		}
		if IsOrderProgressKind(event.Kind) {
			skip, err := checkOrderProgressGroupSnapshot(ctx, database, event.TenantID, event)
			if err != nil {
				return "", advanced, err
			}
			if skip != "" {
				return DeliverySkipped, advanced, nil
			}
		}
		noticeEvent := event
		var heading string
		if !target.Recipient.CustomerDelivery {
			var subject string
			noticeEvent.OrderCode, subject = personalApprovalDraftOrder(ctx, event)
			heading = personalDeliveryDraftHeading(event, ma, subject)
		}
		var body string
		if target.Recipient.HidePrices {
			// The amount the shipper collects stays out of a group with an owner.
			body, err = RenderForPricelessGroup(ctx, current, noticeEvent, now)
		} else {
			body, err = settings.renderNotice(ctx, noticeEvent, now)
		}
		if err != nil {
			return "", advanced, err
		}
		if body == "" {
			return DeliverySkipped, advanced, nil
		}
		if noticeEvent.OrderCode == event.OrderCode {
			body = appendOrderGroupCodes(ctx, body)
		}
		if heading != "" {
			body = heading + "\n" + body
		}
		deliveryID := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:notice", event.ID, target.Recipient.GroupID))))
		err = notices.SendNotice(ctx, event.TenantID, ma, event.CreatedAt, target.Recipient, deliveryID, body)
		switch {
		case err == nil:
			target.NextPage = 1
			advanced, sent = true, true
		case errors.Is(err, ErrInternbotDraftTargetChanged):
			target.Stopped = DeliverySkipped
		case errors.Is(err, ErrInternbotDraftDeliveryUnknown):
			target.Stopped = DeliveryFailed
			uncertain = true
		default:
			retryErr = err
		}
		if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
			return "", advanced, err
		}
		if retryErr != nil {
			break
		}
	}
	switch {
	case retryErr != nil:
		return "", advanced, retryErr
	case uncertain:
		return DeliveryFailed, advanced, nil
	case sent:
		return DeliverySent, advanced, nil
	default:
		return DeliverySkipped, advanced, nil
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

func personalNoticeEnabled(settings Settings, kind string) bool {
	if IsDeliveryKind(kind) {
		return settings.Delivery.WatchEnabled && settings.Notifies(kind)
	}
	return IsOrderProgressKind(kind) && settings.WatchEnabled && settings.Notifies(kind)
}
