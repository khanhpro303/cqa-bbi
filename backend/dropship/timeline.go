package dropship

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ShipmentEvent is one status change a source reports, before it is stored
// on the timeline.
type ShipmentEvent struct {
	Code        string
	Label       string
	Description string
	Phase       string
	At          *time.Time
}

// Event sources on the timeline.
const (
	sourceWebhook = "webhook"
	sourceLookup  = "lookup"
	sourceBooking = "booking"
)

// internalDetail keys start with "_": they steer the phase and are never
// shown or given to the AI.
const detailPhaseHint = "_phase"

const (
	maxDetailKeys  = 60
	maxDetailText  = 500
	maxEventsBatch = 60
)

func clip(value string, limit int) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\x00", ""))
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// eventKey deduplicates one status at one moment, whichever source reports
// it. A status without a time is recorded once.
func eventKey(code string, at *time.Time) string {
	stamp := ""
	if at != nil {
		stamp = fmt.Sprint(at.UTC().Unix())
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(code+"\x00"+stamp)))
}

// recordEvents adds the order's status changes to the shipment's timeline
// and reports whether any was new.
func recordEvents(tx *gorm.DB, row models.DropshipShipment, order CarrierOrder, source string) (bool, error) {
	events := order.Events
	if len(events) == 0 && order.Status != "" {
		events = []ShipmentEvent{{Code: order.Status, Label: order.StatusLabel, Phase: order.Phase, At: order.UpdatedAt}}
	}
	if len(events) > maxEventsBatch {
		events = events[len(events)-maxEventsBatch:]
	}
	added := false
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, event := range events {
		code := clip(event.Code, 100)
		if code == "" {
			continue
		}
		def, _ := statusOf(row.Provider, code)
		label := clip(event.Label, 160)
		if label == "" {
			label = def.Label
		}
		if label == "" {
			label = code
		}
		phase := event.Phase
		if phase == "" {
			phase = def.Phase
		}
		at := now
		if event.At != nil {
			at = event.At.UTC().Truncate(time.Millisecond)
		}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DropshipShipmentEvent{
			ID: uuid.NewString(), TenantID: row.TenantID, ShipmentID: row.ID, Key: eventKey(code, event.At),
			At: at, Code: code, Label: label, Phase: clip(phase, 24), Description: clip(event.Description, 500), Source: source,
		})
		if result.Error != nil {
			return added, result.Error
		}
		added = added || result.RowsAffected > 0
	}
	return added, nil
}

// mergeDetails applies updates (nil removes a key) to the stored details.
func mergeDetails(stored []byte, updates map[string]any) ([]byte, bool) {
	if len(updates) == 0 {
		return stored, false
	}
	current := decodeDetails(stored)
	changed := false
	for key, value := range updates {
		key = clip(key, 64)
		if key == "" {
			continue
		}
		if text, ok := value.(string); ok {
			value = clip(text, maxDetailText)
			if value == "" {
				value = nil
			}
		}
		old, exists := current[key]
		if value == nil {
			if exists {
				delete(current, key)
				changed = true
			}
			continue
		}
		if exists && fmt.Sprint(old) == fmt.Sprint(value) {
			continue
		}
		if !exists && len(current) >= maxDetailKeys {
			continue
		}
		current[key] = value
		changed = true
	}
	if !changed {
		return stored, false
	}
	data, err := json.Marshal(current)
	if err != nil {
		return stored, false
	}
	return data, true
}

func decodeDetails(stored []byte) map[string]any {
	current := map[string]any{}
	if len(stored) != 0 {
		_ = json.Unmarshal(stored, &current)
	}
	return current
}

// phaseOf places a shipment on the common journey.
func phaseOf(row models.DropshipShipment) string {
	switch row.State {
	case "creating", "unconfirmed":
		return PhaseBooked
	case "rejected":
		return PhaseException
	}
	details := decodeDetails(row.Details)
	if truthy(details["is_lost"]) {
		return PhaseException
	}
	if def, ok := statusOf(row.Provider, row.CarrierStatus); ok {
		// Settlement codes (Goship 909-913) follow delivered and returned
		// parcels alike; the return flag tells them apart.
		if def.Phase == PhaseDelivered && truthy(details["is_return"]) {
			return PhaseReturned
		}
		return def.Phase
	}
	if hint, ok := details[detailPhaseHint].(string); ok {
		if _, known := phaseInfo(hint); known {
			return hint
		}
	}
	if row.CarrierStatus == "" {
		return PhaseBooked
	}
	return PhaseUnknown
}

func truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case int:
		return v != 0
	case int64:
		return v != 0
	case string:
		return v == "1" || strings.EqualFold(v, "true")
	}
	return false
}

// statusLabel is how a shipment's status reads to people: the source's own
// wording, else the catalog's, else the code.
func statusLabel(row models.DropshipShipment) string {
	if row.State != "created" {
		return ""
	}
	if row.StatusLabel != "" {
		return row.StatusLabel
	}
	if def, ok := statusOf(row.Provider, row.CarrierStatus); ok {
		return def.Label
	}
	return row.CarrierStatus
}

// shipmentCarrier is the brand that moves the parcel.
func shipmentCarrier(row models.DropshipShipment) string {
	if row.Carrier != "" {
		return row.Carrier
	}
	if profile, ok := sourceProfile(row.Provider); ok && profile.Kind == "direct" {
		return profile.Brand
	}
	return row.Provider
}

// displayCode is the code people track the parcel with: the carrier's own
// code when the source is an aggregator.
func displayCode(row models.DropshipShipment) string {
	if row.TrackingCode != "" {
		return row.TrackingCode
	}
	return row.CarrierCode
}

// ShipmentView is a shipment as the web UI and the AI read it: the stored
// row with its phase, labels and details resolved through the catalog.
type ShipmentView struct {
	models.DropshipShipment
	Phase        string         `json:"phase"`
	StatusText   string         `json:"status_label"`
	Brand        string         `json:"carrier_key"`
	CarrierName  string         `json:"carrier_name"`
	SourceName   string         `json:"source_name"`
	DisplayCode  string         `json:"display_code"`
	StatusAt     *time.Time     `json:"status_at,omitempty"`
	DetailValues map[string]any `json:"details,omitempty"`
	// Route places the pickup and delivery areas on the tracking map.
	Route *ShipmentRoute `json:"route,omitempty"`
	// Who booked the parcel in CQA and who assigned an imported one; filled
	// by Service.Views. AssignedVia says when no person did: "auto" (CQA
	// matched the carrier's order code) or "ai" (a staff chat assistant).
	CreatedByName  string `json:"created_by_name,omitempty"`
	AssignedByName string `json:"assigned_by_name,omitempty"`
	AssignedVia    string `json:"assigned_via,omitempty"`
	// GroupName names the group that receives the parcel's notices (also
	// one no longer active); filled by Service.Views.
	GroupName string `json:"group_name,omitempty"`
	// Replaceable: a wrong assignment can still be corrected (Replaceable).
	Replaceable bool `json:"replaceable,omitempty"`
}

// ViewOf resolves one shipment for display.
func ViewOf(row models.DropshipShipment) ShipmentView {
	details := decodeDetails(row.Details)
	for key := range details {
		if strings.HasPrefix(key, "_") {
			delete(details, key)
		}
	}
	if len(details) == 0 {
		details = nil
	}
	carrier := shipmentCarrier(row)
	source := row.Provider
	if profile, ok := sourceProfile(row.Provider); ok {
		source = profile.Name
	}
	return ShipmentView{
		DropshipShipment: row, Phase: phaseOf(row), StatusText: statusLabel(row),
		Brand: carrier, CarrierName: brandName(carrier), SourceName: source,
		DisplayCode: displayCode(row), StatusAt: row.CarrierUpdatedAt, DetailValues: details,
		Route: routeOf(details), AssignedVia: assignedVia(row), Replaceable: Replaceable(row),
	}
}

// Views resolves shipments for display.
func Views(rows []models.DropshipShipment) []ShipmentView {
	out := make([]ShipmentView, 0, len(rows))
	for _, row := range rows {
		out = append(out, ViewOf(row))
	}
	return out
}

// Events returns a shipment's timeline, newest first.
func (s *Service) Events(ctx context.Context, tenant, id string) ([]models.DropshipShipmentEvent, error) {
	if _, err := s.shipment(ctx, tenant, id); err != nil {
		return nil, err
	}
	return shipmentEvents(s.DB.WithContext(ctx), tenant, []string{id}, 200)
}

// shipmentEvents returns, for each shipment, its perShipment newest events
// (newest first), so one busy shipment cannot crowd out the others.
func shipmentEvents(database *gorm.DB, tenant string, ids []string, perShipment int) ([]models.DropshipShipmentEvent, error) {
	rows := make([]models.DropshipShipmentEvent, 0)
	if len(ids) == 0 || perShipment <= 0 {
		return rows, nil
	}
	ranked := database.Model(&models.DropshipShipmentEvent{}).
		Select("*, ROW_NUMBER() OVER (PARTITION BY shipment_id ORDER BY at DESC, created_at DESC, id DESC) AS event_rank").
		Where("tenant_id = ? AND shipment_id IN ?", tenant, ids)
	err := database.Table("(?) AS ranked", ranked).Where("event_rank <= ?", perShipment).
		Order("at DESC, created_at DESC, id DESC").Find(&rows).Error
	return rows, err
}

// holdsFinishedStatus reports an update that would change a finished
// shipment's status (delivered, returned, cancelled) without a newer time:
// an out-of-order or replayed event. Shipments whose source sends no times
// at all keep moving as before.
func holdsFinishedStatus(row models.DropshipShipment, order CarrierOrder) bool {
	if order.Status == "" || order.Status == row.CarrierStatus || row.CarrierUpdatedAt == nil {
		return false
	}
	if order.UpdatedAt != nil && order.UpdatedAt.After(*row.CarrierUpdatedAt) {
		return false
	}
	current, _ := phaseInfo(phaseOf(row))
	return current.Terminal
}

// milestoneAgrees sends a status's Zalo milestone only when the shipment
// will show that status's phase: a parcel flagged lost or returned does not
// tell the group it was delivered.
func milestoneAgrees(row models.DropshipShipment, status string, fields map[string]any) bool {
	def, ok := statusOf(row.Provider, status)
	if !ok {
		return true
	}
	return projectedPhase(row, status, fields) == def.Phase
}

// projectedPhase is the phase the shipment takes once an update with this
// status and these field changes is stored.
func projectedPhase(row models.DropshipShipment, status string, fields map[string]any) string {
	projected := row
	projected.State, projected.CarrierStatus = "created", status
	if details, ok := fields["details"].([]byte); ok {
		projected.Details = details
	}
	return phaseOf(projected)
}

// adoptEvents moves a shipment's timeline to the shipment that absorbs it.
func adoptEvents(tx *gorm.DB, from, to string) error {
	var events []models.DropshipShipmentEvent
	if err := tx.Where("shipment_id = ?", from).Find(&events).Error; err != nil {
		return err
	}
	for i := range events {
		events[i].ID = uuid.NewString()
		events[i].ShipmentID = to
	}
	if len(events) > 0 {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&events).Error; err != nil {
			return err
		}
	}
	return tx.Where("shipment_id = ?", from).Delete(&models.DropshipShipmentEvent{}).Error
}
