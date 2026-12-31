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
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	text, err := orderConfirmationDebtReply(ctx, cfg, notice, func(ma string) (bool, error) {
		// The sender must still answer for the group's customer when the
		// reminder is sent.
		return GroupOrderCustomer(ctx, channel, group.ID, group.ZaloGroupID, senderID, ma, true)
	})
	if err != nil || text == "" {
		return err
	}
	return adapter.SendGroupMessage(ctx, group.ZaloGroupID, text)
}

// orderConfirmationDebtReply is the group reply after a customer confirmed an
// order while the customer has overdue debt, on any channel. In staff-only
// mode, or when what staff taught the AI speaks against the text, it notifies
// staff and returns no reply. linked rechecks that the
// sender may still speak for the order's customer code.
func orderConfirmationDebtReply(ctx context.Context, cfg *config.Config, notice models.CloudifyOrderConfirmation, linked func(ma string) (bool, error)) (string, error) {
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
	if orderDebtHeld(ctx, notice, ma, text) {
		// What staff taught the AI speaks against it: staff hear about the
		// debt instead of the customer, as in staff-only mode.
		notice.CustomerMA = ma
		return "", orderactions.NotifyStaffDebtAfterOrderConfirmation(ctx, notice, hold)
	}
	return text, nil
}

// orderDebtHeld asks the action guard (engine.CheckAction) about the debt text.
// The check ends in time for the reply, or the staff notice, to still go out.
func orderDebtHeld(ctx context.Context, notice models.CloudifyOrderConfirmation, ma, text string) bool {
	const forSending, atLeast = 3 * time.Second, time.Second
	budget := 10 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		budget = max(time.Until(deadline)-forSending, atLeast)
	}
	guardCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	return engine.CheckAction(guardCtx, engine.ActionCheck{
		TenantID: notice.TenantID, Kind: engine.ActionOrderDebt, Label: "Đơn " + notice.OrderCode, RefID: notice.ID, ChannelID: notice.ChannelID,
		CRMGroupID: notice.GroupID, ZaloGroupID: notice.ZaloGroupID, CustomerCodes: []string{ma}, At: time.Now(), Text: text,
	}).Hold
}
