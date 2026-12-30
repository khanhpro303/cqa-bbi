package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/realtime"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type TenantUserResponse struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Permissions string `json:"permissions"`
	// Avatar is set where a page draws the user; see db.UserAvatars.
	Avatar string `json:"avatar,omitempty"`
}

func ListTenantUsers(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var userTenants []models.UserTenant
	db.DB.Where("tenant_id = ?", tenantID).Find(&userTenants)

	// Name/email/role feed pickers on several pages (case assignee, channel
	// account owners, agent revisions); the permission map is only for the
	// Users page.
	showPermissions := middleware.HasTenantPermission(c, "settings", "r")
	var results []TenantUserResponse
	for _, ut := range userTenants {
		var user models.User
		if err := db.DB.Where("id = ?", ut.UserID).First(&user).Error; err == nil {
			results = append(results, TenantUserResponse{
				UserID:      user.ID,
				Email:       user.Email,
				Name:        user.Name,
				Role:        ut.Role,
				Permissions: permissionsIf(showPermissions, ut.Permissions),
			})
		}
	}
	addUserAvatars(c, tenantID, results)

	c.JSON(http.StatusOK, results)
}

// addUserAvatars is best effort: the list is still useful with initials.
func addUserAvatars(c *gin.Context, tenantID string, users []TenantUserResponse) {
	ids := make([]string, len(users))
	for i, user := range users {
		ids[i] = user.UserID
	}
	avatars, err := db.UserAvatars(db.DB.WithContext(c.Request.Context()), tenantID, ids...)
	if err != nil {
		log.Printf("tenant users: tenant=%s: load avatars: %v", tenantID, err)
	}
	for i := range users {
		users[i].Avatar = avatars[users[i].UserID]
	}
}

// primaryOwnerID is the tenant's first owner (earliest account). Other owners
// cannot demote, remove or reset that person, so a co-owner can never lock
// the founder out.
func primaryOwnerID(tenantID string) (string, error) {
	var id string
	err := db.DB.Table("user_tenants").
		Select("user_tenants.user_id").
		Joins("JOIN users ON users.id = user_tenants.user_id").
		Where("user_tenants.tenant_id = ? AND user_tenants.role = ?", tenantID, "owner").
		Order("users.created_at ASC, users.id ASC").
		Limit(1).
		Scan(&id).Error
	return id, err
}

func protectPrimaryOwner(c *gin.Context, tenantID, targetUserID string) bool {
	if targetUserID == middleware.GetUserID(c) {
		return true
	}
	ownerID, err := primaryOwnerID(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "owner_lookup_failed"})
		return false
	}
	if targetUserID != ownerID {
		return true
	}
	log.Printf("[security] primary owner protected: user=%s target=%s tenant=%s path=%s", middleware.GetUserID(c), targetUserID, tenantID, c.Request.URL.Path)
	c.JSON(http.StatusForbidden, gin.H{"error": "primary_owner_protected", "message": "Không thể thay đổi owner chính của workspace."})
	return false
}

// normalizeMemberPermissions validates the permission JSON and fills groups
// an older client did not send (see models.ExpandLegacyMemberPermissions).
func normalizeMemberPermissions(raw, current string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	var perms map[string]string
	if err := json.Unmarshal([]byte(raw), &perms); err != nil || perms == nil {
		return "", false
	}
	known := map[string]bool{}
	for _, g := range models.MemberPermissionGroups {
		known[g] = true
	}
	for key, value := range perms {
		if !known[key] || strings.Trim(value, "rwd") != "" ||
			(models.IsProtectedAIPermission(key) && value != "" && value != "r" && value != "rw") {
			return "", false
		}
	}
	// Older clients omit newer groups when editing other permissions. Preserve
	// explicitly stored values so a routine save cannot silently revoke them.
	if current != "" {
		var stored map[string]string
		if err := json.Unmarshal([]byte(current), &stored); err == nil {
			for _, key := range append([]string{models.PermServiceQuality, models.PermCompanyZalo, models.PermDropship}, models.ProtectedAIPermissionGroups...) {
				if _, supplied := perms[key]; supplied {
					continue
				}
				if grant, exists := stored[key]; exists {
					perms[key] = grant
				}
			}
			encoded, _ := json.Marshal(perms)
			raw = string(encoded)
		}
	}
	expanded, _ := models.ExpandLegacyMemberPermissions(raw)
	expanded, _ = models.ExpandServiceQualityPermission(expanded)
	return expanded, true
}

func permissionMap(raw string) map[string]string {
	perms := map[string]string{}
	_ = json.Unmarshal([]byte(raw), &perms)
	return perms
}

func protectedPermissions(raw string) map[string]string {
	all := permissionMap(raw)
	protected := make(map[string]string, len(models.ProtectedAIPermissionGroups))
	for _, key := range models.ProtectedAIPermissionGroups {
		if grant, supplied := all[key]; supplied {
			protected[key] = grant
		}
	}
	return protected
}

func applyProtectedPermissions(raw string, grants map[string]string) string {
	perms := permissionMap(raw)
	for _, key := range models.ProtectedAIPermissionGroups {
		delete(perms, key)
		if grant, supplied := grants[key]; supplied {
			perms[key] = grant
		}
	}
	encoded, _ := json.Marshal(perms)
	return string(encoded)
}

func hasProtectedPermission(raw string) bool {
	perms := permissionMap(raw)
	for _, key := range models.ProtectedAIPermissionGroups {
		if perms[key] != "" {
			return true
		}
	}
	return false
}

func permissionsIf(show bool, permissions string) string {
	if show {
		return permissions
	}
	return ""
}

func InviteUser(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		Name        string `json:"name" binding:"required"`
		Email       string `json:"email" binding:"required,email"`
		Password    string `json:"password" binding:"required"`
		Role        string `json:"role" binding:"required,oneof=admin member"`
		Permissions string `json:"permissions"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}
	if err := validatePasswordComplexity(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "weak_password", "message": err.Error()})
		return
	}
	permissions, ok := normalizeMemberPermissions(req.Permissions, "")
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_permissions"})
		return
	}
	// Only owners create admins.
	if req.Role == "admin" && middleware.GetTenantRole(c) != "owner" {
		c.JSON(http.StatusForbidden, gin.H{"error": "admin_cannot_manage_owner_or_admin"})
		return
	}
	if middleware.GetTenantRole(c) != "owner" && hasProtectedPermission(permissions) {
		c.JSON(http.StatusForbidden, gin.H{"error": "owner_required_for_ai_permissions"})
		return
	}
	if req.Role == "admin" {
		permissions = applyProtectedPermissions("{}", protectedPermissions(permissions))
	}

	// Check if user already exists
	var user models.User
	err := db.DB.Where("email = ?", req.Email).First(&user).Error
	if err != nil {
		// User doesn't exist — create new user
		hash, _ := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		user = models.User{
			ID:           uuid.New().String(),
			Email:        req.Email,
			Name:         req.Name,
			PasswordHash: string(hash),
			Language:     "vi",
		}
		if err := db.DB.Create(&user).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "failed_to_create_user"})
			return
		}
	}

	// Check if already in tenant
	var existing models.UserTenant
	if db.DB.Where("user_id = ? AND tenant_id = ?", user.ID, tenantID).First(&existing).Error == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "user_already_in_tenant"})
		return
	}

	// Add to tenant
	ut := models.UserTenant{
		UserID:      user.ID,
		TenantID:    tenantID,
		Role:        req.Role,
		Permissions: permissions,
	}
	if err := db.DB.Create(&ut).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_add_user"})
		return
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.invited", "user", user.ID,
		fmt.Sprintf("Mời %s (%s) vào tenant với vai trò %s", user.Name, user.Email, req.Role), "", c.ClientIP())

	// An existing account can already have an avatar.
	invited := []TenantUserResponse{{
		UserID:      user.ID,
		Email:       user.Email,
		Name:        user.Name,
		Role:        req.Role,
		Permissions: permissions,
	}}
	addUserAvatars(c, tenantID, invited)
	c.JSON(http.StatusOK, invited[0])
}

func UpdateUserRole(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	userID := c.Param("userId")
	currentUserID := middleware.GetUserID(c)
	currentRole := middleware.GetTenantRole(c)

	// Can't change own role
	if userID == currentUserID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot_change_own_role"})
		return
	}

	var req struct {
		Role        string `json:"role" binding:"required,oneof=owner admin member"`
		Permissions string `json:"permissions"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}

	// Role hierarchy: owner can manage all, admin can only manage members
	var targetUT models.UserTenant
	if err := db.DB.Where("user_id = ? AND tenant_id = ?", userID, tenantID).First(&targetUT).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user_not_in_tenant"})
		return
	}
	// Admins may only edit members' permissions; they cannot promote anyone
	// or touch owners/admins.
	if currentRole == "admin" && (targetUT.Role != "member" || req.Role != "member") {
		c.JSON(http.StatusForbidden, gin.H{"error": "admin_cannot_manage_owner_or_admin"})
		return
	}
	if req.Role != "owner" && !protectPrimaryOwner(c, tenantID, userID) {
		return
	}
	requestedProtected := protectedPermissions(req.Permissions)
	currentProtected := protectedPermissions(targetUT.Permissions)
	if currentRole != "owner" {
		for key, requested := range requestedProtected {
			if currentProtected[key] != requested {
				c.JSON(http.StatusForbidden, gin.H{"error": "owner_required_for_ai_permissions"})
				return
			}
		}
	}
	requested := req.Permissions
	if strings.TrimSpace(requested) == "" {
		requested = targetUT.Permissions
		if req.Role != targetUT.Role {
			requested = applyProtectedPermissions(requested, nil)
		}
	}
	permissions, ok := normalizeMemberPermissions(requested, targetUT.Permissions)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_permissions"})
		return
	}
	switch {
	case req.Role == "owner":
		permissions = applyProtectedPermissions(permissions, nil)
	case req.Role != targetUT.Role:
		permissions = applyProtectedPermissions(permissions, requestedProtected)
	case currentRole != "owner":
		permissions = applyProtectedPermissions(permissions, currentProtected)
	}
	if req.Role == targetUT.Role && permissions == targetUT.Permissions {
		c.JSON(http.StatusOK, gin.H{"message": "role_updated", "role": req.Role, "permissions": permissions})
		return
	}

	updates := map[string]interface{}{"role": req.Role, "permissions": permissions}
	result := db.DB.Model(&models.UserTenant{}).
		Where("user_id = ? AND tenant_id = ? AND role = ? AND COALESCE(permissions, '') = ?", userID, tenantID, targetUT.Role, targetUT.Permissions).
		Updates(updates)
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "role_update_failed"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "user_permissions_changed"})
		return
	}

	if req.Role != targetUT.Role {
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.role_changed", "user", userID,
			fmt.Sprintf("Đổi vai trò user %s: %s→%s", userID, targetUT.Role, req.Role), "", c.ClientIP())
	}
	if permissions != targetUT.Permissions {
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.permissions_changed", "user", userID,
			fmt.Sprintf("Cập nhật quyền user %s", userID), "", c.ClientIP())
	}

	c.JSON(http.StatusOK, gin.H{"message": "role_updated", "role": req.Role, "permissions": permissions})
}

func ResetUserPassword(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	userID := c.Param("userId")

	var req struct {
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}

	// Verify user belongs to this tenant
	var ut models.UserTenant
	if err := db.DB.Where("user_id = ? AND tenant_id = ?", userID, tenantID).First(&ut).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user_not_in_tenant"})
		return
	}
	// Same hierarchy as role changes: an admin may only reset members.
	// Without this an admin could set the owner's password and sign in as them.
	if !protectPrimaryOwner(c, tenantID, userID) {
		return
	}
	if middleware.GetTenantRole(c) == "admin" && (ut.Role == "owner" || ut.Role == "admin") {
		log.Printf("[security] password reset denied: user=%s target=%s target_role=%s tenant=%s", middleware.GetUserID(c), userID, ut.Role, tenantID)
		c.JSON(http.StatusForbidden, gin.H{"error": "admin_cannot_manage_owner_or_admin"})
		return
	}
	if middleware.GetTenantRole(c) == "admin" && hasProtectedPermission(ut.Permissions) {
		log.Printf("[security] password reset denied for protected account: user=%s target=%s tenant=%s", middleware.GetUserID(c), userID, tenantID)
		c.JSON(http.StatusForbidden, gin.H{"error": "protected_account_password_reset_denied"})
		return
	}
	if userID != middleware.GetUserID(c) {
		var otherWorkspaceCount int64
		if err := db.DB.Model(&models.UserTenant{}).
			Where("user_id = ? AND tenant_id <> ?", userID, tenantID).
			Count(&otherWorkspaceCount).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "membership_lookup_failed"})
			return
		}
		if otherWorkspaceCount > 0 {
			log.Printf("[security] cross-workspace password reset denied: user=%s target=%s tenant=%s", middleware.GetUserID(c), userID, tenantID)
			c.JSON(http.StatusForbidden, gin.H{"error": "shared_account_password_reset_denied"})
			return
		}
	}

	// Validate password complexity (same rules as registration)
	if err := validatePasswordComplexity(req.Password); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "weak_password", "message": err.Error()})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password_hash_failed"})
		return
	}

	changed := false
	err = db.DB.Transaction(func(tx *gorm.DB) error {
		update := tx.Model(&models.User{}).Where("id = ?", userID)
		if userID != middleware.GetUserID(c) {
			currentMembership := db.DB.Model(&models.UserTenant{}).Select("1").
				Where("user_id = ? AND tenant_id = ? AND role = ? AND COALESCE(permissions, '') = ?", userID, tenantID, ut.Role, ut.Permissions)
			otherMemberships := db.DB.Model(&models.UserTenant{}).Select("1").
				Where("user_id = ? AND tenant_id <> ?", userID, tenantID)
			update = update.Where("EXISTS (?) AND NOT EXISTS (?)", currentMembership, otherMemberships)
		}
		result := update.Updates(map[string]interface{}{
			"password_hash": string(hash),
			"token_version": db.DB.Raw("token_version + 1"), // invalidate existing sessions
		})
		changed = result.RowsAffected > 0
		if result.Error != nil || !changed {
			return result.Error
		}
		// Whoever held the old password could have linked a Google account of
		// their own with it, and would still sign in with that. The same goes
		// for an outside AI app.
		if err := tx.Where("user_id = ?", userID).Delete(&models.GoogleIdentity{}).Error; err != nil {
			return err
		}
		return db.RevokeMCPAccess(tx, userID)
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password_reset_failed"})
		return
	}
	if !changed {
		c.JSON(http.StatusConflict, gin.H{"error": "user_permissions_changed"})
		return
	}
	log.Printf("[security] password reset: user=%s reset_by=%s tenant=%s", userID, middleware.GetUserID(c), tenantID)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.password_reset", "user", userID,
		fmt.Sprintf("Admin đặt lại mật khẩu cho user %s", userID), "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"message": "password_reset"})
}

func RemoveUserFromTenant(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	userID := c.Param("userId")
	currentUserID := middleware.GetUserID(c)

	// Can't remove self
	if userID == currentUserID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot_remove_self"})
		return
	}
	if !protectPrimaryOwner(c, tenantID, userID) {
		return
	}

	// Their personal assistants, in-app chats and Zalo staff records end with
	// the membership: a staff record left active would keep them staff in chats
	// and internal group notices.
	var unsent []string
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		result := tx.Where("user_id = ? AND tenant_id = ?", userID, tenantID).Delete(&models.UserTenant{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := agents.DeletePersonalAgentsOf(tx, tenantID, userID); err != nil {
			return err
		}
		if hasHandlerTable(tx, &models.AppChat{}) {
			if err := appchat.DeleteOf(tx, tenantID, userID); err != nil {
				return err
			}
		}
		if hasHandlerTable(tx, &models.InboxOutgoing{}) {
			var err error
			if unsent, err = inbox.DeleteMember(tx, tenantID, userID); err != nil {
				return err
			}
		}
		if !hasHandlerTable(tx, &models.ZaloWhitelist{}) {
			return nil
		}
		return tx.Model(&models.ZaloWhitelist{}).
			Where("tenant_id = ? AND user_id = ?", tenantID, userID).
			Updates(map[string]any{"user_id": "", "status": models.ZaloWhitelistRevoked}).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "user_not_in_tenant"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "user_remove_failed"})
		return
	}
	if inboxSender != nil {
		inboxSender.RemoveFiles(unsent)
	}
	stopPersonalWork(c.Request.Context(), tenantID, userID, currentUserID, func(models.AgentTask) bool { return true })
	agents.ForgetOwnLinks(c.Request.Context(), tenantID, userID)
	agents.ForgetTold(c.Request.Context(), tenantID, userID)
	realtime.Publish(c.Request.Context(), tenantID, realtime.EventZaloWhitelistUpdated)

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.removed", "user", userID,
		fmt.Sprintf("Gỡ user %s khỏi tenant", userID), "", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{"message": "user_removed"})
}
