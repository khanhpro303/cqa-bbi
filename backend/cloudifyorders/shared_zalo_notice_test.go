package cloudifyorders

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestCloudifyOrderWatchSendsAllCommonEventsToPersonalChatbot(t *testing.T) {
	database := testDatabase(t)
	const tenant = "dealer"
	for key, value := range map[string]string{
		KeyWatchEnabled:    "true",
		KeyNotifyEnabled:   "true",
		KeyNotifyKinds:     "created,status_changed,updated",
		KeyTplCreated:      "NEW {ma_don}",
		KeyTplGroupCreated: "NEW {ma_don} {tong_tien}",
		KeyTplStatus:       "STATUS {ma_don} {tong_tien}",
		KeyTplUpdated:      "UPDATED {ma_don}",
		KeyTplGroupUpdated: "UPDATED {ma_don} {tong_tien}",
	} {
		setSetting(t, database, tenant, key, value)
	}
	now := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	row := func(id int, code, status string) map[string]any {
		order := sampleRow(id, code, status)
		order["THOI_GIAN_TAO"] = "2026-12-14"
		order["MA_KHACH_HANG"] = "S084"
		return order
	}
	oldStatus := row(1, "DH901", "1")
	oldUpdated := row(2, "DH902", "1")
	fetcher := &fakeFetcher{rows: []map[string]any{oldStatus, oldUpdated}}
	oa := &fakeSender{recipients: map[string][]Recipient{}}
	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{
		t: t, targets: []InternbotDraftRecipient{
			{GroupID: "customer-owned", CustomerDelivery: true, HidePrices: true},
			{GroupID: "customer", CustomerDelivery: true},
			{GroupID: "supervisor"},
		},
	}}
	watcher := &Watcher{DB: database, NewFetcher: func(string) (Fetcher, error) { return fetcher, nil },
		Sender: oa, InternbotDraftSender: personal, Now: func() time.Time { return now }, owner: "test-worker"}
	watcher.Tick(t.Context(), tenant)
	updated := row(2, "DH902", "1")
	updated["GHI_CHU"] = "Đã cập nhật ghi chú"
	fetcher.set(row(1, "DH901", "4"), updated, row(3, "DH903", "1"))
	now = now.Add(time.Minute)
	watcher.Tick(t.Context(), tenant)
	now = now.Add(time.Minute)
	watcher.Tick(t.Context(), tenant)
	if len(oa.sent) != 0 || len(personal.sends) != 0 || len(personal.notices) != 6 {
		t.Fatalf("unexpected routes: OA %v, images %v, text %v", oa.sent, personal.sends, personal.notices)
	}
	for _, heading := range []string{"STATUS DH901", "UPDATED DH902", "NEW DH903"} {
		if !slices.ContainsFunc(personal.notices, func(notice noticeSend) bool {
			return notice.group == "customer-owned" && notice.text == heading
		}) {
			t.Errorf("missing price-free customer message for %q: %+v", heading, personal.notices)
		}
	}
	if !slices.ContainsFunc(personal.notices, func(notice noticeSend) bool {
		return notice.group == "customer" && strings.HasPrefix(notice.text, "STATUS DH901 ") && strings.Contains(notice.text, FormatVND(2900000))
	}) {
		t.Fatalf("group without an owner should keep the configured total: %+v", personal.notices)
	}
	for _, event := range events(t, database, tenant) {
		if event.DeliveryStatus != DeliverySkipped || event.DeliveryNote != "no_zalo_group" ||
			!reflect.DeepEqual(PersonalZaloDeliverySummary(event), []PersonalZaloDelivery{{Route: "chatbot", Status: DeliverySent}}) {
			t.Errorf("incorrect delivery history for %s: %s / %s / %+v", event.Kind, event.DeliveryStatus, event.DeliveryNote, PersonalZaloDeliverySummary(event))
		}
	}

	setSetting(t, database, tenant, KeyNotifyKinds, KindOrderApproved+","+KindOrderPacked)
	updated["GHI_CHU"] = "Đã cập nhật lại ghi chú"
	fetcher.set(row(1, "DH901", "5"), updated, row(3, "DH903", "1"), row(4, "DH904", "1"))
	now = now.Add(time.Minute)
	watcher.Tick(t.Context(), tenant)
	if len(personal.notices) != 6 {
		t.Fatalf("TB1/TB2-only configuration sent a generic customer notice: %+v", personal.notices)
	}
	got := events(t, database, tenant)
	if len(got) != 6 {
		t.Fatalf("TB1/TB2-only second poll must still record three disabled events, got %d total", len(got))
	}
	for _, event := range got[3:] {
		if event.DeliveryNote != "kind_off" || event.InternbotDraftStatus != DeliverySkipped {
			t.Errorf("disabled event was not skipped by both channels: %+v", event)
		}
	}
}

func TestPersonalZaloHistorySeparatesCustomerAndSupervisorDelivery(t *testing.T) {
	event := models.CloudifyOrderEvent{Kind: KindOrderPacked, InternbotDraftStatus: DeliveryFailed,
		InternbotDraftProgress: `{"Targets":[{"Recipient":{"CustomerDelivery":true},"NextPage":1},{"Recipient":{"CustomerDelivery":false},"Stopped":"failed"}]}`}
	want := []PersonalZaloDelivery{{Route: "chatbot", Status: DeliverySent}, {Route: "internbot", Status: DeliveryFailed}}
	if got := PersonalZaloDeliverySummary(event); !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
	if got := PersonalZaloDeliverySummary(models.CloudifyOrderEvent{}); len(got) != 0 {
		t.Fatalf("legacy OA-only event shows a personal delivery: %+v", got)
	}
}

func TestQueuedOrderChangesDoNotReachTheFormerCustomer(t *testing.T) {
	database := testDatabase(t)
	const tenant = "dealer"
	setSetting(t, database, tenant, KeyWatchEnabled, "true")
	setSetting(t, database, tenant, KeyNotifyEnabled, "true")
	setSetting(t, database, tenant, KeyNotifyKinds, "status_changed,updated")
	settings, err := LoadSettings(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for i, kind := range []string{KindStatusChanged, KindUpdated} {
		id := int64(i + 1)
		event := models.CloudifyOrderEvent{ID: kind, TenantID: tenant, DedupKey: kind, Kind: kind, OrderID: id,
			OrderCode: "DH901", CustomerERPLabel: "S084", CreatedAt: now, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending}
		if err := database.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&models.CloudifyOrderSnapshot{TenantID: tenant, OrderID: id, OrderCode: event.OrderCode, CustomerERPLabel: "S085", FirstSeenAt: now, UpdatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "former-customer", CustomerDelivery: true},
	}}}
	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "former-customer"}}}}
	if _, err := DeliverPending(t.Context(), database, tenant, settings, oa, now); err != nil {
		t.Fatal(err)
	}
	if err := deliverInternbotDrafts(t.Context(), database, tenant, settings, personal, now); err != nil {
		t.Fatal(err)
	}
	if len(oa.sent) != 0 || len(personal.notices) != 0 || personal.lookups != 0 {
		t.Fatalf("former customer still eligible: OA %v, personal %v", oa.sent, personal.notices)
	}
	for _, event := range events(t, database, tenant) {
		if event.DeliveryNote != "order_customer_changed" || event.InternbotDraftStatus != DeliverySkipped {
			t.Errorf("incorrect stop reason after reassignment: %+v", event)
		}
	}
}

func TestFrozenStatusTransitionsKeepLeadAndDeliverToHealthyGroups(t *testing.T) {
	database := testDatabase(t)
	const tenant = "dealer"
	setSetting(t, database, tenant, KeyWatchEnabled, "true")
	setSetting(t, database, tenant, KeyNotifyEnabled, "true")
	setSetting(t, database, tenant, KeyNotifyKinds, KindStatusChanged)
	settings, err := LoadSettings(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	const code = "DH1234567-2"
	if err := database.Create(&models.CloudifyOrderSnapshot{TenantID: tenant, OrderID: 1, OrderCode: code, CustomerERPLabel: "S084", Status: "3", FirstSeenAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"z-first-chronologically", "a-second-chronologically"} {
		if err := database.Create(&models.CloudifyOrderEvent{ID: id, TenantID: tenant, DedupKey: id,
			Kind: KindStatusChanged, OrderID: 1, OrderCode: code, PrevStatus: "1", Status: "3", CustomerERPLabel: "S084",
			CreatedAt: now.Add(time.Duration(i) * time.Second), InternbotDraftStatus: DeliveryPending}).Error; err != nil {
			t.Fatal(err)
		}
	}
	sender := &flakyProgressNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "disconnected", CustomerDelivery: true}, {GroupID: "healthy", CustomerDelivery: true},
	}}, failGroup: "disconnected"}
	if err := deliverInternbotDrafts(t.Context(), database, tenant, settings, sender, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(sender.notices) != 1 || sender.notices[0].group != "healthy" || !strings.Contains(sender.notices[0].text, "Hủy bỏ") {
		t.Fatalf("a disconnected account blocked a valid cancellation notice: %+v", sender.notices)
	}
	pending := events(t, database, tenant)
	groups, err := stableInternbotProgressGroups(t.Context(), database, pending, now.Add(time.Minute))
	if err != nil || len(groups) != 1 || len(groups[0]) != 2 || groups[0][0].ID != "z-first-chronologically" {
		t.Fatalf("retry changed the original delivery anchor: %+v, %v", groups, err)
	}
	if err := deliverInternbotDrafts(t.Context(), database, tenant, settings, sender, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(sender.notices) != 2 || sender.notices[1].group != "disconnected" {
		t.Fatalf("retry should send only to the outstanding group: %+v", sender.notices)
	}
}

func TestPersonalHistoryRequiresEvidenceOfSendAttempt(t *testing.T) {
	pending := models.CloudifyOrderEvent{InternbotDraftStatus: DeliveryPending}
	if got := PersonalZaloDeliverySummary(pending); len(got) != 0 {
		t.Fatalf("an unprocessed event without an available sender appears queued: %+v", got)
	}
	failed := models.CloudifyOrderEvent{Kind: KindOrderPacked, InternbotDraftStatus: DeliveryFailed,
		InternbotDraftProgress: `{"Targets":[{"Recipient":{"CustomerDelivery":true},"RetryFailed":true},{"Recipient":{"CustomerDelivery":false}}]}`}
	want := []PersonalZaloDelivery{{Route: "chatbot", Status: DeliveryFailed}, {Route: "internbot", Status: DeliverySkipped}}
	if got := PersonalZaloDeliverySummary(failed); !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
}

func TestDeliverySkipReasonsUseSettingsWhenProcessed(t *testing.T) {
	database := testDatabase(t)
	const tenant = "dealer"
	setSetting(t, database, tenant, KeyDeliveryWatchEnabled, "true")
	setSetting(t, database, tenant, KeyDeliveryNotifyEnabled, "true")
	now := time.Now().UTC().Truncate(time.Second)
	oa := &fakeSender{}
	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, customerMA: "LS21"}}
	for index, tc := range []struct {
		id, enabledKind, oaReason, personalReason string
	}{
		{"without-tb4", KindDeliveryStarted, "kind_off", "kind_off"},
		{"with-tb4", KindDeliveryCompleted, "no_zalo_group", "no_personal_recipient"},
	} {
		setSetting(t, database, tenant, KeyDeliveryNotifyKinds, tc.enabledKind)
		settings, err := LoadSettings(database, tenant)
		if err != nil {
			t.Fatal(err)
		}
		at := now.Add(time.Duration(index) * time.Minute)
		event := models.CloudifyOrderEvent{ID: tc.id, TenantID: tenant, DedupKey: tc.id,
			Kind: KindDeliveryCompleted, OrderCode: "DH001", CustomerCode: "LS21",
			CustomerERPLabel: "LS21", DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: at}
		if err := database.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := DeliverPending(t.Context(), database, tenant, settings, oa, at); err != nil {
			t.Fatal(err)
		}
		if err := deliverInternbotDrafts(t.Context(), database, tenant, settings, personal, at); err != nil {
			t.Fatal(err)
		}
		if err := database.First(&event).Error; err != nil {
			t.Fatal(err)
		}
		want := []PersonalZaloDelivery{{Route: "personal_zalo", Status: DeliverySkipped, Reasons: []string{tc.personalReason}}}
		if got := PersonalZaloDeliverySummary(event); event.DeliveryNote != tc.oaReason || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: OA reason %q, personal %+v, want %q and %+v", tc.id, event.DeliveryNote, got, tc.oaReason, want)
		}
	}
	var first models.CloudifyOrderEvent
	if err := database.First(&first, "id = ?", "without-tb4").Error; err != nil {
		t.Fatal(err)
	}
	if first.InternbotDraftSkipReason == nil || *first.InternbotDraftSkipReason != "kind_off" {
		t.Fatal("enabling TB4 later changed the historical reason")
	}
}

func TestPersonalHistoryShowsLegacyOASettingAsContext(t *testing.T) {
	event := models.CloudifyOrderEvent{Kind: KindDeliveryCompleted, DeliveryStatus: DeliverySkipped, DeliveryNote: "kind_off",
		InternbotDraftStatus: DeliverySkipped}
	got := PersonalZaloDeliverySummary(event)
	if len(got) != 1 || !slices.Equal(got[0].Reasons, []string{"legacy_oa_kind_off"}) {
		t.Fatalf("legacy TB4 history = %+v", got)
	}
	unknown := ""
	event.InternbotDraftSkipReason = &unknown
	if got := PersonalZaloDeliverySummary(event); len(got[0].Reasons) != 0 {
		t.Fatalf("an explicitly unknown personal reason borrowed the OA reason: %+v", got)
	}
	event.InternbotDraftSkipReason = nil
	event.DeliveryNote = "no_zalo_group"
	if got := PersonalZaloDeliverySummary(event); len(got[0].Reasons) != 0 {
		t.Fatalf("a legacy personal delivery borrowed an OA-only reason: %+v", got)
	}
}

func TestPersonalHistoryKeepsTargetReasonsInTheirOwnRoute(t *testing.T) {
	event := models.CloudifyOrderEvent{Kind: KindDeliveryCompleted, InternbotDraftStatus: DeliverySkipped,
		InternbotDraftProgress: `{"Targets":[
			{"Recipient":{"CustomerDelivery":true},"Stopped":"skipped","SkipReason":"empty_template"},
			{"Recipient":{"CustomerDelivery":true},"Stopped":"skipped","SkipReason":"personal_target_changed"},
			{"Recipient":{"CustomerDelivery":false},"Stopped":"skipped","SkipReason":"personal_target_changed"}
		]}`}
	want := []PersonalZaloDelivery{
		{Route: "chatbot", Status: DeliverySkipped, Reasons: []string{"empty_template", "personal_target_changed"}},
		{Route: "internbot", Status: DeliverySkipped, Reasons: []string{"personal_target_changed"}},
	}
	if got := PersonalZaloDeliverySummary(event); !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
}

func TestDisabledNewOrderNoticeRecordsKnownChatbotTarget(t *testing.T) {
	database := internbotDraftTestDatabase(t)
	const tenant = "dealer"
	setSetting(t, database, tenant, KeyNotifyEnabled, "true")
	setSetting(t, database, tenant, KeyNotifyKinds, KindOrderApproved)
	settings, err := LoadSettings(database, tenant)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	event := models.CloudifyOrderEvent{ID: "created-disabled", TenantID: tenant, DedupKey: "created-disabled",
		Kind: KindCreated, OrderCode: "DH900004", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1",
		DeliveryStatus: DeliverySkipped, DeliveryNote: "kind_off", InternbotDraftStatus: DeliveryPending, CreatedAt: now}
	if err := database.Create(&event).Error; err != nil {
		t.Fatal(err)
	}
	sender := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t,
		targets: []InternbotDraftRecipient{{GroupID: "customer-group", CustomerDelivery: true}}}}
	for range 2 {
		if err := deliverInternbotDrafts(t.Context(), database, tenant, settings, sender, now); err != nil {
			t.Fatal(err)
		}
	}
	if sender.lookups != 1 || len(sender.notices) != 0 || len(sender.sends) != 0 {
		t.Fatalf("disabled Chatbot route should be recorded once without sending: %+v", sender)
	}
	if err := database.First(&event).Error; err != nil {
		t.Fatal(err)
	}
	want := []PersonalZaloDelivery{{Route: "chatbot", Status: DeliverySkipped, Reasons: []string{"kind_off"}}}
	if got := PersonalZaloDeliverySummary(event); !reflect.DeepEqual(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
}
