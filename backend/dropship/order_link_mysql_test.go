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
		&models.CachedCustomer{}, &models.AppSetting{}, &models.CloudifyOrderSnapshot{}, &models.CloudifyOrderEvent{}, &models.CloudifyOrderExportSnapshot{}, &models.CloudifyDeliverySnapshot{}); err != nil {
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
	for i, code := range []string{"DH-PICK-1", "DH-LISTED-1", "DH-LINK-1", "DH-LINK-2", "ĐH000016", "DH-SLIP-1"} {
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

	// A delivery list line Cloudify could not tie to its order names only
	// the export slip; the order's packing notice knows the slip.
	if err := db.Create(&models.CloudifyOrderEvent{ID: uuid.NewString(), TenantID: tenant, DedupKey: uuid.NewString()[:32] + uuid.NewString()[:32],
		Kind: cloudifyorders.KindOrderPacked, Source: cloudifyorders.SourcePoll, OrderCode: "DH-SLIP-1", ExportSlipCodes: "PXK-0077, PXK-0078",
		DeliveryStatus: cloudifyorders.DeliverySkipped, CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	slipOnly, _ := json.Marshal([]map[string]any{{"line_id": 2, "list_id": 2, "so_bang_ke": "BKGH10", "phieu_xuat": "PXK-0078"}})
	if err := db.Create(&models.CloudifyOrderEvent{ID: uuid.NewString(), TenantID: tenant, DedupKey: uuid.NewString()[:32] + uuid.NewString()[:32],
		Kind: cloudifyorders.KindDeliveryStarted, Source: cloudifyorders.SourcePoll, DeliveryData: string(slipOnly),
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

	// The Goship reference alone never decides whose order a parcel
	// carries: an unassigned parcel waits for staff.
	picked := parcel("DH-PICK-1", "903")
	if job := handOver(picked); job.State != "skipped" || len(carrierEvents("DH-PICK-1")) != 0 {
		t.Fatalf("unassigned parcel handed over: %+v", job)
	}
	// Assigned to the order's customer: the reference links the order and
	// TB3.2 goes, once.
	if _, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), picked.ID, IdentityInput{CustomerCode: "KH1"}); err != nil {
		t.Fatal(err)
	}
	var pickJob models.DropshipNotice
	if err := db.Where("shipment_id = ? AND kind = ?", picked.ID, pickupNotice).Take(&pickJob).Error; err != nil || pickJob.State != "queued" {
		t.Fatalf("assignment did not reopen the hand-over: %+v, %v", pickJob, err)
	}
	if err := service.sendNotice(ctx, pickJob); err != nil {
		t.Fatal(err)
	}
	if again := handOver(picked); again.State != "sent" || !strings.HasPrefix(again.MessageID, "event:") || len(carrierEvents("DH-PICK-1")) != 1 {
		t.Fatalf("pickup not handed over exactly once: %+v", again)
	}
	stored := carrierEvents("DH-PICK-1")[0]
	lines := cloudifyorders.DeliveryEventLines(stored)
	if stored.CustomerCode != "KH1" || stored.Source != cloudifyorders.SourceCarrier || len(lines) != 1 ||
		lines[0].TrackingCode != picked.TrackingCode || lines[0].TrackingURL != picked.TrackingURL || lines[0].Carrier == "" ||
		lines[0].CustomerMA != "KH1" {
		t.Fatalf("TB3.2 event = %+v / %+v", stored, lines)
	}
	if current, _ := service.shipment(ctx, tenant, picked.ID); current.OrderCode != "DH-PICK-1" || current.CustomerCode != "KH1" {
		t.Fatalf("order not linked to the parcel: %+v", current)
	}
	// Assigned to another customer than the reference's order: no TB3.2,
	// no link.
	elsewhere := parcel("DH-LINK-1", "903")
	if _, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), elsewhere.ID, IdentityInput{CustomerCode: "KH2"}); err != nil {
		t.Fatal(err)
	}
	if job := handOver(elsewhere); job.State != "skipped" || len(carrierEvents("DH-LINK-1")) != 0 {
		t.Fatalf("order of another customer got TB3.2: %+v", job)
	}
	if current, _ := service.shipment(ctx, tenant, elsewhere.ID); current.OrderCode != "" {
		t.Fatalf("linked the order of another customer: %+v", current)
	}

	// Cloudify's own codes start with Đ.
	vietnamese := parcel("", "903")
	if linked, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), vietnamese.ID, IdentityInput{OrderCode: "ĐH000016"}); err != nil ||
		linked.OrderCode != "ĐH000016" || linked.CustomerCode != "KH1" {
		t.Fatalf("Cloudify order code not linked: %+v, %v", linked, err)
	}
	if link, err := service.OrderLink(ctx, tenant, "ĐH000016"); err != nil || link.CustomerCode != "KH1" {
		t.Fatalf("order link preview = %+v, %v", link, err)
	}

	// A delivery list line naming only the order's export slip counts.
	if onList, err := cloudifyorders.OrderOnDeliveryList(ctx, db, tenant, "DH-SLIP-1", now); err != nil || !onList {
		t.Fatalf("slip-only delivery line missed: %v, %v", onList, err)
	}
	if onList, err := cloudifyorders.OrderOnDeliveryList(ctx, db, tenant, "DH-LINK-2", now); err != nil || onList {
		t.Fatalf("order off the lists reported listed: %v, %v", onList, err)
	}

	// A job whose parcel is gone (merged into its booking) is dropped.
	orphan := models.DropshipNotice{ID: uuid.NewString(), ShipmentID: uuid.NewString(), Kind: pickupNotice, State: "queued", NextAttempt: now}
	if err := db.Create(&orphan).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.sendNotice(ctx, orphan); err != nil {
		t.Fatal(err)
	}
	if db.Where("id = ?", orphan.ID).Take(&orphan); orphan.State != "skipped" {
		t.Fatalf("orphan notice job = %+v", orphan)
	}

	// A worker using an old read must not discard a newer assignment.
	stale := parcel("", "903")
	if err := queuePickup(db, stale.ID); err != nil {
		t.Fatal(err)
	}
	var staleJob models.DropshipNotice
	if err := db.Where("shipment_id = ? AND kind = ?", stale.ID, pickupNotice).Take(&staleJob).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.AssignIdentity(ctx, tenant, uuid.NewString(), stale.ID, IdentityInput{OrderCode: "ĐH000016"}); err != nil {
		t.Fatal(err)
	}
	if err := service.handOverPickup(ctx, staleJob, stale); err != nil {
		t.Fatal(err)
	}
	if err := db.Take(&staleJob, "id = ?", staleJob.ID).Error; err != nil || staleJob.State != "queued" {
		t.Fatalf("stale read discarded new assignment: %+v, %v", staleJob, err)
	}
	if err := service.sendNotice(ctx, staleJob); err != nil || len(carrierEvents("ĐH000016")) != 1 {
		t.Fatalf("new assignment did not receive TB3.2: %v", err)
	}

	// On a delivery list, before pickup, or assigned to another customer:
	// no TB3.2.
	if job := handOver(parcel("DH-LISTED-1", "903")); job.State != "skipped" || len(carrierEvents("DH-LISTED-1")) != 0 {
		t.Fatalf("listed order got TB3.2: %+v", job)
	}
	if job := handOver(parcel("DH-LINK-1", "901")); job.State != "skipped" {
		t.Fatalf("parcel waiting for pickup got TB3.2: %+v", job)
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
	off := parcel("DH-LINK-2", "903")
	db.Model(&off).Updates(map[string]any{"customer_code": "KH1", "assigned_at": now, "debt_state": trackingOnly})
	if job := handOver(off); job.State != "skipped" {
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
		&models.ZaloCustomer{}, &models.CachedCustomer{}, &models.AppSetting{}, &models.CloudifyOrderSnapshot{}, &models.CloudifyOrderEvent{}, &models.CloudifyOrderExportSnapshot{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	service := New(db, uuid.NewString()[:32])
	tenant := uuid.NewString()
	if err := service.SaveAccountingSettings(ctx, tenant, AccountingSettings{Enabled: true, BranchField: "branch_id", BranchID: 7}); err != nil {
		t.Fatal(err)
	}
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
	// A later callback without a new fee cannot reuse an old, unverified one.
	if err := db.Model(&models.DropshipShipment{}).Where("id = ?", tracked.ID).Update("carrier_fee", fee).Error; err != nil {
		t.Fatal(err)
	}
	tracked, err = service.shipment(ctx, tenant, tracked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.saveCarrier(ctx, tracked, CarrierOrder{Code: tracked.CarrierCode, Status: "904", Source: sourceWebhook}); err != nil {
		t.Fatal(err)
	}

	// Viettel Post callback data cannot prove payer and COD for an imported booking.
	viettel := parcel("", "200")
	if err := db.Model(&viettel).Update("provider", "viettelpost").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.AssignIdentity(ctx, tenant, operator, viettel.ID, IdentityInput{CustomerCode: "KH1", BillShipping: true}); !errors.As(err, &refused) ||
		refused.Code != "dropship_shipment_not_billable" {
		t.Fatalf("billed an imported parcel whose terms cannot be verified: %v", err)
	}
	if assigned, err := service.AssignIdentity(ctx, tenant, operator, viettel.ID, IdentityInput{CustomerCode: "KH1"}); err != nil || assigned.CustomerCode != "KH1" {
		t.Fatalf("could not assign unverified parcel for tracking: %+v, %v", assigned, err)
	}

	var jobs int64
	db.Model(&models.DropshipVoucherJob{}).Where("shipment_id = ?", tracked.ID).Count(&jobs)
	if jobs != 0 {
		t.Fatal("billing queued an expense before the carrier confirmed the fee")
	}
}
