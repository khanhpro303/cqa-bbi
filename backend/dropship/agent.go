package dropship

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// AgentQuery is what the AI shipment tool asks for. The caller has already
// applied the turn's permissions: Customers is the customer codes the turn
// may read (nil: every customer, including shipments not linked to one).
type AgentQuery struct {
	Customers      []string
	Search         string
	Since          time.Time
	Status         string // all | active | problem | delivered | returned | cancelled
	IncludeSandbox bool
	Limit          int
	EventsPerItem  int
	// Unassigned also reads parcels not assigned to any customer yet when
	// Search names one exactly: UnassignedTracking by its tracking codes
	// only (a customer holding the code, as on the carrier's own tracking
	// page), UnassignedAny by any of its codes (staff).
	Unassigned string
}

const (
	UnassignedTracking = "tracking"
	UnassignedAny      = "any"
)

// AgentShipment is one shipment with its latest timeline events.
type AgentShipment struct {
	View   ShipmentView
	Events []models.DropshipShipmentEvent
}

// AgentResult is the tool's answer: the matching shipments (newest status
// first), their total before Limit, and how many sit in each phase.
type AgentResult struct {
	Shipments []AgentShipment
	Total     int
	ByPhase   map[string]int
	// Capped: the read stopped at agentScanLimit rows, so Total and ByPhase
	// count only those; a narrower search or window gives the full count.
	Capped bool
}

const agentScanLimit = 300

// AgentStatuses are the status filters the shipment tool accepts.
var AgentStatuses = []string{"all", "active", "problem", "delivered", "returned", "cancelled"}

func matchesAgentStatus(phase, status string) bool {
	info, _ := phaseInfo(phase)
	switch status {
	case "", "all":
		return true
	case "active":
		return !info.Terminal
	case "problem":
		return info.Problem
	case "delivered":
		return phase == PhaseDelivered
	case "returned":
		return phase == PhaseReturned || phase == PhaseReturning
	case "cancelled":
		return phase == PhaseCancelled
	}
	return false
}

// FindForAgent reads shipments from the inbox the webhooks keep current;
// it never calls a carrier, so the answer is immediate.
func FindForAgent(ctx context.Context, database *gorm.DB, tenant string, q AgentQuery) (AgentResult, error) {
	result := AgentResult{ByPhase: map[string]int{}}
	if q.Customers != nil && len(q.Customers) == 0 {
		return result, nil
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	query := database.WithContext(ctx).Where("tenant_id = ? AND state = ?", tenant, "created")
	if !q.IncludeSandbox {
		query = query.Where("sandbox = ?", false)
	}
	search := strings.TrimSpace(q.Search)
	if q.Customers != nil {
		switch {
		case search != "" && q.Unassigned == UnassignedTracking:
			query = query.Where("customer_code IN ? OR customer_code = '' AND (carrier_code = ? OR tracking_code = ?)", q.Customers, search, search)
		case search != "" && q.Unassigned == UnassignedAny:
			query = query.Where("customer_code IN ? OR customer_code = ''", q.Customers)
		default:
			query = query.Where("customer_code IN ?", q.Customers)
		}
	}
	if search != "" {
		query = query.Where("order_code = ? OR order_reference = ? OR client_ref = ? OR carrier_reference = ? OR carrier_code = ? OR tracking_code = ?",
			search, search, search, search, search, search)
	} else if !q.Since.IsZero() {
		query = query.Where("updated_at >= ?", q.Since)
	}
	var rows []models.DropshipShipment
	if err := query.Order("updated_at DESC, id DESC").Limit(agentScanLimit).Find(&rows).Error; err != nil {
		return result, err
	}
	result.Capped = len(rows) == agentScanLimit
	for _, row := range rows {
		view := ViewOf(row)
		if !matchesAgentStatus(view.Phase, q.Status) {
			continue
		}
		result.Total++
		result.ByPhase[view.Phase]++
		result.Shipments = append(result.Shipments, AgentShipment{View: view})
	}
	// Newest carrier status first, then keep Limit: a shipment that moved
	// recently is not cut by an older row that was merely edited later.
	slices.SortStableFunc(result.Shipments, func(a, b AgentShipment) int {
		return statusTime(b.View).Compare(statusTime(a.View))
	})
	if len(result.Shipments) > q.Limit {
		result.Shipments = result.Shipments[:q.Limit]
	}
	if q.EventsPerItem <= 0 || len(result.Shipments) == 0 {
		return result, nil
	}
	ids := make([]string, 0, len(result.Shipments))
	for _, item := range result.Shipments {
		ids = append(ids, item.View.ID)
	}
	events, err := shipmentEvents(database.WithContext(ctx), tenant, ids, q.EventsPerItem)
	if err != nil {
		return result, err
	}
	for i := range result.Shipments {
		for _, event := range events {
			if event.ShipmentID == result.Shipments[i].View.ID && len(result.Shipments[i].Events) < q.EventsPerItem {
				result.Shipments[i].Events = append(result.Shipments[i].Events, event)
			}
		}
	}
	return result, nil
}

func statusTime(view ShipmentView) time.Time {
	if view.StatusAt != nil {
		return *view.StatusAt
	}
	return view.UpdatedAt
}

// AgentStatusLabel returns a catalog label for an agent's shipment lookup.
func AgentStatusLabel(provider, code, phase string) string {
	if status, ok := statusOf(provider, code); ok && (phase == "" || status.Phase == phase) {
		return status.Label
	}
	if info, ok := phaseInfo(phase); ok {
		return info.Label
	}
	return PhaseLabel(PhaseUnknown)
}

// PhaseLabel is the Vietnamese name of a phase.
func PhaseLabel(phase string) string {
	if info, ok := phaseInfo(phase); ok {
		return info.Label
	}
	return phase
}

// PhaseProblem reports whether a phase needs a person.
func PhaseProblem(phase string) bool {
	info, _ := phaseInfo(phase)
	return info.Problem
}

// DetailLabel is the Vietnamese label of a detail key, or the key itself.
func DetailLabel(key string) string {
	if field, ok := detailField(key); ok {
		return field.Label
	}
	return key
}

// DetailFormat names how a detail key is formatted ("" when unknown).
func DetailFormat(key string) string {
	field, _ := detailField(key)
	return field.Format
}

// DetailGroup names a detail key's group ("money", "route"...; "" when unknown).
func DetailGroup(key string) string {
	field, _ := detailField(key)
	return field.Group
}
