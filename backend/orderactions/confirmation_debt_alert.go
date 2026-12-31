package orderactions

import (
	"context"

	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// NotifyStaffDebtAfterOrderConfirmation uses the order's originating channel
// to route a staff-only warning. The receipt ID identifies this notification.
// note ("" for none) says why staff are told and not the customer.
func NotifyStaffDebtAfterOrderConfirmation(ctx context.Context, receipt models.CloudifyOrderConfirmation, hold customerdebt.Hold, note string) error {
	const subject = "[CQA] Khách đã xác nhận phiếu của đơn chờ duyệt"
	body := engine.RenderOrderDebtHold(receipt.TenantID, engine.PromptOrderDebtHoldStaff, receipt.OrderCode, receipt.CustomerMA, hold, false, "")
	if body == "" {
		return nil
	}
	if note != "" {
		body += "\n" + note
	}
	origin := models.OrderAction{ID: receipt.ID, TenantID: receipt.TenantID, ChannelID: receipt.ChannelID, ZaloGroupID: receipt.ZaloGroupID}
	return sendOrderDebtAlert(ctx, origin, "order_confirm_debt", subject, subject+"\n"+body)
}
