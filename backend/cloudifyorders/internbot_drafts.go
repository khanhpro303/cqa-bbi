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
	"github.com/vietbui/chat-quality-agent/realtime"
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
	Recipient   InternbotDraftRecipient
	NextPage    int
	Stopped     string
	SkipReason  string `json:",omitempty"`
	TextOnly    bool   `json:",omitempty"`
	Completed   bool   `json:",omitempty"`
	RetryFailed bool   `json:",omitempty"`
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
	updated := false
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
		if len(group) > 1 && (hasFrozenInternbotProgress(group) || orderNoticeGroupReady(ctx, database, group)) {
			event, groupedSettings := aggregateOrderProgress(group, settings)
			groupCtx := withOrderProgressGroup(ctx, group)
			status, reason, advanced, deliveryErr := deliverPersonalDeliveryNotice(groupCtx, database, groupedSettings, sender, event, now)
			err := database.Transaction(func(tx *gorm.DB) error {
				for _, child := range group {
					if err := updateInternbotDeliveryResult(groupCtx, tx, child, status, reason, advanced, deliveryErr, now); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			updated = true
			continue
		}
		for _, event := range group {
			if approvalNoticeWaiting(event, now) {
				continue
			}
			var status, reason string
			var advanced bool
			var deliveryErr error
			if event.Kind == KindCreated {
				status, reason, advanced, deliveryErr = deliverInternbotDraft(ctx, database, settings, sender, event, now)
			} else {
				status, reason, advanced, deliveryErr = deliverPersonalDeliveryNotice(ctx, database, settings, sender, event, now)
			}
			if err := updateInternbotDeliveryResult(ctx, database, event, status, reason, advanced, deliveryErr, now); err != nil {
				return err
			}
			updated = true
		}
	}
	if updated {
		realtime.Publish(ctx, tenantID, realtime.EventCloudifyOrdersUpdated)
	}
	return nil
}

func updateInternbotDeliveryResult(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, status, reason string, advanced bool, deliveryErr error, now time.Time) error {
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
	if status != DeliverySkipped {
		reason = ""
	}
	return updateInternbotDraft(ctx, database, event, map[string]any{
		"internbot_draft_status": status, "internbot_draft_attempts": attempts, "internbot_draft_next_attempt_at": nextAttempt,
		"internbot_draft_skip_reason": reason,
	})
}

func deliverInternbotDraft(ctx context.Context, database *gorm.DB, settings Settings, sender InternbotDraftSender, event models.CloudifyOrderEvent, now time.Time) (status, reason string, advanced bool, err error) {
	if !settings.WatchEnabled {
		return DeliverySkipped, "watch_off", false, nil
	}
	if now.Sub(event.CreatedAt) > staleAfter {
		return DeliverySkipped, "stale", false, nil
	}
	customerReason := customerNoticeSkipReason(settings, event, now)
	if customerReason == "" && createdByChatbot(ctx, database, event.TenantID, event.OrderCode) {
		customerReason = "chatbot_order"
	}
	customerEnabled := customerReason == ""
	draftEnabled := !settings.PaymentAccount.IsEmpty() && isDealerOrderDraft(event)
	if !customerEnabled && !draftEnabled && event.InternbotDraftProgress == "" {
		return DeliverySkipped, customerReason, false, nil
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
		type recipientKey struct {
			groupID string
			skipped bool
		}
		seen := map[recipientKey]bool{}
		usesReceipt := customerNoticeUsesReceipt(settings, event)
		for _, recipient := range recipients {
			if !recipient.CustomerDelivery && !draftEnabled {
				continue
			}
			skipCustomer := recipient.CustomerDelivery && !customerEnabled
			// A history-only target must not consume the dedup key of an eligible send.
			key := recipientKey{groupID: recipient.GroupID, skipped: skipCustomer}
			if seen[key] {
				continue
			}
			seen[key] = true
			target := internbotDraftTarget{Recipient: recipient, TextOnly: recipient.CustomerDelivery && !usesReceipt}
			if skipCustomer {
				target.Stopped, target.SkipReason = DeliverySkipped, customerReason
			}
			progress.Targets = append(progress.Targets, target)
		}
		if len(progress.Targets) == 0 {
			return DeliverySkipped, "no_personal_recipient", false, nil
		}
		if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
			return "", "", false, err
		}
	} else if err := json.Unmarshal([]byte(event.InternbotDraftProgress), &progress); err != nil {
		return "", "", false, fmt.Errorf("read personal Zalo receipt progress: %w", err)
	}
	needsReceipt := false
	updatedTargets := false
	for i := range progress.Targets {
		target := &progress.Targets[i]
		if target.Stopped != "" || target.Completed {
			continue
		}
		usesImage := !target.Recipient.HidePrices && !target.TextOnly
		if !usesImage && target.NextPage > 0 {
			target.Completed = true
			updatedTargets = true
			continue
		}
		switch {
		case target.Recipient.CustomerDelivery && !customerEnabled:
			target.SkipReason = customerReason
		case usesImage && settings.PaymentAccount.IsEmpty():
			target.SkipReason = "receipt_config_changed"
		case !target.Recipient.CustomerDelivery && !draftEnabled:
			target.SkipReason = "draft_unavailable"
		default:
			needsReceipt = needsReceipt || usesImage
			continue
		}
		target.Stopped = DeliverySkipped
		updatedTargets = true
	}
	if updatedTargets {
		if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
			return "", "", false, err
		}
	}
	var pages []receiptPage
	if needsReceipt {
		rendered, err := prepareReceipt(ctx, database, event.TenantID, event, ma, settings.PaymentAccount)
		if err != nil {
			return "", "", false, err
		}
		pages = rendered
		layoutKey := receiptLayoutKey(pages, settings.PaymentAccount) + ":" + ma
		if progress.LayoutKey == "" {
			progress.LayoutKey = layoutKey
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", "", false, err
			}
		} else if progress.LayoutKey != layoutKey {
			return DeliveryFailed, "", false, nil
		}
	}
	var sent, uncertain bool
	var retryErr error
	for i := range progress.Targets {
		target := &progress.Targets[i]
		if target.Completed || target.Stopped != "" {
			sent = sent || target.Completed
			uncertain = uncertain || target.Stopped == DeliveryFailed
			continue
		}
		if target.Recipient.HidePrices || target.TextOnly {
			ok, err := sendPersonalOrderText(ctx, database, sender, event, ma, target, now)
			advanced = advanced || ok
			if err != nil {
				retryErr = err
			}
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", "", advanced, err
			}
			sent = sent || target.NextPage > 0
			uncertain = uncertain || target.Stopped == DeliveryFailed
			continue
		}
		for target.Stopped == "" && target.NextPage < len(pages) {
			current, err := LoadSettings(database.WithContext(ctx), event.TenantID)
			if err != nil {
				return "", "", advanced, err
			}
			if !current.WatchEnabled {
				return DeliverySkipped, "watch_off", advanced, nil
			}
			if current.PaymentAccount != settings.PaymentAccount {
				return DeliverySkipped, "receipt_config_changed", advanced, nil
			}
			if reason := customerNoticeSkipReason(current, event, now); target.Recipient.CustomerDelivery && reason != "" {
				target.Stopped, target.SkipReason = DeliverySkipped, reason
				if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
					return "", "", advanced, err
				}
				break
			}
			if reason, err := checkReceiptOrderSnapshot(ctx, database, event.TenantID, event); err != nil || reason != "" {
				return DeliverySkipped, reason, advanced, err
			}
			index := target.NextPage
			page := pages[index]
			deliveryID := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", event.ID, target.Recipient.GroupID, index))))
			caption := personalOrderReceiptCaption(event.OrderCode, ma, target.Recipient.CustomerDelivery, index+1, len(pages))
			err = sender.SendPage(ctx, event.TenantID, ma, event.CreatedAt, target.Recipient, deliveryID, page.filename, page.png, caption)
			switch {
			case err == nil:
				target.NextPage++
				target.Completed = target.NextPage == len(pages)
				advanced = true
				if target.Completed {
					if err := trackPersonalOrderNotice(ctx, database, event, ma, target.Recipient, time.Now()); err != nil {
						log.Printf("[cloudify-orders] could not track personal Zalo receipt %s: %v", event.ID, err)
					}
				}
			case errors.Is(err, ErrInternbotDraftTargetChanged):
				target.Stopped, target.SkipReason = DeliverySkipped, "personal_target_changed"
			case errors.Is(err, ErrInternbotDraftDeliveryUnknown):
				target.Stopped = DeliveryFailed
			default:
				target.RetryFailed = true
				retryErr = err
			}
			if err := saveInternbotDraftProgress(ctx, database, event, progress); err != nil {
				return "", "", advanced, err
			}
			if err != nil {
				break
			}
		}
		sent = sent || (len(pages) > 0 && target.NextPage == len(pages))
		uncertain = uncertain || target.Stopped == DeliveryFailed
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

// sendPersonalOrderText handles the common text fallback and the price-free
// notice for groups with an owner. NextPage 1 marks the notice sent.
func sendPersonalOrderText(ctx context.Context, database *gorm.DB, sender InternbotDraftSender, event models.CloudifyOrderEvent, ma string, target *internbotDraftTarget, now time.Time) (bool, error) {
	if target.Stopped != "" || target.NextPage > 0 {
		return false, nil
	}
	notices, ok := sender.(PersonalNoticeSender)
	if !ok {
		target.Stopped, target.SkipReason = DeliverySkipped, "personal_notice_unavailable"
		return false, nil
	}
	current, err := LoadSettings(database.WithContext(ctx), event.TenantID)
	if err != nil {
		return false, err
	}
	if !current.WatchEnabled {
		target.Stopped, target.SkipReason = DeliverySkipped, "watch_off"
		return false, nil
	}
	if reason := customerNoticeSkipReason(current, event, now); target.Recipient.CustomerDelivery && reason != "" {
		target.Stopped, target.SkipReason = DeliverySkipped, reason
		return false, nil
	}
	if reason, err := checkReceiptOrderSnapshot(ctx, database, event.TenantID, event); err != nil || reason != "" {
		if err == nil {
			target.Stopped, target.SkipReason = DeliverySkipped, reason
		}
		return false, err
	}
	text, err := renderCustomerGroupNotice(ctx, current, event, now, target.Recipient.HidePrices)
	if err != nil {
		return false, err
	}
	if text == "" {
		target.Stopped, target.SkipReason = DeliverySkipped, "empty_template"
		return false, nil
	}
	if !target.Recipient.CustomerDelivery {
		text = fmt.Sprintf("[Internbot] BẢN NHÁP XÁC NHẬN ĐƠN HÀNG · %s · KH %s\nNhóm có chủ nhóm: gửi vào nhóm bản không giá dưới đây; chủ nhóm nhận riêng bản có giá.\n\n%s", event.OrderCode, ma, text)
	}
	format := "text"
	if target.Recipient.HidePrices {
		format = "priceless" // Preserve the delivery ID for already queued notices.
	}
	deliveryID := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%s", event.ID, target.Recipient.GroupID, format))))
	err = notices.SendNotice(ctx, event.TenantID, ma, event.CreatedAt, target.Recipient, deliveryID, text)
	switch {
	case err == nil:
		target.NextPage = 1
		target.Completed = true
		if err := trackPersonalOrderNotice(ctx, database, event, ma, target.Recipient, time.Now()); err != nil {
			log.Printf("[cloudify-orders] could not track personal Zalo notice %s: %v", event.ID, err)
		}
	case errors.Is(err, ErrInternbotDraftTargetChanged):
		target.Stopped, target.SkipReason = DeliverySkipped, "personal_target_changed"
	case errors.Is(err, ErrInternbotDraftDeliveryUnknown):
		target.Stopped = DeliveryFailed
	default:
		target.RetryFailed = true
		return false, err
	}
	return err == nil, nil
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
