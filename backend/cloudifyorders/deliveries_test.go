package cloudifyorders

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// deliveryList is one list in the REST document's shape, as
// pkg.SearchDeliveryLists also returns it.
func deliveryList(id int, code, created string, lines ...map[string]any) map[string]any {
	raw := make([]any, len(lines))
	for i, line := range lines {
		raw[i] = line
	}
	return map[string]any{
		"id": float64(id), "name": code, "TRANG_THAI": "HOAN_THANH", "THOI_GIAN_LAP": created,
		"DIEN_GIAI": false, "NGUOI_VAN_CHUYEN": []any{float64(7), "NV01"}, "TEN_NGUOI_VAN_CHUYEN": "Anh Tài",
		"BANG_KE_GIAO_HANG_CHI_TIET": raw,
	}
}

func deliveryLine(id int, slip, order, customer string, customerID int, created string) map[string]any {
	return map[string]any{
		"id": float64(id), "SO_PHIEU_XUAT": []any{float64(id + 1000), slip}, "SO_DON_HANG": order,
		"MA_KHACH_HANG": []any{float64(customerID), customer}, "TEN_KHACH_HANG": "Shop " + customer,
		"DIEN_THOAI": "0900000000", "DIA_CHI_GIAO_HANG": "12 Lê Lợi", "SO_TIEN_PHAI_THU": 1500000.0,
		"SO_TIEN_THU_THUC_TE": 0.0, "GHI_CHU": false, "TRANG_THAI": "CHO_GIAO", "TEN_VAN_CHUYEN": "Xe Phương Trang",
		"create_date": created,
	}
}

func TestParseDeliveryListsFlattensLines(t *testing.T) {
	rows := []map[string]any{deliveryList(5, "BKGH01212", "2026-12-07 02:00:00",
		deliveryLine(11, "XK0001", "DH0001", "S148 - Biker 176", 2773, "2026-12-08 01:00:00"),
		map[string]any{"id": false},
	)}
	lines := ParseDeliveryLists(rows)
	if len(lines) != 1 {
		t.Fatalf("lines = %+v", lines)
	}
	got := lines[0]
	if got.ID != 11 || got.ListID != 5 || got.ListCode != "BKGH01212" || got.SlipCode != "XK0001" || got.SlipID != 1011 ||
		got.OrderCode != "DH0001" || got.Customer != "S148" || got.CustomerID != 2773 || got.Shipper != "Anh Tài" ||
		got.Carrier != "Xe Phương Trang" || got.Amount != 1500000 || got.Status != "CHO_GIAO" || got.ListNote != "" || got.Fingerprint == "" {
		t.Fatalf("line = %+v", got)
	}
	// The phone number is never serialized into events or tool results.
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "0900000000") {
		t.Fatalf("phone leaked: %s", data)
	}
}

func TestDiffDeliveriesGroupsNewLinesPerListAndCustomer(t *testing.T) {
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour).Format("2006-01-02 15:04:05")
	old := now.Add(-10 * time.Hour).Format("2006-01-02 15:04:05")
	lines := ParseDeliveryLists([]map[string]any{deliveryList(5, "BKGH01212", old,
		deliveryLine(11, "XK0001", "DH0001", "S148 - Biker 176", 2773, fresh),
		deliveryLine(12, "XK0002", "DH0002", "S148 - Biker 176", 2773, fresh),
		deliveryLine(13, "XK0003", "DH0003", "S150 - Moto", 2800, fresh),
		deliveryLine(14, "XK0004", "DH0004", "S151 - Late", 2801, old),
	)})

	changes, updates := DiffDeliveries(nil, lines, DiffOptions{Seeding: true})
	if len(changes) != 0 || len(updates) != 4 {
		t.Fatalf("seeding: changes=%d updates=%d", len(changes), len(updates))
	}

	changes, updates = DiffDeliveries(nil, lines, DiffOptions{FreshAfter: now.Add(-deliveryFreshness)})
	if len(updates) != 4 || len(changes) != 2 {
		t.Fatalf("changes = %+v", changes)
	}
	if changes[0].Kind != KindDeliveryStarted || len(changes[0].Lines) != 2 || changes[1].Lines[0].Customer != "S150" {
		t.Fatalf("grouping = %+v", changes)
	}

	prev := map[int64]Previous{}
	for _, line := range lines {
		prev[line.ID] = Previous{Status: line.Status, Fingerprint: line.Fingerprint}
	}
	if changes, _ := DiffDeliveries(prev, lines, DiffOptions{}); len(changes) != 0 {
		t.Fatalf("unchanged lines produced %+v", changes)
	}
	moved := lines[0]
	moved.Status = "DA_GIAO"
	moved.Fingerprint = moved.fingerprint()
	changes, _ = DiffDeliveries(prev, []DeliveryLine{moved}, DiffOptions{})
	if len(changes) != 1 || changes[0].Kind != KindDeliveryStatus || changes[0].PrevStatus != "CHO_GIAO" {
		t.Fatalf("status change = %+v", changes)
	}
}

func TestRenderDeliveryNotice(t *testing.T) {
	lines := ParseDeliveryLists([]map[string]any{deliveryList(5, "BKGH01212", "2026-12-07 18:30:00",
		deliveryLine(11, "XK0001", "DH0001", "S148 - Biker 176", 2773, "2026-12-07 18:30:00"),
		deliveryLine(12, "XK0002", "DH0002", "S148 - Biker 176", 2773, "2026-12-07 18:30:00"),
	)})
	changes, _ := DiffDeliveries(nil, lines, DiffOptions{})
	event := deliveryEvent("dealer", SourcePoll, changes[0], time.Now())
	if !strings.Contains(event.DeliveryData, `"phieu_xuat_id":1011`) || len(DeliveryEventLines(event)) != 2 || DeliveryEventLines(event)[0].SlipID != 1011 {
		t.Fatalf("private delivery payload lost export slip ID: %s", event.DeliveryData)
	}
	legacy := event
	legacy.DeliveryData = `[{"line_id":11,"ma_don":"DH0001","phieu_xuat":"XK0001"}]`
	if got := DeliveryEventLines(legacy); len(got) != 1 || got[0].OrderCode != "DH0001" || got[0].SlipCode != "XK0001" || got[0].SlipID != 0 {
		t.Fatalf("legacy delivery payload = %+v", got)
	}
	settings := ParseSettings(map[string]string{})
	got := Render(settings.Templates[KindDeliveryStarted], event)
	if got != "Dạ đơn hàng DH0001, DH0002 của anh/chị đang được giao ạ." {
		t.Fatalf("default notice = %q", got)
	}
	got = Render("{so_bang_ke} {nha_van_chuyen} {nguoi_giao} {tien_thu} {ngay} {trang_thai_giao} {phieu_xuat}", event)
	// 18:30 UTC is the next morning in Vietnam.
	if got != "BKGH01212 Xe Phương Trang Anh Tài 3.000.000đ 08/12/2026 Chờ giao XK0001, XK0002" {
		t.Fatalf("placeholders = %q", got)
	}
	if FormatListTime("2026-12-07 18:30:00") != "01:30 08/12/2026" {
		t.Fatalf("list time = %q", FormatListTime("2026-12-07 18:30:00"))
	}
}

func TestDeliverySettingsAreSeparateFromOrderSettings(t *testing.T) {
	s := ParseSettings(map[string]string{KeyDeliveryWatchEnabled: "true"})
	if !s.Watching() || s.WatchEnabled || !s.Delivery.NotifyKinds[KindDeliveryStarted] || s.Delivery.NotifyKinds[KindDeliveryStatus] {
		t.Fatalf("settings = %+v", s)
	}
	if s.Notifies(KindDeliveryStarted) {
		t.Fatal("notify switch off but delivery notices enabled")
	}
	s = ParseSettings(map[string]string{KeyDeliveryNotifyEnabled: "true", KeyDeliveryNotifyKinds: "none", KeyNotifyEnabled: "true"})
	if s.Notifies(KindDeliveryStarted) || !s.Notifies(KindCreated) {
		t.Fatalf("kinds = %+v / %+v", s.Delivery.NotifyKinds, s.NotifyKinds)
	}
}

// fakeDeliveryFetcher serves orders and delivery lists.
type fakeDeliveryFetcher struct {
	fakeFetcher
	lists []map[string]any
	since []time.Time
}

func (f *fakeDeliveryFetcher) DeliveryLists(_ context.Context, since, _ time.Time, _ string) ([]map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.since = append(f.since, since)
	return f.lists, nil
}

func (f *fakeDeliveryFetcher) setLists(lists ...map[string]any) {
	f.mu.Lock()
	f.lists = lists
	f.mu.Unlock()
}

type noticeSend struct{ group, id, text string }

// fakeNoticeSender is a personal Zalo sender with text notices.
type fakeNoticeSender struct {
	fakeInternbotDraftSender
	notices []noticeSend
}

func (s *fakeNoticeSender) SendNotice(_ context.Context, tenantID, customerCode string, _ time.Time, recipient InternbotDraftRecipient, id, text string) error {
	if tenantID != "dealer" || customerCode != s.expectedCustomerMA() || len(id) != 64 {
		s.t.Fatalf("unexpected notice scope: %s / %s / %s", tenantID, customerCode, id)
	}
	s.notices = append(s.notices, noticeSend{recipient.GroupID, id, text})
	return nil
}

func TestWatcherTellsCustomersWhenOrdersGoOnADeliveryList(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CloudifyDeliverySnapshot{}, &models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		KeyDeliveryWatchEnabled: "true", KeyDeliveryNotifyEnabled: "true",
		KeyDeliveryTplStarted: "Dạ đơn {ma_don} đang được giao, nhà xe {nha_van_chuyen} ạ.",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	nowAt := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	database.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: "dealer", ERP_ID: 2773, MA: "S084", CreatedAt: nowAt, UpdatedAt: nowAt})
	stamp := func(at time.Time) string { return at.UTC().Format("2006-01-02 15:04:05") }
	seeded := deliveryLine(11, "XK0001", "DH0001", "S084 - Shop", 2773, stamp(nowAt.Add(-2*time.Hour)))
	fetcher := &fakeDeliveryFetcher{}
	fetcher.setLists(deliveryList(5, "BKGH01212", stamp(nowAt.Add(-3*time.Hour)), seeded))
	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "oa-group"}}}}
	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "personal-customer", CustomerDelivery: true}, {GroupID: "supervisor"},
	}}}
	watcher := &Watcher{
		DB: database, NewFetcher: func(string) (Fetcher, error) { return fetcher, nil },
		Sender: oa, InternbotDraftSender: personal, Now: func() time.Time { return nowAt }, owner: "test-worker",
	}
	ctx := t.Context()
	watcher.Tick(ctx, "dealer")
	if len(oa.sent) != 0 || len(personal.notices) != 0 || len(events(t, database, "dealer")) != 0 {
		t.Fatal("the first scan must only record the lists")
	}
	if fetcher.fakeFetcher.n != 0 {
		t.Fatal("order watch is off but orders were read")
	}

	// A line added to the existing list, and one added long ago that the
	// watch only sees now.
	nowAt = nowAt.Add(time.Minute)
	fetcher.setLists(deliveryList(5, "BKGH01212", stamp(nowAt.Add(-3*time.Hour)), seeded,
		deliveryLine(12, "XK0002", "DH0002", "S084 - Shop", 2773, stamp(nowAt.Add(-time.Minute))),
		deliveryLine(13, "XK0003", "DH0003", "S084 - Shop", 2773, stamp(nowAt.Add(-8*time.Hour))),
	))
	watcher.Tick(ctx, "dealer")
	nowAt = nowAt.Add(time.Minute)
	watcher.Tick(ctx, "dealer")

	want := "Dạ đơn DH0002 đang được giao, nhà xe Xe Phương Trang ạ."
	if len(oa.sent) != 1 || oa.sent[0].group != "oa-group" || oa.sent[0].text != want {
		t.Fatalf("OA messages = %+v", oa.sent)
	}
	if len(personal.notices) != 2 || personal.notices[0].group != "personal-customer" || personal.notices[0].text != want ||
		personal.notices[1].group != "supervisor" || !strings.HasPrefix(personal.notices[1].text, "[Internbot] BẢN NHÁP BÁO GIAO HÀNG · KH S084 · BKGH01212\n") ||
		personal.notices[0].id == personal.notices[1].id {
		t.Fatalf("personal Zalo notices = %+v", personal.notices)
	}
	got := events(t, database, "dealer")
	if len(got) != 1 || got[0].Kind != KindDeliveryStarted || got[0].DeliveryListCode != "BKGH01212" || got[0].OrderCode != "DH0002" ||
		got[0].DeliveryStatus != DeliverySent || got[0].InternbotDraftStatus != DeliverySent {
		t.Fatalf("outbox = %+v", got)
	}

	// The same rows again: nothing new.
	nowAt = nowAt.Add(time.Minute)
	watcher.Tick(ctx, "dealer")
	if len(events(t, database, "dealer")) != 1 || len(oa.sent) != 1 || len(personal.notices) != 2 {
		t.Fatal("a repeated scan sent the notice again")
	}
	var watch models.CloudifyOrderWatch
	database.Where("tenant_id = ?", "dealer").First(&watch)
	if watch.DeliverySeededAt == nil || watch.DeliveryLastOKAt == nil || watch.DeliveryLastCount != 3 || watch.DeliveryLastError != "" {
		t.Fatalf("watch status = %+v", watch)
	}
}

func TestDeliveryNoticeFollowsItsOwnSwitches(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CloudifyDeliverySnapshot{}); err != nil {
		t.Fatal(err)
	}
	setSetting(t, database, "dealer", KeyNotifyEnabled, "true")
	setSetting(t, database, "dealer", KeyWatchEnabled, "true")
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	event := models.CloudifyOrderEvent{
		ID: pkg.NewUUID(), TenantID: "dealer", DedupKey: strings.Repeat("a", 64), Kind: KindDeliveryStarted, Source: SourcePoll,
		OrderID: 5, OrderCode: "DH0002", CustomerCode: "S084", DeliveryListCode: "BKGH01212", DeliveryStatus: DeliveryPending, CreatedAt: now,
	}
	if err := database.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "oa-group"}}}}
	settings, _ := LoadSettings(database, "dealer")
	if _, err := DeliverPending(t.Context(), database, "dealer", settings, oa, now); err != nil {
		t.Fatal(err)
	}
	got := events(t, database, "dealer")
	if len(oa.sent) != 0 || got[0].DeliveryStatus != DeliverySkipped || got[0].DeliveryNote != "watch_off" {
		t.Fatalf("order switches sent a delivery notice: %+v / %+v", oa.sent, got[0])
	}
}
