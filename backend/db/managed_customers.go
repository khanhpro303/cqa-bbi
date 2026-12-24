package db

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ManagedUnverifiedCustomerGroup struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ZaloGroupID string `json:"zalo_group_id"`
}

// ManagedUnverifiedCustomer is a read-only roster projection, never a CRM row.
type ManagedUnverifiedCustomer struct {
	ID         string                           `json:"id"`
	Name       string                           `json:"name"`
	Avatar     string                           `json:"avatar,omitempty"`
	ZaloUserID string                           `json:"zalo_user_id"`
	Groups     []ManagedUnverifiedCustomerGroup `json:"groups"`
	// A Zalo ID only means something within the channel that sees it.
	ChannelID         string `json:"channel_id"`
	ChannelType       string `json:"channel_type"`
	AccountExternalID string `json:"-"`
}

// Management follows CRM memberships and exact Zalo identities in their
// connected account. Keep the membership rules shared by all label reads.
const managedMembershipCTE = `
	WITH active_groups AS (
		SELECT g.id, g.tenant_id, g.channel_id, g.zalo_group_id, g.name, g.needs_management
		FROM crm_groups g
		LEFT JOIN channels ch ON ch.id = g.channel_id AND ch.tenant_id = g.tenant_id AND ch.is_active = TRUE
		WHERE g.tenant_id = ? AND g.archived_at IS NULL
		  AND (g.channel_id = '' OR g.channel_id IS NULL OR ch.id IS NOT NULL)
	),
	roster AS (
		SELECT m.group_id, m.channel_id, m.account_external_id, m.sender_id, m.name, m.avatar,
		       g.tenant_id, ch.channel_type
		FROM crm_group_zalo_members m
		JOIN active_groups g ON g.id = m.group_id AND g.zalo_group_id = m.zalo_group_id
		JOIN channels ch ON ch.id = m.channel_id AND ch.id = g.channel_id
		  AND ch.tenant_id = g.tenant_id AND ch.external_id = m.account_external_id
		  AND ch.is_active = TRUE AND ch.channel_type IN ('personal_zalo_import', 'zalo_oa')
		WHERE m.sender_id <> '' AND m.sender_id <> m.account_external_id
		  AND NOT EXISTS (
			SELECT 1 FROM zalo_whitelist staff
			WHERE staff.tenant_id = g.tenant_id AND staff.status = 'active'
			  AND staff.zalo_user_id = m.sender_id
			  AND (staff.channel_id = ch.id OR
			       (ch.channel_type = 'zalo_oa' AND (staff.channel_id = '' OR staff.channel_id IS NULL)))
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM personal_zalo_identity_links staff_link
			JOIN zalo_whitelist staff ON staff.id = staff_link.target_id
			  AND staff.tenant_id = g.tenant_id AND staff.status = 'active' AND staff.zalo_user_id <> ''
			JOIN channels source ON source.id = staff.channel_id AND source.tenant_id = g.tenant_id
			  AND (source.id = ch.id OR source.channel_type = 'zalo_oa')
			WHERE ch.channel_type = 'personal_zalo_import'
			  AND staff_link.tenant_id = g.tenant_id AND staff_link.channel_id = ch.id
			  AND staff_link.account_external_id = m.account_external_id
			  AND staff_link.sender_id = m.sender_id AND staff_link.kind = 'staff'
			  AND staff_link.verified_at IS NOT NULL
		  )
		  -- The tenant's own Zalo accounts sit in many customer groups.
		  AND NOT EXISTS (
			SELECT 1 FROM channels own_account
			WHERE ch.channel_type = 'personal_zalo_import' AND own_account.tenant_id = g.tenant_id
			  AND own_account.channel_type = 'personal_zalo_import' AND own_account.external_id = m.sender_id
		  )
		  -- This account may know the other one under another number.
		  AND NOT EXISTS (
			SELECT 1 FROM personal_zalo_identity_links sibling
			WHERE ch.channel_type = 'personal_zalo_import'
			  AND sibling.tenant_id = g.tenant_id AND sibling.channel_id = ch.id
			  AND sibling.account_external_id = m.account_external_id
			  AND sibling.sender_id = m.sender_id AND sibling.kind = 'bot'
		  )
		  AND NOT (ch.channel_type = 'personal_zalo_import' AND COALESCE(
			JSON_CONTAINS(ch.metadata, JSON_OBJECT('account_external_id', m.sender_id), '$.account_owners'), FALSE))
	),
	roster_customers AS (
		SELECT m.group_id, m.sender_id, customer.id AS customer_id
		FROM roster m
		JOIN personal_zalo_identity_links link ON m.channel_type = 'personal_zalo_import'
		  AND link.tenant_id = m.tenant_id AND link.channel_id = m.channel_id
		  AND link.account_external_id = m.account_external_id AND link.sender_id = m.sender_id
		  AND link.kind = 'customer' AND link.verified_at IS NOT NULL
		JOIN zalo_customers customer ON customer.id = link.target_id
		  AND customer.tenant_id = m.tenant_id AND customer.status = 'approved'
		UNION ALL
		SELECT m.group_id, m.sender_id, customer.id
		FROM roster m
		JOIN zalo_customers customer ON m.channel_type = 'zalo_oa'
		  AND customer.tenant_id = m.tenant_id AND customer.zalo_user_id = m.sender_id
		  AND customer.status = 'approved'
		WHERE NOT EXISTS (
			SELECT 1 FROM zalo_customers other
			WHERE other.tenant_id = customer.tenant_id AND other.zalo_user_id = m.sender_id
			  AND other.status = 'approved' AND other.id <> customer.id
		)
	),
	customer_memberships AS (
		SELECT g.id AS group_id, customer.id AS customer_id
		FROM active_groups g
		JOIN crm_group_customers gc ON gc.group_id = g.id
		JOIN zalo_customers customer ON customer.id = gc.zalo_customer_id AND customer.tenant_id = g.tenant_id
		UNION DISTINCT
		SELECT group_id, customer_id FROM roster_customers
	),
	inherited_customers AS (
		SELECT DISTINCT membership.customer_id
		FROM customer_memberships membership
		JOIN active_groups g ON g.id = membership.group_id AND g.needs_management = TRUE
	),
	pending_members AS (
		SELECT m.group_id, m.channel_id, m.channel_type, m.account_external_id, m.sender_id, m.name, m.avatar
		FROM roster m
		JOIN active_groups g ON g.id = m.group_id AND g.needs_management = TRUE
		WHERE NOT EXISTS (
			SELECT 1 FROM roster_customers known
			WHERE known.group_id = m.group_id AND known.sender_id = m.sender_id
		)
	)
`

// ManagedCustomerGroupIDs propagates an effective customer label to their
// other active groups. Those group badges do not grant labels to other peers.
func ManagedCustomerGroupIDs(database *gorm.DB, tenantID string) (map[string]bool, error) {
	var ids []string
	err := database.Raw(managedMembershipCTE+`
		SELECT id AS group_id FROM active_groups WHERE needs_management = TRUE
		UNION DISTINCT
		SELECT membership.group_id
		FROM customer_memberships membership
		JOIN zalo_customers customer ON customer.id = membership.customer_id
		LEFT JOIN inherited_customers inherited ON inherited.customer_id = membership.customer_id
		WHERE customer.needs_management = TRUE
		  OR (customer.status = 'approved' AND inherited.customer_id IS NOT NULL)
		UNION DISTINCT
		SELECT m.group_id FROM roster m
		JOIN pending_members pending ON pending.channel_id = m.channel_id
		  AND pending.account_external_id = m.account_external_id AND pending.sender_id = m.sender_id
	`, tenantID).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("managed customer groups: %w", err)
	}
	return managedIDSet(ids), nil
}

// ManagedViaGroupCustomerIDs considers only groups explicitly designated by
// an operator, so inherited group badges do not create recursive grants.
func ManagedViaGroupCustomerIDs(database *gorm.DB, tenantID string, ids []string) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var inherited []string
	err := database.Raw(managedMembershipCTE+`
		SELECT customer_id FROM inherited_customers WHERE customer_id IN ?
	`, tenantID, ids).Scan(&inherited).Error
	if err != nil {
		return nil, fmt.Errorf("managed-via-group customers: %w", err)
	}
	return managedIDSet(inherited), nil
}

func managedIDSet(ids []string) map[string]bool {
	result := make(map[string]bool, len(ids))
	for _, id := range ids {
		result[id] = true
	}
	return result
}

// ListManagedUnverifiedCustomers returns exact roster members from explicitly
// managed groups which do not resolve to verified customers. Staff and bot IDs
// take priority and are excluded.
func ListManagedUnverifiedCustomers(database *gorm.DB, tenantID string) ([]ManagedUnverifiedCustomer, error) {
	if database == nil {
		return nil, errors.New("managed unverified customers: nil database")
	}
	if strings.TrimSpace(tenantID) == "" {
		return nil, errors.New("managed unverified customers: tenant id is required")
	}

	type rosterRow struct {
		ChannelID, ChannelType, AccountExternalID, SenderID, Name, Avatar, GroupID, GroupName, ZaloGroupID string
	}
	var rows []rosterRow
	err := database.Raw(managedMembershipCTE+`
		SELECT m.channel_id, m.channel_type, m.account_external_id, m.sender_id, m.name, COALESCE(m.avatar, '') AS avatar,
		       g.id AS group_id, g.name AS group_name, g.zalo_group_id
		FROM pending_members m
		JOIN active_groups g ON g.id = m.group_id
		ORDER BY m.channel_id, m.account_external_id, m.sender_id, g.name, g.id
	`, tenantID).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("managed unverified customers: %w", err)
	}

	type groupedCustomer struct {
		Customer  ManagedUnverifiedCustomer
		SeenGroup map[string]bool
	}
	grouped := make(map[string]*groupedCustomer)
	order := make([]string, 0)
	for _, row := range rows {
		key := row.ChannelID + "\x00" + row.AccountExternalID + "\x00" + row.SenderID
		entry := grouped[key]
		if entry == nil {
			digest := sha256.Sum256([]byte(key))
			entry = &groupedCustomer{
				Customer: ManagedUnverifiedCustomer{
					ID: "roster_" + hex.EncodeToString(digest[:16]), Name: strings.TrimSpace(row.Name), Avatar: row.Avatar,
					ZaloUserID: row.SenderID, Groups: make([]ManagedUnverifiedCustomerGroup, 0, 1),
					ChannelID: row.ChannelID, ChannelType: row.ChannelType, AccountExternalID: row.AccountExternalID,
				},
				SeenGroup: make(map[string]bool),
			}
			grouped[key] = entry
			order = append(order, key)
		}
		if entry.Customer.Name == "" {
			entry.Customer.Name = strings.TrimSpace(row.Name)
		}
		if entry.Customer.Avatar == "" {
			entry.Customer.Avatar = row.Avatar
		}
		if !entry.SeenGroup[row.GroupID] {
			entry.SeenGroup[row.GroupID] = true
			entry.Customer.Groups = append(entry.Customer.Groups, ManagedUnverifiedCustomerGroup{
				ID: row.GroupID, Name: row.GroupName, ZaloGroupID: row.ZaloGroupID,
			})
		}
	}
	sort.Strings(order)
	result := make([]ManagedUnverifiedCustomer, 0, len(order))
	for _, key := range order {
		result = append(result, grouped[key].Customer)
	}
	return result, nil
}

// SaveCRMGroupZaloMembers replaces the latest observed roster atomically.
// Partial observations replace too: keeping unobserved rows would preserve
// increasingly stale management grants.
func SaveCRMGroupZaloMembers(database *gorm.DB, tenantID, groupID, zaloGroupID, channelID, accountID string, capturedAt time.Time, complete bool, members []models.CRMGroupZaloMember) error {
	if database == nil {
		return errors.New("save CRM group Zalo members: nil database")
	}
	tenantID, groupID = strings.TrimSpace(tenantID), strings.TrimSpace(groupID)
	zaloGroupID, channelID = strings.TrimSpace(zaloGroupID), strings.TrimSpace(channelID)
	accountID = strings.TrimSpace(accountID)
	if tenantID == "" || groupID == "" || zaloGroupID == "" || channelID == "" || accountID == "" {
		return errors.New("save CRM group Zalo members: tenant, group, Zalo group, channel and account are required")
	}
	if capturedAt.IsZero() {
		return errors.New("save CRM group Zalo members: captured timestamp is required")
	}
	capturedAt = capturedAt.UTC().Truncate(time.Millisecond)

	normalized := make([]models.CRMGroupZaloMember, 0, len(members))
	seen := make(map[string]bool, len(members))
	for _, member := range members {
		senderID := strings.TrimSpace(member.SenderID)
		if senderID == "" || len(senderID) > 64 || seen[senderID] {
			continue
		}
		seen[senderID] = true
		name := strings.TrimSpace(member.Name)
		nameRunes := []rune(name)
		if len(nameRunes) > 255 {
			name = string(nameRunes[:255])
		}
		normalized = append(normalized, models.CRMGroupZaloMember{
			GroupID: groupID, ZaloGroupID: zaloGroupID, SenderID: senderID,
			AccountExternalID: accountID, ChannelID: channelID, Name: name, Avatar: strings.TrimSpace(member.Avatar),
		})
	}
	if !complete && len(normalized) == 0 {
		return nil
	}

	return database.Transaction(func(tx *gorm.DB) error {
		var group models.CRMGroup
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ? AND archived_at IS NULL", groupID, tenantID).
			First(&group).Error; err != nil {
			return fmt.Errorf("save CRM group Zalo members: group scope: %w", err)
		}
		if group.ChannelID != channelID || strings.TrimSpace(group.ZaloGroupID) != zaloGroupID {
			return errors.New("save CRM group Zalo members: group is not linked to the supplied channel and Zalo group")
		}

		var channel models.Channel
		if err := tx.Where(
			"id = ? AND tenant_id = ? AND external_id = ? AND is_active = ? AND channel_type IN ?",
			channelID, tenantID, accountID, true, []string{"personal_zalo_import", "zalo_oa"},
		).First(&channel).Error; err != nil {
			return fmt.Errorf("save CRM group Zalo members: channel scope: %w", err)
		}
		if group.ManagementRosterAt != nil && !capturedAt.After(group.ManagementRosterAt.UTC()) {
			return nil
		}

		// Most member lists carry bare IDs. A name or photo read earlier still
		// belongs to the same person, so a new list must not wipe it.
		var known []models.CRMGroupZaloMember
		if err := tx.Select("sender_id", "name", "COALESCE(avatar, '') AS avatar").
			Where("group_id = ? AND channel_id = ? AND account_external_id = ?", groupID, channelID, accountID).
			Find(&known).Error; err != nil {
			return fmt.Errorf("save CRM group Zalo members: read known profiles: %w", err)
		}
		profiles := make(map[string]models.CRMGroupZaloMember, len(known))
		for _, member := range known {
			profiles[member.SenderID] = member
		}
		for i := range normalized {
			profile := profiles[normalized[i].SenderID]
			if normalized[i].Name == "" {
				normalized[i].Name = profile.Name
			}
			if normalized[i].Avatar == "" {
				normalized[i].Avatar = profile.Avatar
			}
		}
		if err := tx.Where("group_id = ?", groupID).Delete(&models.CRMGroupZaloMember{}).Error; err != nil {
			return fmt.Errorf("save CRM group Zalo members: replace old roster: %w", err)
		}
		if len(normalized) > 0 {
			if err := tx.Create(&normalized).Error; err != nil {
				return fmt.Errorf("save CRM group Zalo members: insert roster: %w", err)
			}
		}
		// A bot turn is bound to the group's updated_at, so reading who is in the
		// group must not look like an edit of the group.
		if err := tx.Model(&models.CRMGroup{}).Where("id = ? AND tenant_id = ?", groupID, tenantID).
			UpdateColumn("management_roster_at", capturedAt).Error; err != nil {
			return fmt.Errorf("save CRM group Zalo members: update captured timestamp: %w", err)
		}
		return nil
	})
}

// SaveCRMZaloMemberProfile records how one person looks on Zalo in every group
// where the connected account sees them. It never adds a member.
func SaveCRMZaloMemberProfile(database *gorm.DB, channelID, accountID, senderID, name, avatar string) error {
	return database.Model(&models.CRMGroupZaloMember{}).
		Where("channel_id = ? AND account_external_id = ? AND sender_id = ?", channelID, accountID, senderID).
		Updates(map[string]any{"name": name, "avatar": avatar}).Error
}
