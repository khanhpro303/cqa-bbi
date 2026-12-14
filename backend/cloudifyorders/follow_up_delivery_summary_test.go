package cloudifyorders

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestInternalDeliveryTemplateAcceptsListContentVariables(t *testing.T) {
	active := time.Now().UTC()
	config := models.CampaignFollowUpConfig{Trigger: KindDeliveryListCreated, ActiveSince: &active, InternalGroupID: "900"}
	template := "Bảng kê {so_bang_ke} ({ngay}): {so_khach} khách, {so_don} đơn, {tong_gia_tri}, thu {tong_tien_thu}. Mã: {danh_sach_ma_khach}\n" +
		"• {ma_khach} {ten_khach}: {so_don_khach} đơn ({ma_don_khach}) {gia_tri_khach}, thu {tien_thu_khach}"
	if err := ValidateFollowUpConfig(&config, template); err != nil {
		t.Fatal(err)
	}
	if err := ValidateFollowUpConfig(&config, "{ma_don}"); err == nil {
		t.Fatal("accepted a single-order variable for an internal notice")
	}
	customer := config
	customer.Trigger, customer.InternalGroupID, customer.Days, customer.Time = KindCreated, "", 1, "09:00"
	if err := ValidateFollowUpConfig(&customer, "{so_khach}"); err == nil {
		t.Fatal("accepted a delivery list variable for a customer campaign")
	}
	if needsDeliveryListContent("Bảng kê {so_bang_ke} ngày {ngay}") || !needsDeliveryListContent("{so_don}") {
		t.Fatal("content detection is wrong")
	}
}

func TestSummarizeDeliveryListGroupsOrdersPerCustomer(t *testing.T) {
	lines := []DeliveryLine{
		{ID: 1, Customer: "S062", Name: "Đại lý A", OrderCode: "DH1", SlipCode: "PX1", Amount: 1000},
		{ID: 2, Customer: "K010", Name: "Đại lý B", OrderCode: "DH2", SlipCode: "PX2", Amount: 0},
		// DH1 ships on a second slip of the same list: one order, two collections.
		{ID: 3, Customer: "S062", Name: "Đại lý A", OrderCode: "DH1", SlipCode: "PX3", Amount: 500},
		{ID: 4, Customer: "S062", Name: "Đại lý A", OrderCode: "DH3", SlipCode: "PX4"},
		{ID: 5, Customer: "K010", SlipCode: "PX5"},
	}
	summary := summarizeDeliveryList(lines, map[string]float64{"DH1": 2_000_000, "DH2": 3_500_000, "DH3": 1_250_000})
	if len(summary.Customers) != 2 || summary.Orders != 4 || summary.Value != 6_750_000 || summary.Unknown != 1 || summary.Collect != 1500 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	first, second := summary.Customers[0], summary.Customers[1]
	if first.Code != "S062" || strings.Join(first.Orders, ",") != "DH1,DH3" || first.Value != 3_250_000 || first.Collect != 1500 {
		t.Fatalf("unexpected first customer: %+v", first)
	}
	if second.Code != "K010" || second.Name != "Đại lý B" || strings.Join(second.Orders, ",") != "DH2,PX5" || second.Unknown != 1 {
		t.Fatalf("unexpected second customer: %+v", second)
	}
}

func TestRenderInternalDeliveryRepeatsCustomerLines(t *testing.T) {
	event := models.CloudifyOrderEvent{DeliveryListCode: "BKGH01300", OrderDate: "2026-12-14 02:00:00"}
	summary := deliveryListSummary{
		Customers: []deliveryListCustomer{
			{Code: "S062", Name: "Đại lý A", Orders: []string{"DH1", "DH3"}, Value: 3_250_000, Collect: 1500},
			{Code: "K010", Name: "Đại lý B", Orders: []string{"DH2", "PX5"}, Value: 3_500_000, Unknown: 1},
		},
		Orders: 4, Value: 6_750_000, Unknown: 1, Collect: 1500,
	}
	template := "Bảng kê {so_bang_ke} ngày {ngay}: {so_khach} khách, {so_don} đơn, tổng {tong_gia_tri}\n" +
		"- {ma_khach} ({ten_khach}): {so_don_khach} đơn {ma_don_khach}, {gia_tri_khach}, thu {tien_thu_khach}\n" +
		"Mã KH: {danh_sach_ma_khach}"
	got := renderInternalDelivery(template, event, &summary)
	want := "Bảng kê BKGH01300 ngày 14/12/2026: 2 khách, 4 đơn, tổng 6.750.000đ (chưa tính 1 đơn)\n" +
		"- S062 (Đại lý A): 2 đơn DH1, DH3, 3.250.000đ, thu 1.500đ\n" +
		"- K010 (Đại lý B): 2 đơn DH2, PX5, 3.500.000đ (chưa tính 1 đơn), thu 0đ\n" +
		"Mã KH: S062, K010"
	if got != want {
		t.Fatalf("rendered\n%s\nwant\n%s", got, want)
	}
	if plain := renderInternalDelivery("Bảng kê {so_bang_ke} ngày {ngay}", event, nil); plain != "Bảng kê BKGH01300 ngày 14/12/2026" {
		t.Fatalf("plain notice = %q", plain)
	}
}

func TestRenderInternalDeliveryFitsLongLists(t *testing.T) {
	var summary deliveryListSummary
	for i := 0; i < 120; i++ {
		summary.Customers = append(summary.Customers, deliveryListCustomer{
			Code: "S" + strings.Repeat("9", 3), Name: strings.Repeat("Tên đại lý rất dài ", 2), Orders: []string{"DHWS060488"}, Value: 12_345_678,
		})
	}
	got := renderInternalDelivery("Bảng kê {so_bang_ke}\n• {ma_khach} {ten_khach} {ma_don_khach} {gia_tri_khach}\nHết.", models.CloudifyOrderEvent{DeliveryListCode: "BKGH1"}, &summary)
	if utf8.RuneCountInString(got) > internalDeliveryMaxRunes || !strings.Contains(got, "khách khác") || !strings.HasSuffix(got, "Hết.") {
		t.Fatalf("long list not shortened (%d runes):\n%s", utf8.RuneCountInString(got), got)
	}
}

func TestInternalDeliveryFollowUpSendsListContent(t *testing.T) {
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.Campaign{}, &models.CampaignSegment{}, &models.CampaignRun{}, &models.CampaignFollowUpEvent{},
		&models.CampaignFollowUpDelivery{}, &models.Channel{}, &models.CloudifyOrderSnapshot{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "tenant"
	if err := database.Create(&models.Tenant{ID: tenant, Name: tenant, Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	active := now.Add(-time.Minute)
	setSetting(t, database, tenant, KeyDeliveryWatchEnabled, "true")
	channel := models.Channel{
		ID: "staff-oa", TenantID: tenant, Name: "Staff OA", ChannelType: "zalo_oa", ExternalID: "8",
		IsActive: true, CredentialsEncrypted: []byte("local-test-fixture"), Metadata: "{}",
	}
	campaign := models.Campaign{
		ID: "campaign", TenantID: tenant, ChannelID: channel.ID, Status: "active",
		MessageText: "Bảng kê {so_bang_ke}: {so_khach} khách, {so_don} đơn, {tong_gia_tri}\n• {ma_khach}: {so_don_khach} đơn, {gia_tri_khach}",
		FollowUp:    &models.CampaignFollowUpConfig{Trigger: KindDeliveryListCreated, ActiveSince: &active, InternalGroupID: "900"},
	}
	snapshot := models.CloudifyOrderSnapshot{TenantID: tenant, OrderID: 11, OrderCode: "DH1", Total: 2_000_000, Fingerprint: strings.Repeat("a", 64), FirstSeenAt: now, UpdatedAt: now}
	event := models.CloudifyOrderEvent{ID: "event", TenantID: tenant, DedupKey: "event", Kind: KindDeliveryListCreated, OrderID: 77,
		OrderDate: now.Add(-time.Second).Format(time.RFC3339), DeliveryListCode: "BKGH-MOI", CreatedAt: now, DeliveryStatus: DeliverySkipped}
	for _, row := range []any{&channel, &campaign, &snapshot, &event} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	runner := NewFollowUpRunner(database, "", nil)
	var lines []DeliveryLine
	var listErr error
	runner.deliveryListLines = func(_ context.Context, tenantID string, listID int64) ([]DeliveryLine, error) {
		if tenantID != tenant || listID != 77 {
			t.Errorf("read list %s/%d", tenantID, listID)
		}
		return lines, listErr
	}
	var liveCalls int
	runner.orderValues = func(_ context.Context, _ string, codes []string) (map[string]float64, error) {
		liveCalls++
		if strings.Join(codes, ",") != "DH2" {
			t.Errorf("live lookup for %v; snapshots should cover DH1", codes)
		}
		return map[string]float64{}, errors.New("test: order not readable")
	}
	var sent []string
	runner.SendInternalDelivery = func(_ context.Context, _ models.Channel, _, _, message string) (string, error) {
		sent = append(sent, message)
		return "tracked", nil
	}
	reason := func() string {
		var job models.CampaignFollowUpDelivery
		if err := database.Take(&job).Error; err != nil {
			t.Fatal(err)
		}
		// Let the next tick retry right away.
		database.Model(&job).Update("next_attempt_at", nil)
		return job.Reason
	}

	listErr = errors.New("test: Cloudify unavailable")
	if err := runner.tick(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if got := reason(); got != "cloudify_check_pending" || len(sent) != 0 {
		t.Fatalf("Cloudify error: reason %q, sent %v", got, sent)
	}
	listErr = nil
	if err := runner.tick(t.Context(), now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := reason(); got != "delivery_list_empty" || len(sent) != 0 {
		t.Fatalf("empty list: reason %q, sent %v", got, sent)
	}
	lines = []DeliveryLine{
		{ID: 1, ListID: 77, Customer: "S062", OrderCode: "DH1"},
		{ID: 2, ListID: 77, Customer: "K010", OrderCode: "DH2"},
	}
	if err := runner.tick(t.Context(), now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := reason(); got != "order_value_pending" || len(sent) != 0 || liveCalls != 1 {
		t.Fatalf("missing value: reason %q, sent %v, live calls %d", got, sent, liveCalls)
	}
	// After the wait the notice goes out with the values it has.
	if err := runner.tick(t.Context(), now.Add(internalDeliveryValueWait+time.Minute)); err != nil {
		t.Fatal(err)
	}
	want := "Bảng kê BKGH-MOI: 2 khách, 2 đơn, 2.000.000đ (chưa tính 1 đơn)\n• S062: 1 đơn, 2.000.000đ\n• K010: 1 đơn, chưa rõ"
	if len(sent) != 1 || sent[0] != want {
		t.Fatalf("sent %q, want %q", sent, want)
	}
	var job models.CampaignFollowUpDelivery
	if err := database.Take(&job).Error; err != nil || job.Status != followUpSent || job.MessageText != want {
		t.Fatalf("job %+v (%v)", job, err)
	}
}
