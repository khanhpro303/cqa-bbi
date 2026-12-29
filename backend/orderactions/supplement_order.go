package orderactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SupplementOrderParentField is draft metadata. An empty value selects the customer's daily family.
const SupplementOrderParentField = "_cqa_parent_order_code"

const supplementOrderChangedText = "Dạ chưa ghi được đơn vì em chưa lấy được mã đơn mới trên hệ thống. Anh/chị thử chốt lại đơn sau ít phút, nếu vẫn chưa được thì nhờ nhân viên kiểm tra giúp em nhé."

func allocateSupplementOrder(ctx context.Context, action *models.OrderAction, body map[string]any, parent string, writer Writer, now time.Time) (func(), error) {
	reader, ok := writer.(cloudifyorders.OrderFamilyReader)
	if !ok || action.Kind != KindCreate || action.OrderCode != parent {
		return nil, errors.New("invalid supplemental order draft")
	}
	customerID, err := cloudifyorders.OrderFamilyCustomerID(ctx, db.DB, action.TenantID, action.CustomerERPMA)
	if err != nil {
		return nil, err
	}
	managed := parent == ""
	if managed {
		parent, err = dailyOrderParent(ctx, db.DB, reader, action.TenantID, customerID, now)
		if err != nil {
			return nil, err
		}
	}
	release, locked := TryLockZaloOrderWrite(ctx, action.TenantID, parent)
	if !locked {
		return nil, errors.New("could not lock order family")
	}
	keepLock := false
	defer func() {
		if !keepLock {
			release()
		}
	}()
	code, err := cloudifyorders.NextSupplementOrderCode(ctx, reader, customerID, parent, managed)
	if err != nil {
		return nil, err
	}
	if code, err = unusedOrderCode(ctx, action, code); err != nil {
		return nil, err
	}
	body["MA_HOA_DON"] = code
	body["MA_KHACH_HANG"] = action.CustomerERPMA
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	reservation := db.DB.WithContext(ctx).Model(&models.OrderAction{}).
		Where("id = ? AND status = ?", action.ID, StatusExecuting).
		Updates(map[string]any{"order_code": code, "payload": string(payload)})
	if reservation.Error != nil {
		return nil, reservation.Error
	}
	if reservation.RowsAffected != 1 {
		return nil, ErrNotClaimable
	}
	action.OrderCode, action.Payload = code, string(payload)
	keepLock = true
	return release, nil
}

// unusedOrderCode passes over the codes the chatbot already wrote that Cloudify
// does not return: the search can lag behind a write, and an order may have
// been deleted there. A code whose write has no known outcome stops the
// allocation, because that order may already exist.
func unusedOrderCode(ctx context.Context, action *models.OrderAction, code string) (string, error) {
	for {
		var used []string
		err := db.DB.WithContext(ctx).Model(&models.OrderAction{}).
			Where("tenant_id = ? AND kind = ? AND order_code = ? AND status IN ? AND id <> ?",
				action.TenantID, KindCreate, code, []string{StatusExecuting, StatusDone, StatusUnknown}, action.ID).
			Pluck("status", &used).Error
		if err != nil {
			return "", err
		}
		if len(used) == 0 {
			return code, nil
		}
		for _, status := range used {
			if status != StatusDone {
				return "", fmt.Errorf("order code %s is reserved by a write with no known outcome", code)
			}
		}
		if code, err = cloudifyorders.FollowingOrderCode(code); err != nil {
			return "", err
		}
	}
}

func dailyOrderParent(ctx context.Context, database *gorm.DB, client cloudifyorders.OrderFamilyReader, tenantID string, customerID int64, now time.Time) (string, error) {
	day := now.In(vietnam).Format(time.DateOnly)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var parent string
	err := database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		sequence := models.ChatOrderNumber{TenantID: tenantID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&sequence).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&sequence, "tenant_id = ?", tenantID).Error; err != nil {
			return err
		}
		family := models.ChatOrderFamily{TenantID: tenantID, CustomerERPID: customerID, OrderDay: day}
		lookup := tx.Where(&family).Limit(1).Find(&family)
		if lookup.Error != nil {
			return lookup.Error
		}
		if lookup.RowsAffected == 1 {
			parent = family.ParentCode
			return nil
		}
		for sequence.LastNumber < math.MaxUint64 {
			sequence.LastNumber++
			code := fmt.Sprintf("DH%04d", sequence.LastNumber)
			used, err := cloudifyorders.OrderParentExists(ctx, client, code)
			if err != nil {
				return err
			}
			if !used {
				parent = code
				family.ParentCode = code
				if err := tx.Create(&family).Error; err != nil {
					return err
				}
				return tx.Model(&sequence).Update("last_number", sequence.LastNumber).Error
			}
		}
		return errors.New("order parent sequence is exhausted")
	})
	return parent, err
}
