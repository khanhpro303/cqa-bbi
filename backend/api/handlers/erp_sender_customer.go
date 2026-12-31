package handlers

import (
	"context"
	"log"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// zaloSenderCustomerCodes returns the mã KH of the approved customer whose Zalo
// OA account asks, for a turn whose token carries none. Staff ask as staff, 1:1
// and in a group: a customer record on their Zalo is their own shop's, not the
// one the turn is about. A sender who cannot be told apart gets none.
func zaloSenderCustomerCodes(ctx context.Context, permCtx *engine.GroupPermissionContext, tenantID string) []string {
	if permCtx.ZaloUserID == "" || permCtx.PersonalZalo || permCtx.AgentType == "private" {
		return nil
	}
	if permCtx.ZaloGroupID != "" {
		staff, err := engine.ZaloStaffID(ctx, models.Channel{ID: permCtx.ChannelID, TenantID: tenantID, ChannelType: "zalo_oa"}, permCtx.ZaloUserID)
		if err != nil {
			log.Printf("[erp] recognise the group sender on channel %s: %v", permCtx.ChannelID, err)
		}
		if err != nil || staff != "" {
			return nil
		}
	}
	var customer models.ZaloCustomer
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND zalo_user_id = ? AND status = ?", tenantID, permCtx.ZaloUserID, "approved").First(&customer).Error; err != nil {
		return nil
	}
	return db.GetZaloCustomerCodes(tenantID, customer.ID, customer.CustomerCode)
}
