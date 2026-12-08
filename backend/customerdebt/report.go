package customerdebt

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

const dateLayout = "2006-01-02"

type Config struct {
	StartDate                string `json:"start_date"`
	Branch                   string `json:"branch"`
	Currency                 string `json:"currency"`
	Account                  string `json:"account"`
	IncludeDependentBranches *bool  `json:"include_dependent_branches,omitempty"`
	ReminderTemplate         string `json:"reminder_template"`
	OverdueReminderTemplate  string `json:"overdue_reminder_template"`
	UpcomingReminderTemplate string `json:"upcoming_reminder_template"`
	// UpcomingDays is the "sắp đến hạn" window in days (default 7).
	UpcomingDays int `json:"upcoming_days,omitempty"`
}

// DefaultUpcomingDays is the "sắp đến hạn" window when none is configured.
const DefaultUpcomingDays = 7

// MaxUpcomingDays bounds the configurable "sắp đến hạn" window.
const MaxUpcomingDays = 90

func (cfg Config) Validate() error {
	if day, err := time.Parse(dateLayout, strings.TrimSpace(cfg.StartDate)); err != nil || day.Year() < 1 {
		return errors.New("Ngày bắt đầu công nợ phải theo dạng YYYY-MM-DD.")
	}
	if len(cfg.Branch) > 256 || len(cfg.Account) > 128 {
		return errors.New("Tên chi nhánh hoặc tài khoản kế toán quá dài.")
	}
	currency := strings.ToUpper(strings.TrimSpace(cfg.Currency))
	if currency != "" && (len(currency) != 3 || strings.IndexFunc(currency, func(r rune) bool { return r < 'A' || r > 'Z' }) >= 0) {
		return errors.New("Loại tiền phải là mã ba chữ cái, ví dụ VND.")
	}
	if cfg.UpcomingDays < 0 || cfg.UpcomingDays > MaxUpcomingDays {
		return errors.New("Số ngày báo trước hạn phải từ 1 đến 90.")
	}
	for _, template := range []string{cfg.ReminderTemplate, cfg.OverdueReminderTemplate, cfg.UpcomingReminderTemplate} {
		if err := validateTemplate(template); err != nil {
			return err
		}
	}
	return nil
}

// Totals tracks remaining positive balances. Credits are the absolute value of
// negative lines and do not reduce any document-level due or aging amount.
type Totals struct {
	TotalOutstanding Amount `json:"total_outstanding"`
	DueAmount        Amount `json:"due_amount"`
	OverdueAmount    Amount `json:"overdue_amount"`
	DueTodayAmount   Amount `json:"due_today_amount"`
	DueSoonAmount    Amount `json:"due_soon_amount"`
	FutureAmount     Amount `json:"future_amount"`
	UnknownDueAmount Amount `json:"unknown_due_amount"`
	CreditAmount     Amount `json:"credit_amount"`
	OpenItems        int    `json:"open_items"`
	OverdueItems     int    `json:"overdue_items"`
	Overdue1To30     Amount `json:"overdue_1_30"`
	Overdue31To60    Amount `json:"overdue_31_60"`
	Overdue61To90    Amount `json:"overdue_61_90"`
	OverdueOver90    Amount `json:"overdue_over_90"`
}

type Report struct {
	AsOf      string `json:"as_of"`
	StartDate string `json:"start_date"`
	Branch    string `json:"branch"`
	Currency  string `json:"currency"`
	// UpcomingDays is the window used for DueSoonAmount.
	UpcomingDays int `json:"upcoming_days"`
	// DueDatesEstimated is true when Cloudify gave only closing balances and
	// the due split was rebuilt from sales documents, newest first.
	DueDatesEstimated bool       `json:"due_dates_estimated,omitempty"`
	Totals            Totals     `json:"totals"`
	Customers         []Customer `json:"customers"`
}

type Customer struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	Totals        Totals `json:"totals"`
	OldestDueDate string `json:"oldest_due_date,omitempty"`
	// ClosingBalance is the net balance at AsOf (debts minus credits).
	ClosingBalance Amount `json:"closing_balance"`
	// NextDueDate is the nearest due date after AsOf with an open balance.
	NextDueDate      string      `json:"next_due_date,omitempty"`
	NextDueAmount    Amount      `json:"next_due_amount"`
	DaysUntilNextDue int         `json:"days_until_next_due,omitempty"`
	UpcomingDues     []DueAmount `json:"upcoming_dues,omitempty"`
	MaxOverdueDays   int         `json:"max_overdue_days,omitempty"`
	Documents        []Document  `json:"documents,omitempty"`
}

type Document struct {
	DocumentNumber string  `json:"document_number"`
	InvoiceNumber  string  `json:"invoice_number"`
	OrderNumber    string  `json:"order_number"`
	DocumentDate   string  `json:"document_date"`
	DueDate        string  `json:"due_date"`
	Debt           *Amount `json:"debt,omitempty"`
	Paid           *Amount `json:"paid,omitempty"`
	Balance        Amount  `json:"balance"`
	Status         string  `json:"status"`
}

func (r Report) Customer(code string) (Customer, bool) {
	code = strings.TrimSpace(code)
	for _, customer := range r.Customers {
		if code != "" && strings.EqualFold(customer.Code, code) {
			return customer, true
		}
	}
	return Customer{}, false
}

type cloudifyDocument struct {
	Code           cloudifyText    `json:"MA_KHACH_HANG"`
	Name           cloudifyText    `json:"TEN_KHACH_HANG"`
	DocumentNumber cloudifyText    `json:"SO_CHUNG_TU"`
	InvoiceNumber  cloudifyText    `json:"SO_HOA_DON"`
	OrderNumber    cloudifyText    `json:"SO_DON_HANG"`
	DocumentDate   json.RawMessage `json:"NGAY_CHUNG_TU"`
	DueDate        json.RawMessage `json:"HAN_TT"`
	Debt           *Amount         `json:"TIEN_NO"`
	Paid           *Amount         `json:"TIEN_THANH_TOAN"`
	Balance        *Amount         `json:"SO_DU"`
}

// Fetch reads the tenant's document-level balances from StartDate through asOf.
// A nil customerCodes slice is reserved for the authorized portfolio job.
// JobType is the job that holds the tenant's receivables source settings.
const JobType = "customer_debt_report"

// LoadJobConfig reads the source settings of the tenant's debt report job.
func LoadJobConfig(ctx context.Context, database *gorm.DB, tenantID string) (Config, error) {
	var job models.Job
	err := database.WithContext(ctx).Select("rules_config").Where("tenant_id = ? AND job_type = ?", tenantID, JobType).Take(&job).Error
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal([]byte(job.RulesConfig), &cfg); err != nil {
		return cfg, errors.New("Cấu hình báo cáo công nợ không hợp lệ.")
	}
	return cfg, cfg.Validate()
}

func Fetch(ctx context.Context, database *gorm.DB, tenantID, encryptionKey string, cfg Config, customerCodes []string, asOf time.Time) (Report, error) {
	if err := cfg.Validate(); err != nil {
		return Report{}, err
	}
	end := pkg.ToVN(asOf).Format(dateLayout)
	start := strings.TrimSpace(cfg.StartDate)
	if asOf.IsZero() || start > end {
		return Report{}, errors.New("Ngày bắt đầu công nợ phải trước hoặc bằng ngày chốt.")
	}
	codes, err := requestedCodes(customerCodes)
	if err != nil {
		return Report{}, err
	}
	client, branch, err := loadSource(ctx, database, tenantID, encryptionKey, cfg.Branch)
	if err != nil {
		return Report{}, err
	}
	return fetchFrom(ctx, client, branch, cfg, codes, start, end)
}

func fetchFrom(ctx context.Context, client ledgerSource, branch string, cfg Config, codes []string, start, end string) (Report, error) {
	currency := strings.ToUpper(strings.TrimSpace(cfg.Currency))
	if currency == "" {
		currency = "VND"
	}
	request := pkg.CloudifyCustomerDebtRequest{
		Branch: branch, StartDate: start, EndDate: end, Currency: currency,
		IncludeDependentBranches: cfg.IncludeDependentBranches == nil || *cfg.IncludeDependentBranches,
		CustomerCodes:            strings.Join(codes, ","), Account: strings.TrimSpace(cfg.Account),
	}
	rows, err := client.FetchCustomerDebtReport(ctx, request)
	if err != nil {
		return Report{}, err
	}
	report := Report{AsOf: end, StartDate: start, Branch: branch, Currency: currency, UpcomingDays: cfg.UpcomingDays}
	if report.UpcomingDays <= 0 {
		report.UpcomingDays = DefaultUpcomingDays
	}
	if isBalanceLedger(rows) {
		return summarizeBalances(ctx, client, report, rows, codes, strings.TrimSpace(cfg.Account))
	}
	return summarize(report, rows, codes)
}

func loadSource(ctx context.Context, database *gorm.DB, tenantID, encryptionKey, branch string) (*pkg.CloudifyClient, string, error) {
	if database == nil || strings.TrimSpace(tenantID) == "" {
		return nil, "", errors.New("missing receivables tenant")
	}
	keys := []string{"erp_api_url", "erp_api_db", "erp_api_username", "erp_api_password", "erp_branch_name"}
	var rows []models.AppSetting
	if err := database.WithContext(ctx).Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&rows).Error; err != nil {
		return nil, "", fmt.Errorf("load tenant receivables settings: %w", err)
	}
	values := make(map[string]models.AppSetting, len(rows))
	for _, row := range rows {
		values[row.SettingKey] = row
	}
	client := &pkg.CloudifyClient{
		BaseURL: strings.TrimSpace(values["erp_api_url"].ValuePlain),
		DB:      strings.TrimSpace(values["erp_api_db"].ValuePlain),
		Login:   strings.TrimSpace(values["erp_api_username"].ValuePlain),
	}
	password := values["erp_api_password"]
	client.Password = password.ValuePlain
	if len(password.ValueEncrypted) > 0 {
		cleartext, err := pkg.Decrypt(password.ValueEncrypted, encryptionKey)
		if err != nil {
			return nil, "", errors.New("cannot decrypt ERP password")
		}
		client.Password = string(cleartext)
	}
	if client.BaseURL == "" || client.Login == "" || client.Password == "" {
		return nil, "", errors.New("Chưa cấu hình thông tin kết nối Cloudify.")
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = strings.TrimSpace(values["erp_branch_name"].ValuePlain)
	}
	if branch == "" {
		return nil, "", errors.New("Chưa cấu hình chi nhánh công nợ trong Tác vụ AI hoặc Cloudify.")
	}
	return client, branch, nil
}

func requestedCodes(input []string) ([]string, error) {
	if input == nil {
		return nil, nil
	}
	if len(input) == 0 {
		return nil, errors.New("missing authorized Cloudify customer codes")
	}
	result := make([]string, 0, len(input))
	for _, code := range input {
		code = strings.TrimSpace(code)
		if code == "" || strings.ContainsAny(code, ",\r\n") {
			return nil, errors.New("invalid Cloudify customer code")
		}
		if !containsCode(result, code) {
			result = append(result, code)
		}
	}
	return result, nil
}

func containsCode(codes []string, code string) bool {
	return slices.ContainsFunc(codes, func(allowed string) bool { return strings.EqualFold(allowed, code) })
}

func summarize(report Report, rows []json.RawMessage, scopedCodes []string) (Report, error) {
	asOf, err := time.Parse(dateLayout, report.AsOf)
	if err != nil {
		return Report{}, err
	}
	customers := make(map[string]*Customer)
	for _, raw := range rows {
		var row cloudifyDocument
		if err := json.Unmarshal(raw, &row); err != nil || row.Balance == nil {
			return Report{}, errors.New("Cloudify không trả đủ số dư theo chứng từ. Kiểm tra API báo cáo công nợ mới.")
		}
		code := strings.TrimSpace(string(row.Code))
		if code == "" {
			return Report{}, errors.New("Cloudify trả chứng từ thiếu mã khách hàng.")
		}
		if scopedCodes != nil && !containsCode(scopedCodes, code) {
			// Do not treat a report that ignored DS_KHACH_HANG as a valid lookup,
			// even when it happens to include some authorized rows.
			return Report{}, errors.New("Cloudify trả dữ liệu ngoài phạm vi khách hàng đã yêu cầu.")
		}
		key := strings.ToLower(code)
		customer := customers[key]
		if customer == nil {
			customer = &Customer{Code: code}
			customers[key] = customer
		}
		if customer.Name == "" {
			customer.Name = strings.TrimSpace(string(row.Name))
		}
		document := Document{
			DocumentNumber: string(row.DocumentNumber), InvoiceNumber: string(row.InvoiceNumber), OrderNumber: string(row.OrderNumber),
			DocumentDate: cloudifyDate(row.DocumentDate), DueDate: cloudifyDate(row.DueDate), Debt: row.Debt, Paid: row.Paid,
			Balance: *row.Balance,
		}
		if err := report.addDocument(customer, document, asOf); err != nil {
			return Report{}, err
		}
	}
	return report.finish(customers, scopedCodes), nil
}

// Stable document ordering keeps the reviewed report reproducible if Cloudify
// returns the same ledger rows in a different order.
func compareDocuments(a, b Document) int {
	return cmp.Or(
		cmp.Compare(a.DueDate, b.DueDate),
		cmp.Compare(a.DocumentNumber, b.DocumentNumber),
		cmp.Compare(a.InvoiceNumber, b.InvoiceNumber),
		cmp.Compare(a.OrderNumber, b.OrderNumber),
		cmp.Compare(a.DocumentDate, b.DocumentDate),
		cmp.Compare(a.Balance, b.Balance),
		compareOptionalAmount(a.Debt, b.Debt),
		compareOptionalAmount(a.Paid, b.Paid),
	)
}

func compareOptionalAmount(a, b *Amount) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	default:
		return cmp.Compare(*a, *b)
	}
}

type cloudifyText string

func (text *cloudifyText) UnmarshalJSON(data []byte) error {
	if string(data) == "null" || string(data) == "false" {
		*text = ""
		return nil
	}
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*text = cloudifyText(value)
	return nil
}

func cloudifyDate(raw json.RawMessage) string {
	var date string
	if json.Unmarshal(raw, &date) != nil {
		return ""
	}
	date = strings.TrimSpace(date)
	if _, err := time.Parse(dateLayout, date); err == nil {
		return date
	}
	if value, err := time.Parse(time.RFC3339, date); err == nil {
		return pkg.ToVN(value).Format(dateLayout)
	}
	return ""
}

func classify(asOf time.Time, due string, balance Amount) (string, int) {
	switch {
	case balance < 0:
		return "credit", 0
	case due == "":
		return "unknown_due", 0
	}
	dueDate, _ := time.Parse(dateLayout, due)
	// Unix seconds keep distant but valid accounting dates out of the
	// time.Duration saturation range.
	days := int((asOf.Unix() - dueDate.Unix()) / (24 * 60 * 60))
	switch {
	case days > 0:
		return "overdue", days
	case days == 0:
		return "due_today", 0
	default:
		return "future", days
	}
}

func (totals *Totals) add(balance Amount, status string, days, upcomingWindow int) error {
	if status == "credit" {
		if totals.CreditAmount > maxAmount+balance {
			return errAmountRange
		}
		totals.CreditAmount -= balance
		return nil
	}
	if totals.TotalOutstanding > maxAmount-balance {
		return errAmountRange
	}
	totals.TotalOutstanding += balance
	totals.OpenItems++
	switch status {
	case "overdue":
		totals.DueAmount += balance
		totals.OverdueAmount += balance
		totals.OverdueItems++
		switch {
		case days <= 30:
			totals.Overdue1To30 += balance
		case days <= 60:
			totals.Overdue31To60 += balance
		case days <= 90:
			totals.Overdue61To90 += balance
		default:
			totals.OverdueOver90 += balance
		}
	case "due_today":
		totals.DueAmount += balance
		totals.DueTodayAmount += balance
	case "future":
		totals.FutureAmount += balance
		if days >= -upcomingWindow {
			totals.DueSoonAmount += balance
		}
	case "unknown_due":
		totals.UnknownDueAmount += balance
	}
	return nil
}
