package cloudifyorders

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Delivery statuses.
const (
	DeliveryPending = "pending"
	DeliverySent    = "sent"
	DeliverySkipped = "skipped"
	DeliveryFailed  = "failed"
)

const (
	maxAttempts = 5
	// staleAfter: an event that could not be delivered for this long (for
	// example during an outage) is skipped rather than sent late.
	staleAfter    = 2 * time.Hour
	deliveryBatch = 20
)

// Recipient is one Zalo group (GMF) that serves the order's customer code.
type Recipient struct {
	GroupID   string
	ChannelID string
	Name      string
	// HidePrices: the group has an owner, so it gets the order without
	// prices (RenderForPricelessGroup) and the owner gets it privately.
	HidePrices  bool
	zaloGroupID string
	customerMA  string
}

// Sender finds who to tell about an order and sends the message.
type Sender interface {
	Recipients(tenantID, customerCode string) ([]Recipient, error)
	Send(ctx context.Context, tenantID string, to Recipient, text string) error
}

type receiptSender interface {
	SendReceiptPages(ctx context.Context, tenantID string, to Recipient, pages []receiptPage) error
}

type trackedOrderSender interface {
	sendTrackedText(ctx context.Context, tenantID string, to Recipient, text string) (zaloGroupID, messageID string, err error)
	openTrackedReceipt(ctx context.Context, tenantID string, to Recipient) (string, sendReceiptImage, error)
}

// ZaloGroupSender messages the customer's linked Zalo group through the OA
// channel the group belongs to (the same path CRM campaign alerts use).
type ZaloGroupSender struct{ DB *gorm.DB }

func (s ZaloGroupSender) Recipients(tenantID, customerCode string) ([]Recipient, error) {
	code := strings.TrimSpace(customerCode)
	if code == "" {
		return nil, nil
	}
	var groups []models.CRMGroup
	oaChannels := s.DB.Model(&models.Channel{}).Select("id").Where("tenant_id = ? AND channel_type = ?", tenantID, "zalo_oa")
	err := OrderCustomerGroups(s.DB, tenantID, code).Where("channel_id IN (?)", oaChannels).Find(&groups).Error
	if err != nil {
		return nil, err
	}
	out := make([]Recipient, 0, len(groups))
	for _, g := range groups {
		hidePrices := crmowners.ChatHidesPrices(context.Background(), s.DB, tenantID, g.ChannelID, g.ZaloGroupID)
		out = append(out, Recipient{GroupID: g.ID, ChannelID: g.ChannelID, Name: g.Name, HidePrices: hidePrices, zaloGroupID: g.ZaloGroupID, customerMA: code})
	}
	return out, nil
}

func (s ZaloGroupSender) Send(ctx context.Context, tenantID string, to Recipient, text string) error {
	notifier, err := s.trackedNotifier(ctx, tenantID, to)
	if err != nil {
		return err
	}
	return notifier.Send(ctx, "", text)
}

type receiptPage struct {
	png      []byte
	filename string
	itemEnd  int
}

func (s ZaloGroupSender) SendReceiptPages(ctx context.Context, tenantID string, to Recipient, pages []receiptPage) error {
	_, sendImage, err := s.openTrackedReceipt(ctx, tenantID, to)
	if err != nil {
		return err
	}
	for _, page := range pages {
		if _, err := sendImage(ctx, page.png, page.filename); err != nil {
			return err
		}
	}
	return nil
}

// DeliverPending sends (or skips) the tenant's pending events, oldest first.
// It returns how many events it finished.
func DeliverPending(ctx context.Context, database *gorm.DB, tenantID string, settings Settings, sender Sender, now time.Time) (int, error) {
	events, err := pendingOrderNotices(ctx, database, tenantID, "delivery_status", "next_attempt_at", now)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, group := range orderProgressEventGroups(events, now, true) {
		if ctx.Err() != nil {
			break
		}
		ready := len(group) > 1
		if ready {
			ready = orderNoticeGroupReady(ctx, database, group)
		}
		if ready {
			event, groupedSettings := aggregateOrderProgress(group, settings)
			groupCtx := withOrderProgressGroup(ctx, group)
			status, note := deliverOne(groupCtx, database, tenantID, event, groupedSettings, sender, now)
			err := database.Transaction(func(tx *gorm.DB) error {
				for _, child := range group {
					if _, err := updateDeliveryEvent(groupCtx, tx, tenantID, child, status, note, now); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return done, err
			}
			if status != DeliveryPending {
				done += len(group)
			}
			continue
		}
		for _, event := range group {
			if approvalNoticeWaiting(event, now) {
				continue
			}
			var status, note string
			if event.Kind == KindCreated && settings.NotifyEnabled && settings.NotifyKinds[event.Kind] && createdByChatbot(ctx, database, tenantID, event.OrderCode) {
				// The customer ordered in the chat and already got the bot's
				// closing message; a second "order created" notice is noise.
				status, note = DeliverySkipped, "chatbot_order"
			} else {
				status, note = deliverOne(ctx, database, tenantID, event, settings, sender, now)
			}
			finished, err := updateDeliveryEvent(ctx, database, tenantID, event, status, note, now)
			if err != nil {
				return done, err
			}
			if finished {
				done++
			}
		}
	}
	return done, nil
}

func updateDeliveryEvent(ctx context.Context, database *gorm.DB, tenantID string, event models.CloudifyOrderEvent, status, note string, now time.Time) (bool, error) {
	updates := map[string]any{"delivery_status": status, "delivery_note": truncate(note, 250), "attempts": event.Attempts + 1}
	if status == DeliverySent {
		updates["delivered_at"] = now
	}
	if status == DeliveryPending {
		updates["next_attempt_at"] = now.Add(retryDelay(event.Attempts + 1))
	}
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	err := database.WithContext(updateCtx).Model(&models.CloudifyOrderEvent{}).
		Where("tenant_id = ? AND id = ? AND delivery_status = ?", tenantID, event.ID, DeliveryPending).
		Updates(updates).Error
	return status != DeliveryPending, err
}

func deliverOne(ctx context.Context, database *gorm.DB, tenantID string, event models.CloudifyOrderEvent, settings Settings, sender Sender, now time.Time) (string, string) {
	if reason := customerNoticeSkipReason(settings, event, now); reason != "" {
		return DeliverySkipped, reason
	}
	if reason, err := carrierPickupSkipReason(ctx, database, event, now); err != nil {
		return retryOrFail(event, "carrier pickup: "+err.Error())
	} else if reason != "" {
		return DeliverySkipped, reason
	}
	if needsCurrentOrderSnapshot(event.Kind) {
		skip, err := checkOrderNoticeSnapshot(ctx, database, tenantID, event)
		if err != nil {
			return retryOrFail(event, "order snapshot: "+err.Error())
		}
		if skip != "" {
			return DeliverySkipped, skip
		}
	}
	ma, err := exactOrderCustomerMA(ctx, database, event)
	if err != nil {
		return retryOrFail(event, "customer MA: "+err.Error())
	}
	if ma == "" {
		return DeliverySkipped, "missing_exact_customer_ma"
	}
	recipients, err := sender.Recipients(tenantID, ma)
	if err != nil {
		return retryOrFail(event, "recipients: "+err.Error())
	}
	if len(recipients) == 0 {
		return DeliverySkipped, "no_zalo_group"
	}
	var send func(Recipient) error
	tracked, track := sender.(trackedOrderSender)
	track = track && event.Kind == KindCreated && event.OrderID > 0 && event.OrderCode != ""
	isReceipt := customerNoticeUsesReceipt(settings, event)
	priced, priceless := false, false
	for _, to := range recipients {
		priced = priced || !to.HidePrices
		priceless = priceless || to.HidePrices
	}
	var pricelessText string
	if priceless {
		pricelessText, err = renderCustomerGroupNotice(ctx, settings, event, now, true)
		if err != nil {
			return retryOrFail(event, err.Error())
		}
		pricelessText = appendOrderGroupCodes(ctx, pricelessText)
	}
	// Groups with an owner get the order without prices; the owner gets the
	// priced one privately (owner notices).
	sendPriceless := func(to Recipient) error {
		if pricelessText == "" {
			return errors.New("empty priceless template")
		}
		if !track {
			return sender.Send(ctx, tenantID, to, pricelessText)
		}
		return sendOrderConfirmation(ctx, database, event, ma, to, func(current models.CloudifyOrderConfirmation, _ recordReceiptPage) (string, string, error) {
			if current.ReceiptDelivery != nil {
				return "", "", errors.New("receipt delivery started before the group got an owner")
			}
			return tracked.sendTrackedText(ctx, tenantID, to, pricelessText)
		})
	}
	if !priced {
		send = func(Recipient) error { return errors.New("no priced recipient") }
	} else if isReceipt {
		imageSender, ok := sender.(receiptSender)
		if !ok {
			return retryOrFail(event, "image sender unavailable")
		}
		pages, err := prepareReceipt(ctx, database, tenantID, event, ma, settings.PaymentAccount)
		if err != nil {
			return retryOrFail(event, "receipt image: "+err.Error())
		}
		skip, err := checkReceiptDelivery(ctx, database, tenantID, event, settings.PaymentAccount)
		if err != nil {
			return retryOrFail(event, "receipt image: "+err.Error())
		}
		if skip != "" {
			return DeliverySkipped, skip
		}
		send = func(to Recipient) error { return imageSender.SendReceiptPages(ctx, tenantID, to, pages) }
		if track {
			send = func(to Recipient) error {
				return sendReceiptConfirmation(ctx, database, event, ma, to, tracked, pages, settings.PaymentAccount)
			}
		}
	} else {
		text, err := renderCustomerGroupNotice(ctx, settings, event, now, false)
		if err != nil {
			return retryOrFail(event, err.Error())
		}
		if text == "" {
			return DeliverySkipped, "empty_template"
		}
		text = appendOrderGroupCodes(ctx, text)
		send = func(to Recipient) error { return sender.Send(ctx, tenantID, to, text) }
		if track {
			send = func(to Recipient) error {
				return sendOrderConfirmation(ctx, database, event, ma, to, func(current models.CloudifyOrderConfirmation, _ recordReceiptPage) (string, string, error) {
					if current.ReceiptDelivery != nil {
						return "", "", errors.New("payment settings changed during receipt delivery")
					}
					return tracked.sendTrackedText(ctx, tenantID, to, text)
				})
			}
		}
	}
	sent, failures := 0, []string{}
	for _, to := range recipients {
		if event.Kind == KindDeliveryCarrier {
			reason, err := carrierPickupSkipReason(ctx, database, event, now)
			switch {
			case err != nil && sent == 0:
				return retryOrFail(event, "carrier pickup: "+err.Error())
			case err != nil:
				return DeliverySent, fmt.Sprintf("sent to %d; carrier pickup recheck failed: %v", sent, err)
			case reason != "" && sent == 0:
				return DeliverySkipped, reason
			case reason != "":
				return DeliverySent, fmt.Sprintf("sent to %d; %s", sent, reason)
			}
		}
		deliver := send
		if to.HidePrices {
			deliver = sendPriceless
		}
		if err := deliver(to); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", to.Name, err))
			continue
		}
		sent++
	}
	switch {
	case sent > 0 && len(failures) == 0:
		return DeliverySent, fmt.Sprintf("sent to %d group(s)", sent)
	case sent > 0 && track && isReceipt:
		return retryOrFail(event, strings.Join(failures, "; "))
	case sent > 0:
		// Some groups got it; retrying would message them twice.
		return DeliverySent, fmt.Sprintf("sent to %d, failed %d: %s", sent, len(failures), strings.Join(failures, "; "))
	default:
		return retryOrFail(event, strings.Join(failures, "; "))
	}
}

func customerNoticeSkipReason(settings Settings, event models.CloudifyOrderEvent, now time.Time) string {
	watching, notifying := settings.WatchEnabled, settings.NotifyEnabled
	if IsDeliveryKind(event.Kind) {
		watching, notifying = settings.Delivery.WatchEnabled, settings.Delivery.NotifyEnabled
	}
	switch {
	case !watching:
		return "watch_off"
	case !notifying:
		return "notify_off"
	case !settings.Notifies(event.Kind):
		return "kind_off"
	case now.Sub(event.CreatedAt) > staleAfter:
		return "stale"
	default:
		return ""
	}
}

func customerNoticeUsesReceipt(settings Settings, event models.CloudifyOrderEvent) bool {
	return event.Kind == KindCreated && event.ReceiptData != "" && !settings.PaymentAccount.IsEmpty()
}

func renderCustomerGroupNotice(ctx context.Context, settings Settings, event models.CloudifyOrderEvent, now time.Time, hidePrices bool) (string, error) {
	if hidePrices {
		return RenderForPricelessGroup(ctx, settings, event, now)
	}
	return settings.renderNotice(ctx, event, now)
}

func needsCurrentOrderSnapshot(kind string) bool {
	return IsOrderProgressKind(kind) || kind == KindStatusChanged || kind == KindUpdated
}

// checkOrderNoticeCurrentSnapshot protects customer and order identity for
// queued changes. A cancellation is a valid generic status transition.
func checkOrderNoticeCurrentSnapshot(ctx context.Context, database *gorm.DB, tenantID string, event models.CloudifyOrderEvent) (string, error) {
	var current models.CloudifyOrderSnapshot
	if err := database.WithContext(ctx).
		Select("order_code", "customer_code", "customer_erp_label", "customer_erp_id", "status", "approval_status").
		Where("tenant_id = ? AND order_id = ?", tenantID, event.OrderID).Take(&current).Error; err != nil {
		return "", errors.New("cannot recheck the latest Cloudify order snapshot")
	}
	if !MatchesConfirmationCustomer(models.CloudifyOrderConfirmation{
		CustomerCode: event.CustomerCode, CustomerMA: event.CustomerERPLabel, CustomerERPID: event.CustomerERPID,
	}, current.CustomerCode, current.CustomerERPLabel, current.CustomerERPID) {
		return "order_customer_changed", nil
	}
	if current.OrderCode != event.OrderCode {
		return "order_code_changed", nil
	}
	if IsOrderProgressKind(event.Kind) && NormalizeStatus(current.Status) == "3" {
		return "order_cancelled", nil
	}
	if event.Kind == KindOrderApproved && current.ApprovalStatus != approvalApproved {
		return "order_approval_changed", nil
	}
	return "", nil
}

// retryDelay backs off 30s, 1m, 2m, 4m between attempts.
func retryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	return (30 * time.Second) << (attempts - 1)
}

func retryOrFail(event models.CloudifyOrderEvent, note string) (string, string) {
	if event.Attempts+1 >= maxAttempts {
		return DeliveryFailed, note
	}
	return DeliveryPending, note
}

// createdByChatbot reports whether the order was written by a confirmed
// chatbot order draft (orderactions: kind "create", status "done").
func createdByChatbot(ctx context.Context, database *gorm.DB, tenantID, code string) bool {
	if strings.TrimSpace(code) == "" {
		return false
	}
	var count int64
	if err := database.WithContext(ctx).Model(&models.OrderAction{}).
		Where("tenant_id = ? AND kind = ? AND status = ? AND order_code = ?", tenantID, "create", "done", code).
		Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}
