package workers

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

const cartConfirmationRetryPrefix = "zalo-cart-confirmation-retry:"

func retryCartConfirmation(ctx context.Context, id string) bool {
	return db.RedisClient != nil &&
		!orderactions.ConfirmationDeliveredBefore(ctx, id, time.Now()) &&
		db.RedisClient.GetDel(ctx, cartConfirmationRetryPrefix+id).Err() == nil
}

func deliverOAOrderDraftFallback(ctx context.Context, adapter *channels.ZaloOAAdapter, groupID, senderID, text string, draft *models.OrderAction) error {
	if err := sendChatReply(ctx, adapter, groupID, senderID, text); err != nil {
		if draft != nil && draft.CartID != "" && db.RedisClient != nil {
			// Retry this exact pending draft through Asynq, even if the turn
			// context expired during the failed delivery.
			if ttl := time.Until(draft.ExpiresAt); ttl > 0 {
				saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer cancel()
				if err := db.RedisClient.Set(saveCtx, cartConfirmationRetryPrefix+draft.ID, "1", ttl).Err(); err != nil {
					log.Printf("[order_draft] cannot persist retry for cart confirmation %s: %v", draft.ID, err)
				}
			}
		}
		return fmt.Errorf("failed to resend ERP prompt to Zalo: %w", err)
	}
	if draft != nil {
		if err := orderactions.MarkConfirmationDelivered(ctx, draft.ID, time.Now()); err != nil {
			log.Printf("[order_draft] fallback confirmation receipt unavailable: %v", err)
		}
	}
	return nil
}
