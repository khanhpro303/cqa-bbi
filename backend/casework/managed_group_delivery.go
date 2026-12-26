package casework

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrManagedGroupDestination = errors.New("managed work group destination is not eligible")

// ManagedWorkDeliveryGroup is an internal CRM group that can be selected as a
// delivery destination. Its ID, rather than its mutable Zalo group ID, is saved
// on the work item.
type ManagedWorkDeliveryGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ManagedGroupAssignee binds the recipient shown during chat confirmation to
// one whitelist row and the exact UID used by the destination OA.
type ManagedGroupAssignee struct {
	WhitelistID string `json:"whitelist_id"`
	ZaloUserID  string `json:"zalo_user_id"`
}

// ManagedWorkGroupMember is one expected employee in an internal CRM group.
// ZaloUserID is the exact identifier callers must compare with a fresh, complete
// Zalo roster immediately before delivery.
type ManagedWorkGroupMember struct {
	WhitelistID string `json:"whitelist_id"`
	UserID      string `json:"user_id"`
	ZaloUserID  string `json:"zalo_user_id"`
	Name        string `json:"name"`
}

type ManagedWorkGroupDeliveryDestination struct {
	Channel               models.Channel           `json:"channel"`
	CRMGroupID            string                   `json:"crm_group_id"`
	ZaloGroupID           string                   `json:"zalo_group_id"`
	WhitelistID           string                   `json:"whitelist_id"`
	MentionUserID         string                   `json:"mention_user_id"`
	ExpectedMemberUserIDs []string                 `json:"expected_member_user_ids"`
	ExpectedMembers       []ManagedWorkGroupMember `json:"expected_members"`
}

// ListManagedWorkDeliveryGroups returns internal groups containing at least one
// employee the actor may assign work to. A group is omitted unless every CRM
// employee row resolves to a verified peer on the group's active Zalo account.
func ListManagedWorkDeliveryGroups(ctx context.Context, tenantID, actorID string) ([]ManagedWorkDeliveryGroup, error) {
	tx := db.DB.WithContext(ctx)
	actor, err := managedMember(tx, strings.TrimSpace(tenantID), strings.TrimSpace(actorID), false)
	if err != nil {
		return nil, err
	}
	assignable := managedAssignableUsers(tx.Session(&gorm.Session{NewDB: true}), actor).
		Select("user_tenants.user_id")

	var groups []ManagedWorkDeliveryGroup
	err = visibleManagedWorkGroups(tx, actor).
		Distinct("crm_groups.id", "crm_groups.name").
		Where(`EXISTS (
			SELECT 1
			FROM crm_group_employees candidate
			JOIN (?) AS peer ON peer.whitelist_id = candidate.zalo_whitelist_id
			 AND peer.channel_id = crm_groups.channel_id
			WHERE candidate.group_id = crm_groups.id
			  AND peer.user_id IN (?)
		)`, managedStaffPeers(tx, actor.TenantID), assignable).
		Order("crm_groups.name, crm_groups.id").
		Scan(&groups).Error
	if err != nil {
		return nil, err
	}
	available := groups[:0]
	for _, item := range groups {
		var group models.CRMGroup
		if err := tx.Where("tenant_id=? AND id=?", actor.TenantID, item.ID).Take(&group).Error; err != nil {
			return nil, err
		}
		if _, err := managedGroupChannel(tx, group, false); err == nil {
			available = append(available, item)
		}
	}
	return available, nil
}

func managedGroupChannel(tx *gorm.DB, group models.CRMGroup, lock bool) (models.Channel, error) {
	ch, err := managedDeliveryChannel(tx, group.TenantID, group.ChannelID, lock)
	if err != nil {
		return ch, err
	}
	id := strings.TrimSpace(group.ZaloGroupID)
	if ch.ChannelType == managedDeliveryPersonal {
		_, err = personalzaloalerts.ValidateGroupTx(tx, ch, id, nil)
	} else {
		err = db.CheckInternalZaloGroup(tx, group.TenantID, id)
	}
	return ch, err
}

// ManagedWorkGroupDestination resolves a saved CRM group ID into an exact Zalo
// destination and expected employee roster. Delivery code must still fetch the
// live, complete Zalo roster and require an exact match before sending.
func ManagedWorkGroupDestination(ctx context.Context, tenantID, crmGroupID, actorID, assigneeUserID, whitelistID string) (ManagedWorkGroupDeliveryDestination, error) {
	return ManagedWorkGroupDestinationTx(db.DB.WithContext(ctx), tenantID, crmGroupID, actorID, assigneeUserID, whitelistID, false)
}

// ManagedWorkGroupDestinationTx is safe to call inside the work-creation
// transaction. Set lock=true to keep the validated CRM group, whitelist and
// employee membership stable until the transaction commits.
func ManagedWorkGroupDestinationTx(tx *gorm.DB, tenantID, crmGroupID, actorID, assigneeUserID, whitelistID string, lock bool) (ManagedWorkGroupDeliveryDestination, error) {
	var destination ManagedWorkGroupDeliveryDestination
	if tx == nil {
		return destination, ErrManagedGroupDestination
	}
	tenantID = strings.TrimSpace(tenantID)
	crmGroupID = strings.TrimSpace(crmGroupID)
	assigneeUserID = strings.TrimSpace(assigneeUserID)
	whitelistID = strings.TrimSpace(whitelistID)
	if tenantID == "" || crmGroupID == "" || assigneeUserID == "" {
		return destination, ErrManagedGroupDestination
	}
	if _, err := managedMember(tx, tenantID, assigneeUserID, lock); err != nil {
		return destination, err
	}
	actor, err := managedMember(tx, tenantID, actorID, lock)
	if err != nil {
		return destination, err
	}

	groupQuery := visibleManagedWorkGroups(tx, actor)
	if lock {
		groupQuery = groupQuery.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var group models.CRMGroup
	if err := groupQuery.Take(&group, "crm_groups.id = ?", crmGroupID).Error; err != nil {
		return destination, ErrManagedGroupDestination
	}
	channel, err := managedGroupChannel(tx, group, lock)
	if err != nil {
		return destination, ErrManagedGroupDestination
	}
	peers := db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: tenantID, ChannelID: group.ChannelID, Lock: lock})
	memberQuery := tx.Table("crm_group_employees AS membership").
		Select("peer.whitelist_id, peer.user_id, peer.peer_id AS zalo_user_id, peer.name, peer.link_account").
		Joins("JOIN (?) AS peer ON peer.whitelist_id = membership.zalo_whitelist_id", peers).
		Joins("JOIN user_tenants AS staff ON staff.tenant_id = ? AND staff.user_id = peer.user_id", tenantID).
		Where("membership.group_id = ?", group.ID)
	if lock {
		memberQuery = memberQuery.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var memberPeers []managedGroupPeer
	if err := memberQuery.Scan(&memberPeers).Error; err != nil {
		return destination, err
	}
	members := ownRecordsFirst(memberPeers, func(m ManagedWorkGroupMember) string { return m.WhitelistID })
	var membershipCount int64
	if err := tx.Model(&models.CRMGroupEmployee{}).Where("group_id = ?", group.ID).Count(&membershipCount).Error; err != nil {
		return destination, err
	}
	if membershipCount == 0 || int64(len(members)) != membershipCount {
		return destination, ErrManagedGroupDestination
	}

	// The assignee as one of this group's employees: someone with two Zalo
	// accounts is mentioned by the one that is in the group.
	var candidates []managedGroupPeer
	for _, peer := range memberPeers {
		if strings.TrimSpace(peer.UserID) == assigneeUserID && (whitelistID == "" || peer.WhitelistID == whitelistID) {
			candidates = append(candidates, peer)
		}
	}
	if len(candidates) == 0 {
		return destination, ErrManagedGroupDestination
	}
	recipients := ownRecordsFirst(candidates, func(m ManagedWorkGroupMember) string { return m.UserID })
	if len(recipients) != 1 {
		return destination, ErrManagedRecipient
	}
	recipient := recipients[0]
	if len(recipient.ZaloUserID) > 128 || strings.TrimSpace(recipient.ZaloUserID) != recipient.ZaloUserID {
		return destination, ErrManagedRecipient
	}

	foundActor := managedAdmin(actor)
	seenWhitelist := make(map[string]bool, len(members))
	seenZaloUser := make(map[string]bool, len(members))
	for i := range members {
		members[i].WhitelistID = strings.TrimSpace(members[i].WhitelistID)
		members[i].UserID = strings.TrimSpace(members[i].UserID)
		members[i].ZaloUserID = strings.TrimSpace(members[i].ZaloUserID)
		members[i].Name = strings.TrimSpace(members[i].Name)
		if channel.ChannelType == managedDeliveryPersonal && (!managedPersonalZaloUID.MatchString(members[i].ZaloUserID) || members[i].ZaloUserID == channel.ExternalID) {
			return destination, ErrManagedGroupDestination
		}
		if members[i].WhitelistID == "" || members[i].UserID == "" || members[i].ZaloUserID == "" ||
			seenWhitelist[members[i].WhitelistID] || seenZaloUser[members[i].ZaloUserID] {
			return destination, ErrManagedGroupDestination
		}
		seenWhitelist[members[i].WhitelistID] = true
		seenZaloUser[members[i].ZaloUserID] = true
		foundActor = foundActor || members[i].UserID == actor.UserID
	}
	if !foundActor {
		return destination, ErrManagedGroupDestination
	}
	sort.Slice(members, func(i, j int) bool { return members[i].ZaloUserID < members[j].ZaloUserID })
	expectedMemberUserIDs := make([]string, len(members))
	for i := range members {
		expectedMemberUserIDs[i] = members[i].ZaloUserID
	}

	destination = ManagedWorkGroupDeliveryDestination{
		Channel:               channel,
		CRMGroupID:            group.ID,
		ZaloGroupID:           strings.TrimSpace(group.ZaloGroupID),
		WhitelistID:           recipient.WhitelistID,
		MentionUserID:         strings.TrimSpace(recipient.ZaloUserID),
		ExpectedMemberUserIDs: expectedMemberUserIDs,
		ExpectedMembers:       members,
	}
	return destination, nil
}

type managedGroupPeer struct {
	ManagedWorkGroupMember
	LinkAccount string
}

// ownRecordsFirst keeps identity links only where the channel has no whitelist
// record of its own with the same key.
func ownRecordsFirst(peers []managedGroupPeer, key func(ManagedWorkGroupMember) string) []ManagedWorkGroupMember {
	own := make(map[string]bool, len(peers))
	for _, peer := range peers {
		own[key(peer.ManagedWorkGroupMember)] = own[key(peer.ManagedWorkGroupMember)] || peer.LinkAccount == ""
	}
	members := make([]ManagedWorkGroupMember, 0, len(peers))
	for _, peer := range peers {
		if peer.LinkAccount == "" || !own[key(peer.ManagedWorkGroupMember)] {
			members = append(members, peer.ManagedWorkGroupMember)
		}
	}
	return members
}

func visibleManagedWorkGroups(tx *gorm.DB, actor models.UserTenant) *gorm.DB {
	query := internalManagedWorkGroups(tx, actor.TenantID)
	if managedAdmin(actor) {
		return query
	}
	// Private assignment permission alone does not grant the actor permission
	// to publish a task to a group they cannot participate in.
	return query.Where(`EXISTS (
		SELECT 1 FROM crm_group_employees actor_membership
		JOIN (?) AS peer ON peer.whitelist_id = actor_membership.zalo_whitelist_id
			AND peer.channel_id = crm_groups.channel_id
		WHERE actor_membership.group_id = crm_groups.id AND peer.user_id = ?
	)`, managedStaffPeers(tx, actor.TenantID), actor.UserID)
}

// managedStaffPeers lists the tenant's staff per Zalo account, so that a
// group's CRM employees are found by the ID they have on the group's account,
// whichever channel their whitelist record belongs to.
func managedStaffPeers(tx *gorm.DB, tenantID string) *gorm.DB {
	return db.ZaloStaffPeers(tx.Session(&gorm.Session{NewDB: true}), db.ZaloStaffScope{TenantID: tenantID})
}

// internalManagedWorkGroups are the CRM groups that hold only the workspace's
// own staff. internalGroupProblem names the condition a group fails: change
// both together.
func internalManagedWorkGroups(tx *gorm.DB, tenantID string) *gorm.DB {
	return tx.Model(&models.CRMGroup{}).
		Joins("JOIN channels ON channels.id = crm_groups.channel_id AND channels.tenant_id = crm_groups.tenant_id").
		Where("crm_groups.tenant_id = ? AND crm_groups.archived_at IS NULL", tenantID).
		Where("channels.channel_type IN ? AND channels.is_active = ?", []string{managedDeliveryOA, managedDeliveryPersonal}, true).
		Where("COALESCE(TRIM(crm_groups.zalo_group_id), '') <> '' AND COALESCE(TRIM(crm_groups.customer_code), '') = ''").
		Where(`NOT EXISTS (SELECT 1 FROM crm_groups duplicate_group
			WHERE duplicate_group.tenant_id = crm_groups.tenant_id
			  AND duplicate_group.channel_id = crm_groups.channel_id
			  AND duplicate_group.zalo_group_id = crm_groups.zalo_group_id
			  AND duplicate_group.id <> crm_groups.id
			  AND duplicate_group.archived_at IS NULL)`).
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = crm_groups.id)").
		Where("EXISTS (SELECT 1 FROM crm_group_employees WHERE group_id = crm_groups.id)").
		Where(`NOT EXISTS (
			SELECT 1
			FROM crm_group_employees employee
			LEFT JOIN (?) AS peer ON peer.whitelist_id = employee.zalo_whitelist_id
			 AND peer.channel_id = crm_groups.channel_id AND peer.user_id <> ''
			LEFT JOIN user_tenants employee_staff
			  ON employee_staff.tenant_id = crm_groups.tenant_id
			 AND employee_staff.user_id = peer.user_id
			WHERE employee.group_id = crm_groups.id
			  AND (employee_staff.user_id IS NULL OR EXISTS (
				SELECT 1 FROM (?) AS ambiguous
				WHERE ambiguous.channel_id = peer.channel_id
				  AND ambiguous.peer_id = peer.peer_id AND ambiguous.user_id <> peer.user_id
			  ))
		)`, managedStaffPeers(tx, tenantID), managedStaffPeers(tx, tenantID))
}
