package customerdebt

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

var (
	ErrExpenseMovementNotFound = errors.New("cannot find the posted dropship expense in receivables detail")
	ErrExpenseMovementMismatch = errors.New("dropship expense does not match the dealer or expected ledger accounts")
	ErrExpenseMovementInvalid  = errors.New("dropship expense movement is not a positive whole VND amount")
)

const (
	dropshipExpenseModel = "account.ex.phieu.thu.chi"
	receivableAccount    = "131"
	dropshipCashAccount  = "11112"
)

type ExpenseMovementQuery struct {
	CustomerCode string
	ExpenseRef   string
	ExpenseID    int64
	From         time.Time
}

// VerifyPostedExpense returns the exact positive receivables movement posted by
// one cash expense. Customer closing balances cannot attribute this movement.
func VerifyPostedExpense(ctx context.Context, database *gorm.DB, tenantID, key string, query ExpenseMovementQuery, now time.Time) (int64, error) {
	query.CustomerCode = strings.TrimSpace(query.CustomerCode)
	query.ExpenseRef = strings.TrimSpace(query.ExpenseRef)
	start, end := pkg.ToVN(query.From).Format(dateLayout), pkg.ToVN(now).Format(dateLayout)
	if query.From.IsZero() || now.IsZero() || start > end || query.ExpenseID <= 0 ||
		query.CustomerCode == "" || strings.ContainsAny(query.CustomerCode, ",\r\n") ||
		query.ExpenseRef == "" || strings.ContainsAny(query.ExpenseRef, "\r\n") {
		return 0, ErrExpenseMovementNotFound
	}

	cfg, err := LoadJobConfig(ctx, database, tenantID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, err
	}
	if cfg.Currency != "" && !strings.EqualFold(strings.TrimSpace(cfg.Currency), "VND") {
		return 0, ErrExpenseMovementInvalid
	}
	client, branch, err := loadSource(ctx, database, tenantID, key, cfg.Branch)
	if err != nil {
		return 0, err
	}
	rows, err := client.FetchReceivableDetail(ctx, pkg.CloudifyReceivableDetailRequest{
		Branch: branch, StartDate: start, EndDate: end,
		IncludeDependentBranches: cfg.IncludeDependentBranches == nil || *cfg.IncludeDependentBranches,
		CustomerCodes:            query.CustomerCode, Account: receivableAccount, Currency: "VND",
		ViewByAccounting: true, CombineSimilarEntries: false,
	})
	if err != nil {
		return 0, err
	}
	return matchPostedExpense(rows, query, start, end)
}

func matchPostedExpense(rows []json.RawMessage, query ExpenseMovementQuery, start, end string) (int64, error) {
	var debit, credit int64
	var partnerID int64
	matched := false
	for _, raw := range rows {
		var row struct {
			PartnerID     int64           `json:"DOI_TUONG_ID"`
			CustomerCode  cloudifyText    `json:"MA_KHACH_HANG"`
			EntryDate     json.RawMessage `json:"NGAY_HACH_TOAN"`
			Reference     cloudifyText    `json:"SO_CHUNG_TU"`
			CreditAccount cloudifyText    `json:"TK_CO_ID"`
			OtherAccount  cloudifyText    `json:"TK_DOI_UNG"`
			Debit         json.Number     `json:"NO_SO_PHAT_SINH"`
			Credit        json.Number     `json:"CO_SO_PHAT_SINH"`
			OriginID      int64           `json:"ID_GOC"`
			OriginModel   cloudifyText    `json:"MODEL_GOC"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return 0, ErrExpenseMovementInvalid
		}
		ref := strings.TrimSpace(string(row.Reference))
		model := strings.TrimSpace(string(row.OriginModel))
		byReference := ref == query.ExpenseRef
		byOrigin := row.OriginID == query.ExpenseID && model == dropshipExpenseModel
		if !byReference && !byOrigin {
			continue
		}
		if !byReference || !byOrigin {
			return 0, ErrExpenseMovementMismatch
		}
		matched = true
		date := cloudifyDate(row.EntryDate)
		if row.PartnerID <= 0 || dealerCode(string(row.CustomerCode)) != query.CustomerCode ||
			date == "" || date < start || date > end ||
			strings.TrimSpace(string(row.CreditAccount)) != receivableAccount ||
			strings.TrimSpace(string(row.OtherAccount)) != dropshipCashAccount {
			return 0, ErrExpenseMovementMismatch
		}
		if partnerID != 0 && partnerID != row.PartnerID {
			return 0, ErrExpenseMovementMismatch
		}
		partnerID = row.PartnerID

		rowDebit, ok := wholeVND(row.Debit)
		if !ok {
			return 0, ErrExpenseMovementInvalid
		}
		rowCredit, ok := wholeVND(row.Credit)
		if !ok || debit > math.MaxInt64-rowDebit || credit > math.MaxInt64-rowCredit {
			return 0, ErrExpenseMovementInvalid
		}
		debit += rowDebit
		credit += rowCredit
	}
	if !matched {
		return 0, ErrExpenseMovementNotFound
	}
	if debit <= credit {
		return 0, ErrExpenseMovementInvalid
	}
	return debit - credit, nil
}

func wholeVND(number json.Number) (int64, bool) {
	if number == "" {
		return 0, false
	}
	value, ok := new(big.Rat).SetString(number.String())
	if !ok || !value.IsInt() || value.Sign() < 0 || !value.Num().IsInt64() {
		return 0, false
	}
	return value.Num().Int64(), true
}

func dealerCode(value string) string {
	code, _, _ := strings.Cut(strings.TrimSpace(value), " - ")
	return code
}
