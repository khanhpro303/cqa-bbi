package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	cqadb "github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestGoshipWebhookLifecycleMySQL(t *testing.T) {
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
		&models.DropshipVoucherJob{}, &models.Tenant{}, &models.Channel{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.CRMGroupOwner{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	previous := cqadb.DB
	cqadb.DB = db // the app URL setting is read through the global handle
	t.Cleanup(func() { cqadb.DB = previous })
	t.Setenv("APP_URL", "")
	t.Setenv("CQA_DROPSHIP_PUBLIC_URL", "https://cqa.example.vn")
	service := New(db, uuid.NewString()[:32])
	tenant, operator := uuid.NewString(), uuid.NewString()
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tenant)
	secret := "goship-client-secret-" + uuid.NewString()
	token, _ := pkg.Encrypt([]byte("goship-token-"+uuid.NewString()), service.Key)
	sealed, _ := pkg.Encrypt([]byte(secret), service.Key)
	live := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "goship", Token: token, WebhookSecret: sealed, Enabled: true}
	sandbox := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "goship", Token: token, WebhookSecret: sealed, Enabled: true, Sandbox: true}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "zalo_oa", CredentialsEncrypted: token, Metadata: "{}", IsActive: true}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, Name: "Đại lý Goship", CustomerCode: "S200", ChannelID: channel.ID, ZaloGroupID: "goship-group"}
	for _, record := range []any{&models.Tenant{ID: tenant, Name: "BBI", Slug: tenant, Settings: "{}"}, &live, &sandbox, &channel, &group} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}

	payload := func(status string, at int64) []byte {
		var body map[string]any
		_ = json.Unmarshal([]byte(goshipSample), &body)
		body["status"], body["update_time"], body["payer"] = status, at, "1"
		if def, ok := statusOf("goship", status); ok {
			body["status_text"] = def.Label
		}
		data, _ := json.Marshal(body)
		return data
	}
	deliver := func(body []byte, signature string) error {
		return service.Webhook(ctx, live.ID, WebhookRequest{ContentType: "application/json", Signature: signature, Body: body})
	}
	count := func(model any, where string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := db.Model(model).Where(where, args...).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A forged or unsigned delivery changes nothing.
	body := payload("903", 1735700400)
	for _, signature := range []string{"", signGoship(body, []byte("someone-else-secret-xxxxxxxx"))} {
		if err := deliver(body, signature); !errors.Is(err, errWebhookUnauthorized) {
			t.Fatalf("unsigned delivery: %v", err)
		}
	}
	if count(&models.DropshipShipment{}, "connection_id = ?", live.ID) != 0 {
		t.Fatal("a forged webhook created a shipment")
	}

	if err := deliver(body, signGoship(body, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	var row models.DropshipShipment
	if err := db.Where("connection_id = ? AND carrier_code = ?", live.ID, "GS6ZE234V6").Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	view := ViewOf(row)
	if row.Origin != carrierOrigin || row.Carrier != "ghn" || row.TrackingCode != "GAPBLXAE" || row.CarrierReference != "SML-003749" ||
		row.CarrierStatus != "903" || row.DebtState != awaitingIdentity || row.CarrierFee == nil || *row.CarrierFee != 35650 ||
		row.TrackingURL != "https://donhang.ghn.vn/?order_code=GAPBLXAE" {
		t.Fatalf("stored shipment = %+v", row)
	}
	if view.Phase != PhaseInTransit || view.CarrierName != "Giao Hàng Nhanh" || view.DisplayCode != "GAPBLXAE" ||
		view.DetailValues["weight"] != float64(2360) || view.DetailValues["return_sorting_code"] != "HN-01-01-TM01" {
		t.Fatalf("view = %+v", view)
	}
	var stamped models.DropshipConnection
	if db.Take(&stamped, "id = ?", live.ID).Error != nil || stamped.LastWebhookAt == nil {
		t.Fatal("webhook health was not recorded")
	}

	// Redelivery is idempotent; a late, older status joins the timeline only.
	if err := deliver(body, signGoship(body, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	older := payload("901", 1735690000)
	if err := deliver(older, signGoship(older, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	events, err := service.Events(ctx, tenant, row.ID)
	if err != nil || len(events) != 2 || events[0].Code != "903" || events[1].Code != "901" || events[1].Phase != PhasePickup {
		t.Fatalf("timeline = %+v, %v", events, err)
	}
	if current, _ := service.shipment(ctx, tenant, row.ID); current.CarrierStatus != "903" {
		t.Fatalf("older webhook moved status to %s", current.CarrierStatus)
	}

	// After staff link the dealer, milestones notify the group.
	if _, err := service.AssignIdentity(ctx, tenant, operator, row.ID, IdentityInput{CustomerCode: "S200"}); err != nil {
		t.Fatal(err)
	}
	delivering := payload("904", 1735710000)
	if err := deliver(delivering, signGoship(delivering, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	if count(&models.DropshipNotice{}, "shipment_id = ? AND kind = ?", row.ID, "delivery_started") != 1 ||
		count(&models.DropshipNotice{}, "shipment_id = ? AND kind = ?", row.ID, "tracking") != 1 {
		t.Fatal("milestone notices were not queued")
	}
	if count(&models.DropshipVoucherJob{}, "shipment_id = ?", row.ID) != 0 {
		t.Fatal("a tracking-only shipment was billed")
	}
	if found, err := service.List(ctx, tenant, "GAPBLXAE"); err != nil || len(found) != 1 || found[0].ID != row.ID {
		t.Fatalf("search by carrier tracking code = %d, %v", len(found), err)
	}

	// A booking error for a saved shipment lands on its timeline.
	failure := []byte(`{"order_id":"SML-003749","shipment_code":"GS6ZE234V6","shipment_status":null,"error":"Sai địa chỉ","carrier_error":null,"update_time":1735720000}`)
	if err := deliver(failure, signGoship(failure, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	if count(&models.DropshipShipmentEvent{}, "shipment_id = ? AND phase = ?", row.ID, PhaseException) != 1 {
		t.Fatal("booking error not on the timeline")
	}

	// The search API reads the shipment back with its full history.
	var calls atomic.Int64
	service.Client = &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.Header.Get("Authorization") == "" || !strings.HasPrefix(req.URL.String(), goshipProductionBaseURL) {
			t.Errorf("unexpected request %s", req.URL)
		}
		switch {
		case strings.HasSuffix(req.URL.Path, "/shipments/search"):
			if req.URL.Query().Get("code") != "GS6ZE234V6" {
				t.Errorf("search code = %s", req.URL.RawQuery)
			}
			return inboxJSON(map[string]any{"code": 200, "status": "success", "data": []any{map[string]any{
				"id": "GS6ZE234V6", "order_id": "SML-003749", "carrier_name": "Giao hàng nhanh", "carrier_code": "GAPBLXAE",
				"total_fee": 36000, "delivery_fee": 30000, "status_code": 905, "status_text": "Giao thành công", "payer": 1,
				"address_to": map[string]any{"name": "Trần Văn B", "phone": "0987131313", "district": "Huyện Chương Mỹ", "city": "Hà Nội"},
				"history": []any{
					map[string]any{"status": 903, "status_text": "Đã lấy hàng", "updated_time": 1735700400},
					map[string]any{"status": 905, "status_text": "Giao thành công", "status_desc": "Đã giao", "updated_time": 1735720500},
				},
			}}})
		default:
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
	})}
	refreshed, err := service.Refresh(ctx, tenant, row.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.CarrierStatus != "905" || *refreshed.CarrierFee != 36000 || ViewOf(refreshed).DetailValues["recipient_phone"] != "•••••••313" ||
		ViewOf(refreshed).DetailValues["recipient_area"] != "Huyện Chương Mỹ, Hà Nội" {
		t.Fatalf("refreshed = %+v %+v", refreshed, ViewOf(refreshed).DetailValues)
	}
	// 903 at the same moment is already on the timeline; 905 is new.
	if n := count(&models.DropshipShipmentEvent{}, "shipment_id = ?", row.ID); n != 5 {
		t.Fatalf("timeline has %d events, want 5", n)
	}
	if count(&models.DropshipNotice{}, "shipment_id = ? AND kind = ?", row.ID, "delivery_done") != 1 {
		t.Fatal("delivery_done notice not queued")
	}
	// A delivered shipment is not reopened by an event without a newer time,
	// but the rest of that update (its fee) still goes through.
	var replayBody map[string]any
	_ = json.Unmarshal(payload("904", refreshed.CarrierUpdatedAt.Unix()), &replayBody)
	replayBody["fee"] = 37000
	replay, _ := json.Marshal(replayBody)
	if err := deliver(replay, signGoship(replay, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	if current, _ := service.shipment(ctx, tenant, row.ID); current.CarrierStatus != "905" || current.CarrierFee == nil || *current.CarrierFee != 37000 {
		t.Fatalf("same-time replay: status %s fee %v", current.CarrierStatus, current.CarrierFee)
	}

	// A booking CQA abandoned (the carrier refused it after Goship accepted)
	// stays rejected when Goship reports on that attempt later.
	rejected := models.DropshipShipment{ID: uuid.NewString(), TenantID: tenant, ConnectionID: live.ID, RequestID: uuid.NewString(),
		ClientRef: "DSABANDONED1", Provider: "goship", OrderReference: "SO-ABANDONED", CustomerCode: "S200", CreatedBy: operator,
		State: "rejected", DebtState: "awaiting_fee", Details: []byte(`{"_abandoned":"GSABANDON1"}`)}
	if err := db.Create(&rejected).Error; err != nil {
		t.Fatal(err)
	}
	late := []byte(`{"order_id":"DSABANDONED1","shipment_code":"GSABANDON1","shipment_status":null,"error":"Hãng từ chối","carrier_error":null,"update_time":1735720000}`)
	if err := deliver(late, signGoship(late, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	if current, _ := service.shipment(ctx, tenant, rejected.ID); current.State != "rejected" || current.CarrierCode != "" ||
		count(&models.DropshipShipment{}, "connection_id = ? AND carrier_code = ?", live.ID, "GSABANDON1") != 0 || count(&models.DropshipNotice{}, "shipment_id = ?", rejected.ID) != 0 {
		t.Fatalf("an abandoned attempt revived the shipment: %+v", current)
	}
	// Both environments stay on, so the booking form lets staff pick one.
	if views, err := service.Connections(ctx, tenant, false); err != nil ||
		!slices.ContainsFunc(views, func(v ConnectionView) bool {
			return v.Provider == "goship" && slices.Equal(v.BookingEnvironments, []bool{false, true})
		}) {
		t.Fatalf("booking environments = %+v, %v", views, err)
	}
	// Carrier credentials alone decide which environments a company can use.
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", uuid.NewString())
	if views, _ := service.Connections(ctx, tenant, false); !slices.ContainsFunc(views, func(v ConnectionView) bool {
		return v.Provider == "goship" && slices.Equal(v.BookingEnvironments, []bool{false, true})
	}) {
		t.Fatalf("booking environments of a non-accounting tenant = %+v", views)
	}
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tenant)

	// A booking error for a shipment CQA has not seen yet still lands, as an
	// incident, and its internal error text stays out of the timeline.
	unseen := []byte(`{"order_id":"SML-9","shipment_code":"GSNEWERR1","shipment_status":null,"error":"Sai địa chỉ","carrier_error":"raw carrier reply","update_time":1735720000}`)
	if err := deliver(unseen, signGoship(unseen, []byte(secret))); err != nil {
		t.Fatal(err)
	}
	var failed models.DropshipShipment
	if err := db.Where("connection_id = ? AND carrier_code = ?", live.ID, "GSNEWERR1").Take(&failed).Error; err != nil || ViewOf(failed).Phase != PhaseException {
		t.Fatalf("unseen booking error = %+v, %v", failed, err)
	}
	if count(&models.DropshipShipmentEvent{}, "shipment_id = ? AND description LIKE ?", failed.ID, "%raw carrier%") != 0 {
		t.Fatal("a carrier error reached the timeline")
	}

	// Saving the sandbox keeps production receiving.
	if err := service.SaveConnection(ctx, tenant, "goship", ConnectionInput{Enabled: true, Sandbox: true}); err != nil {
		t.Fatal(err)
	}
	if db.Take(&stamped, "id = ?", live.ID).Error != nil || !stamped.Enabled {
		t.Fatal("saving the Goship sandbox turned production off")
	}

	// Admin actions: register CQA's endpoint once, then simulate in sandbox.
	var registered atomic.Bool
	service.Client = &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(req.URL.Path, "/webhooks") {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
		ours := webhookURL(live.ID)
		if req.Method == http.MethodPost {
			var input map[string]string
			_ = json.NewDecoder(req.Body).Decode(&input)
			if input["endpoint"] != ours {
				t.Errorf("registered endpoint %q", input["endpoint"])
			}
			registered.Store(true)
			return inboxJSON(map[string]any{"code": 200, "data": map[string]any{"id": 12, "event": "Tất cả", "endpoint": ours}})
		}
		hooks := []any{map[string]any{"id": 3, "event": "Tất cả", "endpoint": "https://other.example/hook"}}
		if registered.Load() {
			hooks = append(hooks, map[string]any{"id": 12, "event": "Tất cả", "endpoint": ours})
		}
		return inboxJSON(map[string]any{"code": 200, "data": hooks})
	})}
	t.Setenv("CQA_DROPSHIP_PUBLIC_URL", "")
	if _, err := service.RunConnectionAction(ctx, tenant, "goship", ActionRegisterWebhook, ActionInput{RequestHost: "cqa.example.vn"}); !errors.Is(err, errWebhookInsecure) || registered.Load() {
		t.Fatalf("registration without a server-configured origin: %v", err)
	}
	t.Setenv("CQA_DROPSHIP_PUBLIC_URL", "https://cqa.example.vn")
	if _, err := service.RunConnectionAction(ctx, tenant, "goship", ActionRegisterWebhook, ActionInput{RequestHost: "evil.example:443"}); !errors.Is(err, errWebhookElsewhere) || registered.Load() {
		t.Fatalf("registration to another host: %v", err)
	}
	result, err := service.RunConnectionAction(ctx, tenant, "goship", ActionRegisterWebhook, ActionInput{RequestHost: "CQA.example.vn"})
	if err != nil || !result.Registered || !registered.Load() {
		t.Fatalf("register = %+v, %v", result, err)
	}
	if db.Take(&stamped, "id = ?", live.ID).Error != nil || stamped.WebhookRef != "12" {
		t.Fatalf("webhook ref = %q", stamped.WebhookRef)
	}
	if result, err := service.RunConnectionAction(ctx, tenant, "goship", ActionTest, ActionInput{}); err != nil || !result.Registered || len(result.Webhooks) != 2 {
		t.Fatalf("test = %+v, %v", result, err)
	}
	// After the app moved to another address, a test keeps the saved id and
	// removal still deletes the webhook CQA registered, by that id.
	var deleted []string
	service.Client = &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodDelete {
			deleted = append(deleted, req.URL.Path)
			return inboxJSON(map[string]any{"code": 200})
		}
		if req.Method == http.MethodPost {
			return inboxJSON(map[string]any{"code": 200, "data": map[string]any{"id": 13, "event": "Tất cả", "endpoint": webhookURL(live.ID)}})
		}
		return inboxJSON(map[string]any{"code": 200, "data": []any{
			map[string]any{"id": 3, "event": "Tất cả", "endpoint": "https://other.example/hook"},
			map[string]any{"id": 12, "event": "Tất cả", "endpoint": "https://old-cqa.example.vn/api/v1/dropship/webhook/" + live.ID},
		}})
	})}
	if result, err := service.RunConnectionAction(ctx, tenant, "goship", ActionTest, ActionInput{}); err != nil || result.Registered {
		t.Fatalf("test after the move = %+v, %v", result, err)
	}
	if db.Take(&stamped, "id = ?", live.ID).Error != nil || stamped.WebhookRef != "12" {
		t.Fatalf("a test forgot the saved webhook id: %q", stamped.WebhookRef)
	}
	// Registering again replaces the old address's webhook.
	if _, err := service.RunConnectionAction(ctx, tenant, "goship", ActionRegisterWebhook, ActionInput{RequestHost: "cqa.example.vn"}); err != nil ||
		len(deleted) != 1 || !strings.HasSuffix(deleted[0], "/webhooks/12") {
		t.Fatalf("re-register deleted %v, %v", deleted, err)
	}
	if db.Take(&stamped, "id = ?", live.ID).Error != nil || stamped.WebhookRef != "13" {
		t.Fatalf("webhook ref after re-register = %q", stamped.WebhookRef)
	}
	deleted = nil
	if err := db.Model(&stamped).UpdateColumn("webhook_ref", "12").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.RunConnectionAction(ctx, tenant, "goship", ActionUnregisterWebhook, ActionInput{}); err != nil ||
		len(deleted) != 1 || !strings.HasSuffix(deleted[0], "/webhooks/12") {
		t.Fatalf("unregister deleted %v, %v", deleted, err)
	}
	if db.Take(&stamped, "id = ?", live.ID).Error != nil || stamped.WebhookRef != "" {
		t.Fatalf("webhook ref after removal = %q", stamped.WebhookRef)
	}
	if _, err := service.RunConnectionAction(ctx, tenant, "goship", ActionSimulateWebhook, ActionInput{}); !errors.Is(err, errSandboxOnly) {
		t.Fatalf("simulation on production: %v", err)
	}
	if _, err := service.RunConnectionAction(ctx, tenant, "ghn", ActionTest, ActionInput{}); !errors.Is(err, errActionUnsupported) {
		t.Fatalf("unsupported action: %v", err)
	}
	simulated, err := service.RunConnectionAction(ctx, tenant, "goship", ActionSimulateWebhook, ActionInput{Sandbox: true, Status: "902"})
	if err != nil || !simulated.OK || simulated.Shipment == nil || !simulated.Shipment.Sandbox || simulated.Shipment.Phase != PhasePickup {
		t.Fatalf("simulate = %+v, %v", simulated, err)
	}
	next, err := service.RunConnectionAction(ctx, tenant, "goship", ActionSimulateWebhook, ActionInput{Sandbox: true, Code: simulated.Shipment.CarrierCode, Status: "905"})
	if err != nil || next.Shipment == nil || next.Shipment.ID != simulated.Shipment.ID || next.Shipment.Phase != PhaseDelivered {
		t.Fatalf("simulate next = %+v, %v", next, err)
	}

	// The AI reads the inbox at once: one customer's shipments only, newest
	// events first, test shipments only when the turn is a dry run.
	mine, err := FindForAgent(ctx, db, tenant, AgentQuery{Customers: []string{"S200"}, Since: time.Now().AddDate(0, 0, -14), Limit: 20, EventsPerItem: 3})
	if err != nil || mine.Total != 1 || mine.Shipments[0].View.ID != row.ID || mine.ByPhase[PhaseDelivered] != 1 ||
		len(mine.Shipments[0].Events) != 3 || !slices.ContainsFunc(mine.Shipments[0].Events, func(e models.DropshipShipmentEvent) bool { return e.Code == "905" }) {
		t.Fatalf("customer read = %+v, %v", mine, err)
	}
	if other, err := FindForAgent(ctx, db, tenant, AgentQuery{Customers: []string{"S999"}, Limit: 20}); err != nil || other.Total != 0 {
		t.Fatalf("another customer read %d shipments, %v", other.Total, err)
	}
	if none, _ := FindForAgent(ctx, db, tenant, AgentQuery{Customers: []string{}, Limit: 20}); none.Total != 0 {
		t.Fatal("an empty customer scope read shipments")
	}
	live1, _ := FindForAgent(ctx, db, tenant, AgentQuery{Status: "delivered", Limit: 20, EventsPerItem: 2})
	both, _ := FindForAgent(ctx, db, tenant, AgentQuery{Status: "delivered", IncludeSandbox: true, Limit: 20, EventsPerItem: 2})
	if live1.Total != 1 || both.Total != 2 || len(both.Shipments[0].Events) != 2 || len(both.Shipments[1].Events) != 2 {
		t.Fatalf("sandbox filter: live %d, with sandbox %+v", live1.Total, both)
	}
	if byCode, _ := FindForAgent(ctx, db, tenant, AgentQuery{Search: "GAPBLXAE", Status: "problem"}); byCode.Total != 0 {
		t.Fatal("a delivered shipment matched the problem filter")
	}
}

// A carrier callback that arrives before the booking reply becomes its own
// shipment; when the booking adopts it, the timeline moves along.
func TestEarlyCallbackTimelineFollowsTheBookingMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN is not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.DropshipConnection{}, &models.DropshipShipment{}, &models.DropshipShipmentEvent{}, &models.Tenant{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	service := New(db, uuid.NewString()[:32])
	tenant := uuid.NewString()
	token, _ := pkg.Encrypt([]byte("ghn-token"), service.Key)
	connection := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "ghn", Token: token, ShopID: "1", Enabled: true}
	for _, record := range []any{&models.Tenant{ID: tenant, Name: "BBI", Slug: tenant, Settings: "{}"}, &connection} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	code := "GHN-EARLY-" + uuid.NewString()[:8]
	if _, err := service.syncCarrier(ctx, carrierHint(connection), CarrierOrder{Code: code, Status: "picked", UpdatedAt: &at, Source: sourceWebhook}, false, nil); err != nil {
		t.Fatal(err)
	}
	var early models.DropshipShipment
	if err := db.Where("connection_id = ? AND carrier_code = ?", connection.ID, code).Take(&early).Error; err != nil || early.Origin != carrierOrigin {
		t.Fatalf("early callback = %+v, %v", early, err)
	}
	reservation := models.DropshipShipment{
		ID: uuid.NewString(), TenantID: tenant, ConnectionID: connection.ID, RequestID: uuid.NewString(), ClientRef: "DS-" + code,
		OrderReference: "DH-EARLY", Provider: "ghn", State: "unconfirmed", DebtState: "awaiting_fee", CustomerCode: "S1",
	}
	if err := db.Create(&reservation).Error; err != nil {
		t.Fatal(err)
	}
	later := at.Add(time.Hour)
	if _, err := service.syncCarrier(ctx, reservation, CarrierOrder{Code: code, Reference: reservation.ClientRef, Status: "delivering", UpdatedAt: &later, Source: sourceLookup}, false, nil); err != nil {
		t.Fatal(err)
	}
	var left, moved int64
	db.Model(&models.DropshipShipmentEvent{}).Where("shipment_id = ?", early.ID).Count(&left)
	db.Model(&models.DropshipShipmentEvent{}).Where("shipment_id = ? AND code = ?", reservation.ID, "picked").Count(&moved)
	if left != 0 || moved != 1 {
		t.Fatalf("timeline left on the callback: %d, moved to the booking: %d", left, moved)
	}
}

func TestTenantConnectedMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN is not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&models.DropshipConnection{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	previous := cqadb.DB
	cqadb.DB = db
	t.Cleanup(func() { cqadb.DB = previous })
	tenant, other := uuid.NewString(), uuid.NewString()
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", "")

	accountingOn := func(id string) bool {
		t.Helper()
		settings, err := New(db, "").AccountingSettings(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return settings.Enabled
	}
	if TenantConnected(tenant) || accountingOn(tenant) {
		t.Fatal("a new tenant has no carrier yet")
	}
	if err := db.Create(&models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "goship"}).Error; err != nil {
		t.Fatal(err)
	}
	if !TenantConnected(tenant) || TenantConnected(other) || accountingOn(tenant) {
		t.Fatal("a saved carrier connection turns shipping on for its own tenant only, without accounting")
	}
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", other)
	t.Setenv("CQA_DROPSHIP_ACCOUNTING_ENABLED", "false")
	if !TenantConnected(other) || accountingOn(other) {
		t.Fatal("legacy tool visibility must not imply that accounting is enabled")
	}
	if err := New(db, "").SaveAccountingSettings(t.Context(), tenant, AccountingSettings{Enabled: true, BranchField: "branch_id", BranchID: 8}); err != nil {
		t.Fatal(err)
	}
	if !accountingOn(tenant) || accountingOn(other) {
		t.Fatal("accounting must only be enabled for the configured company")
	}
}

// Exercise the live booking path without contacting a real carrier or ERP.
func TestLiveBookingWithoutAccountingMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_DROPSHIP_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_DROPSHIP_TEST_MYSQL_DSN is not set")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&models.AppSetting{}, &models.DropshipConnection{}, &models.DropshipShipment{}, &models.DropshipShipmentEvent{},
		&models.DropshipNotice{}, &models.DropshipVoucherJob{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}, &models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	service := New(db, uuid.NewString()[:32])
	tenant, other, user := uuid.NewString(), uuid.NewString(), uuid.NewString()
	token, err := pkg.Encrypt([]byte("test-token"), service.Key)
	if err != nil {
		t.Fatal(err)
	}
	conn := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "goship", Token: token, Enabled: true}
	if err := db.Create(&conn).Error; err != nil {
		t.Fatal(err)
	}
	config := AccountingSettings{Enabled: true, BranchField: "branch_id", BranchID: 7}
	if err := service.SaveAccountingSettings(ctx, other, config); err != nil {
		t.Fatal(err)
	}
	var posts int
	code := "GSLIVE001"
	service.Client = &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		switch req.Method + " " + req.URL.Host + req.URL.Path {
		case "POST api.goship.io/api/v2/shipments":
			posts++
			if code == "" {
				return goshipReply(422, `{"code":422,"status":"error"}`)
			}
			return inboxJSON(map[string]any{"code": 200, "id": code, "shipment_status": 901, "cod": 0})
		case "GET api.goship.io/api/v2/shipments/search":
			return inboxJSON(map[string]any{"code": 200, "data": []any{map[string]any{"id": code, "status_code": 901, "total_fee": 22000, "payer": 1, "cod": 0}}})
		}
		t.Errorf("unexpected carrier request %s", req.URL)
		return nil, errCarrier
	})}
	sandbox := false
	input := Input{
		Sandbox: &sandbox, RequestID: uuid.NewString(), Provider: "goship", CustomerCode: "LOCAL1", OrderReference: "SO-1", Quote: "cmF0ZQ==",
		Sender:    Address{Name: "Shop", Phone: "0913131313", Address: "195 Thạch Bàn", Province: "Hà Nội", Ward: "Ba Đình", ProvinceCode: "100", WardCode: "10010"},
		Recipient: Address{Name: "B", Phone: "0912121212", Address: "51 Lê Đại Hành", Province: "HCM", Ward: "Sài Gòn", ProvinceCode: "700", WardCode: "70010"},
		Parcel:    Parcel{Description: "Áo", WeightGrams: 500, LengthCM: 20, WidthCM: 15, HeightCM: 10},
	}
	if _, err := service.Create(ctx, other, user, input); !errors.Is(err, errConnect) || posts != 0 {
		t.Fatalf("a company cannot use another company's carrier: %v, posts=%d", err, posts)
	}
	row, err := service.Create(ctx, tenant, user, input)
	if err != nil || row.State != "created" || row.Sandbox || row.DebtState != trackingOnly || row.AccountingScope != "" ||
		row.BillShipping || row.CarrierFee == nil || *row.CarrierFee != 22000 || posts != 1 {
		t.Fatalf("live booking = %+v, %v, posts=%d", row, err, posts)
	}
	if err := service.SaveAccountingSettings(ctx, tenant, config); err != nil {
		t.Fatal(err)
	}
	replay, err := service.Create(ctx, tenant, user, input)
	if err != nil || replay.ID != row.ID || posts != 1 {
		t.Fatalf("replayed booking = %+v, %v, posts=%d", replay, err, posts)
	}
	fee := int64(27000)
	updated, err := service.saveCarrier(ctx, row, CarrierOrder{Code: row.CarrierCode, Status: "903", Fee: &fee, BillingTermsMismatch: true})
	if err != nil || updated.DebtState != trackingOnly || updated.FeeReview || updated.CarrierStatus != "903" || updated.CarrierFee == nil || *updated.CarrierFee != fee {
		t.Fatalf("tracking-only callback after enabling accounting = %+v, %v", updated, err)
	}
	var jobs int64
	if err := db.Model(&models.DropshipVoucherJob{}).Where("shipment_id = ?", row.ID).Count(&jobs).Error; err != nil || jobs != 0 {
		t.Fatalf("unexpected voucher jobs=%d, err=%v", jobs, err)
	}
	input.RequestID, input.OrderReference = uuid.NewString(), "SO-2"
	var fault *Fault
	expected := false
	input.ExpectedAccounting = &expected
	if _, err := service.Create(ctx, tenant, user, input); !errors.As(err, &fault) || fault.Code != "dropship_accounting_changed" || posts != 1 {
		t.Fatalf("stale booking mode accepted: %v, posts=%d", err, posts)
	}
	expected = true
	if _, err := service.Create(ctx, tenant, user, input); !errors.Is(err, errCustomerUnknown) || posts != 1 {
		t.Fatalf("billed order skipped customer verification: %v, posts=%d", err, posts)
	}
	if err := db.Create(&models.CachedCustomer{ID: uuid.NewString(), TenantID: tenant, MA: input.CustomerCode, HO_VA_TEN: "Shop"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, tenant, user, input); !errors.As(err, &fault) || fault.Code != "dropship_erp_required" || posts != 1 {
		t.Fatalf("billed order skipped ERP verification: %v, posts=%d", err, posts)
	}

	// With accounting explicitly enabled, a verified booking still goes
	// through the existing fee confirmation and voucher queue.
	prepare, check := prepareAccounting, checkAccountingScope
	t.Cleanup(func() { prepareAccounting, checkAccountingScope = prepare, check })
	scope := accountingScope{Branch: "Shop", Fingerprint: tenant}
	prepareAccounting = func(context.Context, *gorm.DB, string, string) (accountingScope, error) { return scope, nil }
	checkAccountingScope = func(_ context.Context, _ *gorm.DB, id, _ string, got accountingScope) error {
		if got != scope || id != tenant {
			return errInvalid
		}
		return nil
	}
	if _, err := service.Create(ctx, tenant, user, input); !errors.Is(err, errBank) || posts != 1 {
		t.Fatalf("missing payment account: %v, posts=%d", err, posts)
	}
	for key, value := range map[string]string{
		cloudifyorders.KeyPaymentAccountNo: "1000234", cloudifyorders.KeyPaymentBankBIN: "970422", cloudifyorders.KeyPaymentAccountName: "SHOP TEST",
	} {
		if err := db.Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	code = "GSLIVE002"
	billed, err := service.Create(ctx, tenant, user, input)
	if err != nil || billed.DebtState != "expense_queued" || billed.AccountingScope != scope.Fingerprint || posts != 2 {
		t.Fatalf("billed live booking = %+v, %v, posts=%d", billed, err, posts)
	}
	if err := db.Model(&models.DropshipVoucherJob{}).Where("shipment_id = ? AND kind = ?", billed.ID, "expense").Count(&jobs).Error; err != nil || jobs != 1 {
		t.Fatalf("expected one shipping expense, got %d, err=%v", jobs, err)
	}
	for _, retry := range []struct {
		ref    string
		enable bool
	}{{"GSLIVE003", true}, {"GSLIVE004", false}} {
		t.Run(retry.ref, func(t *testing.T) {
			setMode := func(on bool) {
				t.Helper()
				config.Enabled, expected = on, on
				if err := service.SaveAccountingSettings(ctx, tenant, config); err != nil {
					t.Fatal(err)
				}
			}
			setMode(!retry.enable)
			input.RequestID, input.OrderReference = uuid.NewString(), retry.ref
			before := posts
			code = ""
			rejected, err := service.Create(ctx, tenant, user, input)
			if err != nil || rejected.State != "rejected" {
				t.Fatalf("expected rejection, got %s, %v", rejected.State, err)
			}
			setMode(retry.enable)
			code = retry.ref
			// A refusal carrying financial evidence must stay pinned.
			if err := db.Model(&rejected).UpdateColumn("expense_ref", "existing").Error; err != nil {
				t.Fatal(err)
			}
			if _, err := service.Create(ctx, tenant, user, input); !errors.As(err, &fault) || fault.Code != "dropship_erp_required" || posts != before+1 {
				t.Fatalf("retry moved an existing expense: %v, posts=%d", err, posts-before)
			}
			if err := db.Model(&rejected).UpdateColumn("expense_ref", nil).Error; err != nil {
				t.Fatal(err)
			}
			created, err := service.Create(ctx, tenant, user, input)
			if err != nil || created.State != "created" || created.ID != rejected.ID || created.ClientRef != rejected.ClientRef || posts != before+2 {
				t.Fatalf("retry after mode change: state=%s, err=%v, posts=%d", created.State, err, posts-before)
			}
			if retry.enable {
				if created.DebtState != "expense_queued" || created.AccountingScope != scope.Fingerprint {
					t.Fatalf("retry lost accounting: %+v", created)
				}
			} else if created.DebtState != trackingOnly || created.AccountingScope != "" || created.AccountingBranch != "" {
				t.Fatalf("retry retained accounting: %+v", created)
			}
		})
	}
}
