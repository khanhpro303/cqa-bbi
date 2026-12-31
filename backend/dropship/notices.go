package dropship

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func queueNotice(tx *gorm.DB, shipmentID, kind string) error {
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DropshipNotice{
		ID: uuid.NewString(), ShipmentID: shipmentID, Kind: kind, State: "queued", NextAttempt: time.Now(),
	}).Error
}

func lockedShipment(tx *gorm.DB, tenant, id string) (models.DropshipShipment, error) {
	var row models.DropshipShipment
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, errMissing
	}
	return row, err
}

func reserveDocument(tx *gorm.DB, row models.DropshipShipment, kind, reference string) error {
	doc := models.DropshipDocument{TenantID: row.TenantID, ShipmentID: row.ID, Kind: kind, Reference: strings.ToUpper(reference)}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&doc)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errReference
	}
	return nil
}

// hasNoticeGroup: notices go to the shipment's customer group. A shipment
// with no group is tracked as usual and tells no one.
func hasNoticeGroup(row models.DropshipShipment) bool {
	return strings.TrimSpace(row.CRMGroupID) != ""
}

// checkBinding confirms the recipient independently of channel reachability.
// Debt notices require the chat to serve exactly the shipment's customer.
func checkBinding(database *gorm.DB, row models.DropshipShipment, debt bool) error {
	var group models.CRMGroup
	err := database.Select("channel_id", "zalo_group_id", "customer_code").
		Where("tenant_id = ? AND id = ?", row.TenantID, row.CRMGroupID).Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errGroup
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(group.ChannelID) == "" || strings.TrimSpace(group.ZaloGroupID) == "" ||
		row.ZaloGroupID != group.ZaloGroupID || row.ChannelID != group.ChannelID {
		return errGroup
	}
	var linked []string
	if err := database.Model(&models.CRMGroupCustomerCode{}).
		Where("tenant_id = ? AND group_id = ?", row.TenantID, row.CRMGroupID).Pluck("customer_code", &linked).Error; err != nil {
		return err
	}
	codes := uniqueCodes(append(linked, group.CustomerCode))
	if !slices.Contains(codes, row.CustomerCode) || debt && len(codes) != 1 {
		return errGroup
	}
	return nil
}

// noticeTarget finds the surface that reaches the shipment's group.
func noticeTarget(database *gorm.DB, row models.DropshipShipment, job models.DropshipNotice) (NoticeTarget, GroupSurface, error) {
	var channel models.Channel
	if err := database.Select("id", "channel_type").Where("tenant_id = ? AND id = ? AND is_active = ?", row.TenantID, row.ChannelID, true).
		Take(&channel).Error; err != nil {
		return NoticeTarget{}, nil, err
	}
	surface, ok := groupSurface(channel.ChannelType)
	if !ok {
		return NoticeTarget{}, nil, errGroup
	}
	id := sha256.Sum256([]byte("cqa-dropship-notice-v1\x00" + job.ID))
	return NoticeTarget{
		TenantID: row.TenantID, ChannelID: row.ChannelID, CRMGroupID: row.CRMGroupID, ZaloGroupID: row.ZaloGroupID,
		CustomerCode: row.CustomerCode, Priced: strings.HasPrefix(job.Kind, "debt_"), DeliveryID: hex.EncodeToString(id[:]), At: time.Now(),
	}, surface, nil
}

// senderName is how notices name the shop: the company name in Settings.
func senderName(database *gorm.DB, tenant string) string {
	var row models.Tenant
	if err := database.Select("name").Where("id = ?", tenant).Take(&row).Error; err == nil {
		if name := strings.TrimSpace(row.Name); name != "" {
			return name
		}
	}
	return "Shop"
}

// RunNotices drains durable jobs. A send with an ambiguous outcome is surfaced
// for reconciliation. It is never automatically sent a second time.
func (s *Service) RunNotices(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.drainNotices(ctx); err != nil && ctx.Err() == nil {
			log.Print("[dropship] notification pass failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) drainNotices(ctx context.Context) error {
	var jobs []models.DropshipNotice
	// A process may have died after sending and before storing the response.
	if err := s.DB.WithContext(ctx).Where("state = ? AND updated_at < ?", "sending", time.Now().Add(-5*time.Minute)).
		Limit(30).Find(&jobs).Error; err != nil {
		return err
	}
	for _, job := range jobs {
		if err := s.finishNotice(ctx, job, "", false); err != nil {
			return err
		}
	}
	jobs = nil
	if err := s.DB.WithContext(ctx).Where("state = ? AND next_attempt <= ? AND kind NOT IN ?", "queued", time.Now(), []string{pickupNotice, autoIdentityJob}).
		Order("next_attempt, id").Limit(30).Find(&jobs).Error; err != nil {
		return err
	}
	for _, job := range jobs {
		jobCtx, cancel := context.WithTimeout(ctx, noticeTimeout)
		err := s.sendNotice(jobCtx, job)
		cancel()
		if err != nil {
			log.Printf("[dropship] could not advance notice %s", job.ID)
		}
	}
	if err := s.drainPickups(ctx); err != nil {
		return err
	}
	return s.drainAutoIdentity(ctx)
}

// TB3.2 hand-overs read the order from Cloudify, which may be slow or down.
// They run after the group notices, within a time budget per pass, so they
// never hold tracking or debt notices back.
const (
	pickupPassBudget = 15 * time.Second
	pickupJobTimeout = 10 * time.Second
)

func (s *Service) drainPickups(ctx context.Context) error {
	var jobs []models.DropshipNotice
	if err := s.DB.WithContext(ctx).Where("state = ? AND next_attempt <= ? AND kind = ?", "queued", time.Now(), pickupNotice).
		Order("next_attempt, id").Limit(30).Find(&jobs).Error; err != nil {
		return err
	}
	deadline := time.Now().Add(pickupPassBudget)
	for _, job := range jobs {
		left := time.Until(deadline)
		if left <= 0 {
			break // the rest wait for the next pass
		}
		jobCtx, cancel := context.WithTimeout(ctx, min(left, pickupJobTimeout))
		err := s.sendNotice(jobCtx, job)
		cancel()
		if err != nil {
			log.Printf("[dropship] could not advance notice %s", job.ID)
		}
	}
	return nil
}

func (s *Service) sendNotice(ctx context.Context, job models.DropshipNotice) error {
	database := s.DB.WithContext(ctx)
	var row models.DropshipShipment
	if err := database.Where("id = ?", job.ShipmentID).Take(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		// The parcel is gone (merged into its CQA booking): nothing to send.
		return database.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
	} else if err != nil {
		return err
	}
	if job.Kind == pickupNotice {
		return s.handOverPickup(ctx, job, row)
	}
	debtNotice := strings.HasPrefix(job.Kind, "debt_")
	var settings AccountingSettings
	if debtNotice {
		var err error
		settings, err = s.AccountingSettings(ctx, row.TenantID)
		if err != nil || !settings.Enabled {
			// Accounting notices resume from this queued job when the company
			// enables accounting again. Delay it so other companies' notices can
			// use the batch, while shipment tracking remains independent.
			return errors.Join(err, s.delayNotice(database, job))
		}
	}
	if row.Sandbox || debtNotice && (row.FeeReview || row.PaymentRef != nil || row.DebtState != "qr_queued") {
		return database.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
	}
	if !hasNoticeGroup(row) {
		if debtNotice {
			return s.holdDebtNotice(database, row, job, "qr_recipient_review")
		}
		return database.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
	}
	if err := checkBinding(database, row, debtNotice); err != nil {
		if debtNotice && errors.Is(err, errGroup) {
			return s.holdDebtNotice(database, row, job, "qr_recipient_review")
		}
		return s.unreachableNotice(database, row, job)
	}
	// Money never goes to a group whose owner gets prices privately. Check
	// before asking the surface, which refuses such a send and would only
	// make the notice wait.
	if debtNotice && crmowners.ChatHidesPrices(ctx, database, row.TenantID, row.ChannelID, row.ZaloGroupID) {
		return s.holdDebtNotice(database, row, job, "qr_recipient_review")
	}
	target, surface, err := noticeTarget(database, row, job)
	if err != nil || surface.Ready(ctx, target) != nil {
		return s.unreachableNotice(database, row, job)
	}
	if job.UnreachableSince != nil {
		if err := database.Model(&job).Update("unreachable_since", nil).Error; err != nil {
			return err
		}
	}
	shop := senderName(database, row.TenantID)

	var account cloudifyorders.PaymentAccount
	if debtNotice {
		var expense models.DropshipVoucherJob
		if err := database.Where("shipment_id = ? AND kind = ? AND phase = ?", row.ID, "expense", phaseDone).
			Take(&expense).Error; err != nil {
			return s.delayNotice(database, job)
		}
		account, err = paymentAccount(database, row.TenantID)
		if err != nil || strings.TrimSpace(account.AccountNo) != expense.BankAccount || strings.TrimSpace(account.BankBIN) != expense.BankBIN {
			return s.holdDebtNotice(database, row, job, "qr_recipient_review")
		}
		matches, err := s.verifyNoticeExpense(ctx, row, expense)
		if err != nil {
			return s.delayNotice(database, job)
		}
		if !matches {
			return s.holdDebtNotice(database, row, job, "qr_debt_changed")
		}
	}
	amountMemo := "SHIP" + strings.ToUpper(strings.ReplaceAll(row.ID, "-", "")[:20])
	orderReference := shipmentOrderLabel(row)
	debtText := fmt.Sprintf(
		"%s vừa ghi nhận %d ₫ phí giao hàng chi hộ cho đại lý %s, vận đơn %s (đơn %s). Vui lòng thanh toán đúng %d ₫ ngay bằng VietQR gửi kèm. Nội dung chuyển khoản %s.",
		shop, row.DebtAmount, row.CustomerCode, displayCode(row), orderReference, row.DebtAmount, amountMemo)
	// The QR image follows the text it belongs to, so only the text asks.
	if job.Kind == "debt_text" && !job.StaffApproved {
		held, ok := s.askGuard(ctx, row, debtText)
		// The check had time of its own, so storing its outcome and sending do
		// not run out of theirs.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), noticeTimeout)
		defer cancel()
		database = s.DB.WithContext(ctx)
		if !ok {
			if err := s.holdDebtNotice(database, row, job, heldDebtState); err != nil {
				return err
			}
			s.warnHeld(ctx, row, held)
			return nil
		}
	}
	var image bytes.Buffer
	switch job.Kind {
	case "debt_image":
		qr, _, err := cloudifyorders.VietQRImage(ctx, account, row.DebtAmount, amountMemo)
		if err != nil || png.Encode(&image, qr) != nil {
			return s.delayNotice(database, job)
		}
	case "debt_text", "tracking":
	default:
		if statusNotice(job.Kind) == "" {
			return database.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
		}
	}

	claimed := false
	if err := database.Transaction(func(tx *gorm.DB) error {
		current, err := lockedShipment(tx, row.TenantID, row.ID)
		if err != nil {
			return err
		}
		if debtNotice {
			if current.DebtState != "qr_queued" || current.PaymentRef != nil {
				return tx.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
			}
			unchanged, err := accountingUnchangedLocked(ctx, tx, current.TenantID, settings)
			if err != nil {
				return err
			}
			if !unchanged {
				return s.delayNotice(tx, job)
			}
		}
		if err := checkBinding(tx, current, debtNotice); err != nil {
			if debtNotice && errors.Is(err, errGroup) {
				return markDebtNoticeHeld(tx, current, job, "qr_recipient_review")
			}
			return s.unreachableNotice(tx, current, job)
		}
		if debtNotice && crmowners.ChatHidesPrices(ctx, tx, current.TenantID, current.ChannelID, current.ZaloGroupID) {
			return markDebtNoticeHeld(tx, current, job, "qr_recipient_review")
		}
		currentTarget, currentSurface, err := noticeTarget(tx, current, job)
		if err != nil {
			return s.unreachableNotice(tx, current, job)
		}
		result := tx.Model(&job).Where("state = ? AND next_attempt <= ?", "queued", time.Now()).Update("state", "sending")
		claimed = result.RowsAffected == 1
		if claimed {
			target, surface = currentTarget, currentSurface
		}
		return result.Error
	}); err != nil || !claimed {
		return err
	}

	var messageID string
	switch job.Kind {
	case "tracking":
		if row.Origin == carrierOrigin {
			messageID, err = surface.SendText(ctx, target, fmt.Sprintf(
				"%s đã liên kết vận đơn %s qua %s với nhóm để theo dõi hành trình.", shop, displayCode(row), shipmentCarrierName(row)))
		} else {
			messageID, err = surface.SendText(ctx, target, fmt.Sprintf(
				"%s đã tạo vận đơn %s qua %s cho đơn %s. %s thanh toán phí vận chuyển với hãng. Khách lẻ không cần trả tiền khi nhận hàng.",
				shop, displayCode(row), shipmentCarrierName(row), orderReference, shop))
		}
	case "debt_text":
		messageID, err = surface.SendText(ctx, target, debtText)
	case "debt_image":
		messageID, err = surface.SendImage(ctx, target, image.Bytes(), "vietqr-"+amountMemo+".png",
			fmt.Sprintf("VietQR %d ₫, nội dung %s", row.DebtAmount, amountMemo))
	default:
		messageID, err = surface.SendText(ctx, target, fmt.Sprintf(
			"Vận đơn %s qua %s (đơn %s) %s.", displayCode(row), shipmentCarrierName(row), orderReference, statusNotice(job.Kind)))
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.finishNotice(recordCtx, job, messageID, err == nil && messageID != "")
}

// heldDebtState: what staff taught the AI speaks against asking this dealer for
// the fee now. An admin can still send it (RefreshAccounting) or record the
// payment.
const heldDebtState = "qr_held"

const (
	// noticeTimeout bounds one group notice, guardBudget the AI check in it.
	noticeTimeout = 35 * time.Second
	guardBudget   = 20 * time.Second
)

// askGuard asks the action guard (engine.CheckAction) before CQA asks a dealer
// for a shipping fee. ok: the notice may go.
func (s *Service) askGuard(ctx context.Context, row models.DropshipShipment, text string) (engine.HeldAction, bool) {
	check := engine.ActionCheck{
		TenantID: row.TenantID, Kind: engine.ActionDropshipFee, Label: displayCode(row), RefID: row.ID, ChannelID: row.ChannelID,
		CRMGroupID: row.CRMGroupID, ZaloGroupID: row.ZaloGroupID, CustomerCodes: []string{row.CustomerCode}, At: time.Now(), Text: text,
	}
	guardCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), guardBudget)
	defer cancel()
	decision := engine.CheckAction(guardCtx, check)
	return engine.HeldAction{Check: check, Decision: decision}, !decision.Hold
}

// warnHeld tells staff on Zalo about the notice the guard held.
func (s *Service) warnHeld(ctx context.Context, row models.DropshipShipment, held engine.HeldAction) {
	warnCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	var channel models.Channel
	if err := s.DB.WithContext(warnCtx).Where("tenant_id = ? AND id = ?", row.TenantID, row.ChannelID).Take(&channel).Error; err != nil {
		log.Printf("[dropship] fee notice of shipment %s held by the AI; staff not warned: %v", row.ID, err)
		return
	}
	engine.NotifyActionsHeld(warnCtx, channel, []engine.HeldAction{held})
}

func (s *Service) holdDebtNotice(database *gorm.DB, row models.DropshipShipment, job models.DropshipNotice, state string) error {
	return database.Transaction(func(tx *gorm.DB) error {
		current, err := lockedShipment(tx, row.TenantID, row.ID)
		if err != nil {
			return err
		}
		return markDebtNoticeHeld(tx, current, job, state)
	})
}

func markDebtNoticeHeld(tx *gorm.DB, row models.DropshipShipment, job models.DropshipNotice, state string) error {
	result := tx.Model(&job).Where("state = ?", "queued").Update("state", "skipped")
	if result.Error != nil || result.RowsAffected != 1 || row.DebtState != "qr_queued" {
		return result.Error
	}
	return tx.Model(&row).Update("debt_state", state).Error
}

func (s *Service) delayNotice(tx *gorm.DB, job models.DropshipNotice) error {
	return tx.Model(&job).Where("state = ?", "queued").Update("next_attempt", time.Now().Add(time.Minute)).Error
}

// noticePatience is how long a notice waits for its group to become
// reachable (a surface switched off, a chat not yet approved, a group moved).
const noticePatience = 24 * time.Hour

// unreachableNotice: the group cannot take the notice now. It is tried again
// less and less often, and once the group has been unreachable for
// noticePatience a status notice is dropped (it is stale) while a debt
// notice goes to staff review.
func (s *Service) unreachableNotice(database *gorm.DB, row models.DropshipShipment, job models.DropshipNotice) error {
	if job.UnreachableSince == nil {
		now := time.Now()
		return database.Model(&job).Where("state = ?", "queued").
			Updates(map[string]any{"unreachable_since": now, "next_attempt": now.Add(time.Minute)}).Error
	}
	waited := time.Since(*job.UnreachableSince)
	if waited > noticePatience {
		if strings.HasPrefix(job.Kind, "debt_") {
			return s.holdDebtNotice(database, row, job, "qr_recipient_review")
		}
		return database.Transaction(func(tx *gorm.DB) error {
			result := tx.Model(&job).Where("state = ?", "queued").Update("state", "skipped")
			if result.Error != nil || result.RowsAffected != 1 || job.Kind != "tracking" {
				return result.Error
			}
			// The shipment shows its tracking notice was given up.
			return tx.Model(&models.DropshipShipment{}).Where("id = ? AND tracking_notice = ?", row.ID, "queued").
				UpdateColumn("tracking_notice", "skipped").Error
		})
	}
	delay := min(max(waited/12, time.Minute), 30*time.Minute)
	return database.Model(&job).Where("state = ?", "queued").Update("next_attempt", time.Now().Add(delay)).Error
}

func (s *Service) finishNotice(ctx context.Context, job models.DropshipNotice, messageID string, ok bool) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		state := "unconfirmed"
		if ok {
			state = "sent"
		}
		// Keep lock order consistent with payment and send admission.
		var shipment models.DropshipShipment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", job.ShipmentID).Take(&shipment).Error; err != nil {
			return err
		}
		result := tx.Model(&job).Where("state = ?", "sending").Updates(map[string]any{"state": state, "message_id": messageID})
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		switch {
		case job.Kind == "tracking":
			return tx.Model(&shipment).Update("tracking_notice", state).Error
		case job.Kind == "debt_text" && ok:
			return queueNotice(tx, job.ShipmentID, "debt_image")
		case strings.HasPrefix(job.Kind, "debt_"):
			return tx.Model(&shipment).Where("debt_state = ?", "qr_queued").Update("debt_state", "qr_"+state).Error
		}
		return nil
	})
}

// shipmentCarrierName is the carrier people know the parcel by: the brand
// moving it, also when an aggregator (Goship) booked it.
func shipmentCarrierName(row models.DropshipShipment) string {
	return brandName(shipmentCarrier(row))
}

func statusNotice(kind string) string {
	switch kind {
	case "delivery_started":
		return "đang giao"
	case "delivery_done":
		return "đã giao thành công"
	case "delivery_cancel":
		return "đã hủy"
	case "delivery_return":
		return "đã hoàn hàng"
	}
	return ""
}
