package dropship

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type testVoucherGateway struct {
	proofs          map[string]voucherProof
	inputs          map[string]voucherInput
	created         map[string]int
	posted          map[string]int
	postUnavailable bool
	receiptConflict bool
}

func (f *testVoucherGateway) FindVoucher(_ context.Context, input voucherInput, _ int64) (voucherProof, bool, error) {
	proof, exists := f.proofs[input.Kind]
	return proof, exists, nil
}

func (f *testVoucherGateway) CreateVoucher(_ context.Context, input voucherInput) (int64, error) {
	f.created[input.Kind]++
	f.inputs[input.Kind] = input
	f.proofs[input.Kind] = voucherProof{ID: int64(len(f.proofs) + 1), Number: input.Number}
	return 0, errors.New("response lost after draft creation")
}

func (f *testVoucherGateway) PostVoucher(_ context.Context, input voucherInput, _ voucherProof) error {
	if f.postUnavailable {
		return errVoucherWriteNotSent
	}
	f.posted[input.Kind]++
	proof := f.proofs[input.Kind]
	proof.Posted = true
	f.proofs[input.Kind] = proof
	return errors.New("response lost after posting")
}

func (f *testVoucherGateway) ReceiptConflict(context.Context, voucherInput, voucherProof, int64, func(int64) (bool, error)) (bool, error) {
	return f.receiptConflict, nil
}

func TestDropshipAccountingLifecycleMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := database.AutoMigrate(&models.DropshipConnection{}, &models.DropshipShipment{}, &models.DropshipShipmentEvent{}, &models.DropshipVoucherJob{},
		&models.DropshipDocument{}, &models.DropshipNotice{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	service := New(database, "")
	row := models.DropshipShipment{
		ID: uuid.NewString(), TenantID: uuid.NewString(), ConnectionID: uuid.NewString(),
		RequestID: uuid.NewString(), ClientRef: "DS" + uuid.NewString()[:24], OrderReference: "DHWS-TEST",
		State: "creating", Provider: "ghn", CustomerCode: "S148", DebtState: "awaiting_fee",
	}
	connection := models.DropshipConnection{ID: row.ConnectionID, TenantID: row.TenantID, Provider: row.Provider, Enabled: true}
	if err := database.Create(&connection).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	loadJob := func(kind string) models.DropshipVoucherJob {
		t.Helper()
		var job models.DropshipVoucherJob
		if err := database.Where("shipment_id = ? AND kind = ?", row.ID, kind).Take(&job).Error; err != nil {
			t.Fatal(err)
		}
		return job
	}
	state := func() models.DropshipShipment {
		t.Helper()
		current, err := service.shipment(ctx, row.TenantID, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	count := func(model any, kind string) int64 {
		t.Helper()
		var n int64
		if err := database.Model(model).Where("shipment_id = ? AND kind = ?", row.ID, kind).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	now := pkg.ToVN(time.Now())
	for key, value := range map[string]string{
		cloudifyorders.KeyPaymentAccountNo: "1000234", cloudifyorders.KeyPaymentBankBIN: "970422", cloudifyorders.KeyPaymentAccountName: "CONG TY BBI",
		dropshipAccountingSettingKey: `{"enabled":true,"branch_field":"branch_id","branch_id":7}`,
	} {
		setting := models.AppSetting{ID: uuid.NewString(), TenantID: row.TenantID, SettingKey: key, ValuePlain: value}
		if err := database.Create(&setting).Error; err != nil {
			t.Fatal(err)
		}
	}
	row, err = service.saveCarrier(ctx, row, CarrierOrder{Code: "TEST-CARRIER-REF", Status: "ready_to_pick"})
	if err != nil || count(&models.DropshipVoucherJob{}, "expense") != 0 {
		t.Fatalf("booking with unknown fees must wait: %v", err)
	}
	fee := int64(4024)
	row, err = service.saveCarrier(ctx, row, CarrierOrder{Code: row.CarrierCode, Status: "ready_to_pick", Fee: &fee})
	if err != nil || row.DebtState != "expense_queued" || row.PaymentAccountSuffix != "0234" || count(&models.DropshipVoucherJob{}, "expense") != 1 {
		t.Fatalf("verified carrier fee must queue one expense: %v", err)
	}
	job := loadJob("expense")
	if job.Amount != fee {
		t.Fatalf("incorrect original expense amount: %d", job.Amount)
	}
	row, err = service.saveCarrier(ctx, row, CarrierOrder{Code: row.CarrierCode, Status: "ready_to_pick", Fee: &fee})
	if err != nil || count(&models.DropshipVoucherJob{}, "expense") != 1 {
		t.Fatalf("repeated carrier read must not enqueue another expense: %v", err)
	}
	gateway := &testVoucherGateway{
		proofs: make(map[string]voucherProof), inputs: make(map[string]voucherInput),
		created: make(map[string]int), posted: make(map[string]int),
	}
	openGateway := func(_ context.Context, current models.DropshipShipment) (voucherGateway, error) {
		if current.TenantID != row.TenantID {
			t.Fatalf("opened ERP for wrong tenant %s", current.TenantID)
		}
		return gateway, nil
	}
	movement := int64(9000)
	readMovement := func(_ context.Context, current models.DropshipShipment, expense models.DropshipVoucherJob, proof voucherProof) (int64, error) {
		if current.CustomerCode != "S148" || expense.Amount != 4024 || proof.ID != 1 || !proof.Posted {
			t.Fatalf("wrong report scope: customer %s, job %v, proof %v", current.CustomerCode, expense, proof)
		}
		return movement, nil
	}
	setAccounting := func(enabled bool) {
		t.Helper()
		value := `{"enabled":false}`
		if enabled {
			value = `{"enabled":true,"branch_field":"branch_id","branch_id":7}`
		}
		if err := database.Model(&models.AppSetting{}).
			Where("tenant_id = ? AND setting_key = ?", row.TenantID, dropshipAccountingSettingKey).
			Update("value_plain", value).Error; err != nil {
			t.Fatal(err)
		}
	}
	step := func(kind string) {
		t.Helper()
		if err := service.advanceAccounting(ctx, loadJob(kind), openGateway, readMovement); err != nil {
			t.Fatal(err)
		}
	}

	payment := PaymentInput{Reference: "BANK-TX-01", Amount: 4024, AccountSuffix: "0234", Date: now.Format(voucherDateLayout)}
	if err := database.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", row.TenantID, dropshipAccountingSettingKey).
		Update("value_plain", "{").Error; err != nil {
		t.Fatal(err)
	}
	if err := service.advanceAccounting(ctx, job, openGateway, readMovement); err == nil {
		t.Fatal("missing configuration error")
	}
	if after := loadJob("expense"); after.Phase != job.Phase || after.Version != job.Version || !after.NextAttempt.After(time.Now()) {
		t.Fatal("bad configuration did not defer the pending voucher")
	}
	if err := database.Model(&job).UpdateColumn("next_attempt", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	setAccounting(false)
	paused := loadJob("expense")
	if err := service.advanceAccounting(ctx, paused, openGateway, readMovement); err != nil {
		t.Fatal(err)
	}
	if after := loadJob("expense"); after.Phase != paused.Phase || after.Version != paused.Version || !after.NextAttempt.After(paused.NextAttempt) {
		t.Fatalf("disabled accounting changed a pending voucher: before=%+v after=%+v", paused, after)
	}
	// Even a worker that already finished its ERP lookup cannot reserve a write.
	previous := AccountingSettings{Enabled: true, BranchField: "branch_id", BranchID: 7}
	if err := service.writeVoucher(ctx, gateway, row, paused, previous, voucherJobInput(row, paused), voucherProof{}); !errors.Is(err, errBusy) ||
		gateway.created["expense"] != 0 || loadJob("expense").Phase != phaseQueued {
		t.Fatalf("paused expense reached the ERP: %v", err)
	}
	var fault *Fault
	if err := service.RefreshAccounting(ctx, row.TenantID, row.ID); !errors.As(err, &fault) || fault.Code != "dropship_erp_required" {
		t.Fatalf("disabled accounting allowed a manual refresh: %v", err)
	}
	setAccounting(true)
	previous.BranchID = 8
	if err := service.writeVoucher(ctx, gateway, row, paused, previous, voucherJobInput(row, paused), voucherProof{}); !errors.Is(err, errBusy) ||
		gateway.created["expense"] != 0 || loadJob("expense").Phase != phaseQueued {
		t.Fatalf("stale branch reached the ERP: %v", err)
	}
	if err := service.MarkPaid(ctx, row.TenantID, "admin", row.ID, payment); !errors.Is(err, errState) {
		t.Fatalf("accepted money before expense verification: %v", err)
	}
	step("expense") // Create draft and lose the response.
	if err := service.advanceAccounting(ctx, job, openGateway, readMovement); !errors.Is(err, errBusy) {
		t.Fatalf("stale worker was admitted: %v", err)
	}
	gateway.postUnavailable = true
	step("expense") // Authentication fails before sending the post.
	if loadJob("expense").Phase != phaseCreated || gateway.posted["expense"] != 0 {
		t.Fatal("a provably unsent post must return to the prior reconciliation state")
	}
	gateway.postUnavailable = false
	step("expense") // Reconcile the same draft and post once.
	step("expense") // Read back posted state.
	step("expense") // Find a mismatched ledger amount.
	if got := state(); got.DebtState != "expense_review" || got.DebtAmount != 0 {
		t.Fatalf("inexact expense should require review: %s, %d", got.DebtState, got.DebtAmount)
	}
	if count(&models.DropshipNotice{}, "debt_text") != 0 || count(&models.DropshipVoucherJob{}, "receipt") != 0 {
		t.Fatal("queued a notice or receipt before the exact expense movement was confirmed")
	}
	movement = 4024
	step("expense")
	if got := state(); got.DebtState != "qr_queued" || got.DebtAmount != 4024 || got.ExpenseRef == nil || got.ReceiptRef != nil {
		t.Fatalf("unexpected shipment after verifying expense: %+v", got)
	}
	if count(&models.DropshipNotice{}, "debt_text") != 1 || gateway.created["expense"] != 1 || gateway.posted["expense"] != 1 {
		t.Fatal("expected exactly one notice, one expense creation, and one post")
	}
	var notice models.DropshipNotice
	if err := database.Where("shipment_id = ? AND kind = ?", row.ID, "debt_text").Take(&notice).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.sendNotice(ctx, notice); err != nil {
		t.Fatal(err)
	}
	if got := state(); got.DebtState != "qr_recipient_review" {
		t.Fatalf("shipment without a notice group must wait for staff payment confirmation: %+v", got)
	}
	setAccounting(false)
	if err := service.MarkPaid(ctx, row.TenantID, "admin", row.ID, payment); !errors.As(err, &fault) || fault.Code != "dropship_erp_required" {
		t.Fatalf("disabled accounting allowed payment confirmation: %v", err)
	}
	if got := state(); got.PaymentRef != nil || count(&models.DropshipVoucherJob{}, "receipt") != 0 {
		t.Fatalf("disabled payment confirmation changed accounting records: %+v", got)
	}
	setAccounting(true)

	wrongPayment := payment
	wrongPayment.Amount--
	amountErr := service.MarkPaid(ctx, row.TenantID, "admin", row.ID, wrongPayment)
	if !errors.As(amountErr, &fault) || fault.Code != "payment_amount_mismatch" {
		t.Fatalf("wrong amount should be rejected: %v", amountErr)
	}
	wrongAccount := payment
	wrongAccount.AccountSuffix = "4321"
	accountErr := service.MarkPaid(ctx, row.TenantID, "admin", row.ID, wrongAccount)
	if !errors.As(accountErr, &fault) || fault.Code != "payment_account_mismatch" {
		t.Fatalf("wrong bank account should be rejected: %v", accountErr)
	}
	if err := service.MarkPaid(ctx, uuid.NewString(), "admin", row.ID, payment); !errors.Is(err, errMissing) {
		t.Fatalf("cross-tenant payment should be rejected: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := service.MarkPaid(ctx, row.TenantID, "admin", row.ID, payment); err != nil {
			t.Fatal(err)
		}
	}
	if got := state(); got.DebtState != "receipt_queued" || got.ReceiptRef != nil || got.PaymentRef == nil ||
		count(&models.DropshipVoucherJob{}, "receipt") != 1 {
		t.Fatalf("confirmation must queue one receipt without marking it paid: %+v", got)
	}
	expenseProof := gateway.proofs["expense"]
	unposted := expenseProof
	unposted.Posted = false
	gateway.proofs["expense"] = unposted
	step("receipt")
	if gateway.created["receipt"] != 0 || state().DebtState != "receipt_review" {
		t.Fatal("must not create a receipt when the source expense has been unposted")
	}
	gateway.proofs["expense"] = expenseProof
	gateway.receiptConflict = true
	step("receipt")
	if gateway.created["receipt"] != 0 || state().DebtState != "receipt_review" {
		t.Fatal("must hold when a bank receipt exists for this dealer, date and account")
	}
	gateway.receiptConflict = false
	step("receipt") // Create once after payment confirmation and independent revalidation.
	movement = 3000
	step("receipt")
	if gateway.posted["receipt"] != 0 || state().DebtState != "receipt_review" {
		t.Fatal("must not post the receipt if the expense movement is now different")
	}
	movement = 4024
	step("receipt") // Post the matched receipt once.
	step("receipt") // Verify the posted receipt.
	if got := state(); got.DebtState != "paid" || got.ReceiptRef == nil || *got.ReceiptRef != gateway.proofs["receipt"].Number {
		t.Fatalf("expected a verified posted receipt: %+v", got)
	}
	input := gateway.inputs["receipt"]
	if gateway.created["receipt"] != 1 || gateway.posted["receipt"] != 1 || input.Amount != 4024 ||
		input.CustomerCode != "S148" || input.BankAccount != "1000234" || input.Date != payment.Date {
		t.Fatalf("unexpected receipt creation: %+v", input)
	}
}

func TestChangedCarrierFeeRequiresReview(t *testing.T) {
	initial, changed, zero := int64(4024), int64(5300), int64(0)
	row := models.DropshipShipment{Provider: "ghn", DebtState: "qr_queued", CarrierFee: &initial}
	for _, test := range []struct {
		name  string
		order CarrierOrder
		want  bool
	}{
		{"same fee", CarrierOrder{Fee: &initial}, false},
		{"same fee with new billing terms", CarrierOrder{Fee: &initial, BillingTermsMismatch: true}, true},
		{"status without fee", CarrierOrder{Status: "delivering"}, false},
		{"increase", CarrierOrder{Fee: &changed}, true},
		{"zero refund", CarrierOrder{Fee: &zero}, true},
		{"cancelled without fee", CarrierOrder{Status: "cancel"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := needsCarrierFeeReview(row, test.order); got != test.want {
				t.Fatalf("review=%v, want %v", got, test.want)
			}
		})
	}
}

func TestBBIProductionTenantUsesServerAllowlist(t *testing.T) {
	tenantID := uuid.NewString()
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tenantID)
	if !bbiProductionTenant(tenantID) || bbiProductionTenant(uuid.NewString()) {
		t.Fatal("the legacy server configuration belongs to the configured BBI tenant only")
	}
	for _, id := range []string{"", "   ", "invalid", "x" + tenantID + "y", uuid.Nil.String()} {
		t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", id)
		if bbiProductionTenant(tenantID) || bbiProductionTenant(uuid.Nil.String()) {
			t.Errorf("invalid BBI ID %q must not enable shipping tools", id)
		}
	}
}
