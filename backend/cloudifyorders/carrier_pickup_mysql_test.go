package cloudifyorders

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// TB3.2: a parcel a carrier picked up becomes its order's notice, sent
// through the TB3 outbox, unless the order is on a delivery list.
func TestCarrierPickupNoticeMySQL(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CachedCustomer{}, &models.CloudifyOrderExportSnapshot{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	tenant := pkg.NewUUID()
	for _, order := range []models.CloudifyOrderSnapshot{
		{TenantID: tenant, OrderID: 11, OrderCode: "DHWS060343", CustomerCode: "KH1", CustomerERPLabel: "KH1", Status: "1", FirstSeenAt: now, UpdatedAt: now},
		{TenantID: tenant, OrderID: 12, OrderCode: "DHWS060344", CustomerCode: "KH1", CustomerERPLabel: "KH1", Status: "1", FirstSeenAt: now, UpdatedAt: now},
		{TenantID: tenant, OrderID: 13, OrderCode: "DHWS060345", CustomerCode: "KH1", CustomerERPLabel: "KH1", Status: "3", FirstSeenAt: now, UpdatedAt: now},
		// Saved before the ERP customer columns: no identity of its own.
		{TenantID: tenant, OrderID: 14, OrderCode: "ĐH000016", CustomerCode: "KH2", Status: "1", FirstSeenAt: now, UpdatedAt: now},
	} {
		if err := database.Create(&order).Error; err != nil {
			t.Fatal(err)
		}
	}
	database.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, MA: "KH1", HO_VA_TEN: "Shop Một"})

	order, found, err := FindLinkedOrder(ctx, database, tenant, " dhws060343 ", nil)
	if err != nil || !found || order.Code != "DHWS060343" || order.CustomerMA != "KH1" || order.CustomerName != "Shop Một" || order.Cancelled {
		t.Fatalf("snapshot order not linked: %+v %v %v", order, found, err)
	}
	if cancelled, _, _ := FindLinkedOrder(ctx, database, tenant, "DHWS060345", nil); !cancelled.Cancelled {
		t.Fatalf("cancelled order not flagged: %+v", cancelled)
	}
	// An order the watcher has not seen is read from Cloudify.
	fetcher := &fakeFetcher{}
	fetcher.set(map[string]any{"id": float64(77), "MA_HOA_DON": "DHWS070001", "MA_KHACH_HANG": "KH2", "TEN_KHACH_HANG": "Shop Hai", "TRANG_THAI": "1"})
	fetched, found, err := FindLinkedOrder(ctx, database, tenant, "DHWS070001", fetcher)
	if err != nil || !found || fetched.ID != 77 || fetched.CustomerMA != "KH2" || fetched.CustomerName != "Shop Hai" {
		t.Fatalf("Cloudify order not read: %+v %v %v", fetched, found, err)
	}
	if _, found, err := FindLinkedOrder(ctx, database, tenant, "NOPE-1", fetcher); found || err != nil {
		t.Fatalf("unknown code linked: %v %v", found, err)
	}
	// A snapshot that cannot name its customer is read again from Cloudify;
	// Cloudify unreachable is an error to retry, not "no customer".
	fetcher.set(map[string]any{"id": float64(14), "MA_HOA_DON": "ĐH000016", "MA_KHACH_HANG": "KH2", "TEN_KHACH_HANG": "Shop Hai", "TRANG_THAI": "1"})
	if refreshed, found, err := FindLinkedOrder(ctx, database, tenant, "ĐH000016", fetcher); err != nil || !found || refreshed.CustomerMA != "KH2" {
		t.Fatalf("identity-less snapshot not read from Cloudify: %+v %v %v", refreshed, found, err)
	}
	if _, _, err := FindLinkedOrder(ctx, database, tenant, "ĐH000016", &downFetcher{}); err == nil {
		t.Fatal("Cloudify failure hidden behind an identity-less snapshot")
	}

	// DHWS060344 is on a delivery list: TB3 is its delivery notice.
	listed, _ := json.Marshal([]persistedDeliveryLine{{DeliveryLine: DeliveryLine{ID: 1, ListID: 1, ListCode: "BKGH1", OrderCode: "DHWS060344", Customer: "KH1"}}})
	if err := database.Create(&models.CloudifyOrderEvent{ID: pkg.NewUUID(), TenantID: tenant, DedupKey: pkg.NewUUID(), Kind: KindDeliveryStarted,
		Source: SourcePoll, OrderCode: "DHWS060344", CustomerCode: "KH1", DeliveryData: string(listed), DeliveryStatus: DeliverySkipped, CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if onList, err := OrderOnDeliveryList(ctx, database, tenant, "DHWS060344", now); err != nil || !onList {
		t.Fatalf("listed order not found on its delivery list: %v %v", onList, err)
	}
	if onList, err := OrderOnDeliveryList(ctx, database, tenant, "DHWS060343", now); err != nil || onList {
		t.Fatalf("order off every list reported listed: %v %v", onList, err)
	}

	pickup := CarrierPickup{ShipmentID: pkg.NewUUID(), Carrier: "GHN", TrackingCode: "GHN123", TrackingURL: "https://track.example/GHN123"}
	event, created, err := QueueCarrierPickup(ctx, database, tenant, order, pickup, now)
	if err != nil || !created || event.Kind != KindDeliveryCarrier || event.InternbotDraftStatus != DeliveryPending {
		t.Fatalf("pickup notice not stored: %+v %v %v", event, created, err)
	}
	if _, created, err := QueueCarrierPickup(ctx, database, tenant, order, pickup, now); err != nil || created {
		t.Fatalf("same parcel stored twice: %v %v", created, err)
	}
	listedOrder, _, _ := FindLinkedOrder(ctx, database, tenant, "DHWS060344", nil)
	if _, _, err := QueueCarrierPickup(ctx, database, tenant, listedOrder, CarrierPickup{ShipmentID: pkg.NewUUID(), Carrier: "GHN", TrackingCode: "GHN124"}, now); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{recipients: map[string][]Recipient{"KH1": {{GroupID: "g1", ChannelID: "c1", Name: "Shop"}}}}
	settings := ParseSettings(map[string]string{
		KeyDeliveryWatchEnabled: "true", KeyDeliveryNotifyEnabled: "true", KeyDeliveryNotifyKinds: KindDeliveryCarrier,
	})
	if _, err := DeliverPending(ctx, database, tenant, settings, sender, now); err != nil {
		t.Fatal(err)
	}
	want := "GIAO HÀNG DHWS060343\nĐơn hàng DHWS060343 của anh/chị đang trên đường vận chuyển.\nAnh/chị theo dõi Mã vận đơn: GHN123 của ĐVVC: GHN để nắm thông tin ngày nhận hàng."
	if len(sender.sent) != 1 || sender.sent[0].text != want {
		t.Fatalf("TB3.2 sent = %+v", sender.sent)
	}
	notes := map[string]string{}
	for _, e := range events(t, database, tenant) {
		if e.Kind == KindDeliveryCarrier {
			notes[e.OrderCode] = e.DeliveryStatus + ":" + e.DeliveryNote
		}
	}
	if !strings.HasPrefix(notes["DHWS060343"], DeliverySent) || notes["DHWS060344"] != "skipped:on_delivery_list" {
		t.Fatalf("notes = %v", notes)
	}
}

// downFetcher is a Cloudify that does not answer.
type downFetcher struct{ fakeFetcher }

func (*downFetcher) ByCode(string) ([]map[string]any, error) { return nil, errors.New("cloudify down") }
