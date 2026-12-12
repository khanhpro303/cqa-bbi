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
	tx := db.DB.WithContext(ctx)
	actor, err := managedMember(tx, tenantID, actorID, false)
	if err != nil {
		return nil, err
	}
	eligible := managedAssignableUsers(tx.Session(&gorm.Session{NewDB: true}), actor).Select("user_tenants.user_id")
	var rows []ManagedEmployee
	err = activeManagedOAWhitelist(tx, tenantID).
		Select("zalo_whitelist.user_id, zalo_whitelist.id AS whitelist_id, COALESCE(NULLIF(TRIM(zalo_whitelist.name), ''), NULLIF(TRIM(users.name), ''), users.email) AS name, p.job_title, p.department").
		Joins("JOIN users ON users.id = zalo_whitelist.user_id").
		Joins("LEFT JOIN internal_work_staff_profiles p ON p.tenant_id = zalo_whitelist.tenant_id AND p.user_id = zalo_whitelist.user_id").
		Where("zalo_whitelist.user_id IN (?)", eligible).
		Order("name, zalo_whitelist.updated_at DESC, zalo_whitelist.id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]ManagedEmployee, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if !seen[row.UserID] {
			out = append(out, row)
			seen[row.UserID] = true
		}
	}
	return out, nil
}
