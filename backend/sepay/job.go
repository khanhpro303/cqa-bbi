package sepay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/vietbui/chat-quality-agent/customercode"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/notifications"
	"gorm.io/gorm"
)

// JobType is the jobs.job_type of "Báo tiền chuyển khoản (SePay)".
const JobType = "sepay_transfer_notify"

// Directions.
const (
	DirectionIn  = "in"
	DirectionOut = "out"
)

// Limits of the job form.
const (
	MaxAccounts    = 50
	MaxLabelLength = 80
	MaxMemoRunes   = 300
	// maxListedCustomers bounds the codes listed when a transfer fits several.
	maxListedCustomers = 5
)

// Config is jobs.rules_config of this job type.
type Config struct {
	// Directions to notify: "in" (tiền vào) and/or "out" (tiền ra).
	Directions []string `json:"directions"`
	// Accounts limits the notice to these bank accounts or VAs; empty = all
	// accounts the SePay webhook sends.
	Accounts []Account `json:"accounts"`
	// MinAmount skips smaller transactions (0 = every amount).
	MinAmount int64 `json:"min_amount"`
	// MatchCustomer looks for an ERP customer code (mã KH) in the SePay payment
	// code, else in the transfer memo, and names the customer in the notice.
	MatchCustomer bool `json:"match_customer"`
}

// Account is one bank account number (or VA) and the name staff know it by.
type Account struct {
	Number string `json:"number"`
	Label  string `json:"label,omitempty"`
}

// DefaultConfig notifies money in on every account.
func DefaultConfig() Config { return Config{Directions: []string{DirectionIn}} }

// ParseConfig reads a stored config, tolerating an empty or legacy value.
func ParseConfig(raw string) Config {
	cfg := DefaultConfig()
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "[]" {
		return cfg
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		raw = s
	}
	_ = json.Unmarshal([]byte(raw), &cfg)
	if len(cfg.Directions) == 0 {
		cfg.Directions = []string{DirectionIn}
	}
	return cfg
}

// NormalizeConfig checks a config from the job form.
func NormalizeConfig(raw []byte) (Config, error) {
	var cfg Config
	if len(raw) > 0 && string(raw) != "null" {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			raw = []byte(s)
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return cfg, errors.New("cấu hình tác vụ báo tiền không hợp lệ")
		}
	}
	seenDir := map[string]bool{}
	var dirs []string
	for _, d := range cfg.Directions {
		d = strings.ToLower(strings.TrimSpace(d))
		if (d == DirectionIn || d == DirectionOut) && !seenDir[d] {
			seenDir[d] = true
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 {
		return cfg, errors.New("chọn ít nhất một loại giao dịch cần báo (tiền vào hoặc tiền ra)")
	}
	cfg.Directions = dirs
	if cfg.MinAmount < 0 {
		return cfg, errors.New("số tiền tối thiểu không được âm")
	}
	if len(cfg.Accounts) > MaxAccounts {
		return cfg, fmt.Errorf("tối đa %d tài khoản", MaxAccounts)
	}
	seen := map[string]bool{}
	accounts := make([]Account, 0, len(cfg.Accounts))
	for _, a := range cfg.Accounts {
		number := normalizeAccount(a.Number)
		if number == "" {
			continue
		}
		if len(number) > 50 {
			return cfg, fmt.Errorf("số tài khoản %q quá dài", clipText(a.Number, 20))
		}
		if seen[number] {
			continue
		}
		seen[number] = true
		accounts = append(accounts, Account{Number: number, Label: clipText(a.Label, MaxLabelLength)})
	}
	cfg.Accounts = accounts
	return cfg, nil
}

// JSON encodes the config for jobs.rules_config.
func (c Config) JSON() string {
	b, _ := json.Marshal(c)
	return string(b)
}

// normalizeAccount drops spaces, dots and dashes people type in account numbers.
func normalizeAccount(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsSpace(r) || r == '.' || r == '-' {
			continue
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// account returns the configured account a transaction landed on.
func (c Config) account(tx models.SePayTransaction) (Account, bool) {
	number, sub := normalizeAccount(tx.AccountNumber), normalizeAccount(tx.SubAccount)
	for _, a := range c.Accounts {
		if a.Number == number || (sub != "" && a.Number == sub) {
			return a, true
		}
	}
	return Account{}, false
}

// Accepts reports whether the job wants this transaction.
func (c Config) Accepts(tx models.SePayTransaction) bool {
	wanted := false
	for _, d := range c.Directions {
		if d == tx.TransferType {
			wanted = true
		}
	}
	if !wanted || tx.TransferAmount < c.MinAmount {
		return false
	}
	if len(c.Accounts) > 0 {
		if _, ok := c.account(tx); !ok {
			return false
		}
	}
	return true
}

// Spec registers this job type with the event dispatcher.
func Spec(database func() *gorm.DB) jobevents.Spec {
	return jobevents.Spec{
		JobType:   JobType,
		EventType: EventTransaction,
		Match: func(job models.Job, ev jobevents.Event) bool {
			tx, ok := ev.Data.(models.SePayTransaction)
			return ok && ParseConfig(job.RulesConfig).Accepts(tx)
		},
		Render: func(ctx context.Context, job models.Job, ev jobevents.Event, outputType string) jobevents.Message {
			tx, _ := ev.Data.(models.SePayTransaction)
			cfg := ParseConfig(job.RulesConfig)
			var customers []string
			if cfg.MatchCustomer && !ev.Test { // the sample memo is not a customer's
				customers = customerLabels(lookupCustomers(ctx, database(), job.TenantID, tx))
			}
			template := engine.TaskPromptInstructions(job.TenantID, engine.PromptSePayTransferAlert)
			// Only a Zalo reply is read back (CaptureStaffReply).
			canReply := outputType == "zalo" && !ev.Test
			text := RenderNotice(template, cfg, tx, customers, canReply, ev.Test)
			return FormatFor(outputType, text)
		},
		Sent: func(ctx context.Context, job models.Job, ev jobevents.Event, output notifications.OutputConfig, msg jobevents.Message, receipt jobevents.Receipt) {
			tx, ok := ev.Data.(models.SePayTransaction)
			if !ok || output.Type != "zalo" {
				return
			}
			var about messageAbout
			if ParseConfig(job.RulesConfig).MatchCustomer {
				template := engine.TaskPromptInstructions(job.TenantID, engine.PromptSePayTransferAlert)
				about.Shown = shownCustomers(template, msg.Body, lookupCustomers(ctx, database(), job.TenantID, tx))
			}
			trackMessage(ctx, database(), models.SePayNoticeMessage{
				TenantID: tx.TenantID, TransactionID: tx.ID, Kind: models.SePayMessageNotice, About: about.json(),
			}, output, receipt)
		},
		Load: LoadEvent,
	}
}

// lookupCustomers finds every ERP customer whose code (mã KH) the transfer
// carries: in the payment code SePay recognized, else written in the memo.
// SePay only recognizes prefixes of 2 to 5 letters, so codes such as S052 reach
// us in the memo alone. A root code selects all its labelled variants (S052 and
// "S052 - Đen Helmets ký gửi"); more than one result means staff must confirm.
// Matching runs in memory: the memo never becomes part of a query.
func lookupCustomers(ctx context.Context, database *gorm.DB, tenantID string, tx models.SePayTransaction) []models.CachedCustomer {
	if database == nil || strings.TrimSpace(tx.Code+tx.Content) == "" {
		return nil
	}
	rows, err := loadCustomers(ctx, database, tenantID)
	if err != nil {
		log.Printf("[sepay] tenant %s: customer lookup failed: %v", tenantID, err)
		return nil
	}
	return matchCustomers(rows, tx)
}

// loadCustomers reads the code and name of every ERP customer.
func loadCustomers(ctx context.Context, database *gorm.DB, tenantID string) ([]models.CachedCustomer, error) {
	var rows []models.CachedCustomer
	err := database.WithContext(ctx).Select("ma", "ho_va_ten").
		Where("tenant_id = ? AND ma <> ''", tenantID).Order("ma").Find(&rows).Error
	return rows, err
}

func matchCustomers(rows []models.CachedCustomer, tx models.SePayTransaction) []models.CachedCustomer {
	codes := make([]string, len(rows))
	for i, c := range rows {
		codes[i] = c.MA
	}
	found := customercode.MatchText(tx.Code, codes)
	if code := strings.TrimSpace(tx.Code); code != "" && len(found) == 0 {
		for i, c := range codes {
			if strings.EqualFold(strings.TrimSpace(c), code) {
				found = append(found, i)
			}
		}
	}
	if len(found) == 0 {
		found = customercode.MatchText(tx.Content, codes)
	}
	return pickCustomers(rows, found)
}

// pickCustomers returns the rows at indexes, one per code.
func pickCustomers(rows []models.CachedCustomer, indexes []int) []models.CachedCustomer {
	var out []models.CachedCustomer
	seen := map[string]bool{}
	for _, i := range indexes {
		if key := strings.TrimSpace(rows[i].MA); !seen[key] {
			seen[key] = true
			out = append(out, rows[i])
		}
	}
	return out
}

func customerLabels(rows []models.CachedCustomer) []string {
	var out []string
	for _, c := range rows {
		out = append(out, customerLabel(c.MA, c.HO_VA_TEN))
	}
	return out
}

// customerLabel is "Name (code)", or the code alone when it already spells
// the name out ("S052 - Đen Helmets").
func customerLabel(code, name string) string {
	code, name = strings.TrimSpace(code), strings.TrimSpace(name)
	if name == "" || strings.Contains(" "+customercode.Fold(code)+" ", " "+customercode.Fold(name)+" ") {
		return code
	}
	return name + " (" + code + ")"
}

// joinCustomers lists the possible customers of one transfer on one line.
func joinCustomers(customers []string) string {
	if len(customers) <= maxListedCustomers {
		return strings.Join(customers, "; ")
	}
	return fmt.Sprintf("%s và %d mã khác", strings.Join(customers[:maxListedCustomers], "; "), len(customers)-maxListedCustomers)
}

// TestNotice is the first line of a notice sent with "Gửi thử".
const TestNotice = "🧪 TIN GỬI THỬ, không phải giao dịch thật"

// RenderNotice fills the message template for one transaction. With several
// possible customers none is chosen: the notice lists them for staff to confirm.
// canReply says that a reply to this message is read (CaptureStaffReply).
func RenderNotice(template string, cfg Config, tx models.SePayTransaction, customers []string, canReply, test bool) string {
	direction := "Tiền vào"
	if tx.TransferType == DirectionOut {
		direction = "Tiền ra"
	}
	accountName := strings.TrimSpace(tx.Gateway + " " + MaskAccount(tx.AccountNumber))
	if a, ok := cfg.account(tx); ok && a.Label != "" {
		accountName = a.Label + " (" + MaskAccount(a.Number) + ")"
	}
	memo := clipText(strings.Join(strings.Fields(tx.Content), " "), MaxMemoRunes)
	if memo == "" {
		memo = "(trống)"
	}
	customer, candidates := "", ""
	switch {
	case len(customers) == 1:
		customer = customers[0]
	case len(customers) > 1:
		candidates = joinCustomers(customers)
		// A template saved before {cac_khach} existed still has to say it.
		if !strings.Contains(template, "{cac_khach}") {
			customer = "cần xác nhận, trùng nhiều mã: " + candidates
		}
	}
	vars := map[string]string{
		"chieu":         direction,
		"so_tien":       FormatVND(tx.TransferAmount),
		"tai_khoan":     accountName,
		"ngan_hang":     tx.Gateway,
		"noi_dung":      memo,
		"ma_thanh_toan": tx.Code,
		"khach":         customer,
		"cac_khach":     candidates,
		"so_du":         FormatVND(tx.Accumulated),
		"gio":           tx.TransactionDate.In(vietnam).Format("15:04 02/01/2006"),
		"ma_tham_chieu": tx.ReferenceCode,
	}
	show := map[string]bool{
		"neu_ma":          tx.Code != "",
		"neu_khach":       customer != "",
		"neu_nhieu_khach": candidates != "",
		"neu_so_du":       tx.Accumulated > 0,
		"neu_tham_chieu":  tx.ReferenceCode != "",
		"neu_tra_loi":     canReply,
	}
	text := strings.TrimSpace(engine.FillMessageTemplate(template, vars, show))
	if test {
		text = TestNotice + "\n" + text
	}
	return text
}

// FormatFor adapts the plain notice to an output: Zalo takes plain text,
// Telegram HTML, email HTML with line breaks. Transfer memos are typed by
// whoever sends money, so they are escaped for the HTML outputs.
func FormatFor(outputType, text string) jobevents.Message {
	firstLine := text
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		firstLine = text[:i]
	}
	switch outputType {
	case "telegram":
		return jobevents.Message{Body: html.EscapeString(text)}
	case "email":
		return jobevents.Message{
			Subject: clipText(firstLine, 150),
			Body:    strings.ReplaceAll(html.EscapeString(text), "\n", "<br>"),
		}
	default:
		return jobevents.Message{Body: text}
	}
}

// FormatVND renders 5000000 as "5.000.000đ".
func FormatVND(amount int64) string {
	negative := amount < 0
	if negative {
		amount = -amount
	}
	digits := strconv.FormatInt(amount, 10)
	var b strings.Builder
	if negative {
		b.WriteByte('-')
	}
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	b.WriteString("đ")
	return b.String()
}

// SampleTransaction is the made-up transaction of "Gửi thử".
func SampleTransaction(tenantID string, cfg Config, now time.Time) models.SePayTransaction {
	tx := models.SePayTransaction{
		TenantID:        tenantID,
		Gateway:         "Vietcombank",
		TransactionDate: now.UTC(),
		AccountNumber:   "0000000000",
		Content:         "KH0001 thanh toan don hang",
		TransferType:    DirectionIn,
		TransferAmount:  1000000,
		ReferenceCode:   "FT00000000000",
	}
	if len(cfg.Accounts) > 0 {
		tx.AccountNumber = cfg.Accounts[0].Number
	}
	if len(cfg.Directions) == 1 && cfg.Directions[0] == DirectionOut {
		tx.TransferType = DirectionOut
		tx.Content = "Thanh toan nha cung cap"
	}
	if tx.TransferAmount < cfg.MinAmount {
		tx.TransferAmount = cfg.MinAmount
	}
	return tx
}
