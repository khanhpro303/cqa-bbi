package cloudifyorders

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// trackPersonalOrderNotice records a new-order notice that a personal Zalo
// Chatbot delivered to the customer's group, as OA notices are tracked, so a
// later customer reply in that group can confirm the order the same way.
// The gateway does not report Zalo message IDs, so the row has no outbound
// message ID; replies anchor to the order code and the group's history.
func trackPersonalOrderNotice(ctx context.Context, database *gorm.DB, event models.CloudifyOrderEvent, ma string, to InternbotDraftRecipient, deliveredAt time.Time) error {
	if !to.CustomerDelivery || event.Kind != KindCreated || event.OrderID <= 0 || event.OrderCode == "" || ma == "" {
		return nil
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	tx := database.WithContext(saveCtx)
	var groups []models.CRMGroup
	if err := OrderCustomerGroups(tx, event.TenantID, ma).
		Where("channel_id = ? AND CAST(zalo_group_id AS BINARY) = CAST(? AS BINARY)", to.ChannelID, to.GroupID).
		Select("id", "name", "zalo_group_id").Limit(2).Find(&groups).Error; err != nil {
		return err
	}
	if len(groups) != 1 {
		return nil
	}
	at := deliveredAt.UTC()
	row := models.CloudifyOrderConfirmation{
		ID: uuid.NewString(), TenantID: event.TenantID, EventID: event.ID, OrderID: event.OrderID,
		OrderCode: event.OrderCode, CustomerCode: event.CustomerCode, CustomerName: event.CustomerName,
		CustomerMA: ma, CustomerERPID: event.CustomerERPID,
		GroupID: groups[0].ID, ChannelID: to.ChannelID, ZaloGroupID: groups[0].ZaloGroupID, GroupName: groups[0].Name,
		DeliveredAt: &at,
	}
	err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return nil
	}
	return err
}
