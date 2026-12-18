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
// employee row resolves to an active whitelist entry on the group's active Zalo account.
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
			JOIN zalo_whitelist candidate_whitelist
			  ON candidate_whitelist.id = candidate.zalo_whitelist_id
			 AND candidate_whitelist.tenant_id = crm_groups.tenant_id
			 AND candidate_whitelist.channel_id = crm_groups.channel_id
			 AND candidate_whitelist.status = 'active'
			 AND COALESCE(TRIM(candidate_whitelist.user_id), '') <> ''
			 AND COALESCE(TRIM(candidate_whitelist.zalo_user_id), '') <> ''
			WHERE candidate.group_id = crm_groups.id
			  AND candidate_whitelist.user_id IN (?)
		)`, assignable).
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
	recipientQuery := tx.Model(&models.ZaloWhitelist{}).Where("tenant_id=? AND status=?", tenantID, "active").
		Select("zalo_whitelist.*").
		Where("zalo_whitelist.channel_id = ? AND zalo_whitelist.user_id = ?", group.ChannelID, assigneeUserID)
	if whitelistID != "" {
		recipientQuery = recipientQuery.Where("zalo_whitelist.id = ?", whitelistID)
	}
	if lock {
		recipientQuery = recipientQuery.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var recipients []models.ZaloWhitelist
	if err := recipientQuery.Order("zalo_whitelist.updated_at DESC, zalo_whitelist.id").Limit(2).Find(&recipients).Error; err != nil {
		return destination, err
	}
	if len(recipients) != 1 {
		return destination, ErrManagedRecipient
	}
	recipient := recipients[0]
	if len(recipient.ZaloUserID) > 128 || strings.TrimSpace(recipient.ZaloUserID) != recipient.ZaloUserID {
		return destination, ErrManagedRecipient
	}

	memberQuery := tx.Table("crm_group_employees AS membership").
		Select(`whitelist.id AS whitelist_id, whitelist.user_id,
			whitelist.zalo_user_id, whitelist.name`).
		Joins(`JOIN zalo_whitelist AS whitelist
			ON whitelist.id = membership.zalo_whitelist_id
			AND whitelist.tenant_id = ?
			AND whitelist.channel_id = ?
			AND whitelist.status = 'active'
			AND COALESCE(TRIM(whitelist.user_id), '') <> ''
			AND COALESCE(TRIM(whitelist.zalo_user_id), '') <> ''`, tenantID, group.ChannelID).
		Joins("JOIN user_tenants AS staff ON staff.tenant_id = whitelist.tenant_id AND staff.user_id = whitelist.user_id").
		Where("membership.group_id = ?", group.ID)
	if lock {
		memberQuery = memberQuery.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var members []ManagedWorkGroupMember
	if err := memberQuery.Scan(&members).Error; err != nil {
		return destination, err
	}
	var membershipCount int64
	if err := tx.Model(&models.CRMGroupEmployee{}).Where("group_id = ?", group.ID).Count(&membershipCount).Error; err != nil {
		return destination, err
	}
	if membershipCount == 0 || int64(len(members)) != membershipCount {
		return destination, ErrManagedGroupDestination
	}

	foundRecipient := false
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
		if members[i].WhitelistID == recipient.ID && members[i].UserID == assigneeUserID && members[i].ZaloUserID == recipient.ZaloUserID {
			foundRecipient = true
		}
	}
	if !foundRecipient || !foundActor {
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
		WhitelistID:           recipient.ID,
		MentionUserID:         strings.TrimSpace(recipient.ZaloUserID),
		ExpectedMemberUserIDs: expectedMemberUserIDs,
		ExpectedMembers:       members,
	}
	return destination, nil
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
		JOIN zalo_whitelist actor_whitelist ON actor_whitelist.id = actor_membership.zalo_whitelist_id
			AND actor_whitelist.tenant_id = crm_groups.tenant_id AND actor_whitelist.channel_id = crm_groups.channel_id
			AND actor_whitelist.status = 'active' AND TRIM(actor_whitelist.zalo_user_id) <> ''
		WHERE actor_membership.group_id = crm_groups.id AND actor_whitelist.user_id = ?
	)`, actor.UserID)
}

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
			LEFT JOIN zalo_whitelist employee_whitelist
			  ON employee_whitelist.id = employee.zalo_whitelist_id
			 AND employee_whitelist.tenant_id = crm_groups.tenant_id
			 AND employee_whitelist.channel_id = crm_groups.channel_id
			 AND employee_whitelist.status = 'active'
			 AND COALESCE(TRIM(employee_whitelist.user_id), '') <> ''
			 AND COALESCE(TRIM(employee_whitelist.zalo_user_id), '') <> ''
			LEFT JOIN user_tenants employee_staff
			  ON employee_staff.tenant_id = employee_whitelist.tenant_id
			 AND employee_staff.user_id = employee_whitelist.user_id
			WHERE employee.group_id = crm_groups.id
			  AND (employee_staff.user_id IS NULL OR EXISTS (
				SELECT 1 FROM zalo_whitelist ambiguous
				WHERE ambiguous.tenant_id = employee_whitelist.tenant_id
				  AND ambiguous.channel_id = employee_whitelist.channel_id
				  AND ambiguous.zalo_user_id = employee_whitelist.zalo_user_id
				  AND ambiguous.status = 'active' AND ambiguous.user_id <> employee_whitelist.user_id
			  ))
		)`)
}
