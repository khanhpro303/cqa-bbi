package casework

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"gorm.io/gorm"
)

// Why an internal group cannot receive work or notices yet. Only an owner or
// admin, who can fix it in CRM, is told.
const (
	InternalGroupChannelOff   = "channel_off"
	InternalGroupNoZalo       = "no_zalo_group"
	InternalGroupHasCustomers = "has_customer_data"
	InternalGroupDuplicate    = "linked_twice_in_crm"
	InternalGroupNoEmployees  = "no_employees"
	InternalGroupNotLinked    = "employee_zalo_not_linked"
	InternalGroupNotConfirmed = "not_confirmed_as_staff_only"
	InternalGroupOther        = "not_ready"
)

// InternalGroup is one of the workspace's own Zalo groups in CRM.
type InternalGroup struct {
	ID      string
	Name    string
	Channel string
	Problem string // "" when it can receive work and notices
}

// InternalGroupMember is one CRM employee of an internal group.
type InternalGroupMember struct {
	UserID     string // "" when nobody in the workspace is linked to them
	Name       string // "" when CRM has no name, never an email address
	Assignable bool   // the actor may give them work
}

// ManagedAdmin reports whether userID is an owner or admin of the workspace.
func ManagedAdmin(ctx context.Context, tenantID, userID string) (bool, error) {
	member, err := managedMember(db.DB.WithContext(ctx), tenantID, userID, false)
	return err == nil && managedAdmin(member), err
}

// ListInternalGroups returns the internal groups the actor may send work to,
// by the same rule as the work form. An owner or admin also gets the groups
// marked internal in CRM that do not pass it, with the reason.
func ListInternalGroups(ctx context.Context, tenantID, actorID string) ([]InternalGroup, error) {
	admin, err := ManagedAdmin(ctx, tenantID, actorID)
	if err != nil {
		return nil, err
	}
	usable, err := ListManagedWorkDeliveryGroups(ctx, tenantID, actorID)
	if err != nil {
		return nil, err
	}
	ready := make(map[string]bool, len(usable))
	ids := make([]string, 0, len(usable))
	for _, group := range usable {
		ready[group.ID] = true
		ids = append(ids, group.ID)
	}
	tx := db.DB.WithContext(ctx)
	query := tx.Where("tenant_id = ? AND archived_at IS NULL", tenantID)
	if admin {
		query = query.Where("bot_internal = ? OR id IN ?", true, ids)
	} else {
		query = query.Where("id IN ?", ids)
	}
	var rows []models.CRMGroup
	if err := query.Order("name, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	var channels []models.Channel
	if err := tx.Select("id", "name").Where("tenant_id = ?", tenantID).Find(&channels).Error; err != nil {
		return nil, err
	}
	names := make(map[string]string, len(channels))
	for _, channel := range channels {
		names[channel.ID] = channel.Name
	}
	groups := make([]InternalGroup, 0, len(rows))
	for _, row := range rows {
		group := InternalGroup{ID: row.ID, Name: row.Name, Channel: names[row.ChannelID]}
		if !ready[row.ID] {
			if group.Problem, err = internalGroupProblem(tx, row); err != nil {
				return nil, err
			}
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// internalGroupProblem names the first condition of internalManagedWorkGroups
// and managedGroupChannel that the group does not meet.
func internalGroupProblem(tx *gorm.DB, group models.CRMGroup) (string, error) {
	channel, err := managedDeliveryChannel(tx, group.TenantID, group.ChannelID, false)
	if errors.Is(err, ErrManagedRecipient) {
		return InternalGroupChannelOff, nil
	}
	if err != nil {
		return "", err
	}
	zaloID := strings.TrimSpace(group.ZaloGroupID)
	if zaloID == "" {
		return InternalGroupNoZalo, nil
	}
	for _, check := range []struct {
		problem string
		query   *gorm.DB
	}{
		{InternalGroupHasCustomers, tx.Table("crm_groups AS g").Where(`g.id = ? AND (COALESCE(TRIM(g.customer_code), '') <> ''
			OR EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = g.id)
			OR EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = g.id)
			OR EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = g.id))`, group.ID)},
		{InternalGroupDuplicate, tx.Model(&models.CRMGroup{}).Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ? AND id <> ? AND archived_at IS NULL",
			group.TenantID, group.ChannelID, group.ZaloGroupID, group.ID)},
	} {
		var n int64
		if err := check.query.Count(&n).Error; err != nil {
			return "", err
		}
		if n > 0 {
			return check.problem, nil
		}
	}
	employees, err := internalGroupEmployees(tx, group)
	if err != nil {
		return "", err
	}
	if len(employees) == 0 {
		return InternalGroupNoEmployees, nil
	}
	if slices.ContainsFunc(employees, func(e InternalGroupMember) bool { return e.UserID == "" }) {
		return InternalGroupNotLinked, nil
	}
	if channel.ChannelType == managedDeliveryPersonal {
		_, err := personalzaloalerts.ValidateGroupTx(tx, channel, zaloID, nil)
		if errors.Is(err, personalzaloalerts.ErrGroupUnavailable) {
			return InternalGroupNotConfirmed, nil
		}
		if err != nil {
			return "", err
		}
	}
	return InternalGroupOther, nil
}

// InternalGroupMembers lists the CRM employees of a group ListInternalGroups
// gave the same actor.
func InternalGroupMembers(ctx context.Context, tenantID, actorID, groupID string) ([]InternalGroupMember, error) {
	tx := db.DB.WithContext(ctx)
	var group models.CRMGroup
	if err := tx.Where("tenant_id = ? AND id = ?", tenantID, groupID).Take(&group).Error; err != nil {
		return nil, err
	}
	members, err := internalGroupEmployees(tx, group)
	if err != nil {
		return nil, err
	}
	// The people internal_work_plan accepts for a group.
	staff, err := ListAssignableManagedStaffForChannel(ctx, tenantID, actorID, "")
	if err != nil {
		return nil, err
	}
	for i := range members {
		members[i].Assignable = members[i].UserID != "" &&
			slices.ContainsFunc(staff, func(e ManagedEmployee) bool { return e.UserID == members[i].UserID })
	}
	return members, nil
}

// internalGroupEmployees reads the group's CRM employees, each with the member
// of the workspace their Zalo is linked to on the group's account.
func internalGroupEmployees(tx *gorm.DB, group models.CRMGroup) ([]InternalGroupMember, error) {
	var rows []struct{ WhitelistID, UserID, Name string }
	err := tx.Table("crm_group_employees AS employee").
		Select("employee.zalo_whitelist_id AS whitelist_id, COALESCE(staff.user_id, '') AS user_id, COALESCE(NULLIF(TRIM(record.name), ''), TRIM(users.name), '') AS name").
		Joins("LEFT JOIN zalo_whitelist AS record ON record.id = employee.zalo_whitelist_id AND record.tenant_id = ?", group.TenantID).
		Joins("LEFT JOIN (?) AS peer ON peer.whitelist_id = employee.zalo_whitelist_id AND peer.user_id <> ''",
			db.ZaloStaffPeers(tx.Session(&gorm.Session{NewDB: true}), db.ZaloStaffScope{TenantID: group.TenantID, ChannelID: group.ChannelID})).
		Joins("LEFT JOIN user_tenants AS staff ON staff.tenant_id = ? AND staff.user_id = peer.user_id", group.TenantID).
		Joins("LEFT JOIN users ON users.id = staff.user_id").
		Where("employee.group_id = ?", group.ID).
		Order("name, whitelist_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	members := make([]InternalGroupMember, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.WhitelistID] || (row.UserID != "" && seen[row.UserID]) {
			continue
		}
		seen[row.WhitelistID], seen[row.UserID] = true, true
		if strings.Contains(row.Name, "@") {
			row.Name = ""
		}
		members = append(members, InternalGroupMember{UserID: row.UserID, Name: row.Name})
	}
	return members, nil
}

// InternalNoticeDestination resolves a whole internal group as the destination
// of a notice: the Zalo group and exactly the people expected in it. Only an
// owner or admin may post to a whole group.
func InternalNoticeDestination(ctx context.Context, tenantID, groupID, actorID string) (ManagedWorkGroupDeliveryDestination, error) {
	var none ManagedWorkGroupDeliveryDestination
	admin, err := ManagedAdmin(ctx, tenantID, actorID)
	if err != nil {
		return none, err
	}
	if !admin {
		return none, ErrManagedForbidden
	}
	tx := db.DB.WithContext(ctx)
	var group models.CRMGroup
	err = tx.Select("id", "channel_id").Where("tenant_id = ? AND id = ?", tenantID, groupID).Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return none, ErrManagedGroupDestination
	}
	if err != nil {
		return none, err
	}
	// The roster check of a work item starts from its assignee; any employee
	// of the group serves for a notice to all of them.
	var employee struct{ WhitelistID, UserID string }
	err = tx.Table("crm_group_employees AS membership").Select("peer.whitelist_id, peer.user_id").
		Joins("JOIN (?) AS peer ON peer.whitelist_id = membership.zalo_whitelist_id",
			db.ZaloStaffPeers(tx.Session(&gorm.Session{NewDB: true}), db.ZaloStaffScope{TenantID: tenantID, ChannelID: group.ChannelID})).
		Joins("JOIN user_tenants AS staff ON staff.tenant_id = ? AND staff.user_id = peer.user_id", tenantID).
		Where("membership.group_id = ?", group.ID).Order("peer.whitelist_id").Limit(1).Scan(&employee).Error
	if err != nil {
		return none, err
	}
	if employee.UserID == "" {
		return none, ErrManagedGroupDestination
	}
	return ManagedWorkGroupDestination(ctx, tenantID, groupID, actorID, employee.UserID, employee.WhitelistID)
}
