package customerdebt

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var reminderVariables = []string{
	"customer_name", "customer_code", "as_of", "total_outstanding",
	"due_amount", "overdue_amount", "due_today_amount", "due_soon_amount", "oldest_due_date", "credit_amount", "currency",
}

var reminderPlaceholder = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

const (
	defaultCreditReminder   = " Bảng có ghi nhận {{credit_amount}} {{currency}} số dư âm riêng để anh/chị đối chiếu."
	defaultDueReminder      = "Chào anh/chị {{customer_name}}, đến ngày {{as_of}}, có {{due_today_amount}} {{currency}} công nợ đến hạn hôm nay. Em gửi kèm bảng công nợ để anh/chị đối chiếu và giúp em xác nhận thời gian thanh toán. Em cảm ơn anh/chị."
	defaultOverdueReminder  = "Chào anh/chị {{customer_name}}, tính đến ngày {{as_of}}, số tiền đã đến hạn là {{due_amount}} {{currency}}, trong đó có {{overdue_amount}} {{currency}} quá hạn. Em gửi kèm bảng công nợ để anh/chị đối chiếu và giúp em xác nhận thời gian thanh toán. Em cảm ơn anh/chị."
	defaultUpcomingReminder = "Chào anh/chị {{customer_name}}, theo bảng công nợ ngày {{as_of}}, có {{due_soon_amount}} {{currency}} sẽ đến hạn trong 7 ngày tới. Em gửi kèm bảng công nợ để anh/chị đối chiếu và thuận tiện sắp xếp thanh toán. Em cảm ơn anh/chị."
)

func validateTemplate(template string) error {
	if strings.ContainsRune(template, 0) || utf8.RuneCountInString(template) > 2000 {
		return errors.New("Mỗi mẫu nhắc công nợ được tối đa 2.000 ký tự.")
	}
	for _, match := range reminderPlaceholder.FindAllStringSubmatch(template, -1) {
		if !slices.Contains(reminderVariables, match[1]) {
			return fmt.Errorf("Biến mẫu nhắc công nợ không được hỗ trợ: %s", match[0])
		}
	}
	withoutPlaceholders := reminderPlaceholder.ReplaceAllString(template, "")
	if strings.Contains(withoutPlaceholders, "{{") || strings.Contains(withoutPlaceholders, "}}") {
		return errors.New("Biến mẫu nhắc công nợ không hợp lệ.")
	}
	return nil
}

// TemplateFor selects language for the most urgent receivable in the report.
func (cfg Config) TemplateFor(customer Customer) string {
	if customer.Totals.OverdueAmount > 0 && strings.TrimSpace(cfg.OverdueReminderTemplate) != "" {
		return cfg.OverdueReminderTemplate
	}
	if customer.Totals.DueAmount == 0 && customer.Totals.DueSoonAmount > 0 && strings.TrimSpace(cfg.UpcomingReminderTemplate) != "" {
		return cfg.UpcomingReminderTemplate
	}
	return cfg.ReminderTemplate
}

// Reminder fills a plain-text template from one customer in this report.
func Reminder(report Report, customer Customer, template string) (string, error) {
	customer, found := report.Customer(customer.Code)
	if !found {
		return "", errors.New("Không tìm thấy khách hàng trong báo cáo công nợ.")
	}
	totals := customer.Totals
	if totals.DueAmount == 0 && totals.DueSoonAmount == 0 {
		return "", errors.New("Khách hàng chưa có chứng từ đến hạn hoặc sắp đến hạn trong 7 ngày.")
	}
	template = strings.TrimSpace(template)
	if template == "" {
		switch {
		case totals.OverdueAmount > 0:
			template = defaultOverdueReminder
		case totals.DueTodayAmount > 0:
			template = defaultDueReminder
		default:
			template = defaultUpcomingReminder
		}
		if totals.CreditAmount > 0 {
			template += defaultCreditReminder
		}
	}
	if err := validateTemplate(template); err != nil {
		return "", err
	}
	name := customer.Name
	if strings.TrimSpace(name) == "" {
		name = customer.Code
	}
	values := map[string]string{
		"customer_name": name, "customer_code": customer.Code, "as_of": displayDate(report.AsOf),
		"currency": report.Currency, "total_outstanding": totals.TotalOutstanding.display(),
		"due_amount": totals.DueAmount.display(), "overdue_amount": totals.OverdueAmount.display(),
		"due_today_amount": totals.DueTodayAmount.display(), "due_soon_amount": totals.DueSoonAmount.display(),
		"oldest_due_date": displayDate(customer.OldestDueDate), "credit_amount": totals.CreditAmount.display(),
	}
	message := reminderPlaceholder.ReplaceAllStringFunc(template, func(placeholder string) string {
		key := reminderPlaceholder.FindStringSubmatch(placeholder)[1]
		return values[key]
	})
	if strings.ContainsRune(message, 0) || utf8.RuneCountInString(message) > 2000 {
		return "", errors.New("Tin nhắn sau khi điền số liệu không hợp lệ hoặc vượt 2.000 ký tự.")
	}
	return message, nil
}

func displayDate(value string) string {
	if len(value) != len(dateLayout) {
		return ""
	}
	return value[8:10] + "/" + value[5:7] + "/" + value[:4]
}
