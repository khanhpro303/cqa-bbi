package dropship

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Replaceable reports an imported parcel whose assignment can still be
// corrected: assigned, tracked only, and no money has moved for it. A billed
// parcel has vouchers and debt notices that name its customer.
func Replaceable(row models.DropshipShipment) bool {
	return row.Origin == carrierOrigin && row.State == "created" && row.AssignedAt != nil &&
		!row.BillShipping && row.DebtState == trackingOnly && !row.FeeReview && row.DebtAmount == 0 &&
		row.ExpenseRef == nil && row.ReceiptRef == nil && row.PaymentRef == nil
}

// ReplaceIdentity corrects a parcel assigned to the wrong customer, group or
// order: they are chosen again as on a first assignment. When the notice
// group changes, the new group hears about the parcel and the notices still
// waiting go to it; what was sent cannot be taken back. The TB3.2 pickup
// notice is sent once per parcel (cloudifyorders.QueueCarrierPickup): one
// handed over before the correction is not sent again. Billing starts
// afterwards, as a completion (AssignIdentity), never here.
func (s *Service) ReplaceIdentity(ctx context.Context, tenant, user, id string, input IdentityInput) (models.DropshipShipment, error) {
	input.CustomerCode, input.CRMGroupID, input.OrderCode = strings.TrimSpace(input.CustomerCode), strings.TrimSpace(input.CRMGroupID), strings.TrimSpace(input.OrderCode)
	if input.BillShipping {
		return models.DropshipShipment{}, errInvalid
	}
	current, err := s.shipment(ctx, tenant, id)
	if err != nil {
		return current, err
	}
	if !Replaceable(current) || input.ExpectVersion != nil && current.Version != *input.ExpectVersion {
		return current, errState
	}
	var order cloudifyorders.LinkedOrder
	if input.OrderCode != "" {
		if order, err = s.findOrder(ctx, tenant, input.OrderCode); err != nil {
			return current, err
		}
		if order.Cancelled {
			return current, errOrderCancelled
		}
		if order.CustomerMA == "" {
			return current, errOrderCustomerUnknown
		}
		if input.CustomerCode == "" {
			input.CustomerCode = order.CustomerMA
		}
		if input.CustomerCode != order.CustomerMA {
			return current, errOrderCustomerMismatch
		}
	}
	changed := false
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := lockedShipment(tx, tenant, id)
		if err != nil {
			return err
		}
		if !Replaceable(row) || row.Version != current.Version {
			// Billed or changed meanwhile: reload and look again.
			return errState
		}
		groups, err := loadGroups(tx, tenant)
		if err != nil {
			return err
		}
		groupID, code, err := identitySelection(groups, input)
		if err != nil {
			return err
		}
		var group models.CRMGroup
		if groupID != "" {
			if group, err = resolveGroup(tx, tenant, groupID, code, false); err != nil {
				return err
			}
		}
		if order.Code != "" && order.CustomerMA != code {
			return errOrderCustomerMismatch
		}
		if code == row.CustomerCode && group.ID == row.CRMGroupID && strings.EqualFold(order.Code, row.OrderCode) {
			return nil
		}
		var sending int64
		if err := tx.Model(&models.DropshipNotice{}).Where("shipment_id = ? AND state = ?", row.ID, "sending").Count(&sending).Error; err != nil {
			return err
		}
		if sending > 0 {
			return errBusy // a notice is on its way to the old group
		}
		fields := map[string]any{
			"crm_group_id": group.ID, "customer_code": code, "channel_id": group.ChannelID, "zalo_group_id": group.ZaloGroupID,
			"order_code": order.Code, "assigned_by": user, "assigned_at": time.Now(),
			"version": gorm.Expr("version + 1"),
		}
		// The same group already heard about the parcel: telling it again
		// would repeat the notice.
		if group.ID != row.CRMGroupID {
			fields["tracking_notice"] = ""
			if !row.Sandbox && group.ID != "" {
				fields["tracking_notice"] = "queued"
				if err := readdressNotices(tx, row.ID); err != nil {
					return err
				}
			}
		}
		if !row.Sandbox && pickedUp(phaseOf(row)) {
			// The new customer's order hears about the pickup, if it has not.
			if err := queuePickup(tx, row.ID); err != nil {
				return err
			}
		}
		changed = true
		return tx.Model(&row).Updates(fields).Error
	})
	if err != nil {
		return current, err
	}
	if changed {
		publishShipmentChange(ctx, tenant)
	}
	return s.shipment(ctx, tenant, id)
}

// completeGroup adds a notice group to a parcel assigned without one; the
// group must serve the parcel's customer (and only that customer when the
// parcel is billed: debt notices name money). The group then hears about it.
func completeGroup(tx *gorm.DB, row models.DropshipShipment, groupID string, billed bool, fields map[string]any) (models.CRMGroup, error) {
	group, err := resolveGroup(tx, row.TenantID, groupID, row.CustomerCode, billed)
	if err != nil {
		return group, err
	}
	fields["crm_group_id"], fields["channel_id"], fields["zalo_group_id"] = group.ID, group.ChannelID, group.ZaloGroupID
	if !row.Sandbox {
		fields["tracking_notice"] = "queued"
		if err := readdressNotices(tx, row.ID); err != nil {
			return group, err
		}
	}
	return group, nil
}

// readdressNotices points the parcel's group notices at a new group: the
// tracking notice is queued again whatever became of it, and the ones still
// waiting go there too. Each gets a new id, because the id names the
// delivery (noticeTarget): a delivery to the old group must not stand in for
// the new one. The TB3.2 hand-over and the assignment attempt are no group
// notices.
func readdressNotices(tx *gorm.DB, shipmentID string) error {
	if err := queueNotice(tx, shipmentID, "tracking"); err != nil {
		return err
	}
	var jobs []models.DropshipNotice
	if err := tx.Where("shipment_id = ? AND kind NOT IN ? AND (kind = ? OR state = ?)",
		shipmentID, []string{pickupNotice, autoIdentityJob}, "tracking", "queued").Find(&jobs).Error; err != nil {
		return err
	}
	for _, job := range jobs {
		fields := map[string]any{"id": uuid.NewString()}
		if job.Kind == "tracking" {
			fields["state"], fields["next_attempt"], fields["message_id"], fields["unreachable_since"] = "queued", time.Now(), "", nil
		}
		if err := tx.Model(&models.DropshipNotice{}).Where("id = ? AND state <> ?", job.ID, "sending").Updates(fields).Error; err != nil {
			return err
		}
	}
	return nil
}
