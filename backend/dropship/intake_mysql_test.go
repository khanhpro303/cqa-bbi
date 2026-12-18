package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestIdentitySelection(t *testing.T) {
	first, second := uuid.NewString(), uuid.NewString()
	groups := []GroupView{
		{ID: first, CustomerCodes: []string{"S148", "S149"}},
		{ID: second, CustomerCodes: []string{"S148"}},
	}
	for _, test := range []struct {
		name        string
		input       IdentityInput
		group, code string
		err         error
	}{
		{"group only", IdentityInput{CRMGroupID: second}, second, "S148", nil},
		{"code only", IdentityInput{CustomerCode: "S149"}, first, "S149", nil},
		{"code needs group", IdentityInput{CustomerCode: "S148"}, "", "", errIdentityChoice},
		{"group needs code", IdentityInput{CRMGroupID: first}, "", "", errIdentityChoice},
		{"explicit linked pair", IdentityInput{CRMGroupID: first, CustomerCode: "S148"}, first, "S148", nil},
		{"unlinked pair", IdentityInput{CRMGroupID: second, CustomerCode: "S149"}, "", "", errGroup},
		{"unknown group", IdentityInput{CRMGroupID: uuid.NewString()}, "", "", errGroup},
	} {
		t.Run(test.name, func(t *testing.T) {
			group, code, err := identitySelection(groups, test.input)
			if !errors.Is(err, test.err) || group != test.group || code != test.code {
				t.Fatalf("got group=%s code=%s err=%v", group, code, err)
			}
		})
	}
}

type inboxTransport func(*http.Request) (*http.Response, error)

func (send inboxTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return send(request)
}

func inboxJSON(body any) (*http.Response, error) {
	message, err := json.Marshal(body)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(message)))}, err
}

func TestCarrierInboxMySQL(t *testing.T) {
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
	if err := db.AutoMigrate(&models.DropshipConnection{}, &models.DropshipShipment{}, &models.DropshipShipmentEvent{}, &models.DropshipNotice{},
		&models.DropshipVoucherJob{}, &models.Tenant{}, &models.Channel{}, &models.ZaloCustomer{}, &models.CRMGroup{},
		&models.CRMGroupCustomerCode{}, &models.CRMGroupOwner{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	service := New(db, uuid.NewString()[:32])
	tenant := uuid.NewString()
	operator := uuid.NewString()
	connection := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "ghn", ShopID: "36", Enabled: true}
	connection.Token, err = pkg.Encrypt([]byte(uuid.NewString()), service.Key)
	if err != nil {
		t.Fatal(err)
	}
	webhookKey := uuid.NewString()
	connection.WebhookSecret, err = pkg.Encrypt([]byte(webhookKey), service.Key)
	if err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "zalo_oa",
		CredentialsEncrypted: connection.Token, Metadata: "{}", IsActive: true}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, Name: "Đại lý thử", CustomerCode: "S148", ChannelID: channel.ID, ZaloGroupID: "fixture-group"}
	tenantRecord := models.Tenant{ID: tenant, Name: "Kho thử", Slug: tenant, Settings: "{}"}
	for _, record := range []any{&tenantRecord, &connection, &channel, &group} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	events, err := realtime.Subscribe(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	otherEvents, err := realtime.Subscribe(ctx, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	expectEvent := func() {
		t.Helper()
		select {
		case event := <-events:
			if event != realtime.EventDropshipShipmentsUpdated {
				t.Fatalf("unexpected event %q", event)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("shipment change not published")
		}
	}
	noEvent := func() {
		t.Helper()
		select {
		case event := <-events:
			t.Fatalf("duplicate change signal %q", event)
		case event := <-otherEvents:
			t.Fatalf("different tenant received change signal %q", event)
		default:
		}
	}
	var modified atomic.Int64
	modified.Store(1)
	var spoofShop atomic.Bool
	var earlyBookingWithRef atomic.Bool
	var sandboxConnectionID string
	var upstreamCalls atomic.Int64
	service.Client = &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		upstreamCalls.Add(1)
		path := req.URL.Path
		switch {
		case strings.HasSuffix(path, "/create"):
			var body struct {
				Ref string `json:"client_order_code"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				return nil, err
			}
			var ref string
			code := "CQA-NO-REF"
			if earlyBookingWithRef.Load() {
				ref, code = body.Ref, "CQA-WITH-REF"
			}
			payload, _ := json.Marshal(map[string]string{"OrderCode": code, "ClientOrderCode": ref})
			if err := service.Webhook(req.Context(), sandboxConnectionID, WebhookRequest{ContentType: "application/json", Authorization: "", SharedSecret: webhookKey, Body: payload}); err != nil {
				return nil, err
			}
			return inboxJSON(map[string]any{"code": 200, "data": map[string]any{"order_code": code, "total_fee": 14000}})
		case strings.HasSuffix(path, "/detail"):
			code := req.URL.Query().Get("order_code")
			status := "ready_to_pick"
			if modified.Load() > 1 || strings.HasPrefix(code, "CQA-") {
				status = "delivering"
			}
			shop := 36
			if spoofShop.Load() {
				shop = 77
			}
			ref := "APP-WAREHOUSE"
			if code == "CQA-NO-REF" {
				ref = ""
			} else if code == "CQA-WITH-REF" {
				var booking models.DropshipShipment
				err := db.Where("tenant_id = ? AND order_reference = ?", tenant, "ORDER-WITH-REF").Take(&booking).Error
				if err != nil {
					return nil, err
				}
				ref = booking.ClientRef
			}
			return inboxJSON(map[string]any{"code": 200, "data": map[string]any{
				"order_code": code, "client_order_code": ref, "shop_id": shop, "status": status, "payment_type_id": 1, "cod_amount": 0,
				"updated_date": time.Unix(modified.Load(), 0).UTC().Format(time.RFC3339),
			}})
		case strings.HasSuffix(path, "/soc"):
			return inboxJSON(map[string]any{"code": 200, "data": map[string]any{
				"order_code": req.URL.Query().Get("order_code"), "detail": map[string]int{"total": 15000},
			}})
		case strings.HasSuffix(path, "/services/shipment/v2/APP-GHTK"):
			return inboxJSON(map[string]any{"success": true, "order": map[string]any{
				"label_id": "APP-GHTK", "partner_id": "", "status": "4", "ship_money": 19300, "is_freeship": "1", "pick_money": 0, "modified": "2026-12-13 10:40:00",
			}})
		case strings.HasSuffix(path, "/getOrder"):
			if req.URL.Query().Get("code") != "VNPOST-APP-REF" {
				return nil, errors.New("wrong VNPost lookup reference")
			}
			return inboxJSON([]any{map[string]any{"results": []any{map[string]any{
				"itemCode": "VNPOST-APP-01", "saleOrderCode": "VNPOST-APP-REF", "senderCode": "VNPOST-FIXTURE",
				"status": 1, "totalFee": 24000,
			}}}})
		default:
			return nil, fmt.Errorf("unexpected fixture path %s", path)
		}
	})}
	send := func(code string) error {
		body, _ := json.Marshal(map[string]any{"OrderCode": code, "Status": "delivered", "Fee": map[string]int{"Total": 99999}})
		return service.Webhook(ctx, connection.ID, WebhookRequest{ContentType: "application/json", Authorization: "", SharedSecret: webhookKey, Body: body})
	}
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tenant)
	for _, credential := range []string{"", uuid.NewString()} {
		err := service.Webhook(ctx, connection.ID, WebhookRequest{ContentType: "application/json", Authorization: "", SharedSecret: credential, Body: []byte(`{"OrderCode":"APP-001"}`)})
		if !errors.Is(err, errWebhookUnauthorized) {
			t.Fatalf("GHN accepted callback without a valid secret: %v", err)
		}
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("rejected callbacks made %d upstream requests", upstreamCalls.Load())
	}
	noEvent()
	spoofShop.Store(true)
	if err := send("OTHER-SHOP"); !errors.Is(err, errLookup) {
		t.Fatalf("accepted order from wrong GHN shop: %v", err)
	}
	spoofShop.Store(false)
	var wg sync.WaitGroup
	const replayCount = 12
	failures := make(chan error, replayCount)
	for range replayCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			failures <- send("APP-001")
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := service.List(ctx, tenant, "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected exactly 1 stored shipment, got %d (%v)", len(rows), err)
	}
	row := rows[0]
	if row.DebtState != awaitingIdentity || row.CarrierStatus != "ready_to_pick" || row.CarrierFee == nil ||
		*row.CarrierFee != 15000 || row.CarrierReference != "APP-WAREHOUSE" || row.CustomerCode != "" {
		t.Fatalf("incorrect unassigned carrier shipment: %+v", row)
	}
	expectEvent()
	noEvent()
	assertCount := func(model any, count int64) {
		t.Helper()
		var got int64
		if err := db.Model(model).Where("shipment_id = ?", row.ID).Count(&got).Error; err != nil || got != count {
			t.Fatalf("expected %d %T for shipment, got %d (%v)", count, model, got, err)
		}
	}
	assertCount(&models.DropshipNotice{}, 0)
	assertCount(&models.DropshipVoucherJob{}, 0)

	if _, err := service.AssignIdentity(ctx, uuid.NewString(), operator, row.ID, IdentityInput{CustomerCode: "S148"}); !errors.Is(err, errMissing) {
		t.Fatalf("cross-tenant identity assignment: %v", err)
	}
	bound, err := service.AssignIdentity(ctx, tenant, operator, row.ID, IdentityInput{CustomerCode: "S148"})
	if err != nil || bound.CRMGroupID != group.ID || bound.AssignedAt == nil || bound.AssignedBy != operator || bound.DebtState != trackingOnly {
		t.Fatalf("wrong assigned identity: %+v, %v", bound, err)
	}
	expectEvent()
	if _, err := service.AssignIdentity(ctx, tenant, operator, row.ID, IdentityInput{CRMGroupID: group.ID}); err != nil {
		t.Fatal(err)
	}
	noEvent()
	assertCount(&models.DropshipNotice{}, 1)
	assertCount(&models.DropshipVoucherJob{}, 0)

	modified.Store(2)
	if err := send("APP-001"); err != nil {
		t.Fatal(err)
	}
	expectEvent()
	modified.Store(1)
	if err := send("APP-001"); err != nil {
		t.Fatal(err)
	}
	noEvent()
	current, err := service.shipment(ctx, tenant, row.ID)
	if err != nil || current.CarrierStatus != "delivering" || current.CRMGroupID != group.ID {
		t.Fatalf("stale webhook or wrong CRM group: %+v, %v", current, err)
	}
	// The tracking notice, the delivering milestone and the hand-over of the
	// order's TB3.2 notice (the carrier has the parcel).
	assertCount(&models.DropshipNotice{}, 3)
	var pickup models.DropshipNotice
	if err := db.Where("shipment_id = ? AND kind = ?", row.ID, pickupNotice).Take(&pickup).Error; err != nil || pickup.State != "queued" {
		t.Fatalf("pickup hand-over not queued: %+v, %v", pickup, err)
	}

	// A positive fee on another imported shipment still waits for affirmative assignment.
	if err := send("APP-BILLED"); err != nil {
		t.Fatal(err)
	}
	expectEvent()
	var billed models.DropshipShipment
	if err := db.Where("connection_id = ? AND carrier_code = ?", connection.ID, "APP-BILLED").Take(&billed).Error; err != nil {
		t.Fatal(err)
	}
	// Billing needs the verified ERP setup this test does not have.
	var refused *Fault
	if _, err := service.AssignIdentity(ctx, tenant, operator, billed.ID, IdentityInput{CRMGroupID: group.ID, BillShipping: true}); !errors.As(err, &refused) ||
		refused.Code != "dropship_erp_required" && refused != errUnsupportedTenant {
		t.Fatalf("billed an imported shipment without the ERP setup: %v", err)
	}
	noEvent()
	for range 2 {
		result, err := service.AssignIdentity(ctx, tenant, operator, billed.ID, IdentityInput{CRMGroupID: group.ID})
		if err != nil || result.DebtState != trackingOnly {
			t.Fatalf("imported shipment not linked for tracking: %s, %v", result.DebtState, err)
		}
	}
	expectEvent()
	noEvent()
	assertCount(&models.DropshipVoucherJob{}, 0)

	// Test the authenticated Viettel format independently, including no user reference.
	viettel := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "viettelpost", Enabled: true}
	callbackCredential := uuid.NewString()
	viettel.WebhookSecret, err = pkg.Encrypt([]byte(callbackCredential), service.Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&viettel).Error; err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"TOKEN": callbackCredential, "DATA": map[string]any{
		"ORDER_NUMBER": "VTP-APP-01", "ORDER_STATUS": -100, "ORDER_STATUSDATE": "13/12/2026 10:30:00",
	}})
	if err := service.Webhook(ctx, viettel.ID, WebhookRequest{ContentType: "application/json", Authorization: "configured-header", SharedSecret: "", Body: body}); err != nil {
		t.Fatal(err)
	}
	expectEvent()
	if err := service.Webhook(ctx, viettel.ID, WebhookRequest{ContentType: "application/json", Authorization: "configured-header", SharedSecret: "", Body: body}); err != nil {
		t.Fatal(err)
	}
	noEvent()

	// A missing create response cannot establish ownership of a later callback.
	pending := models.DropshipShipment{
		ID: uuid.NewString(), TenantID: tenant, ConnectionID: viettel.ID, RequestID: uuid.NewString(),
		ClientRef: "DS-VIETTEL-MISSING-RESPONSE", OrderReference: "TEST-VIETTEL-REPLAY",
		Provider: viettel.Provider, State: "unconfirmed", DebtState: "awaiting_fee",
		CRMGroupID: group.ID, ChannelID: group.ChannelID, ZaloGroupID: group.ZaloGroupID, CustomerCode: group.CustomerCode,
	}
	if err := db.Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	viettelEvent := func(orderReference string) error {
		body, err := json.Marshal(map[string]any{"TOKEN": callbackCredential, "DATA": map[string]any{
			"ORDER_NUMBER": "VTP-APP-02", "ORDER_REFERENCE": orderReference,
			"ORDER_STATUS": 500, "ORDER_STATUSDATE": "13/12/2026 10:31:00",
		}})
		if err != nil {
			t.Fatal(err)
		}
		return service.Webhook(ctx, viettel.ID, WebhookRequest{ContentType: "application/json", Authorization: "configured-header", SharedSecret: "", Body: body})
	}
	var callbackFault *Fault
	if err := viettelEvent(""); !errors.As(err, &callbackFault) || callbackFault.Status != http.StatusServiceUnavailable {
		t.Fatalf("ambiguous callback must request redelivery, got %v", err)
	}
	noEvent()
	if err := viettelEvent(pending.ClientRef); err != nil {
		t.Fatal(err)
	}
	expectEvent()
	if err := viettelEvent(""); err != nil {
		t.Fatalf("known carrier code must reconcile without a reference: %v", err)
	}
	noEvent()
	var reconciled []models.DropshipShipment
	if err := db.Where("connection_id = ? AND carrier_code = ?", viettel.ID, "VTP-APP-02").Find(&reconciled).Error; err != nil ||
		len(reconciled) != 1 || reconciled[0].ID != pending.ID || reconciled[0].State != "created" {
		t.Fatalf("Viettel callback created a separate inbox shipment: %+v, %v", reconciled, err)
	}

	for _, test := range []struct {
		provider, shop, body, code string
		sandbox                    bool
	}{
		{"ghtk", "", "label_id=APP-GHTK&status_id=1", "APP-GHTK", false},
		{"vnpost", "VNPOST-FIXTURE", `{"signature":"fixture","data":[{"saleOrderCode":"VNPOST-APP-REF","itemCode":"VNPOST-APP-01"}]}`, "VNPOST-APP-01", true},
	} {
		channel := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: test.provider, Enabled: true,
			ShopID: test.shop, Token: connection.Token, WebhookSecret: connection.WebhookSecret, Sandbox: test.sandbox}
		if err := db.Create(&channel).Error; err != nil {
			t.Fatal(err)
		}
		contentType := "application/json"
		if test.provider == "ghtk" {
			contentType = "application/x-www-form-urlencoded"
		}
		before := upstreamCalls.Load()
		err := service.Webhook(ctx, channel.ID, WebhookRequest{ContentType: contentType, Authorization: "", SharedSecret: "", Body: []byte(test.body)})
		if !errors.Is(err, errWebhookUnauthorized) || upstreamCalls.Load() != before {
			t.Fatalf("%s callback without a secret reached the carrier: %v", test.provider, err)
		}
		for range 2 {
			if err := service.Webhook(ctx, channel.ID, WebhookRequest{ContentType: contentType, Authorization: "", SharedSecret: webhookKey, Body: []byte(test.body)}); err != nil {
				t.Fatalf("%s import: %v", test.provider, err)
			}
		}
		expectEvent()
		noEvent()
		var count int64
		if err := db.Model(&models.DropshipShipment{}).Where("connection_id = ? AND carrier_code = ? AND debt_state = ?",
			channel.ID, test.code, awaitingIdentity).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%s import created %d unassigned shipments (%v)", test.provider, count, err)
		}
	}

	sandbox := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "ghn", Enabled: true, Sandbox: true,
		ShopID: connection.ShopID, Token: connection.Token, WebhookSecret: connection.WebhookSecret}
	if err := db.Model(&connection).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&sandbox).Error; err != nil {
		t.Fatal(err)
	}
	sandboxConnectionID = sandbox.ID
	for _, withRef := range []bool{false, true} {
		earlyBookingWithRef.Store(withRef)
		orderRef, code := "ORDER-NO-REF", "CQA-NO-REF"
		if withRef {
			orderRef, code = "ORDER-WITH-REF", "CQA-WITH-REF"
		}
		input := Input{Provider: "ghn", Sandbox: &sandbox.Sandbox, RequestID: uuid.NewString(), CRMGroupID: group.ID,
			CustomerCode: "S148", OrderReference: orderRef,
			Recipient: Address{Name: "Khách thử", Phone: strings.Repeat("1", 10), Address: "Địa chỉ thử", Province: "Tỉnh thử", Ward: "Phường thử"},
			Parcel:    Parcel{Description: "Mẫu thử", WeightGrams: 100, LengthCM: 1, WidthCM: 1, HeightCM: 1},
		}
		booking, err := service.Create(ctx, tenant, operator, input)
		if err != nil || booking.State != "created" || booking.CarrierStatus != "delivering" || booking.Origin != "cqa" || booking.CarrierCode != code {
			t.Fatalf("booking response overwrote webhook or used imported identity: %+v, %v", booking, err)
		}
		var count int64
		if err := db.Model(&models.DropshipShipment{}).Where("connection_id = ? AND carrier_code = ?", sandbox.ID, code).
			Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("booking and webhook created %d shipments (%v)", count, err)
		}
	}
}

func TestDropshipSearchFindsOlderShipmentsByExactTenantReference(t *testing.T) {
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
	if err := database.AutoMigrate(&models.DropshipShipment{}); err != nil {
		t.Fatal(err)
	}
	tenant, otherTenant := uuid.NewString(), uuid.NewString()
	now := time.Now()
	old := models.DropshipShipment{
		ID: uuid.NewString(), TenantID: tenant, ConnectionID: uuid.NewString(), RequestID: uuid.NewString(),
		ClientRef: "DS-OLD", OrderReference: "ORDER-OLD", CarrierReference: "CARRIER-OLD", CarrierCode: "TRACK-OLD",
		CreatedAt: now.Add(-time.Hour),
	}
	other := old
	other.ID, other.TenantID, other.ConnectionID = uuid.NewString(), otherTenant, uuid.NewString()
	rows := []models.DropshipShipment{old, other}
	for i := range 251 {
		id := uuid.NewString()
		rows = append(rows, models.DropshipShipment{
			ID: id, TenantID: tenant, ConnectionID: old.ConnectionID, RequestID: id, ClientRef: id,
			OrderReference: id, CreatedAt: now.Add(time.Duration(i) * time.Second),
		})
	}
	if err := database.CreateInBatches(&rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	service := New(database, "")
	recent, err := service.List(t.Context(), tenant, "")
	if err != nil || len(recent) != 250 {
		t.Fatalf("recent window: count=%d error=%v", len(recent), err)
	}
	for _, row := range recent {
		if row.ID == old.ID {
			t.Fatal("old record unexpectedly in recent window")
		}
	}
	for _, ref := range []string{old.OrderReference, old.ClientRef, old.CarrierReference, old.CarrierCode} {
		found, err := service.List(t.Context(), tenant, " "+ref+" ")
		if err != nil || len(found) != 1 || found[0].ID != old.ID {
			t.Fatalf("search %s: count=%d error=%v", ref, len(found), err)
		}
	}
	if found, err := service.List(t.Context(), tenant, "TRACK"); err != nil || len(found) != 0 {
		t.Fatalf("partial match: count=%d error=%v", len(found), err)
	}
}
