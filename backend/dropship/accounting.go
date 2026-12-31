package dropship

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const (
	voucherDateLayout    = "2006-01-02"
	voucherClaimDuration = 3 * time.Minute
	phaseQueued          = "queued"
	phaseCreated         = "create_started"
	phasePosting         = "post_started"
	phaseLedger          = "check_ledger"
	phaseDone            = "done"
	phaseHeld            = "held"
)

type PaymentInput struct {
	Reference     string `json:"payment_ref"`
	Amount        int64  `json:"amount"`
	Date          string `json:"payment_date"`
	AccountSuffix string `json:"payment_account_suffix"`
}

func paymentAccountSuffix(account string) string {
	account = strings.ToUpper(strings.TrimSpace(account))
	if len(account) > 4 {
		return account[len(account)-4:]
	}
	return account
}

func newVoucherJob(row models.DropshipShipment, kind string, amount int64, date time.Time, account cloudifyorders.PaymentAccount, reference string) models.DropshipVoucherJob {
	prefix := "PCDS"
	if kind == "receipt" {
		prefix = "NTDS"
	}
	return models.DropshipVoucherJob{
		ShipmentID: row.ID, Kind: kind, Phase: phaseQueued, NextAttempt: time.Now(),
		Number: prefix + strings.TrimPrefix(row.ClientRef, "DS"), Date: date.Format(voucherDateLayout), Amount: amount,
		BankAccount: strings.TrimSpace(account.AccountNo), BankBIN: strings.TrimSpace(account.BankBIN), PayReference: reference,
		Memo: voucherMemo(row, kind, reference),
	}
}

// voucherMemo describes the voucher in the ERP: the shipment, the order it
// carries and the carrier's code (and the transfer, on a receipt).
func voucherMemo(row models.DropshipShipment, kind, reference string) string {
	memo := fmt.Sprintf("CQA dropship %s - %s - %s", row.ClientRef, shipmentOrderLabel(row), row.CarrierCode)
	if kind == "receipt" {
		memo += " - " + reference
	}
	return memo
}

func cancelledShipment(provider, status string) bool {
	kind := carrierMilestone(provider, status)
	return kind == "delivery_cancel" || kind == "delivery_return"
}

func (s *Service) MarkPaid(ctx context.Context, tenant, user, id string, input PaymentInput) error {
	reference := strings.TrimSpace(input.Reference)
	accountSuffix := strings.ToUpper(strings.TrimSpace(input.AccountSuffix))
	paidOn, err := time.Parse(voucherDateLayout, input.Date)
	if err != nil || paidOn.Format(voucherDateLayout) != input.Date || input.Date > pkg.ToVN(time.Now()).Format(voucherDateLayout) ||
		!safeRef.MatchString(reference) || input.Amount <= 0 {
		return errInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedShipment(tx, tenant, id)
		if err != nil {
			return err
		}
		if err := requireAccountingLocked(ctx, tx, tenant); err != nil {
			return err
		}
		if row.Sandbox || row.FeeReview || row.ExpenseRef == nil || row.DebtERPID <= 0 {
			return errState
		}
		if row.PaymentRef != nil {
			var receipt models.DropshipVoucherJob
			if err := tx.Where("shipment_id = ? AND kind = ?", id, "receipt").Take(&receipt).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return errState
				}
				return err
			}
			if strings.EqualFold(*row.PaymentRef, reference) && receipt.Amount == input.Amount && receipt.Date == input.Date &&
				accountSuffix == paymentAccountSuffix(receipt.BankAccount) {
				return nil
			}
			return errState
		}
		switch row.DebtState {
		case "qr_sent", "qr_queued", "qr_unconfirmed", "qr_recipient_review", heldDebtState:
		default:
			return errState
		}
		if input.Amount != row.DebtAmount {
			return &Fault{409, "payment_amount_mismatch"}
		}
		var expense models.DropshipVoucherJob
		if err := tx.Where("shipment_id = ? AND kind = ? AND phase = ?", id, "expense", phaseDone).Take(&expense).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errState
			}
			return err
		}
		if accountSuffix == "" || accountSuffix != paymentAccountSuffix(expense.BankAccount) {
			return &Fault{409, "payment_account_mismatch"}
		}
		var sending int64
		if err := tx.Model(&models.DropshipNotice{}).Where("shipment_id = ? AND kind IN ? AND state = ?", row.ID,
			[]string{"debt_text", "debt_image"}, "sending").Count(&sending).Error; err != nil {
			return err
		}
		if sending > 0 {
			return errBusy
		}
		if err := reserveDocument(tx, row, "payment", reference); err != nil {
			return err
		}
		receipt := newVoucherJob(row, "receipt", input.Amount, paidOn,
			cloudifyorders.PaymentAccount{AccountNo: expense.BankAccount, BankBIN: expense.BankBIN}, reference)
		if err := tx.Create(&receipt).Error; err != nil {
			return err
		}
		return tx.Model(&row).Updates(map[string]any{"payment_ref": reference, "debt_state": "receipt_queued", "paid_by": user}).Error
	})
}

// RefreshAccounting expedites the next ERP lookup after an inconclusive result
// and queues a debt notice that was held back, also by the AI (qr_held).
func (s *Service) RefreshAccounting(ctx context.Context, tenant, id string) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedShipment(tx, tenant, id)
		if err != nil {
			return err
		}
		if err := requireAccountingLocked(ctx, tx, tenant); err != nil {
			return err
		}
		switch row.DebtState {
		case "expense_check", "expense_review", "receipt_check", "receipt_review":
		case "qr_debt_changed", "qr_recipient_review", heldDebtState:
			if row.FeeReview || row.PaymentRef != nil {
				return errState
			}
			result := tx.Model(&models.DropshipNotice{}).
				Where("shipment_id = ? AND kind IN ? AND state = ?", id, []string{"debt_text", "debt_image"}, "skipped").
				Updates(map[string]any{"state": "queued", "next_attempt": time.Now(),
					// A person sends what the AI held: it is not asked again.
					"staff_approved": gorm.Expr("staff_approved OR ?", row.DebtState == heldDebtState)})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return errState
			}
			return tx.Model(&row).Update("debt_state", "qr_queued").Error
		default:
			return errState
		}
		// A recent timestamp protects the claim of a worker still doing ERP I/O.
		now := time.Now()
		result := tx.Model(&models.DropshipVoucherJob{}).
			Where("shipment_id = ? AND phase IN ? AND updated_at <= ?", row.ID,
				[]string{phaseQueued, phaseCreated, phasePosting, phaseLedger}, now.Add(-2*time.Minute)).
			Update("next_attempt", now)
		return result.Error
	})
}

func (s *Service) RunAccounting(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.drainAccounting(ctx); err != nil && ctx.Err() == nil {
			log.Print("[dropship] accounting pass failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) drainAccounting(ctx context.Context) error {
	var jobs []models.DropshipVoucherJob
	if err := s.DB.WithContext(ctx).Where("phase IN ? AND next_attempt <= ?",
		[]string{phaseQueued, phaseCreated, phasePosting, phaseLedger}, time.Now()).
		Order("next_attempt, shipment_id, kind").Limit(25).Find(&jobs).Error; err != nil {
		return err
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		jobCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
		err := s.advanceAccounting(jobCtx, job, s.openVoucherGateway, s.expenseMovement)
		cancel()
		if err != nil && ctx.Err() == nil && !errors.Is(err, errBusy) {
			log.Printf("[dropship] could not advance accounting %s %s", job.ShipmentID, job.Kind)
		}
	}
	return nil
}

func voucherJobQuery(tx *gorm.DB, job models.DropshipVoucherJob) *gorm.DB {
	return tx.Model(&models.DropshipVoucherJob{}).
		Where("shipment_id = ? AND kind = ? AND version = ?", job.ShipmentID, job.Kind, job.Version)
}

func updateVoucherJob(tx *gorm.DB, job *models.DropshipVoucherJob, fields map[string]any) error {
	fields["version"] = gorm.Expr("version + 1")
	result := voucherJobQuery(tx, *job).Updates(fields)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errBusy
	}
	job.Version++
	return nil
}

// delayPausedVoucher leaves the durable phase and version intact while moving
// a disabled company's job behind other tenants in the worker batch.
func delayPausedVoucher(tx *gorm.DB, job models.DropshipVoucherJob) error {
	result := voucherJobQuery(tx, job).UpdateColumn("next_attempt", time.Now().Add(time.Minute))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errBusy
	}
	return nil
}

func (s *Service) openVoucherGateway(ctx context.Context, row models.DropshipShipment) (voucherGateway, error) {
	return s.openPinnedVoucherGateway(ctx, row)
}

func (s *Service) openPinnedVoucherGateway(ctx context.Context, row models.DropshipShipment) (*cloudifyVoucherGateway, error) {
	gateway, err := loadVoucherGateway(ctx, s.DB, row.TenantID, s.Key)
	if err != nil {
		return nil, err
	}
	// A shipment imported from the carrier is billed only once staff
	// assigned it with billing, which pins its accounting scope.
	if row.Origin == carrierOrigin && !row.BillShipping || row.AccountingScope == "" || row.AccountingScope != gateway.scope.Fingerprint ||
		row.AccountingBranch != gateway.scope.Branch {
		return nil, fmt.Errorf("%w: shipment accounting scope does not match the current configuration", errVoucherUnverified)
	}
	return gateway, nil
}

func (s *Service) advanceAccounting(ctx context.Context, job models.DropshipVoucherJob,
	openGateway func(context.Context, models.DropshipShipment) (voucherGateway, error),
	readMovement func(context.Context, models.DropshipShipment, models.DropshipVoucherJob, voucherProof) (int64, error),
) error {
	database := s.DB.WithContext(ctx)
	var gate struct{ TenantID string }
	if err := database.Model(&models.DropshipShipment{}).Select("tenant_id").Where("id = ?", job.ShipmentID).Take(&gate).Error; err != nil {
		return err
	}
	settings, err := s.AccountingSettings(ctx, gate.TenantID)
	if err != nil || !settings.Enabled {
		// Keep the durable job at its current phase without claiming a worker
		// lease. A short delay prevents one disabled company from filling the
		// batch and starving enabled companies; re-enabling resumes this job.
		return errors.Join(err, delayPausedVoucher(database, job))
	}
	// A durable lease covers the entire bounded iteration. Claiming bumps the
	// version so a worker holding a stale query result cannot perform a write.
	if err := updateVoucherJob(database, &job, map[string]any{"next_attempt": time.Now().Add(voucherClaimDuration)}); err != nil {
		return err
	}
	var row models.DropshipShipment
	if err := database.Where("id = ?", job.ShipmentID).Take(&row).Error; err != nil {
		return err
	}
	if row.FeeReview {
		return s.moveVoucher(ctx, row, &job, settings, phaseHeld, "shipment_fee_review", 0)
	}
	if !validVoucherShipment(row, job) {
		return s.moveVoucher(ctx, row, &job, settings, phaseHeld, job.Kind+"_review", 0)
	}
	input := voucherJobInput(row, job)
	gateway, err := openGateway(ctx, row)
	if err != nil {
		return s.deferVoucher(ctx, row, job, false)
	}
	proof, found, err := gateway.FindVoucher(ctx, input, job.ExternalID)
	if err != nil {
		return s.deferVoucher(ctx, row, job, false)
	}
	willWrite := (!found && job.Phase == phaseQueued) ||
		(found && !proof.Posted && (job.Phase == phaseQueued || job.Phase == phaseCreated))
	if willWrite && job.Kind == "receipt" {
		var expense models.DropshipVoucherJob
		if err := database.Where("shipment_id = ? AND kind = ? AND phase = ?", row.ID, "expense", phaseDone).Take(&expense).Error; err != nil {
			return s.deferVoucher(ctx, row, job, true)
		}
		expenseProof, matches, err := verifyExpense(ctx, gateway, row, expense, readMovement)
		if err != nil || !matches {
			return s.deferVoucher(ctx, row, job, err == nil)
		}
		conflict, err := gateway.ReceiptConflict(ctx, input, expenseProof, proof.ID, func(id int64) (bool, error) {
			return s.verifyOtherReceipt(ctx, gateway, row, job, id)
		})
		if err != nil || conflict {
			return s.deferVoucher(ctx, row, job, conflict)
		}
	}
	switch {
	case !found && job.Phase == phaseQueued:
		return s.writeVoucher(ctx, gateway, row, job, settings, input, voucherProof{})
	case !found:
		return s.deferVoucher(ctx, row, job, false)
	case !proof.Posted && (job.Phase == phaseQueued || job.Phase == phaseCreated):
		return s.writeVoucher(ctx, gateway, row, job, settings, input, proof)
	case !proof.Posted:
		return s.deferVoucher(ctx, row, job, true)
	case job.Kind == "receipt":
		return s.completeVoucher(ctx, row, job, proof, 0)
	case job.Phase != phaseLedger:
		return s.moveVoucher(ctx, row, &job, settings, phaseLedger, "expense_check", proof.ID)
	default:
		amount, err := readMovement(ctx, row, job, proof)
		if err != nil || amount <= 0 || amount != job.Amount {
			return s.deferVoucher(ctx, row, job, expenseMovementChanged(err) || err == nil && amount != job.Amount)
		}
		return s.completeVoucher(ctx, row, job, proof, amount)
	}
}

// A separate completed CQA transfer on the same day is expected. Every receipt
// without a matching local reservation and fresh accounting proof still holds.
func (s *Service) verifyOtherReceipt(ctx context.Context, gateway voucherGateway, row models.DropshipShipment, job models.DropshipVoucherJob, id int64) (bool, error) {
	database := s.DB.WithContext(ctx)
	var doc models.DropshipDocument
	err := database.Where("tenant_id = ? AND kind = ? AND reference = ?", row.TenantID, "erp_receipt",
		strings.ToUpper(fmt.Sprintf("%s:%d", voucherModel, id))).Take(&doc).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	other, err := s.shipment(ctx, row.TenantID, doc.ShipmentID)
	if err != nil {
		return false, err
	}
	if other.ID == row.ID || other.AccountingScope != row.AccountingScope || other.AccountingBranch != row.AccountingBranch ||
		other.CustomerCode != row.CustomerCode || other.DebtState != "paid" || other.ReceiptRef == nil || other.PaymentRef == nil {
		return false, nil
	}
	var receipt models.DropshipVoucherJob
	err = database.Where("shipment_id = ? AND kind = ? AND phase = ?", other.ID, "receipt", phaseDone).Take(&receipt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if receipt.ExternalID != id || receipt.Date != job.Date || receipt.BankAccount != job.BankAccount ||
		receipt.Amount != other.DebtAmount || !strings.EqualFold(receipt.PayReference, *other.PaymentRef) ||
		receipt.PayReference == "" || strings.EqualFold(receipt.PayReference, job.PayReference) {
		return false, nil
	}
	var payment models.DropshipDocument
	err = database.Where("tenant_id = ? AND kind = ? AND reference = ?", row.TenantID, "payment",
		strings.ToUpper(receipt.PayReference)).Take(&payment).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil || payment.ShipmentID != other.ID {
		return false, err
	}
	proof, found, err := gateway.FindVoucher(ctx, voucherJobInput(other, receipt), id)
	return found && proof.Posted && proof.ID == id && proof.Number == *other.ReceiptRef, err
}

func validVoucherShipment(row models.DropshipShipment, job models.DropshipVoucherJob) bool {
	if row.Sandbox || row.FeeReview || row.State != "created" || row.CarrierCode == "" || job.Amount <= 0 {
		return false
	}
	if job.Kind == "receipt" {
		return row.PaymentRef != nil && strings.EqualFold(*row.PaymentRef, job.PayReference) && row.DebtAmount == job.Amount
	}
	return job.Kind == "expense" && row.PaymentRef == nil
}

func voucherJobInput(row models.DropshipShipment, job models.DropshipVoucherJob) voucherInput {
	memo := job.Memo
	if memo == "" {
		// Jobs queued before the memo was stored used the order reference.
		memo = fmt.Sprintf("CQA dropship %s - %s - %s", row.ClientRef, row.OrderReference, row.CarrierCode)
		if job.Kind == "receipt" {
			memo += " - " + job.PayReference
		}
	}
	return voucherInput{
		Kind: job.Kind, Number: job.Number, Memo: memo, Date: job.Date, CustomerCode: row.CustomerCode,
		BankAccount: job.BankAccount, Amount: job.Amount,
	}
}

func (s *Service) writeVoucher(ctx context.Context, gateway voucherGateway, row models.DropshipShipment, job models.DropshipVoucherJob,
	settings AccountingSettings, input voucherInput, draft voucherProof) error {
	externalID := draft.ID
	priorPhase := job.Phase
	nextPhase := phaseCreated
	if externalID > 0 {
		nextPhase = phasePosting
	}
	if err := s.moveVoucher(ctx, row, &job, settings, nextPhase, job.Kind+"_check", externalID); err != nil {
		return err
	}
	if job.Phase == phaseHeld {
		return nil
	}
	writeCtx, stopWrite := context.WithTimeout(context.WithoutCancel(ctx), 35*time.Second)
	defer stopWrite()
	var err error
	if externalID > 0 {
		err = gateway.PostVoucher(writeCtx, input, draft)
	} else {
		externalID, err = gateway.CreateVoucher(writeCtx, input)
	}
	// A timeout or disconnect may follow a successful ERP write. The persisted
	// phase permits lookups of the same reference, so a second create/post can
	// never be admitted by a retry.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var next time.Time
	if err != nil {
		next = time.Now().Add(15 * time.Second)
	} else {
		next = time.Now()
	}
	fields := map[string]any{"next_attempt": next}
	if errors.Is(err, errVoucherWriteNotSent) {
		fields["phase"] = priorPhase
	}
	if externalID > 0 {
		fields["external_id"] = externalID
	}
	return updateVoucherJob(s.DB.WithContext(persistCtx), &job, fields)
}

func (s *Service) moveVoucher(ctx context.Context, row models.DropshipShipment, job *models.DropshipVoucherJob,
	settings AccountingSettings, phase, status string, id int64) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockedShipment(tx, row.TenantID, row.ID)
		if err != nil {
			return err
		}
		writing := phase == phaseCreated || phase == phasePosting
		if writing {
			// ERP lookups can outlast a settings change. Check again when
			// reserving the write, before changing the durable job phase.
			unchanged, err := accountingUnchangedLocked(ctx, tx, row.TenantID, settings)
			if err != nil {
				return err
			}
			if !unchanged {
				return errBusy
			}
		}
		fields := map[string]any{"phase": phase, "next_attempt": time.Now()}
		if current.FeeReview {
			phase, status = phaseHeld, "shipment_fee_review"
			fields["phase"] = phase
		} else if writing {
			if !validVoucherShipment(current, *job) || job.Kind == "expense" && cancelledShipment(current.Provider, current.CarrierStatus) {
				phase, status = phaseHeld, job.Kind+"_review"
				fields["phase"] = phase
			} else {
				fields["next_attempt"] = time.Now().Add(voucherClaimDuration)
			}
		}
		if id > 0 {
			fields["external_id"] = id
		}
		if err := updateVoucherJob(tx, job, fields); err != nil {
			return err
		}
		if err := tx.Model(&current).Update("debt_state", status).Error; err != nil {
			return err
		}
		job.Phase = phase
		return nil
	})
}

func (s *Service) deferVoucher(ctx context.Context, row models.DropshipShipment, job models.DropshipVoucherJob, review bool) error {
	review = review || time.Since(job.CreatedAt) >= 10*time.Minute
	delay := time.Minute
	if review {
		delay = 10 * time.Minute
	}
	changed := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockedShipment(tx, row.TenantID, row.ID)
		if err != nil {
			return err
		}
		enabled, err := accountingEnabledLocked(ctx, tx, row.TenantID)
		if err != nil {
			return err
		}
		if !enabled {
			return delayPausedVoucher(tx, job)
		}
		if current.FeeReview {
			return updateVoucherJob(tx, &job, map[string]any{"phase": phaseHeld})
		}
		if err := updateVoucherJob(tx, &job, map[string]any{"next_attempt": time.Now().Add(delay)}); err != nil {
			return err
		}
		if review && current.DebtState != job.Kind+"_review" {
			changed = true
			return tx.Model(&current).Update("debt_state", job.Kind+"_review").Error
		}
		return nil
	})
	if err == nil && changed {
		publishShipmentChange(ctx, row.TenantID)
	}
	return err
}

func (s *Service) completeVoucher(ctx context.Context, row models.DropshipShipment, job models.DropshipVoucherJob, proof voucherProof, amount int64) error {
	changed := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockedShipment(tx, row.TenantID, row.ID)
		if err != nil {
			return err
		}
		if current.FeeReview {
			return updateVoucherJob(tx, &job, map[string]any{"phase": phaseHeld, "external_id": proof.ID})
		}
		if !validVoucherShipment(current, job) {
			return errState
		}
		if err := updateVoucherJob(tx, &job, map[string]any{"phase": phaseDone, "external_id": proof.ID}); err != nil {
			return err
		}
		if err := reserveDocument(tx, row, "erp_"+job.Kind, fmt.Sprintf("%s:%d", voucherModel, proof.ID)); err != nil {
			return err
		}
		changed = true
		if job.Kind == "receipt" {
			return tx.Model(&current).Updates(map[string]any{"receipt_ref": proof.Number, "debt_state": "paid"}).Error
		}
		if err := tx.Model(&current).Updates(map[string]any{
			"expense_ref": proof.Number, "debt_state": "qr_queued", "debt_amount": amount,
			"debt_erp_model": voucherModel, "debt_erp_id": proof.ID,
		}).Error; err != nil {
			return err
		}
		return queueNotice(tx, row.ID, "debt_text")
	})
	if err == nil && changed {
		publishShipmentChange(ctx, row.TenantID)
	}
	return err
}

func (s *Service) expenseMovement(ctx context.Context, row models.DropshipShipment, job models.DropshipVoucherJob, proof voucherProof) (int64, error) {
	reportCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	date, err := time.Parse(voucherDateLayout, job.Date)
	if err != nil {
		return 0, err
	}
	gateway, err := s.openPinnedVoucherGateway(reportCtx, row)
	if err != nil {
		return 0, err
	}
	return customerdebt.VerifyPostedExpense(reportCtx, gateway.client, row.AccountingBranch, customerdebt.ExpenseMovementQuery{
		CustomerCode: row.CustomerCode, ExpenseRef: proof.Number, ExpenseID: proof.ID, From: date,
	}, time.Now())
}

func (s *Service) verifyNoticeExpense(ctx context.Context, row models.DropshipShipment, job models.DropshipVoucherJob) (bool, error) {
	gateway, err := s.openVoucherGateway(ctx, row)
	if err != nil {
		return false, err
	}
	_, matches, err := verifyExpense(ctx, gateway, row, job, s.expenseMovement)
	return matches, err
}

func verifyExpense(ctx context.Context, gateway voucherGateway, row models.DropshipShipment, job models.DropshipVoucherJob,
	readMovement func(context.Context, models.DropshipShipment, models.DropshipVoucherJob, voucherProof) (int64, error),
) (voucherProof, bool, error) {
	if row.ExpenseRef == nil || row.DebtERPID != job.ExternalID || row.DebtERPModel != voucherModel || row.DebtAmount != job.Amount {
		return voucherProof{}, false, nil
	}
	proof, found, err := gateway.FindVoucher(ctx, voucherJobInput(row, job), job.ExternalID)
	if err != nil {
		return voucherProof{}, false, err
	}
	if !found || !proof.Posted || proof.ID != row.DebtERPID || proof.Number != *row.ExpenseRef {
		return voucherProof{}, false, nil
	}
	amount, err := readMovement(ctx, row, job, proof)
	if expenseMovementChanged(err) || errors.Is(err, customerdebt.ErrExpenseMovementNotFound) {
		return voucherProof{}, false, nil
	}
	return proof, amount == row.DebtAmount, err
}

func expenseMovementChanged(err error) bool {
	return errors.Is(err, customerdebt.ErrExpenseMovementMismatch) || errors.Is(err, customerdebt.ErrExpenseMovementInvalid)
}
