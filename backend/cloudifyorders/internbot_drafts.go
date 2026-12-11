package cloudifyorders

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var (
	ErrInternbotDraftTargetChanged   = errors.New("Internbot draft target changed")
	ErrInternbotDraftDeliveryUnknown = errors.New("Internbot draft delivery unknown")
	dealerOrderCode                  = regexp.MustCompile(`^(?:DH|ĐH)[A-Z]*[0-9][A-Z0-9-]*$`)
)

type InternbotDraftRecipient struct {
	ChannelID, AccountExternalID, GroupID, ConfigVersion string
	CustomerDelivery                                     bool
	// HidePrices: the customer's group (or, for a supervisor draft, one of
	// the customer's groups this account serves) has an owner. The group
	// then gets the order without prices; the owner gets it privately.
	HidePrices bool
}

// InternbotDraftSender resolves personal Zalo receipt destinations and rechecks
// the account and authorized group immediately before sending each page.
type InternbotDraftSender interface {
	Recipients(ctx context.Context, tenantID, customerCode string, detectedAt time.Time) ([]InternbotDraftRecipient, error)
	SendPage(ctx context.Context, tenantID, customerCode string, detectedAt time.Time, recipient InternbotDraftRecipient, deliveryID, filename string, png []byte, caption string) error
}

type internbotDraftTarget struct {
	Recipient InternbotDraftRecipient
	NextPage  int
	Stopped   string
}

type internbotDraftProgress struct {
	LayoutKey     string
	GroupEventIDs []string
	Targets       []internbotDraftTarget
}

func isDealerOrderDraft(event models.CloudifyOrderEvent) bool {
	return event.Kind == KindCreated && (event.CustomerCode != "" || event.CustomerERPID > 0) && NormalizeStatus(event.Status) != "3" &&
		dealerOrderCode.MatchString(strings.ToUpper(strings.TrimSpace(event.OrderCode)))
}

func deliverInternbotDrafts(ctx context.Context, database *gorm.DB, tenantID string, settings Settings, sender InternbotDraftSender, now time.Time) error {
	events, err := pendingOrderNotices(ctx, database, tenantID, "internbot_draft_status", "internbot_draft_next_attempt_at", now)
	if err != nil {
		return err
	}
	groups, err := stableInternbotProgressGroups(ctx, database, events, now)
	if err != nil {
		return err
	}
	for _, group := range groups {
		if ctx.Err() != nil {
			break
		}
		// A retry may leave a separate group of siblings that are all still waiting.
		if !slices.ContainsFunc(group, func(event models.CloudifyOrderEvent) bool {
			return !approvalNoticeWaiting(event, now)
		}) {
			continue
		}
		if len(group) > 1 && (hasFrozenInternbotProgress(group) || orderProgressGroupReady(ctx, database, group)) {
			event, groupedSettings := aggregateOrderProgress(group, settings)
			groupCtx := withOrderProgressGroup(ctx, group)
			status, advanced, deliveryErr := deliverPersonalDeliveryNotice(groupCtx, database, groupedSettings, sender, event, now)
			err := database.Transaction(func(tx *gorm.DB) error {
				for _, child := range group {
					if err := updateInternbotDeliveryResult(groupCtx, tx, child, status, advanced, deliveryErr, now); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			continue
		}
		for _, event := range group {
			if approvalNoticeWaiting(event, now) {
				continue
			}
			var status string
			var advanced bool
			var deliveryErr error
			if IsDeliveryKind(event.Kind) || IsOrderProgressKind(event.Kind) {
				status, advanced, deliveryErr = deliverPersonalDeliveryNotice(ctx, database, settings, sender, event, now)
			} else {
				status, advanced, deliveryErr = deliverInternbotDraft(ctx, database, settings, sender, event, now)
			}
			if err := updateInternbotDeliveryResult(ctx, database, event, status, advanced, deliveryErr, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func updateInternbotDeliveryResult(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, status string, advanced bool, deliveryErr error, now time.Time) error {
	attempts := event.InternbotDraftAttempts
	var nextAttempt *time.Time
	if deliveryErr != nil {
		if advanced {
			attempts = 0
		} else {
			attempts++
		}
		if attempts >= maxAttempts {
			status = DeliveryFailed
		} else {
			status = DeliveryPending
			next := now.Add(retryDelay(attempts))
			nextAttempt = &next
		}
		log.Printf("[cloudify-orders] personal Zalo receipt %s: %s: %v", event.ID, status, deliveryErr)
	}
	return updateInternbotDraft(ctx, database, event, map[string]any{
		"internbot_draft_status": status, "internbot_draft_attempts": attempts, "internbot_draft_next_attempt_at": nextAttempt,
	})
}

func deliverInternbotDraft(ctx context.Context, database *gorm.DB, settings Settings, sender InternbotDraftSender, event models.CloudifyOrderEvent, now time.Time) (string, bool, error) {
	if now.Sub(event.CreatedAt) > staleAfter || settings.PaymentAccount.IsEmpty() || !isDealerOrderDraft(event) {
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
			if recipient.CustomerDelivery && !customerOrderNoticeEnabled(settings) {
				continue
			}
			if !seen[recipient.GroupID] {
				progress.Targets = append(progress.Targets, internbotDraftTarget{Recipient: recipient})
				seen[recipient.GroupID] = true
			}
		}
		if len(progress.Targets) == 0 {
			return DeliverySkipped, false, nil
		}
	} else if err := json.Unmarshal([]byte(event.InternbotDraftProgress), &progress); err != nil {
		return "", false, fmt.Errorf("read personal Zalo receipt progress: %w", err)
	}
	priced := false
	for _, target := range progress.Targets {
		priced = priced || !target.Recipient.HidePrices
	}
	var pages []receiptPage
	if priced {
		rendered, err := prepareReceipt(ctx, database, event.TenantID, event, ma, settings.PaymentAccount)
		if err != nil {
			return "", false, err
		}
		pages = rendered
		layoutKey := receiptLayoutKey(pages, settings.PaymentAccount) + ":" + ma
		if progress.LayoutKey == "" {
			progress.LayoutKey = layoutKey
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", false, err
			}
		} else if progress.LayoutKey != layoutKey {
			return DeliveryFailed, false, nil
		}
	}
	var advanced, sent, uncertain bool
	var retryErr error
	for i := range progress.Targets {
		target := &progress.Targets[i]
		if target.Recipient.HidePrices {
			ok, err := sendPricelessPersonalOrder(ctx, database, sender, event, ma, target, now)
			advanced = advanced || ok
			if err != nil {
				retryErr = err
				break
			}
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", advanced, err
			}
			sent = sent || target.NextPage > 0
			uncertain = uncertain || target.Stopped == DeliveryFailed
			continue
		}
		for target.Stopped == "" && target.NextPage < len(pages) {
			current, err := LoadSettings(database.WithContext(ctx), event.TenantID)
			if err != nil {
				return "", advanced, err
			}
			if !current.WatchEnabled || current.PaymentAccount != settings.PaymentAccount {
				return DeliverySkipped, advanced, nil
			}
			if target.Recipient.CustomerDelivery && !customerOrderNoticeEnabled(current) {
				target.Stopped = DeliverySkipped
				if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
					return "", advanced, err
				}
				break
			}
			if reason, err := checkReceiptOrderSnapshot(ctx, database, event.TenantID, event); err != nil || reason != "" {
				return DeliverySkipped, advanced, err
			}
			index := target.NextPage
			page := pages[index]
			deliveryID := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", event.ID, target.Recipient.GroupID, index))))
			caption := personalOrderReceiptCaption(event.OrderCode, ma, target.Recipient.CustomerDelivery, index+1, len(pages))
			err = sender.SendPage(ctx, event.TenantID, ma, event.CreatedAt, target.Recipient, deliveryID, page.filename, page.png, caption)
			switch {
			case err == nil:
				target.NextPage++
				advanced = true
			case errors.Is(err, ErrInternbotDraftTargetChanged):
				target.Stopped = DeliverySkipped
			case errors.Is(err, ErrInternbotDraftDeliveryUnknown):
				target.Stopped = DeliveryFailed
			default:
				retryErr = err
			}
			if err != nil && target.Stopped == "" {
				break
			}
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", advanced, err
			}
		}
		sent = sent || target.NextPage == len(pages)
		uncertain = uncertain || target.Stopped == DeliveryFailed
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

// sendPricelessPersonalOrder posts the order without prices to a personal
// Zalo group with an owner, or as a draft of that message to an Internbot
// supervisor group. NextPage 1 marks it sent.
func sendPricelessPersonalOrder(ctx context.Context, database *gorm.DB, sender InternbotDraftSender, event models.CloudifyOrderEvent, ma string, target *internbotDraftTarget, now time.Time) (bool, error) {
	if target.Stopped != "" || target.NextPage > 0 {
		return false, nil
	}
	notices, ok := sender.(PersonalNoticeSender)
	if !ok {
		target.Stopped = DeliverySkipped
		return false, nil
	}
	current, err := LoadSettings(database.WithContext(ctx), event.TenantID)
	if err != nil {
		return false, err
	}
	if !current.WatchEnabled || (target.Recipient.CustomerDelivery && !customerOrderNoticeEnabled(current)) {
		target.Stopped = DeliverySkipped
		return false, nil
	}
	if reason, err := checkReceiptOrderSnapshot(ctx, database, event.TenantID, event); err != nil || reason != "" {
		if err == nil {
			target.Stopped = DeliverySkipped
		}
		return false, err
	}
	text, err := RenderForPricelessGroup(ctx, current, event, now)
	if err != nil {
		return false, err
	}
	if text == "" {
		target.Stopped = DeliverySkipped
		return false, nil
	}
	if !target.Recipient.CustomerDelivery {
		text = fmt.Sprintf("[Internbot] BẢN NHÁP XÁC NHẬN ĐƠN HÀNG · %s · KH %s\nNhóm có chủ nhóm: gửi vào nhóm bản không giá dưới đây; chủ nhóm nhận riêng bản có giá.\n\n%s", event.OrderCode, ma, text)
	}
	deliveryID := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:priceless", event.ID, target.Recipient.GroupID))))
	err = notices.SendNotice(ctx, event.TenantID, ma, event.CreatedAt, target.Recipient, deliveryID, text)
	switch {
	case err == nil:
		target.NextPage = 1
	case errors.Is(err, ErrInternbotDraftTargetChanged):
		target.Stopped = DeliverySkipped
	case errors.Is(err, ErrInternbotDraftDeliveryUnknown):
		target.Stopped = DeliveryFailed
	default:
		return false, err
	}
	return err == nil, nil
}

func customerOrderNoticeEnabled(settings Settings) bool {
	return settings.NotifyEnabled && settings.NotifyKinds[KindCreated]
}

func personalOrderReceiptCaption(orderCode, customerMA string, customerDelivery bool, page, totalPages int) string {
	heading := "[Internbot] BẢN NHÁP XÁC NHẬN ĐƠN HÀNG"
	if customerDelivery {
		heading = "XÁC NHẬN ĐƠN HÀNG"
	}
	caption := fmt.Sprintf("%s · %s · KH %s", heading, orderCode, customerMA)
	if totalPages > 1 {
		caption += fmt.Sprintf(" · Trang %d/%d", page, totalPages)
	}
	return caption
}

func saveInternbotDraftProgress(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, progress internbotDraftProgress) error {
	encoded, err := json.Marshal(progress)
	if err != nil {
		return err
	}
	if group, _ := ctx.Value(orderProgressGroupContextKey{}).([]models.CloudifyOrderEvent); len(group) > 1 {
		ids := make([]string, 0, len(group))
		for _, child := range group {
			ids = append(ids, child.ID)
		}
		updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		return database.WithContext(updateCtx).Model(&models.CloudifyOrderEvent{}).
			Where("tenant_id = ? AND id IN ? AND internbot_draft_status = ?", event.TenantID, ids, DeliveryPending).
			Update("internbot_draft_progress", string(encoded)).Error
	}
	return updateInternbotDraft(ctx, database, event, map[string]any{"internbot_draft_progress": string(encoded)})
}

func updateInternbotDraft(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, fields map[string]any) error {
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return database.WithContext(updateCtx).Model(&models.CloudifyOrderEvent{}).
		Where("tenant_id = ? AND id = ? AND internbot_draft_status = ?", event.TenantID, event.ID, DeliveryPending).
		Updates(fields).Error
}
