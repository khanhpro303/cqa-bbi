package cloudifyorders

import (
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
			!slices.Equal(PersonalZaloDeliverySummary(event), []PersonalZaloDelivery{{Route: "chatbot", Status: DeliverySent}}) {
			t.Errorf("incorrect delivery history for %s: %s / %s / %+v", event.Kind, event.DeliveryStatus, event.DeliveryNote, PersonalZaloDeliverySummary(event))
		}
	}
}

func TestPersonalZaloHistorySeparatesCustomerAndSupervisorDelivery(t *testing.T) {
	event := models.CloudifyOrderEvent{Kind: KindOrderPacked, InternbotDraftStatus: DeliveryFailed,
		InternbotDraftProgress: `{"Targets":[{"Recipient":{"CustomerDelivery":true},"NextPage":1},{"Recipient":{"CustomerDelivery":false},"Stopped":"failed"}]}`}
	want := []PersonalZaloDelivery{{"chatbot", DeliverySent}, {"internbot", DeliveryFailed}}
	if got := PersonalZaloDeliverySummary(event); !slices.Equal(got, want) {
		t.Fatalf("history = %+v, want %+v", got, want)
	}
	if got := PersonalZaloDeliverySummary(models.CloudifyOrderEvent{}); len(got) != 0 {
		t.Fatalf("legacy OA-only event shows a personal delivery: %+v", got)
	}
}
