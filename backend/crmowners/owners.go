// Package crmowners keeps the private order recipients of CRM groups.
package crmowners

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MaxOwnersPerGroup keeps the private notices to a handful of people.
const MaxOwnersPerGroup = 10

// Approved is the ZaloCustomer status of a verified customer.
const Approved = "approved"

// ErrNotVerified means a chosen customer is not a verified customer of the tenant.
var ErrNotVerified = errors.New("owners must be verified customers of this tenant")

// ErrGuestUnavailable means the selected private address is not a candidate of this group.
var ErrGuestUnavailable = errors.New("guest is unavailable in the group roster")

// ErrTooMany means more owners were chosen than MaxOwnersPerGroup.
var ErrTooMany = errors.New("too many owners for one group")

// Owner is one private recipient of a CRM group.
type Owner struct {
	GroupID      string `json:"group_id"`
	CustomerID   string `json:"customer_id"`
	Name         string `json:"name"`
	CustomerCode string `json:"customer_code"`
	// ZaloUserID is the customer's Zalo OA user id ("" when they verified
	// only through personal Zalo).
	ZaloUserID string                 `json:"zalo_user_id"`
	Guest      models.GroupOwnerGuest `gorm:"embedded;embeddedPrefix:guest_" json:"-"`
}

// ownerRows includes designated guests and customers who are still approved.
func ownerRows(database *gorm.DB, tenantID string) *gorm.DB {
	return database.Table("crm_group_owners AS o").
		Joins("JOIN crm_groups AS g ON g.id = o.group_id AND g.tenant_id = o.tenant_id AND g.archived_at IS NULL").
		Joins("LEFT JOIN zalo_customers AS c ON c.id = o.zalo_customer_id AND c.tenant_id = o.tenant_id AND c.status = ?", Approved).
		Where("o.tenant_id = ? AND (c.id IS NOT NULL OR o.guest_sender_id <> '')", tenantID)
}

// ChatHidesPrices reports whether the chat is a group whose CRM group has an
// owner. Prices then stay out of that group. A 1:1 chat never hides prices.
// A database error hides prices: showing them to staff the owner wanted to
// keep them from cannot be taken back, a missing price can.
func ChatHidesPrices(ctx context.Context, database *gorm.DB, tenantID, channelID, zaloGroupID string) bool {
	zaloGroupID = strings.TrimSpace(zaloGroupID)
	if database == nil || tenantID == "" || zaloGroupID == "" {
		return false
	}
	queryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	query := ownerRows(database.WithContext(queryCtx), tenantID).
		Where("CAST(TRIM(g.zalo_group_id) AS BINARY) = CAST(? AS BINARY)", zaloGroupID)
	if channelID = strings.TrimSpace(channelID); channelID != "" {
		query = query.Where("(g.channel_id = ? OR COALESCE(TRIM(g.channel_id), '') = '')", channelID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		log.Printf("[crm-owners] cannot check owners of chat %s: %v; hiding prices", zaloGroupID, err)
		return true
	}
	return count > 0
}

// ByGroup returns the owners of each group, ordered by name.
func ByGroup(ctx context.Context, database *gorm.DB, tenantID string, groupIDs []string) (map[string][]Owner, error) {
	out := map[string][]Owner{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	var rows []Owner
	err := ownerRows(database.WithContext(ctx), tenantID).
		Where("o.group_id IN ?", groupIDs).
		Select(`o.group_id, o.zalo_customer_id AS customer_id, COALESCE(c.name, o.guest_name) AS name,
			c.customer_code, c.zalo_user_id, o.guest_channel_id, o.guest_account_external_id,
			o.guest_zalo_group_id, o.guest_sender_id, o.guest_name`).
		Order("name, customer_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.GroupID] = append(out[row.GroupID], row)
	}
	return out, nil
}

// Counts returns how many owners each group has.
func Counts(ctx context.Context, database *gorm.DB, tenantID string, groupIDs []string) (map[string]int, error) {
	owners, err := ByGroup(ctx, database, tenantID, groupIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(owners))
	for id, list := range owners {
		out[id] = len(list)
	}
	return out, nil
}

// Set replaces the owners of a group with approved customers.
func Set(ctx context.Context, database *gorm.DB, tenantID, groupID string, customerIDs []string, userID string) error {
	return SetRecipients(ctx, database, tenantID, groupID, customerIDs, nil, userID)
}

// GuestID is a stable recipient key scoped to the Zalo channel and account.
func GuestID(guest models.GroupOwnerGuest) string {
	digest := sha256.Sum256([]byte(guest.ChannelID + "\x00" + guest.AccountExternalID + "\x00" + guest.SenderID))
	return "guest_" + hex.EncodeToString(digest[:15])
}

// GuestInRoster checks the saved destination against the latest bound group roster.
func GuestInRoster(guest models.GroupOwnerGuest, members []db.CRMGroupOwnerRosterMember) bool {
	for _, member := range members {
		current := member.Guest
		if current.ChannelID == guest.ChannelID && current.AccountExternalID == guest.AccountExternalID &&
			current.ZaloGroupID == guest.ZaloGroupID && current.SenderID == guest.SenderID {
			return true
		}
	}
	return false
}

// PrivateOnlyGuest reports whether this exact Zalo address was designated to
// receive private notices. Call it only after normal identity checks found a guest.
func PrivateOnlyGuest(ctx context.Context, database *gorm.DB, channel models.Channel, senderID string) (bool, error) {
	if channel.ExternalID == "" || senderID == "" {
		return false, nil
	}
	var count int64
	err := database.WithContext(ctx).Table("crm_group_owners AS o").
		Joins("JOIN crm_groups AS g ON g.id = o.group_id AND g.tenant_id = o.tenant_id AND g.archived_at IS NULL").
		Where("o.tenant_id = ? AND o.guest_channel_id = ? AND o.guest_account_external_id = ? AND o.guest_sender_id = ?",
			channel.TenantID, channel.ID, channel.ExternalID, senderID).
		Count(&count).Error
	return count > 0, err
}

// SetRecipients replaces the group's approved customers and private-only guests atomically.
func SetRecipients(ctx context.Context, database *gorm.DB, tenantID, groupID string, customerIDs, guestIDs []string, userID string) error {
	ids, guests := uniqueIDs(customerIDs), uniqueIDs(guestIDs)
	if len(ids)+len(guests) > MaxOwnersPerGroup {
		return ErrTooMany
	}
	return database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var group models.CRMGroup
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Take(&group, "tenant_id = ? AND id = ?", tenantID, groupID).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			var count int64
			if err := tx.Model(&models.ZaloCustomer{}).
				Where("tenant_id = ? AND status = ? AND id IN ?", tenantID, Approved, ids).
				Count(&count).Error; err != nil {
				return err
			}
			if int(count) != len(ids) {
				return ErrNotVerified
			}
		}
		now := time.Now().UTC()
		rows := make([]models.CRMGroupOwner, 0, len(ids)+len(guests))
		for _, id := range ids {
			rows = append(rows, models.CRMGroupOwner{GroupID: groupID, ZaloCustomerID: id, TenantID: tenantID, CreatedBy: userID, CreatedAt: now})
		}
		if len(guests) > 0 {
			members, err := db.CRMGroupOwnerRoster(tx, tenantID, groupID)
			if err != nil {
				return err
			}
			var existing []models.CRMGroupOwner
			if err := tx.Where("tenant_id = ? AND group_id = ? AND guest_sender_id <> ''", tenantID, groupID).Find(&existing).Error; err != nil {
				return err
			}
			retained := make(map[string]bool, len(existing))
			for _, row := range existing {
				retained[row.ZaloCustomerID] = true
			}
			available := make(map[string]models.GroupOwnerGuest, len(members))
			for _, member := range members {
				id := GuestID(member.Guest)
				if !member.Approved || retained[id] {
					available[id] = member.Guest
				}
			}
			for _, id := range guests {
				guest, ok := available[id]
				if !ok {
					return ErrGuestUnavailable
				}
				rows = append(rows, models.CRMGroupOwner{GroupID: groupID, ZaloCustomerID: id, TenantID: tenantID, CreatedBy: userID, CreatedAt: now, Guest: guest})
			}
		}
		if err := tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Delete(&models.CRMGroupOwner{}).Error; err != nil {
			return err
		}
		if len(rows) > 0 {
			return tx.Create(&rows).Error
		}
		return nil
	})
}

func uniqueIDs(customerIDs []string) []string {
	seen := map[string]bool{}
	ids := make([]string, 0, len(customerIDs))
	for _, id := range customerIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
