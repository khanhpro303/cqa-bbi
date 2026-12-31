package workers

import (
	"context"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// remindDebtAfterOrderConfirmation runs after the confirmation is saved by
// the worker that won its conditional update. A failed read or send leaves
// the saved confirmation available to CRM and screenshot handling.
func remindDebtAfterOrderConfirmation(ctx context.Context, cfg *config.Config, senderID string, channel models.Channel, group models.CRMGroup, notice models.CloudifyOrderConfirmation, adapter orderConfirmationAdapter) error {
	text, err := orderConfirmationDebtReply(ctx, cfg, notice, func(ma string) (bool, error) {
		// The sender must still answer for the group's customer when the
		// reminder is sent.
		return GroupOrderCustomer(ctx, channel, group.ID, group.ZaloGroupID, senderID, ma, true)
	})
	if err != nil || text == "" {
		return err
	}
	sendCtx, cancel := context.WithTimeout(ctx, orderDebtTimeout)
	defer cancel()
	return adapter.SendGroupMessage(sendCtx, group.ZaloGroupID, text)
}

const (
	// orderDebtTimeout bounds looking the debt up, and sending the reminder;
	// orderDebtGuardTimeout the AI check between them, which takes time only
	// when staff taught something that may apply.
	orderDebtTimeout      = 12 * time.Second
	orderDebtGuardTimeout = 20 * time.Second
)

// orderConfirmationDebtReply is the group reply after a customer confirmed an
// order while the customer has overdue debt, on any channel. In staff-only
// mode, or when the action guard (engine.CheckAction) holds the text, it
// notifies staff and returns no reply. linked rechecks that the
// sender may still speak for the order's customer code.
func orderConfirmationDebtReply(parent context.Context, cfg *config.Config, notice models.CloudifyOrderConfirmation, linked func(ma string) (bool, error)) (string, error) {
	ctx, cancel := context.WithTimeout(parent, orderDebtTimeout)
	defer cancel()
	settings, err := customerdebt.LoadHoldSettings(ctx, db.DB, notice.TenantID)
	if err != nil || (settings.Mode != customerdebt.HoldModeOn && settings.Mode != customerdebt.HoldModeStaffOnly) {
		return "", err
	}

	ma, err := cloudifyorders.PendingTrackedOrderCustomerMA(ctx, db.DB, notice, cfg.EncryptionKey)
	if err != nil || ma == "" {
		return "", err
	}
	hold, err := customerdebt.CheckApprovalHold(ctx, db.DB, notice.TenantID, cfg.EncryptionKey, ma)
	if err != nil || hold.Mode != settings.Mode || hold.Reason != customerdebt.HoldReasonOverdueDebt {
		return "", err
	}
	if ok, err := linked(ma); err != nil || !ok {
		return "", err
	}
	if hold.Mode == customerdebt.HoldModeStaffOnly {
		notice.CustomerMA = ma
		return "", orderactions.NotifyStaffDebtAfterOrderConfirmation(ctx, notice, hold)
	}
	text := engine.RenderOrderDebtHold(notice.TenantID, engine.PromptOrderDebtHoldClosing, notice.OrderCode, ma, hold, false, "")
	if text == "" {
		return "", nil
	}
	text = "Đơn " + notice.OrderCode + "\n" + text
	check := engine.ActionCheck{
		TenantID: notice.TenantID, Kind: engine.ActionOrderDebt, Label: notice.OrderCode, RefID: notice.ID, ChannelID: notice.ChannelID,
		CRMGroupID: notice.GroupID, ZaloGroupID: notice.ZaloGroupID, CustomerCodes: []string{ma}, At: time.Now(), Text: text, Within: orderDebtGuardTimeout,
	}
	if decision := engine.CheckAction(parent, check); decision.Hold {
		// What staff taught the AI speaks against it: staff hear about it
		// instead of the customer, whose turn does not wait for that.
		go engine.NotifyActionsHeld(parent, []engine.HeldAction{{Check: check, Decision: decision}})
		return "", nil
	}
	return text, nil
}
