package dropship

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// ReceiptConflict holds for review if the verified dealer already has a bank
// receipt on the statement date and account. Cloudify's manual receipts need
// not carry CQA's transfer reference, and may cover multiple charges.
func (g *cloudifyVoucherGateway) ReceiptConflict(ctx context.Context, input voucherInput, expense voucherProof, ownReceiptID int64, knownReceipt func(int64) (bool, error)) (bool, error) {
	if input.Kind != "receipt" || validateVoucherInput(input) != nil || !expense.Posted ||
		expense.PartnerID <= 0 || expense.verifiedBy != g || g.scope.branchID <= 0 {
		return false, errVoucherUnverified
	}
	meta, err := g.modelFields(ctx, voucherModel)
	if err != nil {
		return false, err
	}
	partner := chooseField(meta, "DOI_TUONG_ID", "MA_DOI_TUONG")
	account := chooseField(meta, "TAI_KHOAN_NOP_ID")
	date := chooseField(meta, "NGAY_HACH_TOAN", "date")
	if partner == "" || account == "" || date == "" || meta[g.scope.field].Type != "many2one" {
		return false, fmt.Errorf("%w: receipt reconciliation fields are unavailable", errVoucherUnverified)
	}
	day, _ := time.Parse(voucherDateLayout, input.Date)
	domain := []any{
		[]any{partner, "=", expense.PartnerID}, []any{g.scope.field, "=", g.scope.branchID},
		[]any{date, ">=", input.Date}, []any{date, "<", day.AddDate(0, 0, 1).Format(voucherDateLayout)},
		[]any{account, "!=", false},
	}
	if ownReceiptID > 0 {
		domain = append(domain, []any{"id", "!=", ownReceiptID})
	}
	const searchLimit = 50
	raw, err := g.client.CallKW(ctx, voucherModel, "search_read", []any{domain},
		map[string]any{"fields": []string{"id", account}, "limit": searchLimit})
	if err != nil {
		return false, err
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) >= searchLimit {
		return false, fmt.Errorf("%w: incomplete receipt search", errVoucherUnverified)
	}
	for _, row := range rows {
		id := recordID(row["id"])
		if id <= 0 || id == ownReceiptID {
			return false, errVoucherUnverified
		}
		number, err := g.bankAccount(ctx, relationID(row[account]))
		if err != nil {
			return false, err
		}
		if number != input.BankAccount {
			continue
		}
		if knownReceipt == nil {
			return true, nil
		}
		known, err := knownReceipt(id)
		if err != nil {
			return false, err
		}
		if !known {
			return true, nil
		}
	}
	return false, nil
}
