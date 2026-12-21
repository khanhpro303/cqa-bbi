package workers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

const cartConfirmationRetryPrefix = "zalo-cart-confirmation-retry:"

// retryCartConfirmation: the cart's confirmation was never delivered and a
// retry of it is owed (and now claimed). A Redis error reading the receipt or
// claiming the retry is returned as such, so the turn is retried rather than
// read as "no retry owed" and drafted again by the model.
func retryCartConfirmation(ctx context.Context, id string) (bool, error) {
	if db.RedisClient == nil {
		return false, nil
	}
	delivered, err := orderactions.ConfirmationDeliveredBefore(ctx, id, time.Now())
	if err != nil || delivered {
		return false, err
	}
	err = db.RedisClient.GetDel(ctx, cartConfirmationRetryPrefix+id).Err()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim the cart confirmation retry: %w", err)
	}
	return true, nil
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
