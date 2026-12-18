package casework

import (
	"context"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ManagedEmployee struct {
	UserID      string `json:"user_id"`
	WhitelistID string `json:"whitelist_id"`
	Name        string `json:"name"`
	JobTitle    string `json:"job_title"`
	Department  string `json:"department"`
}

func CanAssignManagedWork(ctx context.Context, tenantID, actorID, assigneeID string) error {
	tx := db.DB.WithContext(ctx)
	return allowedManagedAssignee(tx, tenantID, actorID, assigneeID, false)
}

func managedMember(tx *gorm.DB, tenantID, userID string, lock bool) (models.UserTenant, error) {
	var member models.UserTenant
	if userID == "" || tenantID == "" {
		return member, ErrManagedForbidden
	}
	query := tx.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", tenantID, userID)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	err := query.Take(&member).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = ErrManagedForbidden
	}
	return member, err
}

func managedAdmin(member models.UserTenant) bool {
	return member.Role == "owner" || member.Role == "admin"
}

func allowedManagedAssignee(tx *gorm.DB, tenantID, actorID, assigneeID string, lock bool) error {
	actor, err := managedMember(tx, tenantID, actorID, lock)
	if err != nil {
		return err
	}
	if _, err := managedMember(tx, tenantID, assigneeID, lock); err != nil {
		return err
	}
	if managedAdmin(actor) {
		return nil
	}
	var count int64
	err = managedAssignableUsers(tx, actor).Where("user_tenants.user_id = ?", assigneeID).Count(&count).Error
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrManagedForbidden
	}
	return nil
}

func managedAssignableUsers(tx *gorm.DB, actor models.UserTenant) *gorm.DB {
	query := tx.Model(&models.UserTenant{}).Where("user_tenants.tenant_id = ?", actor.TenantID)
	if managedAdmin(actor) {
		return query
	}
	return query.Where(`(
		EXISTS (SELECT 1 FROM internal_work_staff_profiles p WHERE p.tenant_id = user_tenants.tenant_id AND p.user_id = user_tenants.user_id AND p.manager_user_id = ?)
		OR EXISTS (SELECT 1 FROM internal_work_assignment_grants g WHERE g.tenant_id = user_tenants.tenant_id AND g.assignee_user_id = user_tenants.user_id AND g.grantor_user_id = ?)
	)`, actor.UserID, actor.UserID)
}

func activeManagedOAWhitelist(tx *gorm.DB, tenantID string) *gorm.DB {
	return tx.Model(&models.ZaloWhitelist{}).
		Joins("JOIN channels ON channels.id = zalo_whitelist.channel_id AND channels.tenant_id = zalo_whitelist.tenant_id").
		Where("zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ? AND zalo_whitelist.user_id <> '' AND TRIM(zalo_whitelist.zalo_user_id) <> ''", tenantID, "active").
		Where("channels.channel_type = ? AND channels.is_active = ?", "zalo_oa", true)
}

func managedRecipient(tx *gorm.DB, tenantID, userID, whitelistID string, lock bool) (models.ZaloWhitelist, error) {
	var recipient models.ZaloWhitelist
	query := activeManagedOAWhitelist(tx, tenantID).Select("zalo_whitelist.*").Where("zalo_whitelist.user_id = ?", userID)
	if whitelistID != "" {
		query = query.Where("zalo_whitelist.id = ?", whitelistID)
	}
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	err := query.Order("zalo_whitelist.updated_at DESC, zalo_whitelist.id").Take(&recipient).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = ErrManagedRecipient
	}
	if len(recipient.ZaloUserID) > 128 || strings.TrimSpace(recipient.ZaloUserID) != recipient.ZaloUserID {
		err = ErrManagedRecipient
	}
	return recipient, err
}

func ListAssignableManagedStaff(ctx context.Context, tenantID, actorID string) ([]ManagedEmployee, error) {
	return ListAssignableManagedStaffForChannel(ctx, tenantID, actorID, "")
}

// Preserve web assignments to existing OA staff. When no OA is bound,
// accept a unique approved personal account and persist that exact target.
func defaultManagedTarget(tx *gorm.DB, tenantID, userID string, lock bool) (models.ManagedWorkDeliveryTarget, error) {
	return eligibleManagedTarget(tx, tenantID, userID, lock, false)
}

// A picker needs one display name even when multiple accounts are eligible.
// Actual delivery must resolve an unambiguous target or require a channel.
func eligibleManagedTarget(tx *gorm.DB, tenantID, userID string, lock, listing bool) (models.ManagedWorkDeliveryTarget, error) {
	var result models.ManagedWorkDeliveryTarget
	staff, err := managedRecipient(tx, tenantID, userID, "", lock)
	if err == nil {
		return models.ManagedWorkDeliveryTarget{ChannelID: staff.ChannelID, ChannelType: managedDeliveryOA, WhitelistID: staff.ID}, nil
	}
	if !errors.Is(err, ErrManagedRecipient) {
		return result, err
	}
	var accounts []models.Channel
	query := tx.Where("tenant_id=? AND channel_type=? AND is_active=?", tenantID, managedDeliveryPersonal, true)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "SHARE"})
	}
	if err := query.Order("id").Find(&accounts).Error; err != nil {
		return result, err
	}
	for _, ch := range accounts {
		if !ManagedWorkDeliveryChannelEligible(ch) {
			continue
		}
		target, err := managedDeliveryTargetForChannel(tx, ch, userID, lock)
		if errors.Is(err, ErrManagedRecipient) {
			continue
		}
		if err != nil {
			return result, err
		}
		if listing {
			return target, nil
		}
		if result.ChannelID != "" {
			return result, ErrManagedRecipient
		}
		result = target
	}
	if result.ChannelID == "" {
		return result, ErrManagedRecipient
	}
	return result, nil
}
