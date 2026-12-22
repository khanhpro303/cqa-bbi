package dropship

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	carrierOrigin    = "carrier"
	awaitingIdentity = "awaiting_identity"
	trackingOnly     = "tracking_only"
)

func carrierShipmentKey(connectionID, code string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(connectionID+"\x00"+strings.ToUpper(code))))
}

func publishShipmentChange(ctx context.Context, tenant string) {
	signalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	realtime.Publish(signalCtx, tenant, realtime.EventDropshipShipmentsUpdated)
}

func (s *Service) saveCarrier(ctx context.Context, row models.DropshipShipment, order CarrierOrder) (models.DropshipShipment, error) {
	return s.syncCarrier(ctx, row, order, false, nil)
}

func (s *Service) syncCarrier(ctx context.Context, hint models.DropshipShipment, order CarrierOrder, bookingResponse bool, verifiedConnection *models.DropshipConnection) (models.DropshipShipment, error) {
	if !validCarrierOrder(order) || len(order.Reference) > 100 || strings.ContainsAny(order.Reference, "\x00\r\n") {
		return hint, errLookup
	}
	if order.UpdatedAt != nil {
		at := order.UpdatedAt.UTC().Truncate(time.Millisecond)
		order.UpdatedAt = &at
	}
	source := order.Source
	switch {
	case bookingResponse:
		source = sourceBooking
	case source == "":
		source = sourceLookup
	}
	var row models.DropshipShipment
	changed := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The connection lock orders manual creation, authenticated webhooks,
		// and carrier-code adoption without holding a lock over HTTP requests.
		var connection models.DropshipConnection
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", hint.ConnectionID, hint.TenantID).
			Take(&connection).Error; err != nil {
			return err
		}
		if verifiedConnection != nil && (connection.ShopID != verifiedConnection.ShopID ||
			!bytes.Equal(connection.Token, verifiedConnection.Token) ||
			!bytes.Equal(connection.PartnerCode, verifiedConnection.PartnerCode) ||
			!bytes.Equal(connection.WebhookSecret, verifiedConnection.WebhookSecret)) {
			return errBusy
		}
		key := carrierShipmentKey(connection.ID, order.Code)
		var existingCode models.DropshipShipment
		err := tx.Where("connection_id = ? AND (carrier_key = ? OR carrier_code = ?)", connection.ID, key, order.Code).
			Order("created_at, id").Take(&existingCode).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if hint.ID != "" {
			row, err = lockedShipment(tx, hint.TenantID, hint.ID)
			if err != nil {
				return err
			}
			if row.ConnectionID != connection.ID {
				return errLookup
			}
		} else if order.Reference != "" {
			err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("connection_id = ? AND client_ref = ? AND origin <> ?",
				connection.ID, order.Reference, carrierOrigin).Take(&row).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		if row.ID == "" && existingCode.ID != "" {
			row, err = lockedShipment(tx, connection.TenantID, existingCode.ID)
			if err != nil {
				return err
			}
		}
		if row.ID == "" {
			if !connection.Enabled {
				return nil
			}
			if connection.Provider == "viettelpost" {
				// Viettel has no verified lookup of a timed-out booking. A callback
				// without a matching reference may be that booking. Require redelivery
				// after the existing reservation is reconciled before importing it.
				var pending models.DropshipShipment
				err := tx.Select("id").Where("connection_id = ? AND origin <> ? AND state IN ? AND (carrier_code IS NULL OR carrier_code = '')",
					connection.ID, carrierOrigin, []string{"creating", "unconfirmed"}).Take(&pending).Error
				if err == nil {
					return errBusy
				}
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
			}
			if order.Status == "" {
				return errLookup
			}
			id := uuid.NewString()
			row = models.DropshipShipment{
				ID: id, TenantID: connection.TenantID, ConnectionID: connection.ID,
				RequestID: id, ClientRef: "RX" + strings.ToUpper(strings.ReplaceAll(id, "-", "")[:24]),
				Origin: carrierOrigin, Sandbox: connection.Sandbox, Provider: connection.Provider,
				OrderReference: "EXT-" + id, CarrierCode: order.Code, CarrierReference: order.Reference,
				CarrierKey: &key, CarrierStatus: order.Status, CarrierUpdatedAt: order.UpdatedAt, CarrierFee: order.Fee,
				State: "created", DebtState: awaitingIdentity,
				Carrier: order.Carrier, TrackingCode: clip(order.TrackingCode, 100), TrackingURL: safeTrackingURL(order.TrackingURL),
				StatusLabel: clip(order.StatusLabel, 160),
			}
			if details, ok := mergeDetails(nil, order.Details); ok {
				row.Details = details
			}
			changed = true
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			// An imported parcel has no customer yet: its TB3.2 hand-over is
			// queued when staff assign it.
			_, err := recordEvents(tx, row, order, source)
			return err
		}
		if !bookingResponse && awaitingBookingResponse(row) {
			return errBusy
		}
		if abandonedCode(row, order.Code) {
			// A booking attempt the carrier refused and CQA cancelled.
			return nil
		}
		if row.CarrierCode != "" && row.CarrierCode != order.Code ||
			row.Origin != carrierOrigin && order.Reference != "" && row.ClientRef != order.Reference {
			return errLookup
		}
		if existingCode.ID != "" && existingCode.ID != row.ID {
			existingCode, err = lockedShipment(tx, connection.TenantID, existingCode.ID)
			if err != nil {
				return err
			}
			if existingCode.Origin != carrierOrigin || existingCode.AssignedAt != nil {
				return errReference
			}
			// A callback without a usable client reference can precede the create
			// response. Adopt its data and timeline into the CQA reservation
			// before billing.
			if err := adoptEvents(tx, existingCode.ID, row.ID); err != nil {
				return err
			}
			// The reservation queues its own notices from the adopted status.
			if err := tx.Where("shipment_id = ?", existingCode.ID).Delete(&models.DropshipNotice{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&existingCode).Error; err != nil {
				return err
			}
			order.Status = existingCode.CarrierStatus
			order.UpdatedAt = existingCode.CarrierUpdatedAt
			if existingCode.CarrierFee != nil {
				order.Fee = existingCode.CarrierFee
			}
		}
		if row.CarrierCode == order.Code {
			if order.UpdatedAt != nil && row.CarrierUpdatedAt != nil && order.UpdatedAt.Before(*row.CarrierUpdatedAt) {
				// A late delivery still belongs on the timeline.
				changed, err = recordEvents(tx, row, order, source)
				return err
			}
			if holdsFinishedStatus(row, order) {
				// Without a newer time an event cannot move a finished
				// shipment: it joins the timeline, while its fee and billing
				// terms still go through the checks below.
				if changed, err = recordEvents(tx, row, order, source); err != nil {
					return err
				}
				order.Status, order.UpdatedAt, order.StatusLabel, order.Phase = "", nil, "", ""
				order.Events, order.Details = nil, nil
			}
			if bookingResponse {
				order.Status = ""
				order.UpdatedAt = nil
				if row.CarrierFee != nil {
					order.Fee = nil
				}
			}
			if row.Provider == "viettelpost" && viettelTerminal(row.CarrierStatus) && order.Status != row.CarrierStatus {
				order.Status = ""
			}
		}
		updated, err := applyCarrierUpdate(tx, row, order, key)
		if err != nil {
			return err
		}
		added, err := recordEvents(tx, row, order, source)
		changed = changed || updated || added
		return err
	})
	if err != nil {
		return hint, err
	}
	if changed {
		publishShipmentChange(ctx, row.TenantID)
		return s.shipment(ctx, row.TenantID, row.ID)
	}
	return row, nil
}

// bookingInFlight bounds how long callbacks wait for a booking reply; a
// booking stuck longer than this is no longer in flight.
const bookingInFlight = 2 * time.Minute

func awaitingBookingResponse(row models.DropshipShipment) bool {
	profile, _ := sourceProfile(row.Provider)
	return profile.cancel != nil && row.State == "creating" && time.Since(row.UpdatedAt) < bookingInFlight
}

func applyCarrierUpdate(tx *gorm.DB, row models.DropshipShipment, order CarrierOrder, key string) (bool, error) {
	fields := make(map[string]any)
	if row.CarrierCode != order.Code || row.State != "created" {
		fields["state"] = "created"
		fields["carrier_code"] = order.Code
	}
	if row.CarrierKey == nil {
		fields["carrier_key"] = key
	}
	if order.Reference != "" && row.CarrierReference != order.Reference {
		fields["carrier_reference"] = order.Reference
	}
	if order.UpdatedAt != nil && (row.CarrierUpdatedAt == nil || !order.UpdatedAt.Equal(*row.CarrierUpdatedAt)) {
		fields["carrier_updated_at"] = order.UpdatedAt
	}
	if order.Status != "" && row.CarrierStatus != order.Status {
		fields["carrier_status"] = order.Status
	}
	if order.Status != "" && row.StatusLabel != clip(order.StatusLabel, 160) {
		fields["status_label"] = clip(order.StatusLabel, 160)
	}
	if order.Carrier != "" && row.Carrier != order.Carrier {
		fields["carrier"] = order.Carrier
	}
	if code := clip(order.TrackingCode, 100); code != "" && row.TrackingCode != code {
		fields["tracking_code"] = code
	}
	if link := safeTrackingURL(order.TrackingURL); link != "" && row.TrackingURL != link {
		fields["tracking_url"] = link
	}
	if details, ok := mergeDetails(row.Details, order.Details); ok {
		fields["details"] = details
	}
	fee := row.CarrierFee
	if order.Fee != nil && (fee == nil || *fee != *order.Fee) {
		fields["carrier_fee"] = *order.Fee
		fee = order.Fee
	}

	// A tracking-only booking stays that way across callbacks and later
	// changes to the company's accounting preference.
	billable := row.DebtState != trackingOnly && (row.Origin != carrierOrigin || row.BillShipping)
	needsReview := billable && needsCarrierFeeReview(row, order)
	if needsReview {
		fields["fee_review"] = true
		fields["debt_state"] = "shipment_fee_review"
	}
	assigned := row.Origin != carrierOrigin || row.AssignedAt != nil
	if assigned && !row.Sandbox && row.CarrierCode == "" && hasNoticeGroup(row) {
		fields["tracking_notice"] = "queued"
		if err := queueNotice(tx, row.ID, "tracking"); err != nil {
			return false, err
		}
	}
	// An imported booking must confirm the fee and billing terms together.
	// Goship also requires a current fee for bookings created in CQA.
	confirmedFee := row.Provider != "goship" && row.Origin != carrierOrigin || order.Fee != nil
	if row.Origin == carrierOrigin && !supportsImportedBilling(row.Provider) {
		confirmedFee = false
	}
	if assigned && billable && !row.Sandbox && row.DebtState == "awaiting_fee" && !needsReview && !row.FeeReview && !order.BillingTermsUnknown && confirmedFee {
		if err := addShippingExpense(tx, row, fee, fields); err != nil {
			return false, err
		}
	}
	// The carrier picked the parcel up: its order's TB3.2 notice. An
	// imported parcel gets it once staff assign it.
	if assigned && !row.Sandbox && order.Status != "" && order.Status != row.CarrierStatus && pickedUp(projectedPhase(row, order.Status, fields)) {
		if err := queueNotice(tx, row.ID, pickupNotice); err != nil {
			return false, err
		}
	}
	if assigned && !row.Sandbox && hasNoticeGroup(row) && order.Status != "" && order.Status != row.CarrierStatus {
		if kind := carrierMilestone(row.Provider, order.Status); kind != "" && milestoneAgrees(row, order.Status, fields) {
			if err := queueNotice(tx, row.ID, kind); err != nil {
				return false, err
			}
		}
	}
	if len(fields) == 0 {
		return false, nil
	}
	fields["version"] = gorm.Expr("version + 1")
	return true, tx.Model(&row).Updates(fields).Error
}

func addShippingExpense(tx *gorm.DB, row models.DropshipShipment, fee *int64, fields map[string]any) error {
	if fee == nil || *fee <= 0 {
		return nil
	}
	account, err := paymentAccount(tx, row.TenantID)
	if errors.Is(err, errBank) {
		return nil // a later confirmed carrier update can retry after configuration
	}
	if err != nil {
		return err
	}
	job := newVoucherJob(row, "expense", *fee, pkg.ToVN(time.Now()), account, "")
	if err := tx.Create(&job).Error; err != nil {
		return err
	}
	fields["debt_state"] = "expense_queued"
	fields["payment_account_suffix"] = paymentAccountSuffix(job.BankAccount)
	return nil
}
