// Package crmowners keeps the owners of CRM groups: verified customers (the
// shop owner, the customer's boss) who get the priced order and the payment
// QR privately, while the group chat only sees the order without prices.
package crmowners

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MaxOwnersPerGroup keeps the private notices to a handful of people.
const MaxOwnersPerGroup = 10

// Approved is the ZaloCustomer status of a verified customer.
const Approved = "approved"

// ErrInternalGroup prevents customer owners on staff-only groups.
var ErrInternalGroup = errors.New("internal groups cannot have customer owners")

// ErrNotVerified means a chosen customer is not a verified customer of the tenant.
var ErrNotVerified = errors.New("owners must be verified customers of this tenant")

// ErrTooMany means more owners were chosen than MaxOwnersPerGroup.
var ErrTooMany = errors.New("too many owners for one group")

// Owner is one verified customer who owns a CRM group.
type Owner struct {
	GroupID      string `json:"group_id"`
	CustomerID   string `json:"customer_id"`
	Name         string `json:"name"`
	CustomerCode string `json:"customer_code"`
	// ZaloUserID is the customer's Zalo OA user id ("" when they verified
	// only through personal Zalo).
	ZaloUserID string `json:"zalo_user_id"`
}

// ownerRows joins owners to their group and to verified customers only: an
// owner whose customer record was rejected or removed stops counting.
func ownerRows(database *gorm.DB, tenantID string) *gorm.DB {
	return database.Table("crm_group_owners AS o").
		Joins("JOIN crm_groups AS g ON g.id = o.group_id AND g.tenant_id = o.tenant_id AND g.archived_at IS NULL").
		Joins("JOIN zalo_customers AS c ON c.id = o.zalo_customer_id AND c.tenant_id = o.tenant_id AND c.status = ?", Approved).
		Where("o.tenant_id = ?", tenantID)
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

// ByGroup returns the verified owners of each group, ordered by name.
func ByGroup(ctx context.Context, database *gorm.DB, tenantID string, groupIDs []string) (map[string][]Owner, error) {
	out := map[string][]Owner{}
	if len(groupIDs) == 0 {
		return out, nil
	}
	var rows []Owner
	err := ownerRows(database.WithContext(ctx), tenantID).
		Where("o.group_id IN ?", groupIDs).
		Select("o.group_id AS group_id, c.id AS customer_id, c.name AS name, c.customer_code AS customer_code, c.zalo_user_id AS zalo_user_id").
		Order("c.name, c.id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.GroupID] = append(out[row.GroupID], row)
	}
	return out, nil
}

// Counts returns how many verified owners each group has.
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

// Set replaces the owners of a group. Every customer must be a verified
// customer of the tenant.
func Set(ctx context.Context, database *gorm.DB, tenantID, groupID string, customerIDs []string, userID string) error {
	seen := map[string]bool{}
	ids := make([]string, 0, len(customerIDs))
	for _, id := range customerIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) > MaxOwnersPerGroup {
		return ErrTooMany
	}
	sort.Strings(ids)
	return database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(ids) > 0 {
			var group models.CRMGroup
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "bot_internal").Where("tenant_id = ? AND id = ?", tenantID, groupID).Take(&group).Error; err != nil {
				return err
			}
			if group.BotInternal {
				return ErrInternalGroup
			}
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
		if err := tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Delete(&models.CRMGroupOwner{}).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, id := range ids {
			row := models.CRMGroupOwner{GroupID: groupID, ZaloCustomerID: id, TenantID: tenantID, CreatedBy: userID, CreatedAt: now}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
