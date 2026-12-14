package sepay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/jobevents"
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
	// MatchCustomer looks the SePay payment code up among ERP customer codes
	// (mã KH) and names the customer in the notice.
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
			customer := ""
			if cfg.MatchCustomer {
				customer = LookupCustomer(ctx, database(), job.TenantID, tx.Code)
			}
			template := engine.TaskPromptInstructions(job.TenantID, engine.PromptSePayTransferAlert)
			text := RenderNotice(template, cfg, tx, customer, ev.Test)
			return FormatFor(outputType, text)
		},
		Load: LoadEvent,
	}
}

// LookupCustomer names the ERP customer whose code (mã KH) equals the SePay
// payment code. The code comes from SePay's own recognition; nothing is
// parsed out of the transfer memo here.
func LookupCustomer(ctx context.Context, database *gorm.DB, tenantID, code string) string {
	code = strings.TrimSpace(code)
	if code == "" || database == nil {
		return ""
	}
	var c models.CachedCustomer
	if err := database.WithContext(ctx).Select("ma", "ho_va_ten").
		Where("tenant_id = ? AND ma = ?", tenantID, code).Limit(1).Find(&c).Error; err != nil || c.MA == "" {
		return ""
	}
	if name := strings.TrimSpace(c.HO_VA_TEN); name != "" {
		return name + " (" + c.MA + ")"
	}
	return c.MA
}

// TestNotice is the first line of a notice sent with "Gửi thử".
const TestNotice = "🧪 TIN GỬI THỬ, không phải giao dịch thật"

// RenderNotice fills the message template for one transaction.
func RenderNotice(template string, cfg Config, tx models.SePayTransaction, customer string, test bool) string {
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
	vars := map[string]string{
		"chieu":         direction,
		"so_tien":       FormatVND(tx.TransferAmount),
		"tai_khoan":     accountName,
		"ngan_hang":     tx.Gateway,
		"noi_dung":      memo,
		"ma_thanh_toan": tx.Code,
		"khach":         customer,
		"so_du":         FormatVND(tx.Accumulated),
		"gio":           tx.TransactionDate.In(vietnam).Format("15:04 02/01/2006"),
		"ma_tham_chieu": tx.ReferenceCode,
	}
	show := map[string]bool{
		"neu_ma":         tx.Code != "",
		"neu_khach":      customer != "",
		"neu_so_du":      tx.Accumulated > 0,
		"neu_tham_chieu": tx.ReferenceCode != "",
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
