package dropship

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

type IdentityInput struct {
	CustomerCode string `json:"customer_code"`
	CRMGroupID   string `json:"crm_group_id"`
	BillShipping bool   `json:"bill_shipping"`
}

var errIdentityChoice = &Fault{409, "dropship_identity_choice_required"}

func (s *Service) IdentityGroups(ctx context.Context, tenant string) ([]GroupView, error) {
	return s.Groups(ctx, tenant)
}

// identitySelection picks the customer code and, when one fits, the group
// that receives the shipment's notices. A code no group serves is kept with
// no group: notices are a surface, the code is what matters.
func identitySelection(groups []GroupView, input IdentityInput) (string, string, error) {
	groupID, code := strings.TrimSpace(input.CRMGroupID), strings.TrimSpace(input.CustomerCode)
	if groupID == "" && code == "" {
		return "", "", errInvalid
	}
	if groupID != "" {
		if _, err := uuid.Parse(groupID); err != nil {
			return "", "", errInvalid
		}
	}
	if len(code) > 50 || strings.ContainsAny(code, ",\x00\r\n") {
		return "", "", errInvalid
	}
	var candidates [][2]string
	for _, group := range groups {
		if groupID != "" && group.ID != groupID {
			continue
		}
		for _, linked := range group.CustomerCodes {
			if code == "" || code == linked {
				candidates = append(candidates, [2]string{group.ID, linked})
			}
		}
	}
	switch len(candidates) {
	case 0:
		if groupID == "" && code != "" {
			return "", code, nil
		}
		return "", "", errGroup
	case 1:
		return candidates[0][0], candidates[0][1], nil
	default:
		return "", "", errIdentityChoice
	}
}

func (s *Service) AssignIdentity(ctx context.Context, tenant, user, id string, input IdentityInput) (models.DropshipShipment, error) {
	var row models.DropshipShipment
	changed := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		row, err = lockedShipment(tx, tenant, id)
		if err != nil {
			return err
		}
		if row.Origin != carrierOrigin || row.State != "created" {
			return errState
		}
		if row.AssignedAt != nil {
			group, code := strings.TrimSpace(input.CRMGroupID), strings.TrimSpace(input.CustomerCode)
			if (group != "" || code != "") && (group == "" || group == row.CRMGroupID) &&
				(code == "" || code == row.CustomerCode) && input.BillShipping == row.BillShipping {
				return nil
			}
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
		if input.BillShipping {
			return &Fault{409, "dropship_carrier_fee_unverified"}
		}
		var group models.CRMGroup
		if groupID != "" {
			if group, err = resolveGroup(tx, tenant, groupID, code, false); err != nil {
				return err
			}
		}
		fields := map[string]any{
			"crm_group_id": group.ID, "customer_code": code, "channel_id": group.ChannelID,
			"zalo_group_id": group.ZaloGroupID, "assigned_by": user, "assigned_at": time.Now(),
			"bill_shipping": false, "debt_state": trackingOnly,
			"version": gorm.Expr("version + 1"),
		}
		if !row.Sandbox && group.ID != "" {
			fields["tracking_notice"] = "queued"
			if err := queueNotice(tx, row.ID, "tracking"); err != nil {
				return err
			}
		}
		changed = true
		return tx.Model(&row).Updates(fields).Error
	})
	if err != nil {
		return row, err
	}
	if changed {
		publishShipmentChange(ctx, tenant)
		return s.shipment(ctx, tenant, id)
	}
	return row, nil
}
