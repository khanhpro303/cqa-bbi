package orderactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	ApprovalDebtHoldMessage        = "Khách còn công nợ quá hạn. Đơn chưa được duyệt. Vui lòng đối chiếu thanh toán rồi gửi lại yêu cầu duyệt."
	ApprovalDebtUnavailableMessage = "Chưa xác minh được công nợ của khách. Đơn chưa được duyệt. Vui lòng kiểm tra lại rồi gửi yêu cầu mới."
	// DebtHoldOrderNote marks an order for staff in the first Cloudify line.
	DebtHoldOrderNote = "[CQA giữ đơn: nợ quá hạn]"
)

func refreshCreateDebtHold(ctx context.Context, action *models.OrderAction, body map[string]any) error {
	hold, err := customerdebt.CheckHoldFresh(ctx, db.DB, action.TenantID, os.Getenv("ENCRYPTION_KEY"), action.CustomerERPMA)
	if errors.Is(err, customerdebt.ErrHoldSettingsUnavailable) {
		// Whether the rule is on is unknown: the order is not written
		// without it. Commit hands the draft back (nothing was written).
		return err
	}
	if err != nil {
		// A report failure must not carry the draft-time warning into the order.
		hold.Blocked = false
	}
	encoded, err := json.Marshal(hold)
	if err != nil {
		return err
	}
	snapshot := string(encoded)
	action.DebtHold = &snapshot

	lines, _ := body["DON_DAT_HANG_CHI_TIET"].([]any)
	if len(lines) == 0 {
		return nil
	}
	first, ok := lines[0].(map[string]any)
	if !ok {
		return nil
	}
	note, _ := first["GHI_CHU"].(string)
	marked := strings.Contains(note, DebtHoldOrderNote)
	held := action.AgentType == "public" && hold.Mode == customerdebt.HoldModeOn && hold.Blocked
	if marked == held {
		return nil
	}
	if held {
		first["GHI_CHU"] = strings.TrimSpace(note + " " + DebtHoldOrderNote)
	} else if note = strings.TrimSpace(strings.ReplaceAll(note, DebtHoldOrderNote, "")); note != "" {
		first["GHI_CHU"] = note
	} else {
		delete(first, "GHI_CHU")
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	action.Payload = string(payload)
	return nil
}

func verifyApprovalDebt(ctx context.Context, action models.OrderAction) (status, message string) {
	hold, err := customerdebt.CheckApprovalHold(ctx, db.DB, action.TenantID, os.Getenv("ENCRYPTION_KEY"), action.CustomerERPMA)
	if action.AgentType == "public" {
		switch customerPaymentDebtStatus(hold, err) {
		case StatusDebtHold:
			return StatusDebtHold, paymentOverdue
		case StatusDebtUnverified:
			return StatusDebtUnverified, PaymentCheckUnavailable
		}
	}
	return ApprovalDebtDecision(hold, err)
}

// ApprovalDebtDecision is shared by the draft and confirmation boundaries.
func ApprovalDebtDecision(hold customerdebt.Hold, err error) (status, message string) {
	if err != nil && hold.Mode != customerdebt.HoldModeStaffOnly {
		return StatusDebtUnverified, ApprovalDebtUnavailableMessage
	}
	if hold.Blocked && hold.Mode == customerdebt.HoldModeOn {
		if hold.Reason == customerdebt.HoldReasonOverdueDebt {
			return StatusDebtHold, ApprovalDebtHoldMessage
		}
		return StatusDebtUnverified, ApprovalDebtUnavailableMessage
	}
	return "", ""
}

func debtHold(action *models.OrderAction) customerdebt.Hold {
	var hold customerdebt.Hold
	if action.DebtHold == nil || json.Unmarshal([]byte(*action.DebtHold), &hold) != nil {
		return customerdebt.Hold{}
	}
	return hold
}

func debtHoldClosing(action models.OrderAction, code string, hidePrices bool) string {
	hold := debtHold(&action)
	if action.AgentType != "public" || hold.Mode != customerdebt.HoldModeOn || !hold.Blocked {
		return ""
	}
	action.OrderCode = code
	return RenderDebtHold(&action, engine.PromptOrderDebtHoldClosing, action.DebtAmountVisible && !hidePrices)
}

// RenderDebtHold uses the decision stored on the order action. Callers supply the
// visibility for the intended recipient rather than passing the report to AI.
func RenderDebtHold(action *models.OrderAction, promptKey string, allowAmount bool) string {
	accountText := ""
	if db.DB != nil && action.TenantID != "" && promptKey == engine.PromptOrderDebtHoldClosing {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		settings, err := cloudifyorders.LoadSettings(db.DB.WithContext(ctx), action.TenantID)
		if err == nil && settings.PaymentAccount.Validate() == nil {
			account := settings.PaymentAccount
			accountText = fmt.Sprintf("%s (%s, BIN %s)", account.AccountNo, account.AccountName, account.BankBIN)
		}
	}
	return engine.RenderOrderDebtHold(action.TenantID, promptKey, action.OrderCode, action.CustomerCode, debtHold(action), allowAmount, accountText)
}
