package customerdebt

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestMatchPostedExpenseUsesExactLedgerMovement(t *testing.T) {
	query := ExpenseMovementQuery{CustomerCode: "DL01", ExpenseRef: "PC03757", ExpenseID: 15905}
	baseline := `{"DOI_TUONG_ID":2670,"MA_KHACH_HANG":"DL01 - Đại lý","NGAY_HACH_TOAN":"2026-12-12","SO_CHUNG_TU":"PC03757","TK_CO_ID":"131","TK_DOI_UNG":"11112","NO_SO_PHAT_SINH":4024.0,"CO_SO_PHAT_SINH":0.0,"ID_GOC":15905,"MODEL_GOC":"account.ex.phieu.thu.chi"}`
	cases := []struct {
		name string
		rows []json.RawMessage
		want int64
		err  error
	}{
		{"PC03757 pattern", []json.RawMessage{json.RawMessage(baseline)}, 4024, nil},
		{"sum exact voucher lines", []json.RawMessage{
			json.RawMessage(strings.Replace(baseline, "4024.0", "4000.0", 1)),
			json.RawMessage(strings.Replace(baseline, "4024.0", "24.0", 1)),
		}, 4024, nil},
		{"subtract exact credit", []json.RawMessage{json.RawMessage(strings.Replace(baseline, `"CO_SO_PHAT_SINH":0.0`, `"CO_SO_PHAT_SINH":24.0`, 1))}, 4000, nil},
		{"ignore another document", []json.RawMessage{json.RawMessage(`{"SO_CHUNG_TU":"PC00001","ID_GOC":1,"MODEL_GOC":"account.ex.phieu.thu.chi"}`), json.RawMessage(baseline)}, 4024, nil},
		{"missing", nil, 0, ErrExpenseMovementNotFound},
		{"wrong origin ID", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "15905", "15906", 1))}, 0, ErrExpenseMovementMismatch},
		{"wrong origin model", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "account.ex.phieu.thu.chi", "bank.receipt", 1))}, 0, ErrExpenseMovementMismatch},
		{"same origin wrong reference", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "PC03757", "PC03758", 1))}, 0, ErrExpenseMovementMismatch},
		{"wrong dealer", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "DL01 -", "DL02 -", 1))}, 0, ErrExpenseMovementMismatch},
		{"missing partner identity", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "2670", "0", 1))}, 0, ErrExpenseMovementMismatch},
		{"different partner across lines", []json.RawMessage{json.RawMessage(baseline), json.RawMessage(strings.Replace(baseline, "2670", "2671", 1))}, 0, ErrExpenseMovementMismatch},
		{"wrong receivable account", []json.RawMessage{json.RawMessage(strings.Replace(baseline, `"TK_CO_ID":"131"`, `"TK_CO_ID":"331"`, 1))}, 0, ErrExpenseMovementMismatch},
		{"wrong cash account", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "11112", "11111", 1))}, 0, ErrExpenseMovementMismatch},
		{"outside date", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "2026-12-12", "2026-12-10", 1))}, 0, ErrExpenseMovementMismatch},
		{"fractional VND", []json.RawMessage{json.RawMessage(strings.Replace(baseline, "4024.0", "4024.5", 1))}, 0, ErrExpenseMovementInvalid},
		{"credit consumes debit", []json.RawMessage{json.RawMessage(strings.Replace(baseline, `"CO_SO_PHAT_SINH":0.0`, `"CO_SO_PHAT_SINH":4024.0`, 1))}, 0, ErrExpenseMovementInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := matchPostedExpense(tc.rows, query, "2026-12-11", "2026-12-13")
			if !errors.Is(err, tc.err) {
				t.Fatalf("matchPostedExpense() error = %v, want %v", err, tc.err)
			}
			if got != tc.want {
				t.Fatalf("matchPostedExpense() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestWholeVNDAcceptsIntegralDecimalsOnly(t *testing.T) {
	cases := []struct {
		input  json.Number
		want   int64
		wantOK bool
	}{
		{"0", 0, true}, {"4024.0", 4024, true}, {"4.024e3", 4024, true},
		{"4024.1", 0, false}, {"-1", 0, false}, {"", 0, false}, {"NaN", 0, false},
	}
	for _, tc := range cases {
		got, ok := wholeVND(tc.input)
		if ok != tc.wantOK || got != tc.want {
			t.Fatalf("wholeVND(%q) = %d, %v; want %d, %v", tc.input, got, ok, tc.want, tc.wantOK)
		}
	}
}
