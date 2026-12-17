package dropship

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// A Goship booking the carrier refuses is abandoned: recorded, cancelled at
// Goship, and booked again only once nothing of it is live there. Callbacks
// wait while a booking is in flight and never revive an abandoned attempt.
func TestAbandonedBookingIsCancelledBeforeARetryMySQL(t *testing.T) {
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
		&models.Tenant{}, &models.Channel{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	service := New(db, uuid.NewString()[:32])
	tenant := uuid.NewString()
	token, _ := pkg.Encrypt([]byte("goship-sandbox-token"), service.Key)
	secret := "goship-client-secret-" + uuid.NewString()
	sealed, _ := pkg.Encrypt([]byte(secret), service.Key)
	connection := models.DropshipConnection{ID: uuid.NewString(), TenantID: tenant, Provider: "goship", Token: token, WebhookSecret: sealed, Enabled: true, Sandbox: true}
	for _, record := range []any{&models.Tenant{ID: tenant, Name: "Shop Thử", Slug: tenant, Settings: "{}"}, &connection} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}

	var posts, deletes atomic.Int32
	var deleteFails, deleteRefused atomic.Bool
	deleteFails.Store(true)
	refuse := atomic.Bool{}
	refuse.Store(true)
	service.Client = &http.Client{Transport: inboxTransport(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/shipments"):
			posts.Add(1)
			if refuse.Load() {
				return inboxJSON(map[string]any{"code": 200, "id": "GSERR1", "shipment_status": 900, "carrier_error": "Hãng không nhận tuyến"})
			}
			id := "GSOK2"
			if posts.Load() > 2 {
				id = fmt.Sprintf("GSOK%d", posts.Load())
			}
			return inboxJSON(map[string]any{"code": 200, "id": id, "shipment_status": 900, "shipment_status_txt": "Chờ duyệt", "fee": 22000, "cod": 0})
		case req.Method == http.MethodDelete:
			deletes.Add(1)
			if deleteRefused.Load() {
				return inboxJSON(map[string]any{"code": 422, "status": "error", "message": "Không thể hủy"})
			}
			if deleteFails.Load() {
				return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
			}
			return inboxJSON(map[string]any{"code": 200, "status": "success"})
		case strings.HasSuffix(req.URL.Path, "/shipments/search"):
			return inboxJSON(map[string]any{"code": 200, "data": []any{
				map[string]any{"id": "GSERR1", "order_id": req.URL.Query().Get("code"), "status_code": 1000},
				map[string]any{"id": "GSOK2", "order_id": req.URL.Query().Get("code"), "status_code": 900, "total_fee": 22000, "payer": 1},
				map[string]any{"id": fmt.Sprintf("GSOK%d", posts.Load()), "order_id": req.URL.Query().Get("code"), "status_code": 900, "total_fee": 22000, "payer": 1},
			}})
		}
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})}

	sandbox := true
	input := Input{
		Sandbox: &sandbox, RequestID: uuid.NewString(), Provider: "goship", CustomerCode: "KH1", OrderReference: "SO-" + uuid.NewString()[:8],
		Quote:     "cmF0ZQ==",
		Sender:    Address{Name: "Shop", Phone: "0913131313", Address: "195 Thạch Bàn", Province: "Hà Nội", Ward: "Ba Đình", ProvinceCode: "100", WardCode: "10010"},
		Recipient: Address{Name: "B", Phone: "0912121212", Address: "51 Lê Đại Hành", Province: "HCM", Ward: "Sài Gòn", ProvinceCode: "700", WardCode: "70010"},
		Parcel:    Parcel{Description: "Áo", WeightGrams: 500, LengthCM: 20, WidthCM: 15, HeightCM: 10},
	}

	// The carrier refuses; the cancel fails, so it stays pending.
	row, err := service.Create(ctx, tenant, uuid.NewString(), input)
	if err != nil || row.State != "rejected" || posts.Load() != 1 || deletes.Load() != 1 {
		t.Fatalf("refused booking = %+v, %v (posts %d, deletes %d)", row, err, posts.Load(), deletes.Load())
	}
	if !abandonedCode(row, "GSERR1") || strings.Join(detailCodes(row, detailCancelPending), " ") != "GSERR1" ||
		ViewOf(row).DetailValues[detailRejection] != "Goship: Hãng không nhận tuyến" {
		t.Fatalf("recorded attempt = %s", row.Details)
	}

	// A late callback about the abandoned attempt changes nothing.
	callback, _ := json.Marshal(map[string]any{"order_id": row.ClientRef, "shipment_code": "GSERR1", "shipment_status": nil,
		"error": "Hãng từ chối", "update_time": time.Now().Unix()})
	if err := service.Webhook(ctx, connection.ID, WebhookRequest{ContentType: "application/json", Signature: signGoship(callback, []byte(secret)), Body: callback}); err != nil {
		t.Fatal(err)
	}
	if current, _ := service.shipment(ctx, tenant, row.ID); current.State != "rejected" || current.CarrierCode != "" {
		t.Fatalf("callback revived the attempt: %+v", current)
	}

	// A retry first cancels the attempt; while Goship still has it, nothing
	// new is booked.
	refuse.Store(false)
	if _, err := service.Create(ctx, tenant, uuid.NewString(), input); !errors.Is(err, errCancelPending) || posts.Load() != 1 {
		t.Fatalf("retry with a live attempt: %v (posts %d)", err, posts.Load())
	}
	deleteFails.Store(false)
	row, err = service.Create(ctx, tenant, uuid.NewString(), input)
	if err != nil || row.State != "created" || row.CarrierCode != "GSOK2" || posts.Load() != 2 {
		t.Fatalf("retry = %+v, %v (posts %d)", row, err, posts.Load())
	}
	if len(detailCodes(row, detailCancelPending)) != 0 || ViewOf(row).DetailValues[detailRejection] != nil || !abandonedCode(row, "GSERR1") {
		t.Fatalf("details after the retry = %s", row.Details)
	}

	// An explicit refusal gives staff the old code and blocks replacement.
	refuse.Store(true)
	deleteRefused.Store(true)
	other := input
	other.RequestID, other.OrderReference = uuid.NewString(), "SO-"+uuid.NewString()[:8]
	row, err = service.Create(ctx, tenant, uuid.NewString(), other)
	if err != nil || row.State != "rejected" || strings.Join(detailCodes(row, detailCancelPending), " ") != "GSERR1" ||
		ViewOf(row).DetailValues[detailCancelFailed] != "GSERR1" {
		t.Fatalf("refused cancel = %+v, %v", row, err)
	}
	refuse.Store(false)
	wrongCustomer := other
	wrongCustomer.CustomerCode = "KH2"
	beforeDeletes := deletes.Load()
	if _, err := service.Create(ctx, tenant, uuid.NewString(), wrongCustomer); !errors.Is(err, errReference) || deletes.Load() != beforeDeletes {
		t.Fatalf("attempt with a different customer touched Goship, err=%v deletes=%d", err, deletes.Load())
	}
	if _, err := service.Create(ctx, tenant, uuid.NewString(), other); !errors.Is(err, errCancelPending) || posts.Load() != 3 {
		t.Fatalf("retry after refused cancellation changed booking, err=%v posts=%d", err, posts.Load())
	}
	deleteRefused.Store(false)
	if row, err = service.Create(ctx, tenant, uuid.NewString(), other); err != nil || row.State != "created" ||
		row.CarrierCode != "GSOK4" || ViewOf(row).DetailValues[detailCancelFailed] != nil {
		t.Fatalf("retry after confirmed cancellation = %+v, %v", row, err)
	}

	// A callback or refresh for a booking still in flight is asked to come again.
	inFlight := models.DropshipShipment{ID: uuid.NewString(), TenantID: tenant, ConnectionID: connection.ID, RequestID: uuid.NewString(),
		ClientRef: "DSINFLIGHT1", Provider: "goship", Sandbox: true, OrderReference: "SO-FLIGHT", CustomerCode: "KH1", CreatedBy: uuid.NewString(),
		State: "creating", DebtState: "awaiting_fee"}
	if err := db.Create(&inFlight).Error; err != nil {
		t.Fatal(err)
	}
	early, _ := json.Marshal(map[string]any{"order_id": "DSINFLIGHT1", "shipment_code": "GSFLIGHT", "status": "900", "update_time": time.Now().Unix()})
	deliver := func() error {
		return service.Webhook(ctx, connection.ID, WebhookRequest{ContentType: "application/json", Signature: signGoship(early, []byte(secret)), Body: early})
	}
	var fault *Fault
	if err := deliver(); !errors.As(err, &fault) || fault.Status != http.StatusServiceUnavailable {
		t.Fatalf("callback during the booking: %v", err)
	}
	if _, err := service.Refresh(ctx, tenant, inFlight.ID, "GSFLIGHT"); !errors.Is(err, errBusy) {
		t.Fatalf("refresh during the booking: %v", err)
	}
	provisional := CarrierOrder{Code: "GSFLIGHT", Status: "900"}
	if _, err := service.syncCarrier(ctx, inFlight, provisional, false, &connection); !errors.Is(err, errBusy) {
		t.Fatalf("a lookup racing with the booking changed the shipment: %v", err)
	}
	// A booking stuck past the wait no longer holds its callbacks.
	if err := db.Model(&inFlight).UpdateColumn("updated_at", time.Now().Add(-3*time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if err := deliver(); err != nil {
		t.Fatal(err)
	}
	if current, _ := service.shipment(ctx, tenant, inFlight.ID); current.CarrierCode != "GSFLIGHT" {
		t.Fatalf("stale booking = %+v", current)
	}

	// A reply to an earlier cancellation cannot overwrite a later attempt.
	staleDetails, _ := mergeDetails(nil, map[string]any{detailCancelPending: "GSOLD"})
	newDetails, _ := mergeDetails(nil, map[string]any{detailCancelPending: "GSNEW"})
	stale := models.DropshipShipment{ID: uuid.NewString(), TenantID: tenant, ConnectionID: connection.ID,
		Provider: "goship", Sandbox: true, RequestID: uuid.NewString(), ClientRef: "DSSTALE",
		OrderReference: "SO-STALE", State: "rejected", Details: staleDetails}
	if err := db.Create(&stale).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.DropshipShipment{}).Where("id = ?", stale.ID).
		UpdateColumns(map[string]any{"version": stale.Version + 1, "details": newDetails}).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.cancelAbandoned(ctx, stale); !errors.Is(err, errCancelPending) {
		t.Fatalf("stale cancellation should require a fresh read: %v", err)
	}
	current, err := service.shipment(ctx, tenant, stale.ID)
	if err != nil || strings.Join(detailCodes(current, detailCancelPending), " ") != "GSNEW" {
		t.Fatalf("stale cancellation overwrote a newer attempt: %s, %v", current.Details, err)
	}
}
