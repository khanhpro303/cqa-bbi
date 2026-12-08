package customerdebt

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/vietbui/chat-quality-agent/pkg"
)

type fakeLedger struct {
	rows  []json.RawMessage
	sales map[string]string
	calls int
	fail  bool
}

func (f *fakeLedger) FetchCustomerDebtReport(context.Context, pkg.CloudifyCustomerDebtRequest) ([]json.RawMessage, error) {
	return f.rows, nil
}

func (f *fakeLedger) CallKW(_ context.Context, model, method string, args []any, _ map[string]any) (json.RawMessage, error) {
	f.calls++
	if f.fail {
		return nil, errors.New("access denied")
	}
	if model != saleDocumentModel || method != "search_read" {
		return nil, errors.New("unexpected call")
	}
	code := args[0].([]any)[0].([]any)[2].(string)
	return json.RawMessage(f.sales[code]), nil
}

func balanceRows(rows ...string) []json.RawMessage {
	out := make([]json.RawMessage, len(rows))
	for i, row := range rows {
		out[i] = json.RawMessage(row)
	}
	return out
}

func TestBalanceLedgerEstimatesDueDatesNewestFirst(t *testing.T) {
	source := &fakeLedger{
		rows: balanceRows(
			`{"MA_KHACH_HANG":"S062","TEN_KHACH_HANG":"Shop A","TAI_KHOAN_CONG_NO":"131","NO_SO_DU_CUOI_KY":2500000,"CO_SO_DU_CUOI_KY":0}`,
			`{"MA_KHACH_HANG":"K01","TEN_KHACH_HANG":"Khách trả trước","TAI_KHOAN_CONG_NO":"131","NO_SO_DU_CUOI_KY":0,"CO_SO_DU_CUOI_KY":300000}`,
		),
		sales: map[string]string{"S062": `[
			{"SO_CHUNG_TU":"BH3","NGAY_CHUNG_TU":"2026-12-05","HAN_THANH_TOAN":"2026-12-12","TONG_TIEN_THANH_TOAN":1000000,"DON_DAT_HANG_STR":"DH3"},
			{"SO_CHUNG_TU":"BH2","NGAY_CHUNG_TU":"2026-11-20","HAN_THANH_TOAN":"2026-12-08","TONG_TIEN_THANH_TOAN":1000000,"DON_DAT_HANG_STR":false},
			{"SO_CHUNG_TU":"BH1","NGAY_CHUNG_TU":"2026-11-01","HAN_THANH_TOAN":"2026-11-30","TONG_TIEN_THANH_TOAN":2000000,"DON_DAT_HANG_STR":"DH1"}
		]`},
	}
	report, err := fetchFrom(context.Background(), source, "BBI", Config{UpcomingDays: 10}, nil, "2026-01-01", "2026-12-08")
	if err != nil {
		t.Fatal(err)
	}
	if !report.DueDatesEstimated || report.UpcomingDays != 10 {
		t.Fatalf("report flags = estimated %v, window %d", report.DueDatesEstimated, report.UpcomingDays)
	}
	if source.calls != 1 {
		t.Fatalf("sale documents read %d times, want only for the customer who owes", source.calls)
	}
	var shop, prepaid *Customer
	for i := range report.Customers {
		switch report.Customers[i].Code {
		case "S062":
			shop = &report.Customers[i]
		case "K01":
			prepaid = &report.Customers[i]
		}
	}
	if shop == nil || prepaid == nil {
		t.Fatalf("customers = %+v", report.Customers)
	}
	// 2,500,000 covers BH3 and BH2 fully and 500,000 of BH1.
	if shop.Totals.OverdueAmount != 50000000 || shop.Totals.DueTodayAmount != 100000000 || shop.Totals.DueSoonAmount != 100000000 {
		t.Fatalf("shop totals = %+v", shop.Totals)
	}
	if shop.ClosingBalance != 250000000 || shop.NextDueDate != "2026-12-12" || shop.NextDueAmount != 100000000 || shop.DaysUntilNextDue != 4 {
		t.Fatalf("shop due fields = %+v", shop)
	}
	if shop.MaxOverdueDays != 8 || shop.OldestDueDate != "2026-11-30" {
		t.Fatalf("shop overdue = %d days since %s", shop.MaxOverdueDays, shop.OldestDueDate)
	}
	if prepaid.ClosingBalance != -30000000 || prepaid.Totals.CreditAmount != 30000000 {
		t.Fatalf("prepaid = %+v", prepaid)
	}
}

func TestBalanceLedgerKeepsBalanceWhenDocumentsCannotBeRead(t *testing.T) {
	source := &fakeLedger{
		fail: true,
		rows: balanceRows(`{"MA_KHACH_HANG":"S062","TEN_KHACH_HANG":"Shop A","NO_SO_DU_CUOI_KY":1500000.5,"CO_SO_DU_CUOI_KY":0}`),
	}
	report, err := fetchFrom(context.Background(), source, "BBI", Config{}, []string{"S062"}, "2026-01-01", "2026-12-08")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Customers) != 1 {
		t.Fatalf("customers = %+v", report.Customers)
	}
	customer := report.Customers[0]
	if customer.ClosingBalance != 150000050 || customer.Totals.UnknownDueAmount != 150000050 || customer.NextDueDate != "" {
		t.Fatalf("customer = %+v", customer)
	}
	if report.UpcomingDays != DefaultUpcomingDays {
		t.Fatalf("window = %d", report.UpcomingDays)
	}
}
