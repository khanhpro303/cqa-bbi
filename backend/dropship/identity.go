package dropship

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

type IdentityInput struct {
	CustomerCode string `json:"customer_code"`
	CRMGroupID   string `json:"crm_group_id"`
	// OrderCode links the Cloudify order the parcel carries. The order's
	// customer fills an empty CustomerCode and must match a given one.
	OrderCode string `json:"order_code"`
	// BillShipping bills the carrier's fee to the customer: the expense
	// voucher, the VietQR debt notice, then the receipt once paid.
	BillShipping bool `json:"bill_shipping"`
	// ExpectVersion, when set, is the version of the parcel the caller
	// checked (the staff assistant checks whose parcel it is): a parcel
	// changed since is refused, not overwritten.
	ExpectVersion *uint64 `json:"-"`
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

// AssignIdentity gives an imported parcel its customer, notice group,
// order and billing. A parcel already assigned can be completed (link its
// order, start billing a tracking-only parcel) but never changed.
func (s *Service) AssignIdentity(ctx context.Context, tenant, user, id string, input IdentityInput) (models.DropshipShipment, error) {
	input.CustomerCode, input.CRMGroupID, input.OrderCode = strings.TrimSpace(input.CustomerCode), strings.TrimSpace(input.CRMGroupID), strings.TrimSpace(input.OrderCode)
	current, err := s.shipment(ctx, tenant, id)
	if err != nil {
		return current, err
	}
	if current.Origin != carrierOrigin || current.State != "created" {
		return current, errState
	}
	if input.OrderCode != "" && current.OrderCode != "" && !strings.EqualFold(input.OrderCode, current.OrderCode) {
		return current, errState
	}
	// The order is read before the transaction: it may take a Cloudify call.
	// A parcel the carrier's reference already linked keeps that order, and
	// its customer is the one the parcel is assigned to.
	var order cloudifyorders.LinkedOrder
	if link := firstNonEmpty(current.OrderCode, input.OrderCode); link != "" && (current.AssignedAt == nil || current.OrderCode == "") {
		if order, err = s.findOrder(ctx, tenant, link); err != nil {
			return current, err
		}
		if order.Cancelled && current.OrderCode == "" {
			return current, errOrderCancelled
		}
		if order.CustomerMA == "" {
			return current, errOrderCustomerUnknown
		}
		if input.CustomerCode == "" && current.AssignedAt == nil {
			input.CustomerCode = order.CustomerMA
		}
		if code := firstNonEmpty(input.CustomerCode, current.CustomerCode); code != order.CustomerMA {
			return current, errOrderCustomerMismatch
		}
	}
	var accounting accountingScope
	var accountingErr error
	startBilling := input.BillShipping && !current.BillShipping
	if startBilling {
		if current.Sandbox {
			return current, errUnsupportedTenant
		}
		settings, err := s.AccountingSettings(ctx, tenant)
		if err != nil {
			return current, err
		}
		if !settings.Enabled {
			return current, errUnsupportedTenant
		}
		accounting, accountingErr = prepareAccounting(ctx, s.DB, tenant, s.Key)
	}
	var row models.DropshipShipment
	changed := false
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		row, err = lockedShipment(tx, tenant, id)
		if err != nil {
			return err
		}
		if row.Origin != carrierOrigin || row.State != "created" || input.ExpectVersion != nil && row.Version != *input.ExpectVersion {
			return errState
		}
		fields := map[string]any{}
		var group models.CRMGroup
		code := row.CustomerCode
		if row.AssignedAt != nil {
			// Completing: what is set stays as it is; a group may be added
			// to a parcel assigned without one.
			if input.CRMGroupID != "" && row.CRMGroupID != "" && input.CRMGroupID != row.CRMGroupID || input.CustomerCode != "" && input.CustomerCode != row.CustomerCode ||
				!input.BillShipping && row.BillShipping || input.OrderCode != "" && row.OrderCode != "" && !strings.EqualFold(input.OrderCode, row.OrderCode) {
				return errState
			}
			if startBilling && !row.BillShipping && row.DebtState != trackingOnly {
				return errState
			}
			if row.CRMGroupID == "" && input.CRMGroupID != "" {
				if group, err = completeGroup(tx, row, input.CRMGroupID, row.BillShipping || startBilling, fields); err != nil {
					return err
				}
			} else if row.CRMGroupID != "" {
				err := tx.Where("tenant_id = ? AND id = ?", tenant, row.CRMGroupID).Take(&group).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			}
		} else {
			groups, err := loadGroups(tx, tenant)
			if err != nil {
				return err
			}
			var groupID string
			if groupID, code, err = identitySelection(groups, input); err != nil {
				return err
			}
			if groupID != "" {
				if group, err = resolveGroup(tx, tenant, groupID, code, false); err != nil {
					return err
				}
			}
			fields = map[string]any{
				"crm_group_id": group.ID, "customer_code": code, "channel_id": group.ChannelID,
				"zalo_group_id": group.ZaloGroupID, "assigned_by": user, "assigned_at": time.Now(),
				"bill_shipping": false, "debt_state": trackingOnly,
			}
			if !row.Sandbox && group.ID != "" {
				fields["tracking_notice"] = "queued"
				if err := queueNotice(tx, row.ID, "tracking"); err != nil {
					return err
				}
			}
		}
		if input.OrderCode != "" && row.OrderCode != "" && !strings.EqualFold(input.OrderCode, row.OrderCode) ||
			order.Code == "" && row.OrderCode != current.OrderCode {
			// The parcel was linked to an order meanwhile: reload and look.
			return errState
		}
		if order.Code != "" && order.CustomerMA != code {
			return errOrderCustomerMismatch
		}
		linked := order.Code != "" && row.OrderCode == ""
		if linked {
			fields["order_code"] = order.Code
			row.OrderCode = order.Code
		}
		if (linked || row.AssignedAt == nil) && !row.Sandbox && pickedUp(phaseOf(row)) {
			// Assigned or linked after the pickup was seen: TB3.2 goes now,
			// once the parcel's customer and its order agree.
			if err := queuePickup(tx, row.ID); err != nil {
				return err
			}
		}
		if startBilling && !row.BillShipping {
			enabled, err := accountingEnabledLocked(ctx, tx, tenant)
			if err != nil {
				return err
			}
			if !enabled {
				return errUnsupportedTenant
			}
			if err := s.checkBilling(ctx, tx, tenant, row, code, group, accounting, accountingErr); err != nil {
				return err
			}
			fields["bill_shipping"] = true
			fields["debt_state"] = "awaiting_fee"
			fields["accounting_branch"] = accounting.Branch
			fields["accounting_scope"] = accounting.Fingerprint
		}
		if len(fields) == 0 {
			return nil
		}
		changed = true
		fields["version"] = gorm.Expr("version + 1")
		return tx.Model(&row).Updates(fields).Error
	})
	if err != nil {
		return row, err
	}
	if !changed {
		return row, nil
	}
	publishShipmentChange(ctx, tenant)
	if startBilling {
		// The fee is billed once the carrier confirms it and the billing
		// terms; read the parcel back now rather than wait for a webhook.
		if profile, ok := sourceProfile(row.Provider); ok && profile.CanRefresh {
			refreshCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			_, _ = s.Refresh(refreshCtx, tenant, id, "")
			cancel()
		}
	}
	return s.shipment(ctx, tenant, id)
}

// checkBilling holds billing an imported parcel to what a CQA booking needs:
// a customer known to the ERP, a group that may see money, the verified ERP
// setup and a VietQR account, and a parcel that went through.
func (s *Service) checkBilling(ctx context.Context, tx *gorm.DB, tenant string, row models.DropshipShipment, code string,
	group models.CRMGroup, accounting accountingScope, accountingErr error) error {
	if !supportsImportedBilling(row.Provider) || row.FeeReview || row.ExpenseRef != nil || row.PaymentRef != nil ||
		cancelledShipment(row.Provider, row.CarrierStatus) || voidStatus(row.Provider, row.CarrierStatus) || !feeCanArrive(row) {
		return &Fault{409, "dropship_shipment_not_billable"}
	}
	known, err := knownCustomer(tx, tenant, code)
	if err != nil {
		return err
	}
	if !known {
		return errCustomerUnknown
	}
	if group.ID != "" && crmowners.ChatHidesPrices(ctx, tx, tenant, group.ChannelID, group.ZaloGroupID) {
		return &Fault{409, "debt_group_hides_prices"}
	}
	if accountingErr != nil || checkAccountingScope(ctx, tx, tenant, s.Key, accounting) != nil {
		return &Fault{409, "dropship_erp_required"}
	}
	_, err = paymentAccount(tx, tenant)
	return err
}

// Only sources with a read-back or callback that verifies payer and COD can
// start automated billing for a booking created outside CQA.
func supportsImportedBilling(provider string) bool {
	return provider == "goship" || provider == "ghn" || provider == "ghtk"
}

// feeCanArrive: the expense is posted from a carrier update that confirms
// the fee and billing terms. A finished parcel gets no more webhooks, so it
// can be billed only when CQA can read it back from the carrier.
func feeCanArrive(row models.DropshipShipment) bool {
	if profile, ok := sourceProfile(row.Provider); ok && profile.CanRefresh {
		return true
	}
	info, ok := phaseInfo(phaseOf(row))
	return !ok || !info.Terminal
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
