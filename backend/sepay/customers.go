package sepay

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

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

// CustomerChoice is a person's decision on whose money a transaction is. An
// empty Code takes the customer off again.
type CustomerChoice struct {
	Code   string // full ERP code
	Source string
	// By is the person's name; Ref identifies them (staff key or user id).
	By, Ref string
	// MessageID is the Zalo reply the decision was read from.
	MessageID string
}

// SetCustomer records who a transaction belongs to and returns the row before
// and after. It is the only writer of the confirmed customer. The last
// decision wins; callers log the change.
func SetCustomer(ctx context.Context, database *gorm.DB, tenantID, transactionID string, choice CustomerChoice, now time.Time) (before, after models.SePayTransaction, err error) {
	err = database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Omit("raw_payload").
			Where("id = ? AND tenant_id = ?", transactionID, tenantID).Take(&before).Error; err != nil {
			return err
		}
		after = before
		after.CustomerCode, after.CustomerName, after.CustomerSource = "", "", ""
		after.CustomerConfirmedAt, after.CustomerConfirmedBy, after.CustomerConfirmedRef, after.CustomerMessageID = nil, "", "", ""
		if code := strings.TrimSpace(choice.Code); code != "" {
			var customer models.CachedCustomer
			err := tx.Select("ma", "ho_va_ten").Where("tenant_id = ? AND ma = ?", tenantID, code).Take(&customer).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrUnknownCustomer
			}
			if err != nil {
				return err
			}
			at := now.UTC()
			after.CustomerCode, after.CustomerName = strings.TrimSpace(customer.MA), clipText(customer.HO_VA_TEN, 255)
			after.CustomerSource, after.CustomerConfirmedAt = choice.Source, &at
			after.CustomerConfirmedBy, after.CustomerConfirmedRef = clipText(choice.By, 255), choice.Ref
			after.CustomerMessageID = choice.MessageID
		}
		return tx.Model(&models.SePayTransaction{}).Where("id = ?", before.ID).Updates(map[string]any{
			"customer_code": after.CustomerCode, "customer_name": after.CustomerName, "customer_source": after.CustomerSource,
			"customer_confirmed_at": after.CustomerConfirmedAt, "customer_confirmed_by": after.CustomerConfirmedBy,
			"customer_confirmed_ref": after.CustomerConfirmedRef, "customer_message_id": after.CustomerMessageID,
		}).Error
	})
	return before, after, err
}

// CustomerChange describes a SetCustomer for the activity log.
func CustomerChange(before, after models.SePayTransaction) string {
	name := func(tx models.SePayTransaction) string {
		if tx.CustomerCode == "" {
			return "chưa có"
		}
		return customerLabel(tx.CustomerCode, tx.CustomerName)
	}
	return "Khách của giao dịch " + FormatVND(after.TransferAmount) + ": " + name(before) + " → " + name(after)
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
	out, total = searchCustomers(rows, query, limit)
	return out, total, nil
}

func searchCustomers(rows []models.CachedCustomer, query string, limit int) ([]Customer, int) {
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
			all = all && strings.Contains(text, w)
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
