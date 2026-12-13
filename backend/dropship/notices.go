package dropship

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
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

func checkBinding(database *gorm.DB, row models.DropshipShipment) error {
	group, err := resolveGroup(database, row.TenantID, row.CRMGroupID, row.CustomerCode, row.Origin != carrierOrigin || row.BillShipping)
	if err != nil {
		return err
	}
	if row.ZaloGroupID != group.ZaloGroupID || row.ChannelID != group.ChannelID {
		return errGroup
	}
	return nil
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
	if err := s.DB.WithContext(ctx).Where("state = ? AND next_attempt <= ?", "queued", time.Now()).
		Order("next_attempt, id").Limit(30).Find(&jobs).Error; err != nil {
		return err
	}
	for _, job := range jobs {
		jobCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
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
	if err := database.Where("id = ?", job.ShipmentID).Take(&row).Error; err != nil {
		return err
	}
	if !TenantEnabled(row.TenantID) {
		return s.delayNotice(database, job)
	}
	debtNotice := strings.HasPrefix(job.Kind, "debt_")
	if row.Sandbox || debtNotice && (row.FeeReview || row.PaymentRef != nil || row.DebtState != "qr_queued") {
		return database.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
	}
	if err := checkBinding(database, row); err != nil {
		if debtNotice {
			return s.holdDebtNotice(database, row, job, "qr_recipient_review")
		}
		return s.delayNotice(database, job)
	}
	notifier, err := notifications.BuildZaloGroupNotifier(row.TenantID, row.ChannelID, row.CRMGroupID)
	if err != nil || notifier.ZaloGroupID() != row.ZaloGroupID {
		return s.delayNotice(database, job)
	}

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
	orderReference := row.OrderReference
	if row.Origin == carrierOrigin {
		orderReference = row.CarrierReference
		if orderReference == "" {
			orderReference = row.CarrierCode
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
		if strings.HasPrefix(job.Kind, "debt_") && (current.DebtState != "qr_queued" || current.PaymentRef != nil) {
			return tx.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
		}
		if err := checkBinding(tx, current); err != nil {
			if debtNotice {
				return markDebtNoticeHeld(tx, current, job, "qr_recipient_review")
			}
			return s.delayNotice(tx, job)
		}
		if debtNotice && crmowners.ChatHidesPrices(ctx, tx, current.TenantID, current.ChannelID, current.ZaloGroupID) {
			return markDebtNoticeHeld(tx, current, job, "qr_recipient_review")
		}
		result := tx.Model(&job).Where("state = ? AND next_attempt <= ?", "queued", time.Now()).Update("state", "sending")
		claimed = result.RowsAffected == 1
		return result.Error
	}); err != nil || !claimed {
		return err
	}

	var messageID string
	switch job.Kind {
	case "tracking":
		if row.Origin == carrierOrigin {
			messageID, err = notifier.SendTrackedText(ctx, fmt.Sprintf(
				"BBI đã liên kết vận đơn %s qua %s với nhóm để theo dõi hành trình.", row.CarrierCode, carrierName(row.Provider)))
		} else {
			messageID, err = notifier.SendTrackedText(ctx, fmt.Sprintf(
				"BBI đã tạo vận đơn %s qua %s cho đơn %s. BBI thanh toán phí vận chuyển với hãng. Khách lẻ không cần trả tiền khi nhận hàng.",
				row.CarrierCode, carrierName(row.Provider), orderReference))
		}
	case "debt_text":
		messageID, err = notifier.SendTrackedText(ctx, fmt.Sprintf(
			"BBI vừa ghi nhận %d ₫ phí giao hàng chi hộ cho đại lý %s, vận đơn %s (đơn %s). Vui lòng thanh toán đúng %d ₫ ngay bằng VietQR gửi kèm. Nội dung chuyển khoản %s.",
			row.DebtAmount, row.CustomerCode, row.CarrierCode, orderReference, row.DebtAmount, amountMemo))
	case "debt_image":
		messageID, err = notifier.SendTrackedImage(ctx, image.Bytes(), "vietqr-"+amountMemo+".png")
	default:
		messageID, err = notifier.SendTrackedText(ctx, fmt.Sprintf(
			"Vận đơn %s qua %s (đơn %s) %s.", row.CarrierCode, carrierName(row.Provider), orderReference, statusNotice(job.Kind)))
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.finishNotice(recordCtx, job, messageID, err == nil && messageID != "")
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

func carrierName(provider string) string {
	switch provider {
	case "ghn":
		return "Giao Hàng Nhanh"
	case "ghtk":
		return "Giao Hàng Tiết Kiệm"
	case "viettelpost":
		return "Viettel Post"
	default:
		return provider
	}
}

func carrierMilestone(provider, status string) string {
	switch provider {
	case "ghn":
		switch status {
		case "delivering":
			return "delivery_started"
		case "delivered":
			return "delivery_done"
		case "cancel", "cancelled":
			return "delivery_cancel"
		case "returned":
			return "delivery_return"
		}
	case "viettelpost":
		switch status {
		case "500":
			return "delivery_started"
		case "501":
			return "delivery_done"
		case "101", "107", "201", "503":
			return "delivery_cancel"
		case "504":
			return "delivery_return"
		}
	case "ghtk":
		switch status {
		case "4":
			return "delivery_started"
		case "5", "6":
			return "delivery_done"
		case "-1":
			return "delivery_cancel"
		case "11", "21":
			return "delivery_return"
		}
	}
	return ""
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
