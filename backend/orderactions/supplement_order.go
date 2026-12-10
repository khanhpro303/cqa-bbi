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

const supplementOrderChangedText = "Dạ chưa ghi được đơn. Anh/chị chốt lại đơn để em kiểm tra mã đơn và trạng thái duyệt mới nhất nhé."
const supplementOrderPendingText = "Dạ mã đơn gốc vẫn còn đơn chờ duyệt. Anh/chị có thể yêu cầu sửa đúng mã đơn đang mở, hoặc chốt đơn thêm sau khi các đơn trước được duyệt."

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
	// The remote search can lag behind a successful write or an unknown outcome.
	// Keep that code reserved until Cloudify confirms it is part of the family.
	var reserved int64
	err = db.DB.WithContext(ctx).Model(&models.OrderAction{}).
		Where("tenant_id = ? AND kind = ? AND order_code = ? AND status IN ? AND id <> ?",
			action.TenantID, KindCreate, code, []string{StatusExecuting, StatusDone, StatusUnknown}, action.ID).
		Count(&reserved).Error
	if err != nil {
		return nil, err
	}
	if reserved != 0 {
		return nil, errors.New("next order family code is already reserved")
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
