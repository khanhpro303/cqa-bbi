package cloudifyorders

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestDiffDeliveriesUsesListStatusForCompletion(t *testing.T) {
	lines := ParseDeliveryLists([]map[string]any{deliveryList(5, "BKGH01212", "2026-12-07 02:00:00",
		deliveryLine(11, "XK0001", "DH0001", "S084", 2773, "2026-12-07 02:00:00"),
	)})
	line := lines[0]
	for _, test := range []struct {
		name      string
		completed map[int64]string
		seed      bool
		want      bool
	}{
		{name: "known transition", completed: map[int64]string{5: "DANG_GIAO"}, want: true},
		{name: "completion not observed"},
		{name: "different list completed", completed: map[int64]string{6: "DANG_GIAO"}},
		{name: "seeding", completed: map[int64]string{5: "DANG_GIAO"}, seed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			prior := map[int64]Previous{line.ID: {Fingerprint: line.Fingerprint, Status: line.Status}}
			changes, updates := DiffDeliveries(prior, lines, DiffOptions{Seeding: test.seed, completedDeliveryLists: test.completed})
			if len(updates) != 0 {
				t.Fatalf("header change rewrote an unchanged line: %+v", updates)
			}
			if test.want {
				if len(changes) != 1 || changes[0].Kind != KindDeliveryCompleted || changes[0].PrevStatus != "DANG_GIAO" {
					t.Fatalf("completion changes = %+v", changes)
				}
			} else if len(changes) != 0 {
				t.Fatalf("unexpected changes = %+v", changes)
			}
		})
	}
	defaults := ParseSettings(map[string]string{KeyDeliveryNotifyEnabled: "true"})
	if defaults.Notifies(KindDeliveryCompleted) || !defaults.Notifies(KindDeliveryStarted) ||
		defaults.Templates[KindDeliveryCompleted] != DefaultTplDeliveryCompleted {
		t.Fatalf("default completion settings = %+v", defaults)
	}
}

func TestDiffDeliveriesKeepsQuietLineStatusForFollowUp(t *testing.T) {
	rows := []map[string]any{deliveryList(5, "BKGH01212", "2026-12-07 02:00:00",
		deliveryLine(11, "XK0001", "DH0001", "S084", 2773, "2026-12-07 02:00:00"),
	)}
	lines := ParseDeliveryLists(rows)
	before := lines[0]
	lines[0].Status = "DA_GIAO"
	lines[0].Fingerprint = lines[0].fingerprint()
	previous := map[int64]Previous{before.ID: {Fingerprint: before.Fingerprint, Status: before.Status}}

	changes, _ := DiffDeliveries(previous, lines, DiffOptions{
		notifyDeliveryCompleted: true,
		followUpDeliveryStatus:  true,
		completedDeliveryLists:  map[int64]string{5: "DANG_GIAO"},
	})
	if len(changes) != 2 || changes[0].Kind != KindDeliveryCompleted || changes[1].Kind != KindDeliveryStatus || !changes[1].FollowUpOnly {
		t.Fatalf("changes = %+v", changes)
	}
	event := deliveryEvent("dealer", SourcePoll, changes[1], time.Now())
	if event.DeliveryStatus != DeliverySkipped || event.DeliveryNote != "covered_by_delivery_completed" || event.InternbotDraftStatus != "" {
		t.Fatalf("quiet follow-up event = %+v", event)
	}

	changes, _ = DiffDeliveries(previous, lines, DiffOptions{
		notifyDeliveryCompleted: true,
		completedDeliveryLists:  map[int64]string{5: "DANG_GIAO"},
	})
	if len(changes) != 1 || changes[0].Kind != KindDeliveryCompleted {
		t.Fatalf("immediate notice behavior changed without follow-up: %+v", changes)
	}
}

func TestWatcherTellsCustomersWhenDeliveryListCompletes(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CachedCustomer{}); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		KeyDeliveryWatchEnabled:  "true",
		KeyDeliveryNotifyEnabled: "true",
		KeyDeliveryNotifyKinds:   KindDeliveryCompleted + "," + KindDeliveryStatus,
		KeyDeliveryTplCompleted:  "Đã giao {ma_don} ({trang_thai_cu} → {trang_thai_giao}, {so_bang_ke}).",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	if err := database.Create(&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: "dealer", ERP_ID: 2773, MA: "S084", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	const listDate = "2026-12-07 02:00:00"
	pending := deliveryLine(11, "XK0001", "DH0001", "S084", 2773, listDate)
	failed := deliveryLine(12, "XK0002", "DH0002", "S084", 2773, listDate)
	failed["TRANG_THAI"] = "KHONG_THANH_CONG"
	delivered := deliveryLine(13, "XK0003", "DH0003", "S084", 2773, listDate)
	other := deliveryLine(14, "XK0004", "DH0004", "S151", 2801, listDate)
	partial := deliveryLine(16, "XK0006", "DH0002", "S084", 2773, listDate)
	partial["TRANG_THAI"] = "DA_GIAO"
	rows := func(status string) map[string]any {
		list := deliveryList(5, "BKGH01212", listDate, pending, failed, delivered, other, partial)
		list["TRANG_THAI"] = status
		return list
	}
	historical := deliveryList(6, "BKGH01213", listDate, deliveryLine(15, "XK0005", "DH0005", "S084", 2773, listDate))
	fetcher := &fakeDeliveryFetcher{}
	initial := deliveryList(5, "BKGH01212", listDate, deliveryLine(10, "XK0000", "DH0000", "S084", 2773, listDate))
	initial["TRANG_THAI"] = "DANG_GIAO"
	fetcher.setLists(initial, historical)
	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "oa-group"}}}}
	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "personal-customer", CustomerDelivery: true}, {GroupID: "supervisor"},
	}}}
	watcher := &Watcher{
		DB: database, NewFetcher: func(string) (Fetcher, error) { return fetcher, nil },
		Sender: oa, InternbotDraftSender: personal, Now: func() time.Time { return now }, owner: "test-worker",
	}
	w := func() {
		watcher.Tick(t.Context(), "dealer")
		now = now.Add(time.Minute)
	}
	w()
	if got := events(t, database, "dealer"); len(got) != 0 {
		t.Fatalf("seeding queued completion events: %+v", got)
	}
	delivered["TRANG_THAI"] = "DA_GIAO"
	fetcher.setLists(rows(deliveryListCompleted), historical)
	w()
	w()
	const want = "Đã giao DH0001, DH0003 (Đang giao → Hoàn thành, BKGH01212)."
	if len(oa.sent) != 1 || oa.sent[0].group != "oa-group" || oa.sent[0].text != want {
		t.Fatalf("OA notices = %+v", oa.sent)
	}
	if len(personal.notices) != 2 || personal.notices[0].group != "personal-customer" || personal.notices[0].text != want ||
		personal.notices[1].group != "supervisor" || !strings.Contains(personal.notices[1].text, "BẢN NHÁP BÁO ĐÃ GIAO HÀNG") ||
		!strings.HasSuffix(personal.notices[1].text, "\n"+want) {
		t.Fatalf("personal notices = %+v", personal.notices)
	}
	got := events(t, database, "dealer")
	if len(got) != 2 {
		t.Fatalf("outbox = %+v", got)
	}
	for _, event := range got {
		if event.Kind != KindDeliveryCompleted || event.Status != deliveryListCompleted || event.DeliveryListCode != "BKGH01212" {
			t.Fatalf("unexpected outbox event = %+v", event)
		}
		if event.CustomerERPID == 2773 && (event.DeliveryStatus != DeliverySent || event.InternbotDraftStatus != DeliverySent || event.OrderCode != "DH0001, DH0003") {
			t.Fatalf("customer outbox event = %+v", event)
		}
	}
	fetcher.setLists(rows("DANG_GIAO"))
	w()
	fetcher.setLists(rows(deliveryListCompleted))
	w()
	if len(events(t, database, "dealer")) != 2 || len(oa.sent) != 1 || len(personal.notices) != 2 {
		t.Fatal("an already reported delivery list sent another completion notice")
	}
}
