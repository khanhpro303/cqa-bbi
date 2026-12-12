package customerdebt

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDetailedOverdueNoticeFromReceivables(t *testing.T) {
	report, err := summarize(Report{AsOf: "2026-12-11", Currency: "VND"}, []json.RawMessage{
		json.RawMessage(`{"MA_KHACH_HANG":"FIXTURE","TEN_KHACH_HANG":"Thuần","SO_DON_HANG":"DH7654321","HAN_TT":"2026-11-26","SO_DU":35091550}`),
		json.RawMessage(`{"MA_KHACH_HANG":"FIXTURE","TEN_KHACH_HANG":"Thuần","SO_DON_HANG":"DH1234567","HAN_TT":"2026-11-20","TIEN_NO":40000000,"TIEN_THANH_TOAN":10000000,"SO_DU":30000000}`),
		json.RawMessage(`{"MA_KHACH_HANG":"FIXTURE","SO_DON_HANG":"DH-DUE-TODAY","HAN_TT":"2026-12-11","SO_DU":98903100}`),
		json.RawMessage(`{"MA_KHACH_HANG":"FIXTURE","SO_DON_HANG":"DH-PAID","HAN_TT":"2026-11-20","SO_DU":0}`),
	}, []string{"FIXTURE"})
	if err != nil {
		t.Fatal(err)
	}
	customer := report.Customers[0]
	got, err := Render(report, customer, DetailedOverdueNotice)
	want := `QUÁ HẠN THANH TOÁN
Em chào anh/chị Thuần!
Tổng công nợ cho đến 11/12/2026 là 163.994.650 VND. Các đơn hàng quá hạn thanh toán gồm:
DH1234567: 30.000.000 quá hạn 21 ngày
DH7654321: 35.091.550 quá hạn 15 ngày
Tổng công nợ quá hạn cần thanh toán ngay là 65.091.550
Anh/chị Thuần vui lòng hoàn tất thanh toán trong hôm nay để tránh gián đoạn dịch vụ/đơn hàng. Nếu đã thanh toán, xin phép bỏ qua tin nhắn này.`
	if err != nil || got != want {
		t.Fatalf("detailed notice = %q, %v", got, err)
	}
	got, err = Render(report, customer, NoticeTemplate(NoticeOverdue))
	want = "Chào anh/chị Thuần, tính đến ngày 11/12/2026, anh/chị có 65.091.550 VND công nợ đã quá hạn (lâu nhất 21 ngày, từ ngày 20/11/2026). Tổng công nợ hiện tại là 163.994.650 VND. Anh/chị giúp em xác nhận thời gian thanh toán nhé. Em cảm ơn anh/chị."
	if err != nil || got != want {
		t.Fatalf("summary notice = %q, %v", got, err)
	}
	if _, err := Reminder(report, customer, DetailedOverdueNotice); err == nil {
		t.Fatal("manual reminder accepted the CRM-only order variable")
	}
}

func TestDetailedOverdueNoticeGroupsOrderIDsAndLabelsEstimates(t *testing.T) {
	customer := Customer{Code: "FIXTURE", Documents: []Document{
		{OrderNumber: "DH01", Status: "overdue", DueDate: "2026-12-01", Balance: 500000},
		{OrderNumber: "DH01", Status: "overdue", DueDate: "2026-12-10", Balance: 100000},
		{DocumentNumber: "CT01", Status: "overdue", DueDate: "2026-12-10", Balance: 200000},
		{Status: "overdue", DueDate: "2026-12-10", Balance: 300000},
		{OrderNumber: "DH01", Status: "future", DueDate: "2026-12-19", Balance: 900000},
	}}
	report := Report{AsOf: "2026-12-11", DueDatesEstimated: true, Customers: []Customer{customer}}
	got, err := Render(report, customer, "{{ overdue_orders }}")
	want := "DH01: 6.000 quá hạn lâu nhất 10 ngày\n" +
		"Chứng từ CT01: 2.000 quá hạn 1 ngày\n" +
		"Khoản chưa có mã đơn: 3.000 quá hạn 1 ngày\n" +
		"Số dư theo từng đơn là ước tính."
	if err != nil || got != want {
		t.Fatalf("order list = %q, %v", got, err)
	}
}

func TestDetailedOverdueNoticeFitsZaloAndKeepsTheTotal(t *testing.T) {
	customer := Customer{Code: "FIXTURE", Totals: Totals{OverdueAmount: 12000000}}
	for index := range 120 {
		customer.Documents = append(customer.Documents, Document{
			OrderNumber: fmt.Sprintf("DH%06d", index), DueDate: "2026-11-20",
			Balance: 100000, Status: "overdue",
		})
	}
	report := Report{AsOf: "2026-12-11", Customers: []Customer{customer}}
	got, err := Render(report, customer, DetailedOverdueNotice)
	if err != nil || utf8.RuneCountInString(got) > 1800 {
		t.Fatalf("long notice has %d runes: %v", utf8.RuneCountInString(got), err)
	}
	shown := strings.Count(got, "\nDH")
	if shown == 0 || shown >= len(customer.Documents) ||
		!strings.Contains(got, fmt.Sprintf("… còn %d khoản quá hạn.", len(customer.Documents)-shown)) ||
		!strings.Contains(got, "Tổng công nợ quá hạn cần thanh toán ngay là 120.000") {
		t.Fatalf("long notice lost its omitted count or total: %q", got)
	}
}
