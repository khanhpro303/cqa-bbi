package customerdebt

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var reminderVariables = []string{
	"customer_name", "customer_code", "as_of", "total_outstanding",
	"due_amount", "overdue_amount", "due_today_amount", "due_soon_amount", "oldest_due_date", "credit_amount", "currency",
	"closing_balance", "next_due_date", "next_due_amount", "days_until_due", "overdue_days", "upcoming_days",
}

const (
	overdueOrdersVariable = "overdue_orders"
	maxReminderRunes      = 2000
	// Cap the generated list so a normal detailed notice fits one OA text.
	maxDetailedNoticeRunes = 1800
)

// Notice kinds used by scheduled debt notices (CRM campaign "Nhắc công nợ").
const (
	NoticeUpcoming = "upcoming"
	NoticeDue      = "due"
	NoticeOverdue  = "overdue"
)

// ReminderVariables lists the placeholders a reminder template may use.
func ReminderVariables() []string { return slices.Clone(reminderVariables) }

// NoticeVariables includes the additional placeholder available in CRM campaigns.
func NoticeVariables() []string { return append(ReminderVariables(), overdueOrdersVariable) }

// ValidateTemplate checks one reminder template.
func ValidateTemplate(template string) error { return validateTemplate(template) }

// ValidateNoticeTemplate checks a CRM campaign's reminder template.
func ValidateNoticeTemplate(template string) error {
	return validateTemplate(template, overdueOrdersVariable)
}

// NoticeTemplate is the built-in text of a scheduled notice kind, used when
// the campaign left its template empty. Notices are text only, so unlike the
// manual reminder they do not mention an attached statement.
func NoticeTemplate(kind string) string {
	switch kind {
	case NoticeOverdue:
		return defaultOverdueNotice
	case NoticeDue:
		return defaultDueNotice
	default:
		return defaultUpcomingReminder
	}
}

const (
	defaultDueNotice     = "Chào anh/chị {{customer_name}}, hôm nay ({{as_of}}) có {{due_today_amount}} {{currency}} công nợ đến hạn thanh toán. Tổng công nợ hiện tại là {{closing_balance}} {{currency}}. Anh/chị giúp em xác nhận thời gian thanh toán nhé. Em cảm ơn anh/chị."
	defaultOverdueNotice = "Chào anh/chị {{customer_name}}, tính đến ngày {{as_of}}, anh/chị có {{overdue_amount}} {{currency}} công nợ đã quá hạn (lâu nhất {{overdue_days}} ngày, từ ngày {{oldest_due_date}}). Tổng công nợ hiện tại là {{closing_balance}} {{currency}}. Anh/chị giúp em xác nhận thời gian thanh toán nhé. Em cảm ơn anh/chị."
)

// DetailedOverdueNotice is an optional CRM campaign template.
const DetailedOverdueNotice = `QUÁ HẠN THANH TOÁN
Em chào anh/chị {{customer_name}}!
Tổng công nợ cho đến {{as_of}} là {{closing_balance}} {{currency}}. Các đơn hàng quá hạn thanh toán gồm:
{{overdue_orders}}
Tổng công nợ quá hạn cần thanh toán ngay là {{overdue_amount}}
Anh/chị {{customer_name}} vui lòng hoàn tất thanh toán trong hôm nay để tránh gián đoạn dịch vụ/đơn hàng. Nếu đã thanh toán, xin phép bỏ qua tin nhắn này.`

var reminderPlaceholder = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

const (
	defaultCreditReminder   = " Bảng có ghi nhận {{credit_amount}} {{currency}} số dư âm riêng để anh/chị đối chiếu."
	defaultDueReminder      = "Chào anh/chị {{customer_name}}, đến ngày {{as_of}}, có {{due_today_amount}} {{currency}} công nợ đến hạn hôm nay. Em gửi kèm bảng công nợ để anh/chị đối chiếu và giúp em xác nhận thời gian thanh toán. Em cảm ơn anh/chị."
	defaultOverdueReminder  = "Chào anh/chị {{customer_name}}, tính đến ngày {{as_of}}, số tiền đã đến hạn là {{due_amount}} {{currency}}, trong đó có {{overdue_amount}} {{currency}} quá hạn. Em gửi kèm bảng công nợ để anh/chị đối chiếu và giúp em xác nhận thời gian thanh toán. Em cảm ơn anh/chị."
	defaultUpcomingReminder = "Chào anh/chị {{customer_name}}, theo công nợ ngày {{as_of}}, khoản {{next_due_amount}} {{currency}} sẽ đến hạn ngày {{next_due_date}} (còn {{days_until_due}} ngày). Em báo trước để anh/chị thuận tiện sắp xếp thanh toán. Em cảm ơn anh/chị."
)

func validateTemplate(template string, extraVariables ...string) error {
	if strings.ContainsRune(template, 0) || utf8.RuneCountInString(template) > maxReminderRunes {
		return errors.New("Mỗi mẫu nhắc công nợ được tối đa 2.000 ký tự.")
	}
	for _, match := range reminderPlaceholder.FindAllStringSubmatch(template, -1) {
		if !slices.Contains(reminderVariables, match[1]) && !slices.Contains(extraVariables, match[1]) {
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
		return "", errors.New("Khách hàng chưa có chứng từ đến hạn hoặc sắp đến hạn.")
	}
	return render(report, customer, template)
}

// Render fills a CRM notice template from one customer in this report without checking
// whether a reminder is due. An empty template uses the default for the
// customer's most urgent amount.
func Render(report Report, customer Customer, template string) (string, error) {
	customer, found := report.Customer(customer.Code)
	if !found {
		return "", errors.New("Không tìm thấy khách hàng trong báo cáo công nợ.")
	}
	return render(report, customer, template, overdueOrdersVariable)
}

func render(report Report, customer Customer, template string, extraVariables ...string) (string, error) {
	totals := customer.Totals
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
	if err := validateTemplate(template, extraVariables...); err != nil {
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
		"closing_balance": customer.ClosingBalance.display(), "next_due_date": displayDate(customer.NextDueDate),
		"next_due_amount": customer.NextDueAmount.display(), "days_until_due": strconv.Itoa(customer.DaysUntilNextDue),
		"overdue_days": strconv.Itoa(customer.MaxOverdueDays), "upcoming_days": strconv.Itoa(report.upcomingWindow()),
	}
	fillTemplate := func() (string, int) {
		uses := 0
		message := reminderPlaceholder.ReplaceAllStringFunc(template, func(placeholder string) string {
			key := reminderPlaceholder.FindStringSubmatch(placeholder)[1]
			if key == overdueOrdersVariable {
				uses++
			}
			return values[key]
		})
		return message, uses
	}
	message, overdueOrdersUses := fillTemplate()
	if overdueOrdersUses > 0 {
		budget := (maxDetailedNoticeRunes - utf8.RuneCountInString(message)) / overdueOrdersUses
		values[overdueOrdersVariable] = overdueOrderList(report, customer.Documents, budget)
		message, _ = fillTemplate()
	}
	if strings.ContainsRune(message, 0) || utf8.RuneCountInString(message) > maxReminderRunes {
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
