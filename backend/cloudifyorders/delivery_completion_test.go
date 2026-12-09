package cloudifyorders

import (
	"encoding/json"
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

func TestFollowUpDeliveryStatusMatchesPriorPerOrder(t *testing.T) {
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	row := deliveryList(5, "BKGH01212", "2026-12-07 02:00:00",
		deliveryLine(11, "XK0001", "DH0001", "S084", 2773, "2026-12-07 02:00:00"),
		deliveryLine(12, "XK0002", "DH0002", "S084", 2773, "2026-12-07 02:00:00"),
	)
	row["NGAY_HOAN_THANH"] = "2026-12-08 02:58:00"
	lines := ParseDeliveryLists([]map[string]any{row})
	if lines[0].ListCompletedAt != "2026-12-08 02:58:00" {
		t.Fatalf("completion time = %q", lines[0].ListCompletedAt)
	}
	previous := make(map[int64]Previous)
	for i := range lines {
		before := lines[i]
		if i == 1 {
			before.Status = "DANG_GIAO"
			before.Fingerprint = before.fingerprint()
		}
		previous[before.ID] = Previous{Fingerprint: before.Fingerprint, Status: before.Status}
		lines[i].Status = "DA_GIAO"
		lines[i].Fingerprint = lines[i].fingerprint()
	}
	changes, _ := DiffDeliveries(previous, lines, DiffOptions{})
	if len(changes) != 1 || len(changes[0].Lines) != 2 {
		t.Fatalf("ordinary notice should remain batched: %+v", changes)
	}
	event := deliveryEvent("dealer", SourcePoll, changes[0], now)
	cfg := models.CampaignFollowUpConfig{Trigger: KindDeliveryStatus, FromStatus: "DANG_GIAO", ToStatus: "DA_GIAO"}
	matched := followUpDeliveryLines(cfg, event)
	if !followUpMatches(cfg, event) || len(matched) != 1 || matched[0].OrderCode != "DH0002" {
		t.Fatalf("per-order match = %+v", matched)
	}
	if got := renderFollowUp("{ma_don}: {trang_thai_cu}", event, "DH0002", matched); got != "DH0002: Đang giao" {
		t.Fatalf("rendered prior status = %q", got)
	}
	copied := DeliveryEventLines(event)
	legacy, err := json.Marshal(copied)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacy), "previous_line_status") || strings.Contains(string(legacy), "2026-12-08 02:58:00") {
		t.Fatalf("internal metadata leaked to public payload: %s", legacy)
	}
	event.DeliveryData = string(legacy)
	cfg.FromStatus = "CHO_GIAO"
	if got := followUpDeliveryLines(cfg, event); len(got) != 2 {
		t.Fatalf("legacy event should fall back to event prior: %+v", got)
	}
}

func TestFollowUpCompletionAfterClosedManifestLineCorrection(t *testing.T) {
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	raw := deliveryLine(11, "XK0001", "DH0001", "S084", 2773, "2026-12-07 02:00:00")
	row := deliveryList(5, "BKGH01212", "2026-12-07 02:00:00", raw)
	raw["TRANG_THAI"] = "KHONG_THANH_CONG"
	prior := ParseDeliveryLists([]map[string]any{row})[0]
	previous := map[int64]Previous{prior.ID: {Fingerprint: prior.Fingerprint, Status: prior.Status}}
	raw["TRANG_THAI"] = "DA_GIAO"
	lines := ParseDeliveryLists([]map[string]any{row})

	changes, _ := DiffDeliveries(previous, lines, DiffOptions{followUpDeliveryCompletion: true})
	if len(changes) != 2 || changes[0].Kind != KindDeliveryCompleted || !changes[0].FollowUpOnly ||
		changes[1].Kind != KindDeliveryStatus || changes[1].FollowUpOnly {
		t.Fatalf("correction changes = %+v", changes)
	}
	quiet := deliveryEvent("dealer", SourcePoll, changes[0], now)
	if quiet.DeliveryStatus != DeliverySkipped || quiet.DeliveryNote != "follow_up_delivery_corrected" || quiet.InternbotDraftStatus != "" {
		t.Fatalf("unexpected immediate notice state: %+v", quiet)
	}

	changes, _ = DiffDeliveries(previous, lines, DiffOptions{
		followUpDeliveryCompletion: true, completedDeliveryLists: map[int64]string{5: "DANG_GIAO"},
	})
	if changes[0].FollowUpOnly || deliveryEvent("dealer", SourcePoll, changes[0], now).DedupKey == quiet.DedupKey {
		t.Fatalf("normal header completion overlaps correction: %+v", changes)
	}
	changes, _ = DiffDeliveries(previous, lines, DiffOptions{})
	if len(changes) != 1 || changes[0].Kind != KindDeliveryStatus {
		t.Fatalf("correction follow-up emitted without active campaign: %+v", changes)
	}
	changes, _ = DiffDeliveries(nil, lines, DiffOptions{followUpDeliveryCompletion: true, Seeding: true})
	if len(changes) != 0 {
		t.Fatalf("baseline correction follow-up emitted: %+v", changes)
	}
}

func TestDeliveryEventKeepsExactDirectCustomerIdentityPrivate(t *testing.T) {
	groupLine := func(id int, ma, order string) map[string]any {
		raw := deliveryLine(id, "XK"+order, order, ma, 0, "2026-12-07 02:00:00")
		raw["MA_KHACH_HANG"] = ma
		raw["TEN_KHACH_HANG"] = "Tên hiển thị"
		return raw
	}
	lines := ParseDeliveryLists([]map[string]any{deliveryList(5, "BKGH01212", "2026-12-07 02:00:00",
		groupLine(1, "S084 - Cửa hàng 1", "DH1"), groupLine(2, "S084 - Cửa hàng 2", "DH2"),
	)})
	changes, _ := DiffDeliveries(nil, lines, DiffOptions{completedDeliveryLists: map[int64]string{5: "DANG_GIAO"}, notifyDeliveryCompleted: true})
	if len(changes) != 2 {
		t.Fatalf("two customers with the same prefix were combined: %+v", changes)
	}
	event := deliveryEvent("dealer", SourcePoll, changes[1], time.Now())
	data := DeliveryEventLines(event)
	if len(data) != 1 || data[0].Customer != "S084" || data[0].CustomerMA != "S084 - Cửa hàng 2" {
		t.Fatalf("customer identity = %+v", data)
	}
	clean, err := json.Marshal(data)
	if err != nil || strings.Contains(string(clean), "exact_customer_ma") || strings.Contains(string(clean), "S084 - Cửa hàng 2") {
		t.Fatalf("exact customer identity leaked to JSON: %s, %v", clean, err)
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
