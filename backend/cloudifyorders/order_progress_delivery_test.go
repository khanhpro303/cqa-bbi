package cloudifyorders

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

type flakyProgressNoticeSender struct {
	fakeInternbotDraftSender
	failGroup string
	failed    bool
	notices   []noticeSend
}

func (s *flakyProgressNoticeSender) SendNotice(_ context.Context, tenantID, customerCode string, _ time.Time, recipient InternbotDraftRecipient, id, text string) error {
	if tenantID != "dealer" || customerCode != s.expectedCustomerMA() || len(id) != 64 {
		s.t.Fatalf("unexpected notice scope: %s / %s / %s", tenantID, customerCode, id)
	}
	if recipient.GroupID == s.failGroup && !s.failed {
		s.failed = true
		return errors.New("temporary personal Zalo failure")
	}
	s.notices = append(s.notices, noticeSend{recipient.GroupID, id, text})
	return nil
}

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
	orderEvents := []models.CloudifyOrderEvent{
		{ID: "event-delivery", TenantID: "dealer", DedupKey: strings.Repeat("d", 64), Kind: KindDeliveryStarted, Source: SourcePoll, OrderID: 3, OrderCode: "DH003", CustomerCode: "S084", CustomerERPLabel: "S084", DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now},
		{ID: "event-packed", TenantID: "dealer", DedupKey: strings.Repeat("p", 64), Kind: KindOrderPacked, Source: SourcePoll, OrderID: 2, OrderCode: "DH002", CustomerCode: "S084", CustomerERPLabel: "S084", ExportSlipCodes: "PXK002", Status: "1", Total: 999, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now},
		{ID: "event-approved", TenantID: "dealer", DedupKey: strings.Repeat("a", 64), Kind: KindOrderApproved, Source: SourcePoll, OrderID: 1, OrderCode: "DH001", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", Total: 999, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now},
	}
	if err := database.Create(&orderEvents).Error; err != nil {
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

func TestOrderProgressGroupsSiblingCodesByParentOnEveryZaloPath(t *testing.T) {
	database := testDatabase(t)
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	for key, value := range map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindOrderApproved,
		KeyTplOrderApproved: "APPROVED {ma_don}",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	settings, err := LoadSettings(database, "dealer")
	if err != nil {
		t.Fatal(err)
	}
	snapshots := []models.CloudifyOrderSnapshot{
		{TenantID: "dealer", OrderID: 10, OrderCode: "DH1234567", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Fingerprint: strings.Repeat("0", 64), FirstSeenAt: now, UpdatedAt: now},
		{TenantID: "dealer", OrderID: 11, OrderCode: "DH1234567-2", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Fingerprint: strings.Repeat("1", 64), FirstSeenAt: now, UpdatedAt: now},
		{TenantID: "dealer", OrderID: 12, OrderCode: "DH7654321-1", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Fingerprint: strings.Repeat("2", 64), FirstSeenAt: now, UpdatedAt: now},
		{TenantID: "dealer", OrderID: 13, OrderCode: "DH1234567-3", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Fingerprint: strings.Repeat("3", 64), FirstSeenAt: now, UpdatedAt: now},
	}
	if err := database.Create(&snapshots).Error; err != nil {
		t.Fatal(err)
	}
	orderEvents := []models.CloudifyOrderEvent{
		{ID: "group-parent", TenantID: "dealer", DedupKey: strings.Repeat("7", 64), Kind: KindOrderApproved, OrderID: 10, OrderCode: "DH1234567", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", Total: 50, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now.Add(-time.Second)},
		{ID: "group-child-2", TenantID: "dealer", DedupKey: strings.Repeat("4", 64), Kind: KindOrderApproved, OrderID: 11, OrderCode: "DH1234567-2", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", Total: 200, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now},
		{ID: "single-child", TenantID: "dealer", DedupKey: strings.Repeat("5", 64), Kind: KindOrderApproved, OrderID: 12, OrderCode: "DH7654321-1", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", Total: 300, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now.Add(time.Second)},
		{ID: "group-child-3", TenantID: "dealer", DedupKey: strings.Repeat("6", 64), Kind: KindOrderApproved, OrderID: 13, OrderCode: "DH1234567-3", CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", Total: 100, DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now.Add(2 * time.Second)},
	}
	if err := database.Create(&orderEvents).Error; err != nil {
		t.Fatal(err)
	}

	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "oa"}}}}
	if done, err := DeliverPending(t.Context(), database, "dealer", settings, oa, now.Add(3*time.Second)); err != nil || done != 4 {
		t.Fatalf("OA delivery = %d, %v", done, err)
	}
	wantGrouped := "APPROVED DH1234567\nCác đơn con: DH1234567-2, DH1234567-3"
	if len(oa.sent) != 2 || oa.sent[0] != (sentMessage{"oa", wantGrouped}) || oa.sent[1] != (sentMessage{"oa", "APPROVED DH7654321-1"}) {
		t.Fatalf("OA sends = %+v", oa.sent)
	}

	personal := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "customer", CustomerDelivery: true},
		{GroupID: "customer-owned", CustomerDelivery: true, HidePrices: true},
		{GroupID: "supervisor"},
	}}}
	if err := deliverInternbotDrafts(t.Context(), database, "dealer", settings, personal, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(personal.notices) != 6 || personal.notices[0].text != wantGrouped ||
		personal.notices[1].text != wantGrouped ||
		!strings.HasSuffix(personal.notices[2].text, "\n"+wantGrouped) ||
		personal.notices[3].text != "APPROVED DH7654321-1" {
		t.Fatalf("personal notices = %+v, events = %+v", personal.notices, events(t, database, "dealer"))
	}
	for _, event := range events(t, database, "dealer") {
		if event.DeliveryStatus != DeliverySent || event.InternbotDraftStatus != DeliverySent {
			t.Fatalf("event %s statuses = %s / %s", event.ID, event.DeliveryStatus, event.InternbotDraftStatus)
		}
	}
}

func TestOrderProgressGroupingKeepsStaleEventsSeparate(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	events := []models.CloudifyOrderEvent{
		{ID: "stale-parent", Kind: KindOrderApproved, OrderCode: "DH1234567", CustomerERPLabel: "S084", CreatedAt: now.Add(-staleAfter - time.Second)},
		{ID: "fresh-2", Kind: KindOrderApproved, OrderCode: "DH1234567-2", CustomerERPLabel: "S084", CreatedAt: now},
		{ID: "fresh-3", Kind: KindOrderApproved, OrderCode: "DH1234567-3", CustomerERPLabel: "S084", CreatedAt: now},
	}
	groups := orderProgressEventGroups(events, now, true)
	if len(groups) != 2 || len(groups[0]) != 1 || groups[0][0].ID != "stale-parent" ||
		len(groups[1]) != 2 || groups[1][0].ID != "fresh-2" || groups[1][1].ID != "fresh-3" {
		t.Fatalf("freshness groups = %+v", groups)
	}
}

func TestGroupedDefaultApprovalTemplateKeepsWorkCalendarDate(t *testing.T) {
	now := time.Date(2026, 12, 11, 7, 59, 0, 0, time.UTC)
	group := []models.CloudifyOrderEvent{
		{ID: "parent", Kind: KindOrderApproved, OrderCode: "DH1234567", CustomerERPLabel: "S084", CreatedAt: now},
		{ID: "child", Kind: KindOrderApproved, OrderCode: "DH1234567-2", CustomerERPLabel: "S084", CreatedAt: now.Add(2 * time.Minute)},
	}
	settings := ParseSettings(map[string]string{
		KeyWorkCalendar: `{"weekly_days_off":[0],"dt":"15:00","ws":"08:00","we":"17:00","lt_bbi":9}`,
	})
	event, settings := aggregateOrderProgress(group, settings)
	text, err := settings.renderNotice(withOrderProgressGroup(t.Context(), group), event, now)
	if err != nil {
		t.Fatal(err)
	}
	text = appendOrderGroupCodes(withOrderProgressGroup(t.Context(), group), text)
	if strings.Contains(text, deliveryDateToken) || !strings.Contains(text, "Dự kiến giao vào") ||
		!strings.Contains(text, "DH1234567") || !strings.Contains(text, "Các đơn con: DH1234567-2") {
		t.Fatalf("grouped default approval = %q", text)
	}
	if event.ApprovalConfirmedAt == nil || !event.ApprovalConfirmedAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("aggregate approval time = %v", event.ApprovalConfirmedAt)
	}
}

func TestStablePersonalProgressDoesNotAbsorbLaterOrMalformedEvents(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	standalone := `{"Targets":[{"Recipient":{"GroupID":"customer"},"NextPage":1}]}`
	for name, progress := range map[string]string{"standalone": standalone, "malformed": "{"} {
		t.Run(name, func(t *testing.T) {
			events := []models.CloudifyOrderEvent{
				{ID: "existing", Kind: KindOrderApproved, OrderCode: "DH1234567-2", CustomerERPLabel: "S084", CreatedAt: now, InternbotDraftProgress: progress},
				{ID: "later", Kind: KindOrderApproved, OrderCode: "DH1234567-3", CustomerERPLabel: "S084", CreatedAt: now},
			}
			groups, err := stableInternbotProgressGroups(t.Context(), nil, events, now)
			if err != nil || len(groups) != 2 || len(groups[0]) != 1 || len(groups[1]) != 1 ||
				groups[0][0].ID != "existing" || groups[1][0].ID != "later" {
				t.Fatalf("stable groups = %+v, %v", groups, err)
			}
		})
	}
}

func TestGroupedPersonalRetryFreezesMembership(t *testing.T) {
	database := testDatabase(t)
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	for key, value := range map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindOrderApproved,
		KeyTplOrderApproved: "APPROVED {ma_don}",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	settings, err := LoadSettings(database, "dealer")
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id int64, code, dedup string, created time.Time) {
		t.Helper()
		snapshot := models.CloudifyOrderSnapshot{TenantID: "dealer", OrderID: id, OrderCode: code, CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Fingerprint: strings.Repeat(dedup, 64), FirstSeenAt: created, UpdatedAt: created}
		event := models.CloudifyOrderEvent{ID: "event-" + dedup, TenantID: "dealer", DedupKey: strings.Repeat(dedup, 64), Kind: KindOrderApproved, OrderID: id, OrderCode: code, CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: created}
		if err := database.Create(&snapshot).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed(21, "DH1234567-2", "a", now)
	seed(22, "DH1234567-3", "b", now.Add(time.Second))
	sender := &flakyProgressNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "first", CustomerDelivery: true},
		{GroupID: "retry", CustomerDelivery: true},
	}}, failGroup: "retry"}
	if err := deliverInternbotDrafts(t.Context(), database, "dealer", settings, sender, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	seed(23, "DH1234567-4", "c", now.Add(3*time.Second))
	if err := deliverInternbotDrafts(t.Context(), database, "dealer", settings, sender, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	grouped := "APPROVED DH1234567\nCác đơn con: DH1234567-2, DH1234567-3"
	seen := map[string][]string{}
	for _, notice := range sender.notices {
		seen[notice.group] = append(seen[notice.group], notice.text)
	}
	if got := seen["first"]; len(got) != 2 || got[0] != grouped || got[1] != "APPROVED DH1234567-4" {
		t.Fatalf("first recipient notices = %+v", got)
	}
	if got := seen["retry"]; len(got) != 2 || got[0] != grouped || got[1] != "APPROVED DH1234567-4" {
		t.Fatalf("retry recipient notices = %+v", got)
	}
}

func TestGroupedPersonalRetryStopsChangedFrozenGroup(t *testing.T) {
	database := testDatabase(t)
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	for key, value := range map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindOrderApproved,
		KeyTplOrderApproved: "APPROVED {ma_don}",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	settings, err := LoadSettings(database, "dealer")
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id int64, code, dedup string, created time.Time) {
		t.Helper()
		snapshot := models.CloudifyOrderSnapshot{TenantID: "dealer", OrderID: id, OrderCode: code, CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Fingerprint: strings.Repeat(dedup, 64), FirstSeenAt: created, UpdatedAt: created}
		event := models.CloudifyOrderEvent{ID: "changed-" + dedup, TenantID: "dealer", DedupKey: strings.Repeat(dedup, 64), Kind: KindOrderApproved, OrderID: id, OrderCode: code, CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: created}
		if err := database.Create(&snapshot).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed(51, "DH1234567-2", "h", now)
	seed(52, "DH1234567-3", "i", now.Add(time.Second))
	sender := &flakyProgressNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "first", CustomerDelivery: true},
		{GroupID: "retry", CustomerDelivery: true},
	}}, failGroup: "retry"}
	if err := deliverInternbotDrafts(t.Context(), database, "dealer", settings, sender, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&models.CloudifyOrderSnapshot{}).Where("tenant_id = ? AND order_id = ?", "dealer", 52).
		Update("approval_status", approvalPending).Error; err != nil {
		t.Fatal(err)
	}
	seed(53, "DH1234567-4", "j", now.Add(3*time.Second))
	if err := deliverInternbotDrafts(t.Context(), database, "dealer", settings, sender, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	grouped := "APPROVED DH1234567\nCác đơn con: DH1234567-2, DH1234567-3"
	seen := map[string][]string{}
	for _, notice := range sender.notices {
		seen[notice.group] = append(seen[notice.group], notice.text)
	}
	if got := seen["first"]; len(got) != 2 || got[0] != grouped || got[1] != "APPROVED DH1234567-4" {
		t.Fatalf("first recipient notices = %+v", got)
	}
	if got := seen["retry"]; len(got) != 1 || got[0] != "APPROVED DH1234567-4" {
		t.Fatalf("retry recipient notices = %+v", got)
	}
	var changed []models.CloudifyOrderEvent
	if err := database.Where("tenant_id = ? AND id IN ?", "dealer", []string{"changed-h", "changed-i"}).Find(&changed).Error; err != nil {
		t.Fatal(err)
	}
	for _, event := range changed {
		if event.InternbotDraftStatus != DeliverySkipped {
			t.Fatalf("changed frozen event %s status = %s", event.ID, event.InternbotDraftStatus)
		}
	}
}

func TestMalformedPersonalProgressDoesNotBlockLaterSibling(t *testing.T) {
	database := testDatabase(t)
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	for key, value := range map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindOrderApproved,
		KeyTplOrderApproved: "APPROVED {ma_don}",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	settings, err := LoadSettings(database, "dealer")
	if err != nil {
		t.Fatal(err)
	}
	for i, code := range []string{"DH1234567-2", "DH1234567-3"} {
		id := int64(41 + i)
		dedup := strings.Repeat(string(rune('f'+i)), 64)
		snapshot := models.CloudifyOrderSnapshot{TenantID: "dealer", OrderID: id, OrderCode: code, CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", ApprovalStatus: approvalApproved, Fingerprint: dedup, FirstSeenAt: now, UpdatedAt: now}
		event := models.CloudifyOrderEvent{ID: code, TenantID: "dealer", DedupKey: dedup, Kind: KindOrderApproved, OrderID: id, OrderCode: code, CustomerCode: "S084", CustomerERPLabel: "S084", Status: "1", DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: now.Add(time.Duration(i) * time.Second)}
		if i == 0 {
			event.InternbotDraftProgress = "{"
		}
		if err := database.Create(&snapshot).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}
	sender := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{{GroupID: "customer", CustomerDelivery: true}}}}
	if err := deliverInternbotDrafts(t.Context(), database, "dealer", settings, sender, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(sender.notices) != 1 || sender.notices[0].text != "APPROVED DH1234567-3" {
		t.Fatalf("later sibling notices = %+v", sender.notices)
	}
	var malformed models.CloudifyOrderEvent
	if err := database.First(&malformed, "tenant_id = ? AND id = ?", "dealer", "DH1234567-2").Error; err != nil {
		t.Fatal(err)
	}
	if malformed.InternbotDraftStatus != DeliveryPending || malformed.InternbotDraftAttempts != 1 {
		t.Fatalf("malformed event state = %+v", malformed)
	}
}

func TestStatusChangedGroupsMatchingTransitionsByParent(t *testing.T) {
	database := testDatabase(t)
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	settings := ParseSettings(map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindStatusChanged,
		KeyTplStatus: "STATUS {ma_don} {trang_thai_cu}>{trang_thai} {tong_tien}",
	})
	events := []models.CloudifyOrderEvent{
		{ID: "status-parent", TenantID: "dealer", DedupKey: strings.Repeat("d", 64), Kind: KindStatusChanged, OrderID: 31, OrderCode: "DH1234567", CustomerCode: "S084", CustomerERPLabel: "S084", PrevStatus: "Đang thực hiện", Status: "Hủy bỏ", Total: 10, DeliveryStatus: DeliveryPending, CreatedAt: now},
		{ID: "status-child", TenantID: "dealer", DedupKey: strings.Repeat("e", 64), Kind: KindStatusChanged, OrderID: 32, OrderCode: "DH1234567-2", CustomerCode: "S084", CustomerERPLabel: "S084", PrevStatus: "1", Status: "3", Total: 20, DeliveryStatus: DeliveryPending, CreatedAt: now.Add(time.Second)},
		{ID: "status-child-repeat", TenantID: "dealer", DedupKey: strings.Repeat("k", 64), Kind: KindStatusChanged, OrderID: 32, OrderCode: "DH1234567-2", CustomerCode: "S084", CustomerERPLabel: "S084", PrevStatus: "Đang thực hiện", Status: "Hủy bỏ", Total: 20, DeliveryStatus: DeliveryPending, CreatedAt: now.Add(2 * time.Second)},
	}
	if err := database.Create(&events).Error; err != nil {
		t.Fatal(err)
	}
	sender := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "oa"}, {GroupID: "oa-owned", HidePrices: true}}}}
	if done, err := DeliverPending(t.Context(), database, "dealer", settings, sender, now.Add(3*time.Second)); err != nil || done != 3 {
		t.Fatalf("status delivery = %d, %v", done, err)
	}
	want := "STATUS DH1234567 Đang thực hiện>Hủy bỏ 30đ\nCác đơn con: DH1234567-2"
	if len(sender.sent) != 2 || sender.sent[0] != (sentMessage{"oa", want}) || sender.sent[1] != (sentMessage{"oa-owned", want}) {
		t.Fatalf("status notices = %+v", sender.sent)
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
