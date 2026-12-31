package dropship

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// A parcel booked outside CQA arrives with the shop's order code the carrier
// reports (Goship order_id). When that code names exactly one recent
// Cloudify order and the order's customer has at most one notice group, CQA
// assigns the parcel itself, as staff would: tracking only, never billed.
// Anything less certain waits for staff, who can also correct an
// assignment that went wrong (ReplaceIdentity).

const (
	// autoIdentityJob is the parcel's one assignment attempt, kept with its
	// notices: queued while it may still succeed, "sent" once assigned,
	// "skipped" with the reason in message_id.
	autoIdentityJob = "auto_identity"
	// assignedByAuto and assignedByAI stand in assigned_by when no person
	// assigned the parcel: CQA from its order code, or a staff chat assistant
	// that does not know its sender. Until 2026-12-31 it also stood for staff
	// without a CQA account, who are now named by their whitelist record.
	assignedByAuto = "auto"
	assignedByAI   = "ai"
)

// autoIdentity bounds: an order is the parcel's when it was created at most
// orderWindow before the parcel (a typo rarely names a recent order); an
// order Cloudify does not know yet is asked again for lookupHorizon.
const (
	orderWindow       = 30 * 24 * time.Hour
	orderClockSkew    = 48 * time.Hour
	lookupHorizon     = 72 * time.Hour
	autoIdentityBatch = 20
	autoPassBudget    = 15 * time.Second
	autoJobTimeout    = 10 * time.Second
)

func assignedVia(row models.DropshipShipment) string {
	if row.AssignedAt == nil {
		return ""
	}
	switch row.AssignedBy {
	case assignedByAuto, assignedByAI:
		return row.AssignedBy
	}
	return ""
}

// queueAutoIdentity opens an attempt for the imported parcels that have
// none: unassigned, with an order code, from the last month.
func (s *Service) queueAutoIdentity(ctx context.Context) error {
	var ids []string
	err := s.DB.WithContext(ctx).Model(&models.DropshipShipment{}).
		Where("origin = ? AND state = ? AND assigned_at IS NULL AND carrier_reference <> '' AND created_at >= ?",
			carrierOrigin, "created", time.Now().Add(-orderWindow)).
		Where("NOT EXISTS (SELECT 1 FROM dropship_notices WHERE dropship_notices.shipment_id = dropship_shipments.id AND dropship_notices.kind = ?)", autoIdentityJob).
		Order("created_at").Limit(autoIdentityBatch).Pluck("id", &ids).Error
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := queueNotice(s.DB.WithContext(ctx), id, autoIdentityJob); err != nil {
			return err
		}
	}
	return nil
}

// drainAutoIdentity runs the due attempts within a time budget, after the
// notices: a slow Cloudify never holds a notice back.
func (s *Service) drainAutoIdentity(ctx context.Context) error {
	if err := s.queueAutoIdentity(ctx); err != nil {
		return err
	}
	var jobs []models.DropshipNotice
	if err := s.DB.WithContext(ctx).Where("state = ? AND next_attempt <= ? AND kind = ?", "queued", time.Now(), autoIdentityJob).
		Order("next_attempt, id").Limit(autoIdentityBatch).Find(&jobs).Error; err != nil {
		return err
	}
	deadline := time.Now().Add(autoPassBudget)
	for _, job := range jobs {
		left := time.Until(deadline)
		if left <= 0 {
			break
		}
		jobCtx, cancel := context.WithTimeout(ctx, min(left, autoJobTimeout))
		err := s.runAutoIdentity(jobCtx, job)
		cancel()
		if err != nil {
			log.Printf("[dropship] could not advance assignment %s", job.ID)
		}
	}
	return nil
}

// autoDecision is what one attempt concluded.
type autoDecision struct {
	input  IdentityInput
	reason string // why it was not assigned; "" when it was
	retry  bool   // the answer may change: ask again later
}

func (s *Service) runAutoIdentity(ctx context.Context, job models.DropshipNotice) error {
	// The outcome is recorded with a context of its own: the attempt's may
	// have run out on a slow Cloudify, and an unrecorded wait would make the
	// job due again at once.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	record := s.DB.WithContext(recordCtx)
	finish := func(state, note string) error {
		return record.Model(&job).Where("state = ?", "queued").
			Updates(map[string]any{"state": state, "message_id": clip(note, 150)}).Error
	}
	// later asks again while the answer may still change, then gives up.
	later := func(row models.DropshipShipment, reason string, wait time.Duration) error {
		if time.Since(row.CreatedAt) >= lookupHorizon {
			return finish("skipped", reason)
		}
		return record.Model(&job).Where("state = ?", "queued").
			Updates(map[string]any{"next_attempt": time.Now().Add(wait), "message_id": clip(reason, 150)}).Error
	}
	var row models.DropshipShipment
	if err := s.DB.WithContext(ctx).Where("id = ?", job.ShipmentID).Take(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return finish("skipped", "gone")
	} else if err != nil {
		return err
	}
	decision := s.decideIdentity(ctx, row)
	if decision.reason != "" {
		if decision.retry {
			return later(row, decision.reason, min(max(time.Since(job.CreatedAt)/4, 10*time.Minute), 6*time.Hour))
		}
		return finish("skipped", decision.reason)
	}
	_, err := s.AssignIdentity(ctx, row.TenantID, assignedByAuto, row.ID, decision.input)
	var fault *Fault
	switch {
	case err == nil:
		return finish("sent", "assigned:"+decision.input.CustomerCode)
	case errors.Is(err, errOrderLookup) || errors.Is(err, errBusy) || ctx.Err() != nil:
		return later(row, "assign_retry", 10*time.Minute)
	case errors.As(err, &fault):
		return finish("skipped", fault.Code)
	default:
		return err
	}
}

// decideIdentity tells whether the parcel's order code names its customer
// beyond doubt, and with which group.
func (s *Service) decideIdentity(ctx context.Context, row models.DropshipShipment) autoDecision {
	if row.Origin != carrierOrigin || row.State != "created" || row.AssignedAt != nil {
		return autoDecision{reason: "not_waiting"}
	}
	code := strings.TrimSpace(row.CarrierReference)
	if !validOrderCode(code) {
		return autoDecision{reason: "no_order_code"}
	}
	order, err := s.findOrder(ctx, row.TenantID, code)
	switch {
	case errors.Is(err, errOrderLookup):
		return autoDecision{reason: "order_lookup_failed", retry: true}
	case errors.Is(err, errOrderUnknown):
		// Cloudify may learn the order after the carrier does.
		return autoDecision{reason: "order_unknown", retry: true}
	case err != nil:
		return autoDecision{reason: "order_ambiguous"}
	case order.Cancelled:
		return autoDecision{reason: "order_cancelled"}
	case order.CustomerMA == "":
		return autoDecision{reason: "order_customer_unknown"}
	}
	// The parcel's age is the carrier's: CQA may learn of it days later (a
	// lost webhook read back by the sync), so its earliest carrier event
	// counts when it is older than the row.
	born := row.CreatedAt
	var first struct{ At *time.Time }
	if err := s.DB.WithContext(ctx).Model(&models.DropshipShipmentEvent{}).Where("shipment_id = ?", row.ID).
		Select("MIN(at) AS at").Scan(&first).Error; err != nil {
		return autoDecision{reason: "events_unavailable", retry: true}
	}
	if first.At != nil && !first.At.IsZero() && first.At.Before(born) {
		born = *first.At
	}
	created, ok := cloudifyorders.ListTime(order.Date)
	if !ok || created.Before(born.Add(-orderWindow)) || created.After(born.Add(orderClockSkew)) {
		return autoDecision{reason: "order_not_recent"}
	}
	groups, err := loadGroups(s.DB.WithContext(ctx), row.TenantID)
	if err != nil {
		return autoDecision{reason: "groups_unavailable", retry: true}
	}
	var serving []string
	for _, group := range groups {
		for _, linked := range group.CustomerCodes {
			if linked == order.CustomerMA {
				serving = append(serving, group.ID)
			}
		}
	}
	if len(serving) > 1 {
		// Which group hears about the parcel is staff's choice.
		return autoDecision{reason: "several_groups"}
	}
	input := IdentityInput{CustomerCode: order.CustomerMA, OrderCode: order.Code}
	if len(serving) == 1 {
		input.CRMGroupID = serving[0]
	}
	return autoDecision{input: input}
}
