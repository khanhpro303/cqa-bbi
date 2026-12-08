package customerdebt

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func financialReport(t *testing.T) Report {
	t.Helper()
	ref := Report{AsOf: "2026-12-08", StartDate: "2025-01-01", Branch: "Chi nhánh thử", Currency: "VND"}
	rows := []json.RawMessage{
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","TEN_KHACH_HANG":"Cửa hàng Alpha","SO_CHUNG_TU":"=FORMULA()","NGAY_CHUNG_TU":"2026-08-03","HAN_TT":"2026-09-01","TIEN_NO":170.99,"TIEN_THANH_TOAN":70.50,"SO_DU":100.49,"DIEN_GIAI":"SECRET_INTERNAL_NOTE"}`),
		json.RawMessage(`{"MA_KHACH_HANG":"s101 - alpha","SO_CHUNG_TU":"A-2","HAN_TT":"2026-12-15","SO_DU":"20.25"}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","SO_CHUNG_TU":"A-3","HAN_TT":"2026-11-08","SO_DU":25}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","SO_CHUNG_TU":"A-4","HAN_TT":"2026-10-08","SO_DU":30.1}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","SO_CHUNG_TU":"A-5","HAN_TT":"2026-11-07","SO_DU":10.55}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","SO_CHUNG_TU":"A-6","HAN_TT":"2026-11-20","SO_DU":0}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","SO_CHUNG_TU":"A-7","HAN_TT":"2026-12-08","SO_DU":40}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","SO_CHUNG_TU":"A-8","HAN_TT":"2026-12-08","SO_DU":-25.1}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Alpha","SO_CHUNG_TU":"A-9","HAN_TT":false,"SO_DU":15}`),
		json.RawMessage(`{"MA_KHACH_HANG":"S101 - Secondary","SO_CHUNG_TU":"PRIVATE_OTHER_CUSTOMER","HAN_TT":"2026-12-16","SO_DU":50.05}`),
	}
	report, err := summarize(ref, rows, nil)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestSummarizeAgingAndCredits(t *testing.T) {
	report := financialReport(t)
	if len(report.Customers) != 2 || report.Customers[0].Code != "S101 - Alpha" {
		t.Fatalf("wrong customer ranking or identity: %+v", report.Customers)
	}
	totals := report.Totals
	if totals.TotalOutstanding != 29144 || totals.DueAmount != 20614 ||
		totals.OverdueAmount != 16614 || totals.DueTodayAmount != 4000 ||
		totals.DueSoonAmount != 2025 || totals.FutureAmount != 7030 ||
		totals.CreditAmount != 2510 || totals.UnknownDueAmount != 1500 ||
		totals.OpenItems != 8 || totals.OverdueItems != 4 {
		t.Fatalf("wrong amount totals: %+v", totals)
	}
	if totals.Overdue1To30 != 2500 || totals.Overdue31To60 != 1055 ||
		totals.Overdue61To90 != 3010 || totals.OverdueOver90 != 10049 {
		t.Fatalf("wrong aging buckets: %+v", totals)
	}
	if got := report.Customers[0].OldestDueDate; got != "2026-09-01" {
		t.Fatalf("oldest overdue date = %s", got)
	}
	if _, ok := report.Customer("S101"); ok {
		t.Fatal("accepted an ambiguous leading code")
	}
	if _, ok := report.Customer("s101 - aLpHa"); !ok {
		t.Fatal("strict exact code should accept case variations")
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"total_outstanding":291.44`)) {
		t.Fatalf("amount JSON must use currency units: %s", raw)
	}
	var restored Report
	if err := json.Unmarshal(raw, &restored); err != nil || restored.Totals != report.Totals {
		t.Fatalf("amount did not survive persistence: %+v, %v", restored.Totals, err)
	}
}

func TestSummarizeRefusesLegacyAndOutOfScopeRows(t *testing.T) {
	report := Report{AsOf: "2026-12-08"}
	for name, fixture := range map[string]string{
		"legacy":           `{"MA_KHACH_HANG":"S101 - Alpha","NO_SO_DU_CUOI_KY":100}`,
		"sibling":          `{"MA_KHACH_HANG":"S101 - Other","SO_DU":100}`,
		"missing customer": `{"SO_DU":0}`,
		"wrong amount":     `{"MA_KHACH_HANG":"S101 - Alpha","SO_DU":1.004}`,
	} {
		t.Run(name, func(t *testing.T) {
			rows := []json.RawMessage{json.RawMessage(fixture)}
			if _, err := summarize(report, rows, []string{"S101 - Alpha"}); err == nil {
				t.Fatal("accepted invalid or out-of-scope statement")
			}
		})
	}
	for _, codes := range [][]string{{}, {"   "}, {"S101 - Alpha,S201 - Beta"}, {"S101\nOther"}} {
		if _, err := requestedCodes(codes); err == nil {
			t.Fatalf("accepted malformed scoped customer codes %q", codes)
		}
	}
}

func TestWorkbookIsExactAndSafeToOpen(t *testing.T) {
	report := financialReport(t)
	if _, _, err := Workbook(report, Customer{Code: "S101"}); err == nil {
		t.Fatal("created file for ambiguous account")
	}
	customer, _ := report.Customer("S101 - Alpha")
	filename, data, err := Workbook(report, customer)
	if err != nil {
		t.Fatal(err)
	}
	if filename != "cong-no-S101-2026-12-08.xlsx" {
		t.Fatalf("wrong filename: %s", filename)
	}
	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	rows, err := file.GetRows("Chứng từ")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 9 {
		t.Fatalf("wrong rows in XLSX: %v", rows)
	}
	var safeText bool
	for i, row := range rows {
		joined := strings.Join(row, " ")
		if strings.Contains(joined, "PRIVATE_OTHER_CUSTOMER") || strings.Contains(joined, "SECRET_INTERNAL_NOTE") {
			t.Fatalf("export contains private data: %v", row)
		}
		if row[0] == "=FORMULA()" {
			cell, _ := excelize.CoordinatesToCellName(1, i+1)
			formula, err := file.GetCellFormula("Chứng từ", cell)
			safeText = err == nil && formula == ""
		}
	}
	if !safeText {
		t.Fatal("XLSX did not preserve spreadsheet formula-like data as literal text")
	}
}

func TestReminderUsesConfiguredDeterministicValues(t *testing.T) {
	report := financialReport(t)
	alpha, _ := report.Customer("S101 - Alpha")
	cfg := Config{
		StartDate: "2025-01-01", ReminderTemplate: "fallback",
		OverdueReminderTemplate:  "{{ customer_name }}: {{due_amount}} {{currency}}, {{as_of}}, {{oldest_due_date}}",
		UpcomingReminderTemplate: "Hạn sắp tới: {{due_soon_amount}}",
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := Reminder(report, alpha, cfg.TemplateFor(alpha))
	want := "Cửa hàng Alpha: 206,14 VND, 08/12/2026, 01/09/2026"
	if got != want || err != nil {
		t.Fatalf("reminder = %q, err = %v", got, err)
	}
	for _, bad := range []string{"{{other_customer}}", "{{customer-id}}", "{{customer_name}", strings.Repeat("ệ", 2001)} {
		if _, err := Reminder(report, alpha, bad); err == nil {
			t.Fatalf("accepted invalid template: %q", bad)
		}
	}
	secondary, _ := report.Customer("S101 - Secondary")
	if _, err := Reminder(report, secondary, cfg.TemplateFor(secondary)); err == nil {
		t.Fatal("reminder was allowed for an account outside the reminder window")
	}
}
