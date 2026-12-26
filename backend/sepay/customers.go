package sepay

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/vietbui/chat-quality-agent/customercode"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Where a confirmed customer came from (SePayTransaction.CustomerSource).
const (
	CustomerFromReply  = "staff_reply" // a staff reply to the bot's notice
	CustomerFromManual = "manual"      // chosen in the transaction journal
)

// ErrUnknownCustomer is returned for a code that is not an ERP customer's.
var ErrUnknownCustomer = errors.New("mã KH không có trong danh sách khách ERP")

// ErrNewerDecision is returned when someone decided later than this choice.
var ErrNewerDecision = errors.New("giao dịch này đã có xác nhận mới hơn")

// ErrNotCustomerWithCode is returned for a choice that names a customer and
// says at once that the money is no customer's.
var ErrNotCustomerWithCode = errors.New("đã chọn khách thì không ghi là không phải tiền khách")

// maxNotCustomerReason is the size of SePayTransaction.NotCustomerReason.
const maxNotCustomerReason = 255

// CustomerChoice is a person's decision on whose money a transaction is. An
// empty Code takes the customer off again, unless NotCustomer says what the
// money is instead.
type CustomerChoice struct {
	Code        string // full ERP code
	NotCustomer string // why it is no customer's money, only without Code
	Source      string
	// By is the person's name; Ref identifies them (staff key or user id).
	By, Ref string
	// MessageID is the Zalo reply the decision was read from.
	MessageID string
	// At is when the person decided: when the reply was sent, or now.
	At time.Time
}

// SetCustomer records who a transaction belongs to and returns the row before
// and after. It is the only writer of the confirmed customer. The last
// decision wins, not the last one read: a reply can be read late, so an older
// choice is refused with ErrNewerDecision. Callers log the change.
func SetCustomer(ctx context.Context, database *gorm.DB, tenantID, transactionID string, choice CustomerChoice) (before, after models.SePayTransaction, err error) {
	code, reason := strings.TrimSpace(choice.Code), clipText(choice.NotCustomer, maxNotCustomerReason)
	if code != "" && reason != "" {
		return before, after, ErrNotCustomerWithCode
	}
	err = database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Omit("raw_payload").
			Where("id = ? AND tenant_id = ?", transactionID, tenantID).Take(&before).Error; err != nil {
			return err
		}
		at := choice.At.UTC().Truncate(time.Millisecond) // as MySQL stores it
		if before.CustomerDecidedAt != nil && at.Before(*before.CustomerDecidedAt) {
			after = before
			return ErrNewerDecision
		}
		after = before
		after.CustomerDecidedAt = &at
		after.CustomerCode, after.CustomerName, after.CustomerSource, after.NotCustomerReason = "", "", "", reason
		after.CustomerConfirmedAt, after.CustomerConfirmedBy, after.CustomerConfirmedRef, after.CustomerMessageID = nil, "", "", ""
		if code != "" {
			customer, err := exactCustomer(tx, tenantID, code)
			if err != nil {
				return err
			}
			after.CustomerCode, after.CustomerName = strings.TrimSpace(customer.MA), clipText(customer.HO_VA_TEN, 255)
		}
		if code != "" || reason != "" {
			after.CustomerSource, after.CustomerConfirmedAt = choice.Source, &at
			after.CustomerConfirmedBy, after.CustomerConfirmedRef = clipText(choice.By, 255), choice.Ref
			after.CustomerMessageID = choice.MessageID
		}
		return tx.Model(&models.SePayTransaction{}).Where("id = ?", before.ID).Updates(map[string]any{
			"customer_code": after.CustomerCode, "customer_name": after.CustomerName, "customer_source": after.CustomerSource,
			"customer_confirmed_at": after.CustomerConfirmedAt, "customer_confirmed_by": after.CustomerConfirmedBy,
			"customer_confirmed_ref": after.CustomerConfirmedRef, "customer_message_id": after.CustomerMessageID,
			"customer_decided_at": after.CustomerDecidedAt, "not_customer_reason": after.NotCustomerReason,
		}).Error
	})
	return before, after, err
}

// exactCustomer reads the ERP customer of a full code. MySQL compares without
// accents, so "S100 - Hà" also finds "S100 - Hạ": the exact text decides.
func exactCustomer(query *gorm.DB, tenantID, code string) (models.CachedCustomer, error) {
	var rows []models.CachedCustomer
	if err := query.Select("ma", "ho_va_ten").Where("tenant_id = ? AND ma = ?", tenantID, code).Find(&rows).Error; err != nil {
		return models.CachedCustomer{}, err
	}
	for _, row := range rows {
		if strings.TrimSpace(row.MA) == code {
			return row, nil
		}
	}
	return models.CachedCustomer{}, ErrUnknownCustomer
}

// CustomerChange describes a SetCustomer for the activity log.
func CustomerChange(before, after models.SePayTransaction) string {
	name := func(tx models.SePayTransaction) string {
		return customerText(tx, "chưa có")
	}
	return "Khách của giao dịch " + FormatVND(after.TransferAmount) + ": " + name(before) + " → " + name(after)
}

// customerText names whose money a transaction was confirmed to be, or none
// when nobody confirmed.
func customerText(tx models.SePayTransaction, none string) string {
	switch {
	case tx.CustomerCode != "":
		return customerLabel(tx.CustomerCode, tx.CustomerName)
	case tx.NotCustomerReason != "":
		return "không phải tiền khách (" + tx.NotCustomerReason + ")"
	}
	return none
}

// suggestCustomer keeps the customer whose code the transfer carries, when
// there is exactly one. It never confirms, and a failure never holds back the
// notice.
func (p *Processor) suggestCustomer(ctx context.Context, tx models.SePayTransaction) {
	found := lookupCustomers(ctx, p.DB, tx.TenantID, tx)
	if len(found) != 1 {
		return
	}
	if err := p.DB.WithContext(ctx).Model(&models.SePayTransaction{}).Where("id = ?", tx.ID).Updates(map[string]any{
		"suggested_customer_code": strings.TrimSpace(found[0].MA), "suggested_customer_name": clipText(found[0].HO_VA_TEN, 255),
	}).Error; err != nil {
		log.Printf("[sepay] tenant %s: keep suggested customer: %v", tx.TenantID, err)
	}
}

// Customer is one ERP customer a person or the AI can choose.
type Customer struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// SearchCustomers finds ERP customers by code or name, codes written in the
// query first. total counts every match.
func SearchCustomers(ctx context.Context, database *gorm.DB, tenantID, query string, limit int) (out []Customer, total int, err error) {
	rows, err := loadCustomers(ctx, database, tenantID)
	if err != nil {
		return nil, 0, err
	}
	out, total = searchCustomers(rows, query, limit, false)
	return out, total, nil
}

// searchCustomers lists the customers holding every word of the query.
// wholeCodes makes a word with a digit match whole words only: the AI reads
// finished codes, so S052 must not find S0520, while a person typing in the
// journal sees partial matches and picks one.
func searchCustomers(rows []models.CachedCustomer, query string, limit int, wholeCodes bool) ([]Customer, int) {
	words := strings.Fields(customercode.Fold(query))
	if len(words) == 0 {
		return []Customer{}, 0
	}
	codes := make([]string, len(rows))
	for i, c := range rows {
		codes[i] = c.MA
	}
	found := customercode.MatchText(query, codes)
	for i, c := range rows {
		text := customercode.Fold(c.MA + " " + c.HO_VA_TEN)
		all := true
		for _, w := range words {
			if wholeCodes && strings.ContainsFunc(w, unicode.IsDigit) {
				all = all && slices.Contains(strings.Fields(text), w)
			} else {
				all = all && strings.Contains(text, w)
			}
		}
		if all {
			found = append(found, i)
		}
	}
	picked := pickCustomers(rows, found)
	out := make([]Customer, 0, min(limit, len(picked)))
	for _, c := range picked[:min(limit, len(picked))] {
		out = append(out, Customer{Code: strings.TrimSpace(c.MA), Name: strings.TrimSpace(c.HO_VA_TEN)})
	}
	return out, len(picked)
}
