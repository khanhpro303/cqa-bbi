package dropship

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// A parcel and the Cloudify order it carries. The link feeds the order's
// TB3.2 notice (the carrier picked the order up), the order code the AI and
// the vouchers name, and the customer an imported parcel is assigned to.

// pickupNotice is the job that hands a picked-up parcel's order to the
// Cloudify order notices (TB3.2). It sends nothing to the parcel's group.
const pickupNotice = "order_pickup"

var (
	errOrderUnknown          = &Fault{404, "dropship_order_unknown"}
	errOrderLookup           = &Fault{502, "dropship_order_lookup_failed"}
	errOrderCancelled        = &Fault{409, "dropship_order_cancelled"}
	errOrderCustomerUnknown  = &Fault{409, "dropship_order_customer_unknown"}
	errOrderCustomerMismatch = &Fault{409, "dropship_order_customer_mismatch"}
)

// orderCodeRef is a shop order code: Cloudify's own ("ĐH000016",
// "DHWS060343") or a code staff typed. Letters of any script, digits and
// plain separators, at most 64 characters like the order_code column.
var orderCodeRef = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._/-]{0,63}$`)

func validOrderCode(code string) bool {
	return orderCodeRef.MatchString(code)
}

// pickedUp: the carrier has the parcel and it is on its way to the customer.
func pickedUp(phase string) bool {
	return phase == PhaseInTransit || phase == PhaseDelivering
}

// CarrierPickupEligible checks the shipping inbox's current state for TB3.2.
func CarrierPickupEligible(row models.DropshipShipment) bool {
	return !row.Sandbox && row.State == "created" && (row.Origin != carrierOrigin || row.AssignedAt != nil) &&
		strings.TrimSpace(row.CustomerCode) != "" && pickedUp(phaseOf(row))
}

// linkedOrderCandidate is the code that names the parcel's Cloudify order:
// the linked order, else the reference staff typed when booking in CQA
// ("Mã đơn/phiếu Cloudify"), else the shop's order code the carrier reports
// for a parcel booked outside CQA (Goship order_id).
func linkedOrderCandidate(row models.DropshipShipment) string {
	switch {
	case row.OrderCode != "":
		return row.OrderCode
	case row.Origin != carrierOrigin:
		return strings.TrimSpace(row.OrderReference)
	default:
		return strings.TrimSpace(row.CarrierReference)
	}
}

// shipmentOrderLabel is how notices and vouchers name the parcel's order.
func shipmentOrderLabel(row models.DropshipShipment) string {
	if row.OrderCode != "" {
		return row.OrderCode
	}
	if row.Origin != carrierOrigin {
		return row.OrderReference
	}
	if row.CarrierReference != "" {
		return row.CarrierReference
	}
	return displayCode(row)
}

// orderFetcher reads orders from the tenant's Cloudify; nil when the tenant
// has not connected it (the watcher's orders are still read). Settings that
// cannot be read are an error: the lookup is retried, not answered "none".
func (s *Service) orderFetcher(tenant string) (cloudifyorders.Fetcher, error) {
	fetcher, err := cloudifyorders.NewCloudifyFetcher(s.DB, tenant, s.Key)
	if errors.Is(err, cloudifyorders.ErrNotConfigured) {
		return nil, nil
	}
	return fetcher, err
}

// findOrder reads the Cloudify order with this code.
func (s *Service) findOrder(ctx context.Context, tenant, code string) (cloudifyorders.LinkedOrder, error) {
	code = strings.TrimSpace(code)
	if !validOrderCode(code) {
		return cloudifyorders.LinkedOrder{}, errInvalid
	}
	fetcher, err := s.orderFetcher(tenant)
	if err != nil {
		return cloudifyorders.LinkedOrder{}, errOrderLookup
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	order, found, err := cloudifyorders.FindLinkedOrder(lookupCtx, s.DB, tenant, code, fetcher)
	switch {
	case errors.Is(err, cloudifyorders.ErrOrderAmbiguous):
		return order, &Fault{409, "dropship_order_ambiguous"}
	case err != nil:
		return order, errOrderLookup
	case !found:
		return order, errOrderUnknown
	}
	return order, nil
}

// OrderLink is what the assignment form shows about an order code.
type OrderLink struct {
	OrderCode      string `json:"order_code"`
	CustomerCode   string `json:"customer_code"`
	CustomerName   string `json:"customer_name,omitempty"`
	Cancelled      bool   `json:"cancelled"`
	OnDeliveryList bool   `json:"on_delivery_list"`
}

// OrderLink reads the order a parcel could be linked to, so staff see whose
// order it is before assigning.
func (s *Service) OrderLink(ctx context.Context, tenant, code string) (OrderLink, error) {
	order, err := s.findOrder(ctx, tenant, code)
	if err != nil {
		return OrderLink{}, err
	}
	onList, err := cloudifyorders.OrderOnDeliveryList(ctx, s.DB, tenant, order.Code, time.Now())
	if err != nil {
		return OrderLink{}, err
	}
	return OrderLink{
		OrderCode: order.Code, CustomerCode: order.CustomerMA, CustomerName: order.CustomerName,
		Cancelled: order.Cancelled, OnDeliveryList: onList,
	}, nil
}

// queuePickup (re)opens the parcel's TB3.2 hand-over: a parcel linked to
// its order after the pickup was seen gets its notice then.
func queuePickup(tx *gorm.DB, shipmentID string) error {
	if err := queueNotice(tx, shipmentID, pickupNotice); err != nil {
		return err
	}
	return tx.Model(&models.DropshipNotice{}).
		Where("shipment_id = ? AND kind = ? AND state = ?", shipmentID, pickupNotice, "skipped").
		Updates(map[string]any{"state": "queued", "next_attempt": time.Now(), "unreachable_since": nil}).Error
}

// handOverPickup turns a picked-up parcel into its order's TB3.2 notice.
// The notice itself is sent by the Cloudify order notices, which re-check
// the switches and the delivery lists before sending. Only a parcel with a
// customer goes: a carrier's free-text reference alone never decides whose
// order a parcel carries, so an imported parcel waits for staff to assign
// it (assignment reopens the hand-over).
func (s *Service) handOverPickup(ctx context.Context, job models.DropshipNotice, row models.DropshipShipment) error {
	database := s.DB.WithContext(ctx)
	skip := func() error {
		return database.Transaction(func(tx *gorm.DB) error {
			current, err := lockedShipment(tx, row.TenantID, row.ID)
			if errors.Is(err, errMissing) {
				return tx.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
			}
			if err != nil || current.Version != row.Version {
				return err
			}
			return tx.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
		})
	}
	if !CarrierPickupEligible(row) {
		return skip()
	}
	settings, err := cloudifyorders.LoadSettings(database, row.TenantID)
	if err != nil {
		return s.retryPickup(ctx, job)
	}
	if !settings.Delivery.WatchEnabled || !settings.Notifies(cloudifyorders.KindDeliveryCarrier) {
		return skip()
	}
	code := linkedOrderCandidate(row)
	if !validOrderCode(code) {
		return skip()
	}
	order, err := s.findOrder(ctx, row.TenantID, code)
	if errors.Is(err, errOrderLookup) {
		return s.retryPickup(ctx, job)
	}
	if err != nil || order.Cancelled || order.CustomerMA == "" || strings.TrimSpace(row.CustomerCode) != order.CustomerMA {
		// No order, or an order of another customer than the parcel's:
		// the reference does not name this parcel's order.
		return skip()
	}
	now := time.Now()
	onList, err := cloudifyorders.OrderOnDeliveryList(ctx, database, row.TenantID, order.Code, now)
	if err != nil {
		return s.retryPickup(ctx, job)
	}
	if onList {
		return skip() // TB3 told the customer
	}
	err = database.Transaction(func(tx *gorm.DB) error {
		current, err := lockedShipment(tx, row.TenantID, row.ID)
		if err != nil {
			return err
		}
		// A new assignment or carrier status may have arrived during the lookup.
		// Let the queued job read that version on its next pass.
		if current.Version != row.Version {
			return nil
		}
		if !CarrierPickupEligible(current) || current.OrderCode != "" && current.OrderCode != order.Code ||
			strings.TrimSpace(current.CustomerCode) != order.CustomerMA {
			return tx.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
		}
		event, _, err := cloudifyorders.QueueCarrierPickup(ctx, tx, row.TenantID, order, cloudifyorders.CarrierPickup{
			ShipmentID: current.ID, Carrier: shipmentCarrierName(current), TrackingCode: displayCode(current), TrackingURL: current.TrackingURL,
		}, now)
		if err != nil {
			return err
		}
		if current.OrderCode == "" {
			if err := tx.Model(&current).Updates(map[string]any{"order_code": order.Code, "version": gorm.Expr("version + 1")}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&job).Where("state = ?", "queued").Updates(map[string]any{"state": "sent", "message_id": "event:" + event.ID}).Error
	})
	if err != nil {
		log.Printf("[dropship] tenant=%s shipment=%s TB3.2 hand-over failed: %v", row.TenantID, row.ID, err)
		return s.retryPickup(ctx, job)
	}
	return nil
}

// retryPickup waits for Cloudify or the database to answer again, for up to
// noticePatience from the first failure. It records the wait with a context
// of its own: the job's may have run out on the slow lookup.
func (s *Service) retryPickup(ctx context.Context, job models.DropshipNotice) error {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	database := s.DB.WithContext(recordCtx)
	now := time.Now()
	if job.UnreachableSince == nil {
		return database.Model(&job).Where("state = ?", "queued").
			Updates(map[string]any{"unreachable_since": now, "next_attempt": now.Add(time.Minute)}).Error
	}
	waited := now.Sub(*job.UnreachableSince)
	if waited > noticePatience {
		return database.Model(&job).Where("state = ?", "queued").Update("state", "skipped").Error
	}
	return database.Model(&job).Where("state = ?", "queued").Update("next_attempt", now.Add(min(max(waited/12, time.Minute), 30*time.Minute))).Error
}
