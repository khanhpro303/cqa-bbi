package customerdebt

import (
	"errors"
	"fmt"
	"strings"

	"github.com/xuri/excelize/v2"
)

const WorkbookContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// Workbook builds an XLSX statement exclusively from the exact customer code
// in report. Source narration, internal model IDs and other accounts are omitted.
func Workbook(report Report, customer Customer) (string, []byte, error) {
	customer, found := report.Customer(customer.Code)
	if !found {
		return "", nil, errors.New("Không tìm thấy khách hàng trong báo cáo công nợ.")
	}
	list := excelize.NewFile()
	defer list.Close()

	const summary, details = "Tổng hợp", "Chứng từ"
	if err := list.SetSheetName("Sheet1", summary); err != nil {
		return "", nil, err
	}
	if _, err := list.NewSheet(details); err != nil {
		return "", nil, err
	}
	header, err := list.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F4561"}},
	})
	if err != nil {
		return "", nil, err
	}
	numberFormat := "#,##0.##"
	amountStyle, err := list.NewStyle(&excelize.Style{CustomNumFmt: &numberFormat})
	if err != nil {
		return "", nil, err
	}
	t := customer.Totals
	summaryRows := [][]any{
		{"Thông tin công nợ", "Giá trị"},
		{"Mã khách hàng", customer.Code},
		{"Tên khách hàng", customer.Name},
		{"Chi nhánh", report.Branch},
		{"Ngày chốt", displayDate(report.AsOf)},
		{"Từ ngày", displayDate(report.StartDate)},
		{"Loại tiền", report.Currency},
		{"Tổng số dư phải thu", t.TotalOutstanding.Float64()},
		{"Số dư đã đến hạn", t.DueAmount.Float64()},
		{"Trong đó quá hạn", t.OverdueAmount.Float64()},
		{"Trong đó đến hạn hôm nay", t.DueTodayAmount.Float64()},
		{fmt.Sprintf("Sắp đến hạn trong %d ngày", report.upcomingWindow()), t.DueSoonAmount.Float64()},
		{"Chưa đến hạn", t.FutureAmount.Float64()},
		{"Chưa có hạn thanh toán", t.UnknownDueAmount.Float64()},
		{"Tổng số dư âm (giá trị tuyệt đối)", t.CreditAmount.Float64()},
	}
	if report.DueDatesEstimated {
		summaryRows = append(summaryRows, []any{"Ghi chú", "Hạn thanh toán ước tính từ chứng từ bán hàng, coi tiền đã thu trả cho chứng từ cũ trước."})
	}
	if err := writeRows(list, summary, 1, summaryRows); err != nil {
		return "", nil, err
	}
	if err := list.SetColWidth(summary, "A", "B", 39); err != nil {
		return "", nil, err
	}
	if err := list.SetCellStyle(summary, "A1", "B1", header); err != nil {
		return "", nil, err
	}
	if err := list.SetCellStyle(summary, "B8", "B15", amountStyle); err != nil {
		return "", nil, err
	}

	headerRow := []any{"Số chứng từ", "Số hóa đơn", "Số đơn hàng", "Ngày chứng từ", "Hạn thanh toán", "Phát sinh nợ", "Đã thanh toán", "Số dư", "Trạng thái"}
	if err := list.SetSheetRow(details, "A1", &headerRow); err != nil {
		return "", nil, err
	}
	if err := list.SetCellStyle(details, "A1", "I1", header); err != nil {
		return "", nil, err
	}
	if err := list.SetColWidth(details, "A", "I", 21); err != nil {
		return "", nil, err
	}
	for index, document := range customer.Documents {
		number := document.DocumentNumber
		if number == estimatedDocumentNote {
			number = "Chưa xác định chứng từ"
		}
		row := []any{
			number, document.InvoiceNumber, document.OrderNumber,
			displayDate(document.DocumentDate), displayDate(document.DueDate), optionalAmount(document.Debt),
			optionalAmount(document.Paid), document.Balance.Float64(), balanceStatusLabel(document.Status),
		}
		if err := writeRows(list, details, index+2, [][]any{row}); err != nil {
			return "", nil, err
		}
	}
	if len(customer.Documents) > 0 {
		lastCell, err := excelize.CoordinatesToCellName(8, len(customer.Documents)+1)
		if err != nil {
			return "", nil, err
		}
		if err := list.SetCellStyle(details, "F2", lastCell, amountStyle); err != nil {
			return "", nil, err
		}
	}
	buffer, err := list.WriteToBuffer()
	if err != nil {
		return "", nil, err
	}
	code, _, _ := strings.Cut(customer.Code, " - ")
	code = strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, code)
	if len(code) > 40 {
		code = code[:40]
	}
	return "cong-no-" + code + "-" + report.AsOf + ".xlsx", buffer.Bytes(), nil
}

func writeRows(file *excelize.File, sheet string, firstRow int, rows [][]any) error {
	for index, row := range rows {
		cell, err := excelize.CoordinatesToCellName(1, firstRow+index)
		if err != nil {
			return err
		}
		if err := file.SetSheetRow(sheet, cell, &row); err != nil {
			return err
		}
	}
	return nil
}

func optionalAmount(amount *Amount) any {
	if amount == nil {
		return nil
	}
	return amount.Float64()
}

func balanceStatusLabel(status string) string {
	switch status {
	case "overdue":
		return "Quá hạn"
	case "due_today":
		return "Đến hạn hôm nay"
	case "future":
		return "Chưa đến hạn"
	case "credit":
		return "Số dư âm"
	default:
		return "Chưa có hạn thanh toán"
	}
}
