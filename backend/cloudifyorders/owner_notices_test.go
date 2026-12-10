package cloudifyorders

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func pricedEvent(kind string) models.CloudifyOrderEvent {
	details, _ := json.Marshal(receiptDetails{Lines: []ReceiptLine{
		{SKU: "AQ12", Name: "Bình ắc quy", Unit: "Bình", Quantity: 6, UnitPrice: 485000},
	}})
	return models.CloudifyOrderEvent{
		Kind: kind, OrderCode: "DH900010", CustomerName: "Shop A", Status: "1",
		OrderDate: "2026-12-08", Total: 2900000, ReceiptData: string(details),
	}
}

func TestRenderForPricelessGroupKeepsPricesOut(t *testing.T) {
	settings := ParseSettings(map[string]string{
		// An edited group template that still asks for a price.
		KeyTplGroupCreated: "Đơn {ma_don}: {chi_tiet} | {chi_tiet_co_gia} | tổng {tong_tien}",
	})
	for _, kind := range []string{KindCreated, KindUpdated} {
		text, err := RenderForPricelessGroup(t.Context(), settings, pricedEvent(kind), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "Bình ắc quy (AQ12): 6 bình") {
			t.Fatalf("%s: lines missing: %q", kind, text)
		}
		for _, leak := range []string{"485.000", "2.910.000", "2.900.000", "×"} {
			if strings.Contains(text, leak) {
				t.Fatalf("%s: price %q leaked: %q", kind, leak, text)
			}
		}
	}
	delivery := pricedEvent(KindDeliveryStarted)
	settings.Templates[KindDeliveryStarted] = "Đơn {ma_don} đang giao, thu {tien_thu}"
	if text, err := RenderForPricelessGroup(t.Context(), settings, delivery, time.Time{}); err != nil || strings.Contains(text, "2.900.000") {
		t.Fatalf("unexpected delivery text %q, err = %v", text, err)
	}
}

func TestRenderOwnerNoticeAlwaysOpensWithPrefix(t *testing.T) {
	event := pricedEvent(KindCreated)
	text := RenderOwnerNotice("Đơn {ma_don} ({nhom}):\n{chi_tiet_co_gia}\nTổng {tong_tien}", event, "Nhóm S084")
	if !strings.HasPrefix(text, OwnerNoticePrefix+" Đơn DH900010 (Nhóm S084)") ||
		!strings.Contains(text, "6 bình × 485.000") || !strings.Contains(text, "2.900.000") {
		t.Fatalf("unexpected owner text: %q", text)
	}
	if text := RenderOwnerNotice(DefaultTplOwnerCreated, event, "Nhóm S084"); strings.Count(text, OwnerNoticePrefix) != 1 {
		t.Fatalf("prefix doubled: %q", text)
	}
	if RenderOwnerNotice("  ", event, "") != "" {
		t.Fatal("an empty template must send nothing")
	}
}

func TestOwnerDebtHoldTextUsesExactPublicActionAndPrivateAmount(t *testing.T) {
	database := ownerTestDatabase(t)
	hold := customerdebt.Hold{Mode: customerdebt.HoldModeOn, Blocked: true, OverdueAmount: customerdebt.Amount(125000000), MaxOverdueDays: 12, OldestDueDate: "2026-11-26"}
	raw, _ := json.Marshal(hold)
	ma := "S084"
	code := "CQA-261208-ABC123"
	if err := database.Create(&models.OrderAction{ID: "action-hold", TenantID: "dealer", Kind: "create", Status: "done", AgentType: "public", OrderCode: code, CustomerERPMA: ma, DebtHold: ptrString(string(raw)), ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	event := pricedEvent(KindCreated)
	event.TenantID, event.OrderCode, event.CustomerCode = "dealer", code, ma
	text, staff := ownerDebtHoldText(t.Context(), database, event, ma, PaymentAccount{AccountNo: "001234"})
	if !strings.Contains(text, "Anh/chị đang có công nợ quá hạn, đơn hàng chưa được duyệt để soạn. Vui lòng thanh toán.") ||
		!strings.Contains(text, "1.250.000") || !strings.Contains(text, "001234") {
		t.Fatalf("hold details missing: %q", text)
	}
	if !strings.Contains(staff, "công nợ quá hạn") || strings.Contains(staff, "1.250.000") {
		t.Fatalf("staff fallback text = %q", staff)
	}
	if got, _ := ownerDebtHoldText(t.Context(), database, event, "S085", PaymentAccount{AccountNo: "001234"}); got != "" {
		t.Fatalf("mismatched MA leaked hold: %q", got)
	}
	if err := database.Model(&models.OrderAction{}).Where("id = ?", "action-hold").Update("agent_type", "private").Error; err != nil {
		t.Fatal(err)
	}
	if got, _ := ownerDebtHoldText(t.Context(), database, event, ma, PaymentAccount{AccountNo: "001234"}); got != "" {
		t.Fatalf("non-public action leaked hold: %q", got)
	}
	if err := database.Model(&models.OrderAction{}).Where("id = ?", "action-hold").Update("agent_type", "public").Error; err != nil {
		t.Fatal(err)
	}
	hold.Mode = customerdebt.HoldModeStaffOnly
	raw, _ = json.Marshal(hold)
	if err := database.Model(&models.OrderAction{}).Where("id = ?", "action-hold").Update("debt_hold", string(raw)).Error; err != nil {
		t.Fatal(err)
	}
	if got, _ := ownerDebtHoldText(t.Context(), database, event, ma, PaymentAccount{AccountNo: "001234"}); got != "" {
		t.Fatalf("staff-only hold leaked to owner: %q", got)
	}
}

func ptrString(value string) *string { return &value }

type ownerSend struct {
	target OwnerTarget
	notice OwnerNotice
}

type fakeOwnerSender struct {
	sends []ownerSend
	route string
	err   error
}

func (s *fakeOwnerSender) SendOwnerNotice(_ context.Context, target OwnerTarget, notice OwnerNotice) (string, error) {
	s.sends = append(s.sends, ownerSend{target, notice})
	return s.route, s.err
}

func ownerTestDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	database := internbotDraftTestDatabase(t)
	if err := database.AutoMigrate(&models.ZaloCustomer{}, &models.CRMGroupOwner{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// Groups reference channels, channels tenants; this test only needs groups.
	if sqlDB, err := database.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	database.Exec("SET FOREIGN_KEY_CHECKS = 0")
	channel := models.Channel{ID: "oa", TenantID: "dealer", ChannelType: "zalo_oa", Name: "OA", ExternalID: "oa-1", Metadata: "{}", CredentialsEncrypted: []byte("test")}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	for _, group := range []models.CRMGroup{
		{ID: "g-owned", TenantID: "dealer", Name: "Nhóm S084", ZaloGroupID: "zg-1", ChannelID: "oa", CustomerCode: "S084", CreatedAt: now, UpdatedAt: now},
		{ID: "g-plain", TenantID: "dealer", Name: "Nhóm phụ S084", ZaloGroupID: "zg-2", ChannelID: "oa", CustomerCode: "S084", CreatedAt: now, UpdatedAt: now},
	} {
		if err := database.Create(&group).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, customer := range []models.ZaloCustomer{
		{ID: "owner", TenantID: "dealer", Name: "Anh Chủ", Status: "approved", ZaloUserID: "oa-owner", CustomerCode: "S084", CreatedAt: now, UpdatedAt: now},
		{ID: "pending", TenantID: "dealer", Name: "Chưa duyệt", Status: "pending_approval", CustomerCode: "S084", CreatedAt: now, UpdatedAt: now},
	} {
		if err := database.Create(&customer).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"owner", "pending"} {
		if err := database.Create(&models.CRMGroupOwner{GroupID: "g-owned", ZaloCustomerID: id, TenantID: "dealer", CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return database
}

func TestWatcherSendsPricelessGroupNoticeAndPrivateOwnerNotice(t *testing.T) {
	database := ownerTestDatabase(t)
	setSetting(t, database, "dealer", KeyNotifyEnabled, "true")
	owned, err := GroupsWithOwners(t.Context(), database, "dealer", []string{"g-owned", "g-plain"})
	if err != nil || !owned["g-owned"] || owned["g-plain"] {
		t.Fatalf("owned groups = %v, %v", owned, err)
	}
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	row := sampleRow(10, "DH900010", "1")
	row["MA_KHACH_HANG"] = "S084"
	row["THOI_GIAN_TAO"] = now.Format("2006-01-02")
	fetcher := &fakeFetcher{}
	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "zg-1", HidePrices: true}}}}
	owners := &fakeOwnerSender{route: OwnerRouteOA}
	watcher := &Watcher{
		DB: database, NewFetcher: func(string) (Fetcher, error) { return fetcher, nil },
		Sender: oa, OwnerSender: owners, Now: func() time.Time { return now }, owner: "test-worker",
	}
	watcher.Tick(t.Context(), "dealer")
	fetcher.set(row)
	now = now.Add(time.Minute)
	watcher.Tick(t.Context(), "dealer")
	watcher.Tick(t.Context(), "dealer")

	if len(oa.sent) != 1 || oa.sent[0].group != "zg-1" {
		t.Fatalf("group messages = %+v", oa.sent)
	}
	group := oa.sent[0].text
	if !strings.Contains(group, "Bình ắc quy") || strings.Contains(group, "485.000") || strings.Contains(group, "2.900.000") {
		t.Fatalf("group notice must list goods without prices: %q", group)
	}
	if len(owners.sends) != 1 {
		t.Fatalf("owner sends = %+v (unverified owners must be skipped, retries must not repeat)", owners.sends)
	}
	send := owners.sends[0]
	if send.target.CustomerID != "owner" || send.target.ZaloUserID != "oa-owner" || send.target.GroupNames() != "Nhóm S084" {
		t.Fatalf("unexpected owner target: %+v", send.target)
	}
	if !strings.HasPrefix(send.notice.Text, OwnerNoticePrefix) || !strings.Contains(send.notice.Text, "485.000") ||
		send.notice.CustomerMA != "S084" || len(send.notice.DeliveryID) != 64 {
		t.Fatalf("unexpected owner notice: %+v", send.notice)
	}
	if len(send.notice.Pages) == 0 {
		t.Fatal("owner notice must carry the receipt with the payment QR")
	}
	got := events(t, database, "dealer")
	if len(got) != 1 || got[0].OwnerNoticeStatus != DeliverySent || !strings.Contains(got[0].OwnerNoticeNote, OwnerRouteOA) {
		t.Fatalf("unexpected owner notice state: %+v", got)
	}
}

func TestOwnerNoticeUnreachableIsFailedNotRetried(t *testing.T) {
	database := ownerTestDatabase(t)
	setSetting(t, database, "dealer", KeyNotifyEnabled, "false")
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	row := sampleRow(11, "DH900011", "1")
	row["MA_KHACH_HANG"] = "S084"
	row["THOI_GIAN_TAO"] = now.Format("2006-01-02")
	fetcher := &fakeFetcher{}
	owners := &fakeOwnerSender{err: ErrOwnerUnreachable}
	watcher := &Watcher{
		DB: database, NewFetcher: func(string) (Fetcher, error) { return fetcher, nil },
		Sender: &fakeSender{}, OwnerSender: owners, Now: func() time.Time { return now }, owner: "test-worker",
	}
	watcher.Tick(t.Context(), "dealer")
	fetcher.set(row)
	now = now.Add(time.Minute)
	watcher.Tick(t.Context(), "dealer")
	now = now.Add(time.Hour)
	watcher.Tick(t.Context(), "dealer")
	if len(owners.sends) != 1 {
		t.Fatalf("an unreachable owner was retried: %d sends", len(owners.sends))
	}
	if got := events(t, database, "dealer"); len(got) != 1 || got[0].OwnerNoticeStatus != DeliveryFailed {
		t.Fatalf("unexpected state: %+v", got)
	}

	// Switching the owner notices off leaves new orders alone.
	setSetting(t, database, "dealer", KeyOwnerNotifyEnabled, "false")
	second := sampleRow(12, "DH900012", "1")
	second["MA_KHACH_HANG"] = "S084"
	second["THOI_GIAN_TAO"] = now.Format("2006-01-02")
	fetcher.set(row, second)
	now = now.Add(time.Minute)
	watcher.Tick(t.Context(), "dealer")
	watcher.Tick(t.Context(), "dealer")
	if len(owners.sends) != 1 {
		t.Fatalf("owner notice sent while switched off: %+v", owners.sends)
	}
}
