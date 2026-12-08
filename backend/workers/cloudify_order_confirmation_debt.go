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
	settings, err := customerdebt.LoadHoldSettings(ctx, db.DB, notice.TenantID)
	if err != nil || (settings.Mode != customerdebt.HoldModeOn && settings.Mode != customerdebt.HoldModeStaffOnly) {
		return err
	}

	ma, err := cloudifyorders.PendingTrackedOrderCustomerMA(ctx, db.DB, notice, cfg.EncryptionKey)
	if err != nil || ma == "" {
		return err
	}
	hold, err := customerdebt.CheckApprovalHold(ctx, db.DB, notice.TenantID, cfg.EncryptionKey, ma)
	if err != nil || hold.Mode != settings.Mode || hold.Reason != customerdebt.HoldReasonOverdueDebt {
		return err
	}

	// The account and group must still be linked when the reminder is sent.
	customer, err := confirmingCustomer(db.DB.WithContext(ctx), channel, group, senderID, ma, true)
	if err != nil || customer == nil {
		return err
	}
	if hold.Mode == customerdebt.HoldModeStaffOnly {
		notice.CustomerMA = ma
		return orderactions.NotifyStaffDebtAfterOrderConfirmation(ctx, notice, hold)
	}
	text := engine.RenderOrderDebtHold(notice.TenantID, engine.PromptOrderDebtHoldClosing, notice.OrderCode, ma, hold, false, "")
	if text == "" {
		return nil
	}
	return adapter.SendGroupMessage(ctx, group.ZaloGroupID, "Đơn "+notice.OrderCode+"\n"+text)
}
