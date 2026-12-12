package customerdebt

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type overdueNoticeItem struct {
	reference string
	balance   Amount
	days      int
	mixedAges bool
}

func overdueOrderList(report Report, documents []Document, budget int) string {
	if budget < 1 {
		return ""
	}
	asOf, _ := time.Parse(dateLayout, report.AsOf)
	var items []overdueNoticeItem
	orders := make(map[string]int)
	for _, doc := range documents {
		if doc.Status != "overdue" || doc.Balance <= 0 {
			continue
		}
		days := daysBetween(doc.DueDate, asOf)
		if days <= 0 {
			continue
		}
		order := noticeReference(doc.OrderNumber)
		if index, found := orders[order]; found {
			item := &items[index]
			item.balance += doc.Balance
			item.mixedAges = item.mixedAges || item.days != days
			item.days = max(item.days, days)
			continue
		}
		reference := order
		if order != "" {
			orders[order] = len(items)
		} else if number := noticeReference(doc.DocumentNumber); number != "" {
			reference = "Chứng từ " + number
		} else if invoice := noticeReference(doc.InvoiceNumber); invoice != "" {
			reference = "Hóa đơn " + invoice
		} else {
			reference = "Khoản chưa có mã đơn"
		}
		items = append(items, overdueNoticeItem{reference: reference, balance: doc.Balance, days: days})
	}

	if len(items) == 0 {
		const missingDetails = "Chưa có chi tiết đơn quá hạn."
		if utf8.RuneCountInString(missingDetails) <= budget {
			return missingDetails
		}
		return "…"
	}
	details := make([]string, 0, len(items))
	for _, item := range items {
		age := "quá hạn"
		if item.mixedAges {
			age = "quá hạn lâu nhất"
		}
		details = append(details, fmt.Sprintf("%s: %s %s %d ngày", item.reference, item.balance.display(), age, item.days))
	}
	note := ""
	if report.DueDatesEstimated {
		note = "\nSố dư theo từng đơn là ước tính."
	}
	return fitOverdueOrderList(details, note, budget)
}

func noticeReference(value string) string {
	if strings.ContainsRune(value, 0) || strings.Contains(value, "[@") {
		return ""
	}
	return strings.Join(strings.Fields(value), " ")
}

func fitOverdueOrderList(details []string, note string, budget int) string {
	if all := strings.Join(details, "\n") + note; utf8.RuneCountInString(all) <= budget {
		return all
	}
	const omitted = "… còn %d khoản quá hạn."
	// Reserve room for the longest possible omitted count.
	remaining := budget - utf8.RuneCountInString(fmt.Sprintf(omitted, len(details))+note)
	if remaining < 0 {
		return "…"
	}
	var output strings.Builder
	for index, detail := range details {
		length := utf8.RuneCountInString(detail) + 1
		if length > remaining {
			fmt.Fprintf(&output, omitted, len(details)-index)
			output.WriteString(note)
			return output.String()
		}
		output.WriteString(detail)
		output.WriteByte('\n')
		remaining -= length
	}
	return output.String() + note
}
