package cloudifyorders

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image/png"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func TestInternbotDealerOrderDraftEligibility(t *testing.T) {
	for _, test := range []struct {
		kind, code, customer, status string
		eligible                     bool
	}{
		{KindCreated, "DH900004", "S084", "1", true},
		{KindCreated, "ĐH000016", "S084", "1", true},
		{KindCreated, "DHWS900001", "S084", "1", true},
		{KindCreated, "CQA-261202-ABC123", "S084", "1", false},
		{KindCreated, "DH900004", "S084", "Hủy bỏ", false},
		{KindCreated, "DH900004", "", "1", false},
		{KindStatusChanged, "DH900004", "S084", "2", false},
	} {
		event := models.CloudifyOrderEvent{Kind: test.kind, OrderCode: test.code, CustomerCode: test.customer, Status: test.status}
		if got := isDealerOrderDraft(event); got != test.eligible {
			t.Errorf("%+v: eligibility = %t", test, got)
		}
	}
}

type draftSend struct {
	group, id, filename, caption string
	imageDigest                  [sha256.Size]byte
}

type fakeInternbotDraftSender struct {
	t          *testing.T
	customerMA string
	targets    []InternbotDraftRecipient
	lookups    int
	sends      []draftSend
	pageResult func(draftSend) error
}

func (s *fakeInternbotDraftSender) Recipients(_ context.Context, tenantID, customerCode string, _ time.Time) ([]InternbotDraftRecipient, error) {
	s.t.Helper()
	if tenantID != "dealer" || customerCode != s.expectedCustomerMA() {
		s.t.Fatalf("unexpected draft scope: %s / %s", tenantID, customerCode)
	}
	s.lookups++
	return s.targets, nil
}

func (s *fakeInternbotDraftSender) SendPage(_ context.Context, tenantID, customerCode string, _ time.Time, recipient InternbotDraftRecipient, id, filename string, data []byte, caption string) error {
	s.t.Helper()
	if tenantID != "dealer" || customerCode != s.expectedCustomerMA() || len(id) != 64 {
		s.t.Fatalf("unexpected page scope or ID: %s / %s / %s", tenantID, customerCode, id)
	}
	if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
		s.t.Fatalf("draft page is not a PNG: %v", err)
	}
	send := draftSend{recipient.GroupID, id, filename, caption, sha256.Sum256(data)}
	s.sends = append(s.sends, send)
	if s.pageResult != nil {
		return s.pageResult(send)
	}
	return nil
}

func (s *fakeInternbotDraftSender) expectedCustomerMA() string {
	if s.customerMA != "" {
		return s.customerMA
	}
	return "S084"
}

func internbotDraftTestDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	database := testDatabase(t)
	if err := database.AutoMigrate(&models.CachedProduct{}); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		KeyWatchEnabled: "true", KeyNotifyEnabled: "false", KeyPaymentBankBIN: "970415",
		KeyPaymentAccountNo: "0012345678", KeyPaymentAccountName: "Cong Ty Mau",
	} {
		setSetting(t, database, "dealer", key, value)
	}
	return database
}

func TestWatcherSendsInternbotDraftWithoutOANotifications(t *testing.T) {
	database := internbotDraftTestDatabase(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	oldOrder := sampleRow(1, "DH900001", "1")
	newOrder := sampleRow(2, "DH900002", "1")
	oldOrder["THOI_GIAN_TAO"] = now.Format("2006-01-02")
	newOrder["THOI_GIAN_TAO"] = now.Format("2006-01-02")
	newOrder["MA_KHACH_HANG"] = "S084"
	fetcher := &fakeFetcher{rows: []map[string]any{oldOrder}}
	oa := &fakeSender{recipients: map[string][]Recipient{"S084": {{GroupID: "customer-group"}}}}
	drafts := &fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "supervisor"}, {GroupID: "supervisor"}, {GroupID: "customer-group", CustomerDelivery: true},
	}}
	watcher := &Watcher{
		DB: database, NewFetcher: func(string) (Fetcher, error) { return fetcher, nil },
		Sender: oa, InternbotDraftSender: drafts, Now: func() time.Time { return now }, owner: "test-worker",
	}
	watcher.Tick(ctx, "dealer")
	if len(drafts.sends) != 0 {
		t.Fatal("seeding sent an old order")
	}
	fetcher.set(oldOrder, newOrder)
	now = now.Add(time.Minute)
	watcher.Tick(ctx, "dealer")
	watcher.Tick(ctx, "dealer")
	if len(drafts.sends) != 1 || len(oa.sent) != 0 {
		t.Fatalf("draft sends = %v, customer messages = %v", drafts.sends, oa.sent)
	}
	send := drafts.sends[0]
	if send.group != "supervisor" || send.filename != "XNDH-DH900002-S084-1.png" || !strings.Contains(send.caption, "BẢN NHÁP") {
		t.Fatalf("unexpected supervisor message: %+v", send)
	}
	got := events(t, database, "dealer")
	if len(got) != 1 || got[0].DeliveryStatus != DeliverySkipped || got[0].InternbotDraftStatus != DeliverySent {
		t.Fatalf("unexpected outbox state: %+v", got)
	}
	want := []PersonalZaloDelivery{
		{Route: "chatbot", Status: DeliverySkipped, Reasons: []string{"notify_off"}},
		{Route: "internbot", Status: DeliverySent},
	}
	if summary := PersonalZaloDeliverySummary(got[0]); !reflect.DeepEqual(summary, want) {
		t.Fatalf("history = %+v, want %+v", summary, want)
	}
}

func TestWatcherSendsSameReceiptInChatbotAndInternbotModes(t *testing.T) {
	database := internbotDraftTestDatabase(t)
	setSetting(t, database, "dealer", KeyNotifyEnabled, "true")
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	row := sampleRow(3, "DH900003", "1")
	row["MA_KHACH_HANG"] = "S084"
	row["THOI_GIAN_TAO"] = now.Format("2006-01-02")
	fetcher := &fakeFetcher{}
	oa := &fakeSender{}
	sender := &fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{
		{GroupID: "personal-customer", CustomerDelivery: true},
		{GroupID: "personal-customer", CustomerDelivery: true},
		{GroupID: "supervisor"},
	}}
	watcher := &Watcher{
		DB: database, NewFetcher: func(string) (Fetcher, error) { return fetcher, nil },
		Sender: oa, InternbotDraftSender: sender, Now: func() time.Time { return now }, owner: "test-worker",
	}
	watcher.Tick(t.Context(), "dealer")
	fetcher.set(row)
	now = now.Add(time.Minute)
	watcher.Tick(t.Context(), "dealer")
	watcher.Tick(t.Context(), "dealer")
	if len(sender.sends) != 2 || len(oa.sent) != 0 {
		t.Fatalf("personal sends = %+v, OA sends = %+v", sender.sends, oa.sent)
	}
	live, draft := sender.sends[0], sender.sends[1]
	if live.group != "personal-customer" || draft.group != "supervisor" || live.filename != draft.filename || live.imageDigest != draft.imageDigest || live.id == draft.id ||
		strings.Contains(live.caption, "BẢN NHÁP") || !strings.Contains(draft.caption, "BẢN NHÁP") {
		t.Fatalf("unexpected destinations or captions: %+v", sender.sends)
	}
}

func TestOrderReceiptKeepsERPIdentityForSharedCustomerPrefix(t *testing.T) {
	database := internbotDraftTestDatabase(t)
	setSetting(t, database, "dealer", KeyNotifyEnabled, "true")
	if err := database.AutoMigrate(&models.CachedCustomer{}, &models.CloudifyOrderConfirmation{}); err != nil {
		t.Fatal(err)
	}
	customers := []models.CachedCustomer{
		{ID: "bare", TenantID: "dealer", ERP_ID: 1, MA: "S084"},
		{ID: "full", TenantID: "dealer", ERP_ID: 2, MA: "S084 - Chợ Bảo Hộ"},
		{ID: "sibling", TenantID: "dealer", ERP_ID: 3, MA: "S084 - Thuần"},
		{ID: "other-tenant", TenantID: "other", ERP_ID: 2, MA: "S084 - Other"},
	}
	if err := database.Create(&customers).Error; err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	settings, err := LoadSettings(database, "dealer")
	if err != nil {
		t.Fatal(err)
	}
	putOrder := func(id int, customer any) models.CloudifyOrderEvent {
		t.Helper()
		row := sampleRow(id, fmt.Sprintf("DH900%03d", id), "1")
		row["MA_KHACH_HANG"] = customer
		result, err := Ingest(ctx, database, "dealer", []map[string]any{row}, SourcePoll, DiffOptions{}, now)
		if err != nil || len(result.Events) != 1 {
			t.Fatalf("ingest = %+v, %v", result, err)
		}
		return result.Events[0]
	}
	for i, customer := range []any{[]any{2.0, "Chợ Bảo Hộ"}, "S084 - Chợ Bảo Hộ"} {
		event := putOrder(10+i, customer)
		sender := &fakeInternbotDraftSender{t: t, customerMA: "S084 - Chợ Bảo Hộ", targets: []InternbotDraftRecipient{{GroupID: "supervisor"}}}
		if status, _, _, err := deliverInternbotDraft(ctx, database, settings, sender, event, now); err != nil || status != DeliverySent || len(sender.sends) != 1 {
			t.Fatalf("valid ERP reference delivery = %s, error = %v, sends = %v", status, err, sender.sends)
		}
		if !strings.Contains(sender.sends[0].caption, "S084 - Chợ Bảo Hộ") {
			t.Fatalf("caption omitted exact MA: %q", sender.sends[0].caption)
		}
		oa := &trackedConfirmationImageSender{
			confirmationImageSender: confirmationImageSender{fakeSender: fakeSender{recipients: map[string][]Recipient{
				"S084 - Chợ Bảo Hộ": {{GroupID: "oa-correct"}}, "S084": {{GroupID: "oa-wrong"}}, "S084 - Thuần": {{GroupID: "oa-sibling"}},
			}}},
			sentPages: map[string][]string{},
		}
		if status, note := deliverOne(ctx, database, "dealer", event, settings, oa, now); status != DeliverySent || len(oa.sentPages) != 1 || len(oa.sentPages["oa-correct"]) != 1 {
			t.Fatalf("OA delivery = %s (%s), pages = %v", status, note, oa.sentPages)
		}
		var tracked models.CloudifyOrderConfirmation
		if err := database.Where("event_id = ?", event.ID).Take(&tracked).Error; err != nil ||
			tracked.CustomerMA != "S084 - Chợ Bảo Hộ" || tracked.CustomerERPID != event.CustomerERPID {
			t.Fatalf("OA tracking omitted exact MA or ERP ID: %+v, %v", tracked, err)
		}
	}
	unresolved := putOrder(20, []any{99.0, "S084 - Chợ Bảo Hộ"})
	sender := &fakeInternbotDraftSender{t: t}
	if _, _, _, err := deliverInternbotDraft(ctx, database, settings, sender, unresolved, now); err == nil || sender.lookups != 0 {
		t.Fatalf("unresolved ID attempted to route via its label: err = %v, lookups = %d", err, sender.lookups)
	}
	changed := putOrder(21, []any{2.0, "S084"})
	if err := database.Model(&models.CloudifyOrderSnapshot{}).Where("tenant_id = ? AND order_id = ?", "dealer", changed.OrderID).
		Update("customer_erp_id", 3).Error; err != nil {
		t.Fatal(err)
	}
	sender = &fakeInternbotDraftSender{t: t, customerMA: "S084 - Chợ Bảo Hộ", targets: []InternbotDraftRecipient{{GroupID: "supervisor"}}}
	if status, _, _, err := deliverInternbotDraft(ctx, database, settings, sender, changed, now); err != nil || status != DeliverySkipped || len(sender.sends) != 0 {
		t.Fatalf("customer change sharing the same prefix reached a group: %s, %v, %v", status, err, sender.sends)
	}
}

func TestInternbotDraftRetriesOnlyUnsentPages(t *testing.T) {
	database := internbotDraftTestDatabase(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	row := sampleRow(2, "DH900002", "1")
	row["MA_KHACH_HANG"] = "S084"
	lines := make([]any, 40)
	for i := range lines {
		lines[i] = map[string]any{"MA_HANG": fmt.Sprintf("SKU%d", i), "SO_LUONG": 1.0, "DON_GIA": 0.0}
	}
	row["DON_DAT_HANG_CHI_TIET"] = lines
	if result, err := Ingest(ctx, database, "dealer", []map[string]any{row}, SourceWebhook, DiffOptions{}, now); err != nil || len(result.Events) != 1 {
		t.Fatalf("ingest: %+v, %v", result, err)
	}
	settings, err := LoadSettings(database, "dealer")
	if err != nil {
		t.Fatal(err)
	}
	drafts := &fakeInternbotDraftSender{t: t, targets: []InternbotDraftRecipient{{GroupID: "supervisor"}, {GroupID: "ambiguous"}}}
	var triedPageTwo bool
	drafts.pageResult = func(send draftSend) error {
		if send.group == "ambiguous" {
			return ErrInternbotDraftDeliveryUnknown
		}
		if strings.HasSuffix(send.filename, "-2.png") && !triedPageTwo {
			triedPageTwo = true
			return errors.New("gateway temporarily unavailable")
		}
		return nil
	}
	if err := deliverInternbotDrafts(ctx, database, "dealer", settings, drafts, now); err != nil {
		t.Fatal(err)
	}
	if len(drafts.sends) != 3 || events(t, database, "dealer")[0].InternbotDraftStatus != DeliveryPending {
		t.Fatalf("first attempt sent %+v", drafts.sends)
	}
	drafts.targets = []InternbotDraftRecipient{{GroupID: "new-supervisor"}}
	if err := deliverInternbotDrafts(ctx, database, "dealer", settings, drafts, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(drafts.sends) < 4 || drafts.lookups != 1 || drafts.sends[3] != drafts.sends[1] {
		t.Fatalf("retry did not resume at the same page with the same delivery ID: %+v", drafts.sends)
	}
	for _, send := range drafts.sends[3:] {
		if send.group != "supervisor" || strings.HasSuffix(send.filename, "-1.png") {
			t.Fatalf("unexpected retry: %+v", send)
		}
	}
	if got := events(t, database, "dealer")[0]; got.InternbotDraftStatus != DeliveryFailed || got.DeliveryStatus != DeliveryPending {
		t.Fatalf("unexpected outbox state: %+v", got)
	}
}
