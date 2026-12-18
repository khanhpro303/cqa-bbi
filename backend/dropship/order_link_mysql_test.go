package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// A parcel picked up by its carrier becomes its Cloudify order's TB3.2
// notice, and staff can link the order (and its customer) when assigning.
func TestCarrierPickupHandOverAndOrderLinkMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN is not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.DropshipShipment{}, &models.DropshipNotice{}, &models.DropshipShipmentEvent{}, &models.DropshipVoucherJob{},
		&models.Tenant{}, &models.Channel{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupOwner{}, &models.ZaloCustomer{},
		&models.CachedCustomer{}, &models.AppSetting{}, &models.CloudifyOrderSnapshot{}, &models.CloudifyOrderEvent{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	service := New(db, uuid.NewString()[:32])
	tenant := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Second)
	setting := func(key, value string) {
		t.Helper()
		db.Where("tenant_id = ? AND setting_key = ?", tenant, key).Delete(&models.AppSetting{})
		if err := db.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: key, ValuePlain: value, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	setting(cloudifyorders.KeyDeliveryWatchEnabled, "true")
	setting(cloudifyorders.KeyDeliveryNotifyEnabled, "true")
	setting(cloudifyorders.KeyDeliveryNotifyKinds, cloudifyorders.KindDeliveryStarted+","+cloudifyorders.KindDeliveryCarrier)
	for i, code := range []string{"DH-PICK-1", "DH-LISTED-1", "DH-LINK-1", "DH-LINK-2"} {
		if err := db.Create(&models.CloudifyOrderSnapshot{TenantID: tenant, OrderID: int64(900 + i), OrderCode: code, CustomerCode: "KH1",
			CustomerERPLabel: "KH1", Status: "1", Fingerprint: strings.Repeat("0", 64), FirstSeenAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Create(&models.CachedCustomer{ID: uuid.NewString(), TenantID: tenant, MA: "KH1", HO_VA_TEN: "Shop Một"})
	db.Create(&models.CachedCustomer{ID: uuid.NewString(), TenantID: tenant, MA: "KH2", HO_VA_TEN: "Shop Hai"})
	listed, _ := json.Marshal([]map[string]any{{"line_id": 1, "list_id": 1, "so_bang_ke": "BKGH9", "ma_don": "DH-LISTED-1"}})
	if err := db.Create(&models.CloudifyOrderEvent{ID: uuid.NewString(), TenantID: tenant, DedupKey: uuid.NewString()[:32] + uuid.NewString()[:32],
		Kind: cloudifyorders.KindDeliveryStarted, Source: cloudifyorders.SourcePoll, OrderCode: "DH-LISTED-1", DeliveryData: string(listed),
		DeliveryStatus: cloudifyorders.DeliverySkipped, CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}

	parcel := func(reference, status string) models.DropshipShipment {
		t.Helper()
		id := uuid.NewString()
		code := "GS" + strings.ToUpper(id[:8])
		row := models.DropshipShipment{
			ID: id, TenantID: tenant, ConnectionID: uuid.NewString(), RequestID: id, ClientRef: "RX" + strings.ToUpper(strings.ReplaceAll(id, "-", "")[:24]),
			Origin: carrierOrigin, Provider: "goship", OrderReference: "EXT-" + id, CarrierReference: reference, CarrierCode: code,
			CarrierStatus: status, Carrier: "ghn", TrackingCode: "GHN" + id[:6], TrackingURL: "https://track.example/" + id[:6],
			State: "created", DebtState: awaitingIdentity,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	handOver := func(row models.DropshipShipment) models.DropshipNotice {
		t.Helper()
		if err := queuePickup(db, row.ID); err != nil {
			t.Fatal(err)
		}
		var job models.DropshipNotice
		if err := db.Where("shipment_id = ? AND kind = ?", row.ID, pickupNotice).Take(&job).Error; err != nil {
			t.Fatal(err)
		}
		if err := service.sendNotice(ctx, job); err != nil {
			t.Fatal(err)
		}
		if err := db.Where("id = ?", job.ID).Take(&job).Error; err != nil {
			t.Fatal(err)
		}
		return job
	}
	carrierEvents := func(order string) []models.CloudifyOrderEvent {
		t.Helper()
		var rows []models.CloudifyOrderEvent
		if err := db.Where("tenant_id = ? AND kind = ? AND order_code = ?", tenant, cloudifyorders.KindDeliveryCarrier, order).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		return rows
	}

	// The Goship reference names the order: TB3.2 goes without assignment.
	picked := parcel("DH-PICK-1", "903")
	if job := handOver(picked); job.State != "sent" || !strings.HasPrefix(job.MessageID, "event:") {
		t.Fatalf("pickup not handed over: %+v", job)
	}
	if again := handOver(picked); again.State != "sent" || len(carrierEvents("DH-PICK-1")) != 1 {
		t.Fatalf("pickup handed over twice: %+v", again)
	}
	stored := carrierEvents("DH-PICK-1")[0]
	lines := cloudifyorders.DeliveryEventLines(stored)
	if stored.CustomerCode != "KH1" || stored.Source != cloudifyorders.SourceCarrier || len(lines) != 1 ||
		lines[0].TrackingCode != picked.TrackingCode || lines[0].TrackingURL != picked.TrackingURL || lines[0].Carrier == "" {
		t.Fatalf("TB3.2 event = %+v / %+v", stored, lines)
	}
	if current, _ := service.shipment(ctx, tenant, picked.ID); current.OrderCode != "DH-PICK-1" || current.CustomerCode != "" {
		t.Fatalf("order not linked to the parcel: %+v", current)
	}

	// On a delivery list, before pickup, or assigned to another customer:
	// no TB3.2.
	if job := handOver(parcel("DH-LISTED-1", "903")); job.State != "skipped" || len(carrierEvents("DH-LISTED-1")) != 0 {
		t.Fatalf("listed order got TB3.2: %+v", job)
	}
	if job := handOver(parcel("DH-LINK-1", "901")); job.State != "skipped" {
		t.Fatalf("parcel waiting for pickup got TB3.2: %+v", job)
	}
	other := parcel("DH-LINK-1", "903")
	db.Model(&other).Updates(map[string]any{"customer_code": "KH2", "assigned_at": now, "debt_state": trackingOnly})
	if job := handOver(other); job.State != "skipped" || len(carrierEvents("DH-LINK-1")) != 0 {
		t.Fatalf("order of another customer got TB3.2: %+v", job)
	}

	// Staff link the order: the customer comes from it, and TB3.2 follows.
	unlinked := parcel("SHOP-NOTE", "904")
	if _, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), unlinked.ID, IdentityInput{OrderCode: "DH-LINK-2", CustomerCode: "KH2"}); !errors.Is(err, errOrderCustomerMismatch) {
		t.Fatalf("assigned an order of another customer: %v", err)
	}
	if _, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), unlinked.ID, IdentityInput{OrderCode: "NO-SUCH-ORDER"}); !errors.Is(err, errOrderUnknown) {
		t.Fatalf("linked an unknown order: %v", err)
	}
	linked, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), unlinked.ID, IdentityInput{OrderCode: "dh-link-2"})
	if err != nil || linked.CustomerCode != "KH1" || linked.OrderCode != "DH-LINK-2" || linked.AssignedAt == nil || linked.DebtState != trackingOnly {
		t.Fatalf("order link did not assign the parcel: %+v, %v", linked, err)
	}
	var job models.DropshipNotice
	if err := db.Where("shipment_id = ? AND kind = ?", unlinked.ID, pickupNotice).Take(&job).Error; err != nil || job.State != "queued" {
		t.Fatalf("linked parcel's TB3.2 not queued: %+v, %v", job, err)
	}
	if err := service.sendNotice(ctx, job); err != nil || len(carrierEvents("DH-LINK-2")) != 1 {
		t.Fatalf("linked parcel's TB3.2 not handed over: %v", err)
	}

	// An assigned parcel is completed, never changed.
	tracked := parcel("", "905")
	if _, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), tracked.ID, IdentityInput{CustomerCode: "KH1"}); err != nil {
		t.Fatal(err)
	}
	completed, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), tracked.ID, IdentityInput{OrderCode: "DH-PICK-1"})
	if err != nil || completed.OrderCode != "DH-PICK-1" || completed.CustomerCode != "KH1" {
		t.Fatalf("order not linked to an assigned parcel: %+v, %v", completed, err)
	}
	if _, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), tracked.ID, IdentityInput{OrderCode: "DH-LINK-2"}); !errors.Is(err, errState) {
		t.Fatalf("changed a linked order: %v", err)
	}
	if again, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), tracked.ID, IdentityInput{OrderCode: "DH-PICK-1"}); err != nil || again.OrderCode != "DH-PICK-1" {
		t.Fatalf("repeated completion not idempotent: %+v, %v", again, err)
	}
	// Delivered before the link: no TB3.2 ("on its way" would be wrong).
	var delivered int64
	db.Model(&models.DropshipNotice{}).Where("shipment_id = ? AND kind = ?", tracked.ID, pickupNotice).Count(&delivered)
	if delivered != 0 {
		t.Fatal("delivered parcel queued a TB3.2")
	}

	// TB3.2 switched off: the hand-over stops there.
	setting(cloudifyorders.KeyDeliveryNotifyKinds, cloudifyorders.KindDeliveryStarted)
	if job := handOver(parcel("DH-PICK-1", "903")); job.State != "skipped" {
		t.Fatalf("TB3.2 off but handed over: %+v", job)
	}
}

// Billing an imported parcel: the expense voucher waits for the carrier's
// confirmed fee and carries the order, on the VietQR account chosen for
// dropship fees.
func TestBillImportedParcelMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN is not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.DropshipConnection{}, &models.DropshipShipment{}, &models.DropshipNotice{}, &models.DropshipShipmentEvent{},
		&models.DropshipVoucherJob{}, &models.Tenant{}, &models.Channel{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CRMGroupOwner{},
		&models.ZaloCustomer{}, &models.CachedCustomer{}, &models.AppSetting{}, &models.CloudifyOrderSnapshot{}, &models.CloudifyOrderEvent{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	service := New(db, uuid.NewString()[:32])
	tenant := uuid.NewString()
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tenant)
	scope := accountingScope{Branch: "Chi nhánh 1", Fingerprint: "fixture-" + tenant[:8]}
	prepare, check := prepareAccounting, checkAccountingScope
	prepareAccounting = func(context.Context, *gorm.DB, string, string) (accountingScope, error) { return scope, nil }
	checkAccountingScope = func(_ context.Context, _ *gorm.DB, _, _ string, got accountingScope) error {
		if got != scope {
			return errors.New("scope changed")
		}
		return nil
	}
	t.Cleanup(func() { prepareAccounting, checkAccountingScope = prepare, check })
	now := time.Now().UTC().Truncate(time.Second)
	profiles, _ := json.Marshal(cloudifyorders.PaymentProfileConfig{
		Profiles: []cloudifyorders.PaymentProfile{
			{ID: "receipt", Name: "Tiền hàng", Description: "Thu tiền đơn hàng", PaymentAccount: cloudifyorders.PaymentAccount{BankBIN: "970436", AccountNo: "1110011", AccountName: "CONG TY BBI"}},
			{ID: "fees", Name: "Phí dropship", Description: "Thu phí giao hàng chi hộ", PaymentAccount: cloudifyorders.PaymentAccount{BankBIN: "970436", AccountNo: "2220022", AccountName: "CONG TY BBI"}},
		},
		ReceiptProfileID: "receipt", DropshipProfileID: "fees",
	})
	if err := db.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: cloudifyorders.KeyPaymentProfiles, ValuePlain: string(profiles), CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.CloudifyOrderSnapshot{TenantID: tenant, OrderID: 1, OrderCode: "DH-BILL-1", CustomerCode: "KH1", CustomerERPLabel: "KH1",
		Status: "1", Fingerprint: strings.Repeat("0", 64), FirstSeenAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	db.Create(&models.CachedCustomer{ID: uuid.NewString(), TenantID: tenant, MA: "KH1", HO_VA_TEN: "Shop Một"})
	connection := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "goship", Enabled: true}
	if err := db.Create(&connection).Error; err != nil {
		t.Fatal(err)
	}
	parcel := func(reference, status string) models.DropshipShipment {
		t.Helper()
		id := uuid.NewString()
		row := models.DropshipShipment{
			ID: id, TenantID: tenant, ConnectionID: connection.ID, RequestID: id, ClientRef: "RX" + strings.ToUpper(strings.ReplaceAll(id, "-", "")[:24]),
			Origin: carrierOrigin, Provider: "goship", OrderReference: "EXT-" + id, CarrierReference: reference, CarrierCode: "GS" + strings.ToUpper(id[:8]),
			CarrierStatus: status, Carrier: "ghn", State: "created", DebtState: awaitingIdentity,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row
	}
	operator := uuid.NewString()

	billed := parcel("DH-BILL-1", "903")
	row, err := service.AssignIdentity(ctx, tenant, operator, billed.ID, IdentityInput{OrderCode: "DH-BILL-1", BillShipping: true})
	if err != nil || !row.BillShipping || row.DebtState != "awaiting_fee" || row.CustomerCode != "KH1" || row.OrderCode != "DH-BILL-1" ||
		row.AccountingScope != scope.Fingerprint || row.AccountingBranch != scope.Branch {
		t.Fatalf("billing not started: %+v, %v", row, err)
	}
	fee := int64(32000)
	// Goship confirms the fee and the billing terms (shop pays, no COD).
	if _, err := service.saveCarrier(ctx, row, CarrierOrder{Code: row.CarrierCode, Status: "904", Fee: &fee, Source: sourceWebhook}); err != nil {
		t.Fatal(err)
	}
	var expense models.DropshipVoucherJob
	if err := db.Where("shipment_id = ? AND kind = ?", row.ID, "expense").Take(&expense).Error; err != nil {
		t.Fatal(err)
	}
	if expense.Amount != fee || expense.BankAccount != "2220022" || expense.Memo != "CQA dropship "+row.ClientRef+" - DH-BILL-1 - "+row.CarrierCode {
		t.Fatalf("expense voucher = %+v", expense)
	}
	if input := voucherJobInput(row, expense); input.Memo != expense.Memo || input.CustomerCode != "KH1" {
		t.Fatalf("voucher input = %+v", input)
	}
	current, _ := service.shipment(ctx, tenant, row.ID)
	if current.DebtState != "expense_queued" || current.PaymentAccountSuffix != "0022" {
		t.Fatalf("shipment after the fee = %+v", current)
	}
	if _, err := service.openPinnedVoucherGateway(ctx, current); err == nil {
		t.Fatal("opened the ERP without its configuration")
	}

	// A tracking-only parcel can start billing; a cancelled one cannot.
	tracked := parcel("", "903")
	if _, err := service.AssignIdentity(ctx, tenant, operator, tracked.ID, IdentityInput{CustomerCode: "KH1"}); err != nil {
		t.Fatal(err)
	}
	if upgraded, err := service.AssignIdentity(ctx, tenant, operator, tracked.ID, IdentityInput{BillShipping: true}); err != nil ||
		!upgraded.BillShipping || upgraded.DebtState != "awaiting_fee" {
		t.Fatalf("tracking-only parcel not billed: %+v, %v", upgraded, err)
	}
	if _, err := service.AssignIdentity(ctx, tenant, operator, tracked.ID, IdentityInput{}); !errors.Is(err, errState) {
		t.Fatalf("billing switched off: %v", err)
	}
	var refused *Fault
	if _, err := service.AssignIdentity(ctx, tenant, operator, parcel("", "914").ID, IdentityInput{CustomerCode: "KH1", BillShipping: true}); !errors.As(err, &refused) ||
		refused.Code != "dropship_shipment_not_billable" {
		t.Fatalf("billed a cancelled parcel: %v", err)
	}
	if _, err := service.AssignIdentity(ctx, tenant, operator, parcel("", "903").ID, IdentityInput{CustomerCode: "NOBODY", BillShipping: true}); !errors.Is(err, errCustomerUnknown) {
		t.Fatalf("billed an unknown customer: %v", err)
	}
	var jobs int64
	db.Model(&models.DropshipVoucherJob{}).Where("shipment_id = ?", tracked.ID).Count(&jobs)
	if jobs != 0 {
		t.Fatal("billing queued an expense before the carrier confirmed the fee")
	}
}
