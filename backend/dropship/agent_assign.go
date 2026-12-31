package dropship

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The staff chat assistant assigns imported parcels with the same rules as
// the web page: AssignIdentity for a first assignment or a completion,
// ReplaceIdentity for a correction while no money has moved. It only finds
// the parcel and the group by what staff typed.

// AgentAssignment is what the assistant asks: the parcel one of its codes
// names, and the customer (with the group and the order, when staff named
// them) it belongs to.
type AgentAssignment struct {
	Code         string
	CustomerCode string
	// Group is a notice group's id or its exact name.
	Group     string
	OrderCode string
	// MayActFor reports a customer code the staff member may act for (nil:
	// every customer). It is asked for the new customer and, on a
	// correction, for the parcel's current one.
	MayActFor      func(customer string) bool
	IncludeSandbox bool
	// Preview tells what the call would do and saves nothing: the outcome's
	// View is the parcel as it would be, Was the parcel as it is.
	Preview bool
	// ExpectVersion refuses a parcel that changed since a preview.
	ExpectVersion *uint64
}

// AgentStaff is the staff member who asks the assistant, as their chat names
// them: UserID is their CQA account, WhitelistID their record on the Zalo
// channel. A Zalo can be staff without an account.
type AgentStaff struct{ UserID, WhitelistID string }

func (a AgentStaff) id() string {
	for _, id := range []string{a.UserID, a.WhitelistID} {
		if uuid.Validate(id) == nil {
			return id
		}
	}
	return assignedByAI
}

// AgentAssigned is the outcome. Action: assigned | completed | replaced |
// unchanged. Matches lists the parcels a code fits when it fits several.
type AgentAssigned struct {
	View    ShipmentView
	Was     ShipmentView // Preview only
	Action  string
	Matches []ShipmentView
}

var (
	errAgentAmbiguous = &Fault{409, "dropship_code_ambiguous"}
	errAgentScope     = &Fault{403, "dropship_customer_forbidden"}
)

// assignScanLimit bounds the parcels one code is looked up in; agentMatchLimit
// the ones listed back when it fits several.
const (
	assignScanLimit = 50
	agentMatchLimit = 5
)

// AssignForAgent assigns the parcel `in.Code` names. The parcel keeps who asked:
// the staff member's app account, else their whitelist record, which has their
// name (staffNames); assignedByAI when the chat names neither.
func (s *Service) AssignForAgent(ctx context.Context, tenant string, by AgentStaff, in AgentAssignment) (AgentAssigned, error) {
	var out AgentAssigned
	code := strings.TrimSpace(in.Code)
	in.CustomerCode, in.Group, in.OrderCode = strings.TrimSpace(in.CustomerCode), strings.TrimSpace(in.Group), strings.TrimSpace(in.OrderCode)
	if code == "" || len(code) > 100 || len(in.CustomerCode) > 50 || len(in.Group) > 255 || len(in.OrderCode) > 64 ||
		in.CustomerCode == "" && in.OrderCode == "" && in.Group == "" {
		return out, errInvalid
	}
	user := by.id()
	may := func(customer string) bool { return in.MayActFor == nil || in.MayActFor(customer) }
	query := s.DB.WithContext(ctx).Where("tenant_id = ? AND origin = ? AND state = ?", tenant, carrierOrigin, "created").
		Where("carrier_code = ? OR tracking_code = ? OR carrier_reference = ? OR order_code = ?", code, code, code, code)
	if !in.IncludeSandbox {
		query = query.Where("sandbox = ?", false)
	}
	// Parcels of customers outside the staff member's scope are neither
	// changed nor listed: matching them only says the code is taken.
	var found []models.DropshipShipment
	if err := query.Order("created_at DESC, id DESC").Limit(assignScanLimit).Find(&found).Error; err != nil {
		return out, err
	}
	rows := make([]models.DropshipShipment, 0, len(found))
	for _, row := range found {
		if row.CustomerCode == "" || may(row.CustomerCode) {
			rows = append(rows, row)
		}
	}
	switch {
	case len(rows) == 0 && len(found) > 0:
		return out, errAgentScope
	case len(rows) == 0:
		return out, errMissing
	case len(rows) > 1:
		out.Matches = Views(rows[:min(len(rows), agentMatchLimit)])
		return out, errAgentAmbiguous
	}
	row := rows[0]
	assigned := row.AssignedAt != nil
	if in.CustomerCode != "" {
		spelled, err := customerSpelling(s.DB.WithContext(ctx), tenant, in.CustomerCode)
		if err != nil {
			return out, err
		}
		in.CustomerCode = spelled
	}
	// What staff did not name stays as it is while the customer does.
	sameCustomer := assigned && (in.CustomerCode == "" || strings.EqualFold(in.CustomerCode, row.CustomerCode))
	if sameCustomer {
		in.CustomerCode = row.CustomerCode
		if in.OrderCode == "" {
			in.OrderCode = row.OrderCode
		}
	}
	if in.CustomerCode == "" {
		// A new customer is the order's: read it now, so the staff member's
		// scope is checked against it before anything is saved.
		if in.OrderCode == "" {
			return out, errInvalid
		}
		order, err := s.findOrder(ctx, tenant, in.OrderCode)
		if err != nil {
			return out, err
		}
		if order.CustomerMA == "" {
			return out, errOrderCustomerUnknown
		}
		in.CustomerCode = order.CustomerMA
	}
	if !may(in.CustomerCode) {
		return out, errAgentScope
	}
	// The parcel must still be the one checked above when it is saved.
	if in.ExpectVersion != nil && *in.ExpectVersion != row.Version {
		return out, errState
	}
	version := row.Version
	input := IdentityInput{CustomerCode: in.CustomerCode, OrderCode: in.OrderCode, ExpectVersion: &version}
	if in.Group != "" {
		groupID, customer, err := s.agentGroup(ctx, tenant, in.Group, in.CustomerCode)
		if err != nil {
			return out, err
		}
		input.CRMGroupID, input.CustomerCode = groupID, customer
	} else if sameCustomer {
		input.CRMGroupID = row.CRMGroupID
	}
	if in.Preview {
		return s.previewAssignment(ctx, tenant, row, input, sameCustomer)
	}

	var updated models.DropshipShipment
	var err error
	switch {
	case !assigned:
		out.Action = "assigned"
		updated, err = s.AssignIdentity(ctx, tenant, user, row.ID, input)
	case sameCustomer && (input.CRMGroupID == row.CRMGroupID || row.CRMGroupID == "") &&
		(row.OrderCode == "" || strings.EqualFold(input.OrderCode, row.OrderCode)):
		if input.CRMGroupID == row.CRMGroupID && strings.EqualFold(input.OrderCode, row.OrderCode) {
			out.Action, updated = "unchanged", row
			break
		}
		// A completion names only what is added; billing stays as it is.
		out.Action = "completed"
		if row.CRMGroupID != "" {
			input.CRMGroupID = ""
		}
		if row.OrderCode != "" {
			input.OrderCode = ""
		}
		input.CustomerCode, input.BillShipping = "", row.BillShipping
		updated, err = s.AssignIdentity(ctx, tenant, user, row.ID, input)
	default:
		out.Action = "replaced"
		updated, err = s.ReplaceIdentity(ctx, tenant, user, row.ID, input)
	}
	if err != nil {
		return out, err
	}
	out.View, err = s.View(ctx, tenant, updated)
	return out, err
}

// previewAssignment is what AssignForAgent would make of row: the group a new
// customer gets is chosen here as the assignment chooses it.
func (s *Service) previewAssignment(ctx context.Context, tenant string, row models.DropshipShipment, input IdentityInput, sameCustomer bool) (AgentAssigned, error) {
	var out AgentAssigned
	if row.AssignedAt != nil && !Replaceable(row) && (!sameCustomer || row.CRMGroupID != "" && input.CRMGroupID != row.CRMGroupID ||
		row.OrderCode != "" && !strings.EqualFold(input.OrderCode, row.OrderCode)) {
		return out, errState
	}
	next := row
	next.CustomerCode, next.CRMGroupID = input.CustomerCode, input.CRMGroupID
	if input.CRMGroupID == "" && !sameCustomer {
		groups, err := loadGroups(s.DB.WithContext(ctx), tenant)
		if err != nil {
			return out, err
		}
		if next.CRMGroupID, next.CustomerCode, err = identitySelection(groups, input); err != nil {
			return out, err
		}
	}
	next.OrderCode = firstNonEmpty(input.OrderCode, row.OrderCode)
	if !sameCustomer {
		next.OrderCode = input.OrderCode
	}
	var err error
	if out.Was, err = s.View(ctx, tenant, row); err != nil {
		return out, err
	}
	out.View, err = s.View(ctx, tenant, next)
	return out, err
}

// agentGroup finds the notice group staff named, by id or exact name,
// among the groups that can receive notices and serve the customer; the
// customer code comes back as the group spells it.
func (s *Service) agentGroup(ctx context.Context, tenant, name, customer string) (string, string, error) {
	groups, err := loadGroups(s.DB.WithContext(ctx), tenant)
	if err != nil {
		return "", "", err
	}
	var found [][2]string
	for _, group := range groups {
		if group.ID != name && !strings.EqualFold(strings.TrimSpace(group.Name), name) {
			continue
		}
		for _, linked := range group.CustomerCodes {
			if strings.EqualFold(linked, customer) {
				found = append(found, [2]string{group.ID, linked})
				break
			}
		}
	}
	switch len(found) {
	case 0:
		return "", "", errGroup
	case 1:
		return found[0][0], found[0][1], nil
	default:
		return "", "", errIdentityChoice
	}
}
