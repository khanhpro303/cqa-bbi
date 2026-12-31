package dropship

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// ShipmentFilter narrows the shipments list. Every field is optional.
type ShipmentFilter struct {
	// Reference is a code the shipment carries: the shop's order or
	// reference, CQA's reference, or the carrier's code.
	Reference string
	// Customer is a customer code; "-" lists the shipments with none yet.
	Customer string
	// Group is the CRM group that receives the shipment's notices.
	Group string
	// Staff is the user who booked the shipment in CQA or assigned it.
	Staff string
}

const (
	listLimit       = 250
	listSearchLimit = 25
	// noCustomer is the Customer filter of shipments not assigned yet.
	noCustomer = "-"
)

// Find lists the tenant's shipments, newest first, narrowed by the filter.
func (s *Service) Find(ctx context.Context, tenant string, filter ShipmentFilter) ([]models.DropshipShipment, error) {
	rows := make([]models.DropshipShipment, 0)
	reference := strings.TrimSpace(filter.Reference)
	customer := strings.TrimSpace(filter.Customer)
	group := strings.TrimSpace(filter.Group)
	staff := strings.TrimSpace(filter.Staff)
	if len(reference) > 100 || len(customer) > 50 || group != "" && uuid.Validate(group) != nil || staff != "" && uuid.Validate(staff) != nil {
		return rows, errInvalid
	}
	query := s.DB.WithContext(ctx).Where("tenant_id = ?", tenant)
	limit := listLimit
	if reference != "" {
		query = query.Where(
			"order_code = ? OR order_reference = ? OR client_ref = ? OR carrier_reference = ? OR carrier_code = ? OR tracking_code = ?",
			reference, reference, reference, reference, reference, reference,
		)
		limit = listSearchLimit
	}
	switch customer {
	case "":
	case noCustomer:
		query = query.Where("customer_code = ''")
	default:
		query = query.Where("customer_code = ?", customer)
	}
	if group != "" {
		query = query.Where("crm_group_id = ?", group)
	}
	if staff != "" {
		query = query.Where("created_by = ? OR assigned_by = ?", staff, staff)
	}
	err := query.Order("created_at DESC, id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// Views resolves shipments for display, with the names of the people who
// booked or assigned them.
func (s *Service) Views(ctx context.Context, tenant string, rows []models.DropshipShipment) ([]ShipmentView, error) {
	views := Views(rows)
	ids := make([]string, 0, len(rows)*2)
	for _, row := range rows {
		for _, id := range []string{row.CreatedBy, row.AssignedBy} {
			if uuid.Validate(id) == nil {
				ids = append(ids, id)
			}
		}
	}
	names, err := s.staffNames(ctx, tenant, ids)
	if err != nil {
		return views, err
	}
	groupIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.CRMGroupID != "" {
			groupIDs = append(groupIDs, row.CRMGroupID)
		}
	}
	groups, err := s.groupNames(ctx, tenant, groupIDs)
	if err != nil {
		return views, err
	}
	for i := range views {
		views[i].CreatedByName = names[views[i].CreatedBy]
		views[i].AssignedByName = names[views[i].AssignedBy]
		views[i].GroupName = groups[views[i].CRMGroupID]
	}
	return views, nil
}

// groupNames maps the tenant's CRM groups among ids to their names.
func (s *Service) groupNames(ctx context.Context, tenant string, ids []string) (map[string]string, error) {
	names := map[string]string{}
	if len(ids) == 0 {
		return names, nil
	}
	var rows []models.CRMGroup
	err := s.DB.WithContext(ctx).Select("id", "name").Where("tenant_id = ? AND id IN ?", tenant, uniqueStrings(ids)).Find(&rows).Error
	for _, row := range rows {
		names[row.ID] = strings.TrimSpace(row.Name)
	}
	return names, err
}

// View is Views for one shipment.
func (s *Service) View(ctx context.Context, tenant string, row models.DropshipShipment) (ShipmentView, error) {
	views, err := s.Views(ctx, tenant, []models.DropshipShipment{row})
	return views[0], err
}

// staffNames maps the tenant's users among ids to their names (their email
// when they have none), and the Zalo staff without an account (AgentStaff) to
// the name on their whitelist record. A user no longer in the tenant keeps no
// name.
func (s *Service) staffNames(ctx context.Context, tenant string, ids []string) (map[string]string, error) {
	names := map[string]string{}
	if len(ids) == 0 {
		return names, nil
	}
	var users []models.User
	err := s.DB.WithContext(ctx).Select("users.id", "users.name", "users.email").
		Joins("JOIN user_tenants ON user_tenants.user_id = users.id AND user_tenants.tenant_id = ?", tenant).
		Where("users.id IN ?", uniqueStrings(ids)).Find(&users).Error
	if err != nil {
		return names, err
	}
	for _, user := range users {
		names[user.ID] = firstNonEmpty(strings.TrimSpace(user.Name), user.Email)
	}
	rest := slices.DeleteFunc(uniqueStrings(ids), func(id string) bool { return names[id] != "" || uuid.Validate(id) != nil })
	if len(rest) == 0 {
		return names, nil
	}
	var staff []models.ZaloWhitelist
	err = s.DB.WithContext(ctx).Select("id", "name").Where("tenant_id = ? AND id IN ?", tenant, rest).Find(&staff).Error
	for _, person := range staff {
		names[person.ID] = strings.TrimSpace(person.Name)
	}
	return names, err
}

// FilterOption is one choice of a list filter.
type FilterOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// FilterOptions are the customers, groups and people the tenant's recent
// shipments name, for the list's filters.
type FilterOptions struct {
	Customers []FilterOption `json:"customers"`
	Groups    []FilterOption `json:"groups"`
	Staff     []FilterOption `json:"staff"`
}

// filterWindow bounds the shipments the filter choices are read from.
const filterWindow = 180 * 24 * time.Hour

// ListFilters reads the filter choices from the shipments of the last months.
func (s *Service) ListFilters(ctx context.Context, tenant string) (FilterOptions, error) {
	options := FilterOptions{Customers: []FilterOption{}, Groups: []FilterOption{}, Staff: []FilterOption{}}
	database := s.DB.WithContext(ctx)
	recent := func() *gorm.DB {
		return database.Model(&models.DropshipShipment{}).Where("tenant_id = ? AND created_at >= ?", tenant, time.Now().Add(-filterWindow))
	}
	type count struct {
		Value string
		Count int
	}
	var customers []count
	if err := recent().Select("customer_code AS value, COUNT(*) AS count").Group("customer_code").
		Order("customer_code").Scan(&customers).Error; err != nil {
		return options, err
	}
	for _, item := range customers {
		value := item.Value
		if value == "" {
			value = noCustomer
		}
		options.Customers = append(options.Customers, FilterOption{Value: value, Label: item.Value, Count: item.Count})
	}
	var groups []count
	if err := recent().Select("crm_group_id AS value, COUNT(*) AS count").Where("crm_group_id <> ''").Group("crm_group_id").
		Scan(&groups).Error; err != nil {
		return options, err
	}
	groupIDs := make([]string, 0, len(groups))
	for _, item := range groups {
		groupIDs = append(groupIDs, item.Value)
	}
	groupName, err := s.groupNames(ctx, tenant, groupIDs)
	if err != nil {
		return options, err
	}
	for _, item := range groups {
		options.Groups = append(options.Groups, FilterOption{Value: item.Value, Label: groupName[item.Value], Count: item.Count})
	}
	var people []count
	if err := database.Raw(`SELECT value, COUNT(*) AS count FROM (
		SELECT created_by AS value FROM dropship_shipments WHERE tenant_id = ? AND created_at >= ? AND created_by <> ''
		UNION ALL
		SELECT assigned_by AS value FROM dropship_shipments WHERE tenant_id = ? AND created_at >= ? AND assigned_by <> '' AND assigned_by <> created_by
	) AS people GROUP BY value`, tenant, time.Now().Add(-filterWindow), tenant, time.Now().Add(-filterWindow)).Scan(&people).Error; err != nil {
		return options, err
	}
	ids := make([]string, 0, len(people))
	for _, item := range people {
		ids = append(ids, item.Value)
	}
	names, err := s.staffNames(ctx, tenant, ids)
	if err != nil {
		return options, err
	}
	for _, item := range people {
		if label := names[item.Value]; label != "" {
			options.Staff = append(options.Staff, FilterOption{Value: item.Value, Label: label, Count: item.Count})
		}
	}
	byLabel := func(a, b FilterOption) int { return cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)) }
	slices.SortFunc(options.Groups, byLabel)
	slices.SortFunc(options.Staff, byLabel)
	return options, nil
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}
