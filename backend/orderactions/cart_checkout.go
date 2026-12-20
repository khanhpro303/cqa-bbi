package orderactions

import (
	"context"
	"errors"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrCartChanged    = errors.New("cart changed during checkout")
	ErrCartFinalizing = errors.New("cart order is being finalized")
)

func SameCartVersion(snapshot, current *models.OrderCart) bool {
	return snapshot.ID == current.ID && snapshot.Revision == current.Revision
}

// cartDraftUnderLock also prevents an edit from racing a confirmation that has
// claimed the current action. Hold the cart row before locking the draft.
func cartDraftUnderLock(tx *gorm.DB, cart *models.OrderCart, now time.Time) (bool, error) {
	if cart.DraftID == "" {
		return false, nil
	}
	var draft models.OrderAction
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND cart_id = ?", cart.DraftID, cart.ID).Take(&draft).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch {
	case draft.Status == StatusExecuting, draft.Status == StatusDone,
		// The sweep closed an interrupted commit whose write may have
		// reached Cloudify: the cart stays closed, never checked out twice.
		draft.Status == StatusUnknown && draft.Error == staleCommitError:
		return false, ErrCartFinalizing
	case draft.Status == StatusPending:
		return draft.ExpiresAt.After(now), nil
	default:
		return false, nil
	}
}

// StageCartCheckout locks and checks the snapshot after the caller has read
// stock and built the draft. For Internbot, the caller supplies only prepare
// and no order action. A duplicate returns false without staging delivery.
func StageCartCheckout(ctx context.Context, snapshot *models.OrderCart, turnID string, action *models.OrderAction, prepare func() (bool, error)) (bool, error) {
	staged := false
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.OrderCart
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND status = ?", snapshot.ID, CartOpen).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCartChanged
		}
		if err != nil {
			return err
		}
		now := time.Now()
		if !current.ExpiresAt.After(now) || !SameCartVersion(snapshot, &current) {
			return ErrCartChanged
		}
		active, err := cartDraftUnderLock(tx, &current, now)
		if err != nil || active || current.CheckoutTurnID == turnID {
			return err
		}
		if prepare != nil {
			ok, err := prepare()
			if err != nil || !ok {
				return err
			}
		}
		state := DecodeCartState(current.State)
		fields := map[string]any{"checkout_turn_id": turnID}
		if state.CheckoutWaiting {
			state.CheckoutWaiting, state.CheckoutChoiceTurn = false, ""
			fields["state"] = state.encode()
		}
		if action != nil {
			action.Status = StatusPending
			if action.ExpiresAt.After(current.ExpiresAt) {
				action.ExpiresAt = current.ExpiresAt
			}
			if err := savePendingDraft(tx, action); err != nil {
				return err
			}
			fields["draft_id"] = action.ID
		}
		if err := tx.Model(&current).UpdateColumns(fields).Error; err != nil {
			return err
		}
		staged = true
		return nil
	})
	if err == nil && staged && action != nil && db.RedisClient != nil {
		db.RedisClient.Del(ctx, action.WorkKey+engine.PendingOptionsSuffix)
	}
	return staged && err == nil, err
}
