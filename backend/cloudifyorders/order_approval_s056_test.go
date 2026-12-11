package cloudifyorders

import (
	"slices"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestInternbotApprovalDraftS056ChildrenBeforeParent(t *testing.T) {
	database := testDatabase(t)
	const (
		tenantID = "dealer"
		customer = "S056"
		parent   = "DHWS060435"
		template = "Đơn hàng {ma_don} của anh/chị đã được chuyển sang bộ phận kho và bắt đầu soạn. Nếu không có thay đổi về chi tiết đặt hàng, đơn hàng dự kiến sẽ được giao vào ngày {ngay_giao_du_kien}."
	)
	for key, value := range map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "true", KeyNotifyKinds: KindOrderApproved,
		KeyTplOrderApproved: template,
		KeyWorkCalendar:     `{"weekly_days_off":[0,6],"holiday_dates":["2026-12-14"],"dt":"15:00","ws":"08:00","we":"17:00","lt_bbi":18}`,
	} {
		setSetting(t, database, tenantID, key, value)
	}
	settings, err := LoadSettings(database, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	addApproval := func(id int64, code string, at time.Time) {
		t.Helper()
		snapshot := models.CloudifyOrderSnapshot{
			TenantID: tenantID, OrderID: id, OrderCode: code, CustomerCode: customer, CustomerERPLabel: customer,
			Status: "1", ApprovalStatus: approvalApproved, Fingerprint: code, FirstSeenAt: at, UpdatedAt: at,
		}
		if err := database.Create(&snapshot).Error; err != nil {
			t.Fatal(err)
		}
		event := models.CloudifyOrderEvent{
			ID: code, TenantID: tenantID, DedupKey: code, Kind: KindOrderApproved, Source: SourcePoll, OrderID: id,
			OrderCode: code, CustomerCode: customer, CustomerERPLabel: customer, Status: "1",
			DeliveryStatus: DeliveryPending, InternbotDraftStatus: DeliveryPending, CreatedAt: at, ApprovalConfirmedAt: &at,
		}
		if err := database.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}

	sender := &fakeNoticeSender{fakeInternbotDraftSender: fakeInternbotDraftSender{t: t, customerMA: customer, targets: []InternbotDraftRecipient{
		{GroupID: "customer", CustomerDelivery: true},
		{GroupID: "supervisor", HidePrices: true},
	}}}
	oa := &fakeSender{recipients: map[string][]Recipient{customer: {{GroupID: "oa"}}}}
	run := func(at time.Time) {
		t.Helper()
		if err := deliverInternbotDrafts(t.Context(), database, tenantID, settings, sender, at); err != nil {
			t.Fatal(err)
		}
		if _, err := DeliverPending(t.Context(), database, tenantID, settings, oa, at); err != nil {
			t.Fatal(err)
		}
	}

	childApproval := time.Date(2026, 12, 11, 7, 54, 4, 0, time.UTC)
	addApproval(2, parent+"-2", childApproval)
	addApproval(1, parent+"-1", childApproval)
	run(childApproval.Add(approvalNoticeWait))
	if len(sender.notices) != 2 {
		t.Fatalf("expected one child-group message per recipient before parent approval, got %+v", sender.notices)
	}

	parentApproval := time.Date(2026, 12, 11, 7, 56, 30, 0, time.UTC)
	addApproval(3, parent, parentApproval)
	run(parentApproval.Add(approvalNoticeWait))
	run(parentApproval.Add(2 * approvalNoticeWait))

	const (
		heading    = "[Internbot] BẢN NHÁP BÁO ĐƠN BẮT ĐẦU SOẠN"
		childCodes = "DHWS060435-1, DHWS060435-2"
	)
	body := func(code string) string {
		return "Đơn hàng " + code + " của anh/chị đã được chuyển sang bộ phận kho và bắt đầu soạn. Nếu không có thay đổi về chi tiết đặt hàng, đơn hàng dự kiến sẽ được giao vào ngày 16/12/2026."
	}
	customerChildren := body(parent) + "\nCác đơn con: " + childCodes
	wantPersonal := []noticeSend{
		{group: "customer", text: customerChildren},
		{group: "supervisor", text: heading + " · ĐƠN CON " + childCodes + " · KH " + customer + "\n" + body(childCodes)},
		{group: "customer", text: body(parent)},
		{group: "supervisor", text: heading + " · KH " + customer + "\n" + body(parent)},
	}
	if !slices.EqualFunc(sender.notices, wantPersonal, func(got, want noticeSend) bool {
		return got.group == want.group && got.text == want.text
	}) {
		t.Fatalf("personal notices = %+v, want %+v", sender.notices, wantPersonal)
	}
	if wantOA := []sentMessage{{"oa", customerChildren}, {"oa", body(parent)}}; !slices.Equal(oa.sent, wantOA) {
		t.Fatalf("OA notices = %+v, want %+v", oa.sent, wantOA)
	}
}
