package cloudifyorders

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestOrderProgressPersonalNoticePolicy(t *testing.T) {
	settings := ParseSettings(map[string]string{
		KeyWatchEnabled:          "true",
		KeyNotifyEnabled:         "true",
		KeyNotifyKinds:           KindOrderApproved + "," + KindOrderPacked,
		KeyDeliveryWatchEnabled:  "true",
		KeyDeliveryNotifyEnabled: "true",
		KeyDeliveryNotifyKinds:   KindDeliveryStarted,
	})
	for _, kind := range []string{KindOrderApproved, KindOrderPacked, KindDeliveryStarted} {
		if !personalNoticeEnabled(settings, kind) {
			t.Fatalf("%s notice unexpectedly disabled", kind)
		}
	}
	settings.WatchEnabled = false
	if personalNoticeEnabled(settings, KindOrderApproved) || personalNoticeEnabled(settings, KindOrderPacked) ||
		!personalNoticeEnabled(settings, KindDeliveryStarted) {
		t.Fatalf("order and delivery watch switches leaked across notice kinds: %+v", settings)
	}
	for kind, want := range map[string]string{
		KindOrderApproved:   "BẢN NHÁP BÁO ĐƠN BẮT ĐẦU SOẠN",
		KindOrderPacked:     "BẢN NHÁP BÁO HOÀN TẤT ĐÓNG GÓI",
		KindDeliveryStarted: "BẢN NHÁP BÁO GIAO HÀNG",
	} {
		if got := personalDeliveryDraftHeading(models.CloudifyOrderEvent{Kind: kind}, "S084"); !strings.Contains(got, want) {
			t.Fatalf("heading for %s = %q", kind, got)
		}
	}
}

func TestOrderProgressNoticesUseStableMilestoneOrderOnEveryZaloPath(t *testing.T) {
	database := testDatabase(t)
	const sheet = "https://docs.google.com/spreadsheets/d/e/test-progress-holidays/pub?output=csv"
	seedPublishedHolidays(t, sheet, []string{"2026-12-14", "2026-12-15"}, nil)
	for key, value := range map[string]string{
		KeyWatchEnabled:          "true",
		KeyNotifyEnabled:         "true",
		KeyNotifyKinds:           KindOrderApproved + "," + KindOrderPacked,
		KeyTplOrderApproved:      "APPROVED {ma_don} {ngay_giao_du_kien} {tong_tien}",
		KeyWorkCalendar:          `{"weekly_days_off":[0],"holiday_dates":["2026-12-14"],"dt":"15:00","ws":"08:00","we":"17:00","lt_bbi":18,"holiday_sheet_url":"` + sheet + `"}`,
		KeyTplOrderPacked:        "PACKED {ma_don} {phieu_xuat} {tong_tien}",
		KeyDeliveryWatchEnabled:  "true",
		KeyDeliveryNotifyEnabled: "true",
		KeyDeliveryNotifyKinds:   KindDeliveryStarted,
		KeyDeliveryTplStarted:    "DELIVERY {ma_don}",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	snapshots := []models.CloudifyOrderSnapshot{
		{TenantID: "dealer", OrderID: 1, OrderCode: "DH001", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Total: 999, Fingerprint: strings.Repeat("1", 64), FirstSeenAt: now, UpdatedAt: now},
		{TenantID: "dealer", OrderID: 2, OrderCode: "DH002", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", Total: 999, Fingerprint: strings.Repeat("2", 64), FirstSeenAt: now, UpdatedAt: now},
	}
	if err := database.Create(&snapshots).Error; err != nil {
		t.Fatal(err)
	}
	events := []models.CloudifyOrderEvent{
		{ID: "event-delivery", TenantID: "dealer", DedupKey: strings.Repeat("d", 64), Kind: KindDeliveryStarted, Source: SourcePoll, OrderID: 3, OrderCode: "DH003", CustomerCode: "S084", CustomerERPLabel: "S084", DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now},
		{ID: "event-packed", TenantID: "dealer", DedupKey: strings.Repeat("p", 64), Kind: KindOrderPacked, Source: SourcePoll, OrderID: 2, OrderCode: "DH002", CustomerCode: "S084", CustomerERPLabel: "S084", ExportSlipCodes: "PXK002", Status: "1", Total: 999, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now},
		{ID: "event-approved", TenantID: "dealer", DedupKey: strings.Repeat("a", 64), Kind: KindOrderApproved, Source: SourcePoll, OrderID: 1, OrderCode: "DH001", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", Total: 999, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now},
	}
	if err := database.Create(&events).Error; err != nil {
		t.Fatal(err)
	}
	settings, err := LoadSettings(database, "dealer")
	if err != nil {
		t.Fatal(err)
	}
	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "oa"}, {GroupID: "oa-owned", HidePrices: true}}}}
	if done, err := DeliverPending(t.Context(), database, "dealer", settings, oa, now); err != nil || done != 3 {
		t.Fatalf("OA delivery = %d, %v", done, err)
	}
	wantCustomer := []string{"APPROVED DH001 16/12/2026 999đ", "PACKED DH002 PXK002 999đ", "DELIVERY DH003"}
	wantPriceless := []string{"APPROVED DH001 16/12/2026", "PACKED DH002 PXK002", "DELIVERY DH003"}
	wantOA := []sentMessage{
		{"oa", wantCustomer[0]}, {"oa-owned", wantPriceless[0]},
		{"oa", wantCustomer[1]}, {"oa-owned", wantPriceless[1]},
		{"oa", wantCustomer[2]}, {"oa-owned", wantPriceless[2]},
	}
	if len(oa.sent) != len(wantOA) {
		t.Fatalf("OA sends = %+v", oa.sent)
	}
	for i, want := range wantOA {
		if oa.sent[i] != want {
			t.Fatalf("OA send %d = %+v, want %+v", i, oa.sent[i], want)
		}
	}

	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "customer", CustomerDelivery: true},
		{GroupID: "customer-owned", CustomerDelivery: true, HidePrices: true},
		{GroupID: "supervisor", HidePrices: true},
	}}}
	if err := deliverInternbotDrafts(t.Context(), database, "dealer", settings, personal, now); err != nil {
		t.Fatal(err)
	}
	if len(personal.notices) != 9 {
		t.Fatalf("personal notices = %+v", personal.notices)
	}
	wantDraftHeading := []string{"BẢN NHÁP BÁO ĐƠN BẮT ĐẦU SOẠN", "BẢN NHÁP BÁO HOÀN TẤT ĐÓNG GÓI", "BẢN NHÁP BÁO GIAO HÀNG"}
	for i := range wantCustomer {
		customer, owned, draft := personal.notices[i*3], personal.notices[i*3+1], personal.notices[i*3+2]
		if customer.group != "customer" || customer.text != wantCustomer[i] {
			t.Fatalf("customer notice %d = %+v", i, customer)
		}
		if owned.group != "customer-owned" || owned.text != wantPriceless[i] {
			t.Fatalf("owned customer notice %d = %+v", i, owned)
		}
		if draft.group != "supervisor" || !strings.Contains(draft.text, wantDraftHeading[i]) || !strings.HasSuffix(draft.text, "\n"+wantPriceless[i]) {
			t.Fatalf("supervisor notice %d = %+v", i, draft)
		}
	}
}

func TestOrderProgressDeliveryRechecksCurrentOrderIdentity(t *testing.T) {
	database := testDatabase(t)
	now := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	settings := ParseSettings(map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindOrderApproved,
	})
	event := models.CloudifyOrderEvent{
		ID: "event-approved", TenantID: "dealer", Kind: KindOrderApproved, OrderID: 1, OrderCode: "DH001",
		CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", CreatedAt: now,
	}
	sender := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "oa"}}}}

	status, note := deliverOne(t.Context(), database, "dealer", event, settings, sender, now)
	if status != DeliveryPending || !strings.Contains(note, "cannot recheck") || len(sender.sent) != 0 {
		t.Fatalf("missing snapshot = %s (%s), sends = %+v", status, note, sender.sent)
	}
	snapshot := models.CloudifyOrderSnapshot{
		TenantID: "dealer", OrderID: 1, OrderCode: "DH001", CustomerCode: "S084", CustomerERPLabel: "S084",
		Status: "3", ApprovalStatus: approvalApproved, Total: event.Total + 1000, Fingerprint: strings.Repeat("c", 64), FirstSeenAt: now, UpdatedAt: now,
	}
	if err := database.Create(&snapshot).Error; err != nil {
		t.Fatal(err)
	}
	status, note = deliverOne(t.Context(), database, "dealer", event, settings, sender, now)
	if status != DeliverySkipped || note != "order_cancelled" || len(sender.sent) != 0 {
		t.Fatalf("cancelled snapshot = %s (%s), sends = %+v", status, note, sender.sent)
	}
	if err := database.Model(&models.CloudifyOrderSnapshot{}).Where("tenant_id = ? AND order_id = ?", "dealer", 1).
		Updates(map[string]any{"status": "1", "customer_erp_label": "S099"}).Error; err != nil {
		t.Fatal(err)
	}
	status, note = deliverOne(t.Context(), database, "dealer", event, settings, sender, now)
	if status != DeliverySkipped || note != "order_customer_changed" || len(sender.sent) != 0 {
		t.Fatalf("changed customer = %s (%s), sends = %+v", status, note, sender.sent)
	}
	if err := database.Model(&models.CloudifyOrderSnapshot{}).Where("tenant_id = ? AND order_id = ?", "dealer", 1).
		Updates(map[string]any{"customer_erp_label": "S084", "approval_status": approvalPending}).Error; err != nil {
		t.Fatal(err)
	}
	status, note = deliverOne(t.Context(), database, "dealer", event, settings, sender, now)
	if status != DeliverySkipped || note != "order_approval_changed" || len(sender.sent) != 0 {
		t.Fatalf("withdrawn approval = %s (%s), sends = %+v", status, note, sender.sent)
	}
}
