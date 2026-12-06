package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"golang.org/x/crypto/bcrypt"
)

type TenantUserResponse struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Permissions string `json:"permissions"`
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

	c.JSON(http.StatusOK, results)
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
		if !known[key] || strings.Trim(value, "rwd") != "" {
			return "", false
		}
	}
	// Older clients omit the new group when editing other permissions.
	// Keep a Service Quality value that's already been set for this member.
	if _, supplied := perms[models.PermServiceQuality]; !supplied && current != "" {
		var stored map[string]string
		if err := json.Unmarshal([]byte(current), &stored); err == nil {
			if grant, exists := stored[models.PermServiceQuality]; exists {
				perms[models.PermServiceQuality] = grant
				encoded, _ := json.Marshal(perms)
				raw = string(encoded)
			}
		}
	}
	expanded, _ := models.ExpandLegacyMemberPermissions(raw)
	expanded, _ = models.ExpandServiceQualityPermission(expanded)
	return expanded, true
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
		Permissions string `json:"permissions"` // JSON permissions for member role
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
	if req.Role != "member" {
		permissions = ""
	}
	// Only owners create admins.
	if req.Role == "admin" && middleware.GetTenantRole(c) != "owner" {
		c.JSON(http.StatusForbidden, gin.H{"error": "admin_cannot_manage_owner_or_admin"})
		return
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
	db.DB.Create(&ut)

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.invited", "user", user.ID,
		fmt.Sprintf("Mời %s (%s) vào tenant với vai trò %s", user.Name, user.Email, req.Role), "", c.ClientIP())

	c.JSON(http.StatusOK, TenantUserResponse{
		UserID: user.ID,
		Email:  user.Email,
		Name:   user.Name,
		Role:   req.Role,
	})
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
	permissions, ok := normalizeMemberPermissions(req.Permissions, targetUT.Permissions)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_permissions"})
		return
	}

	updates := map[string]interface{}{"role": req.Role}
	if permissions != "" {
		updates["permissions"] = permissions
	}
	db.DB.Model(&models.UserTenant{}).
		Where("user_id = ? AND tenant_id = ?", userID, tenantID).
		Updates(updates)

	if req.Role != targetUT.Role {
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.role_changed", "user", userID,
			fmt.Sprintf("Đổi vai trò user %s: %s→%s", userID, targetUT.Role, req.Role), "", c.ClientIP())
	}

	c.JSON(http.StatusOK, gin.H{"message": "role_updated"})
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

	result := db.DB.Model(&models.User{}).Where("id = ?", userID).Updates(map[string]interface{}{
		"password_hash": string(hash),
		"token_version": db.DB.Raw("token_version + 1"), // invalidate existing sessions
	})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password_reset_failed"})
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

	result := db.DB.Where("user_id = ? AND tenant_id = ?", userID, tenantID).
		Delete(&models.UserTenant{})
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "user_not_in_tenant"})
		return
	}
	if hasHandlerTable(db.DB, &models.ZaloWhitelist{}) {
		_ = db.DB.Model(&models.ZaloWhitelist{}).
			Where("tenant_id = ? AND user_id = ?", tenantID, userID).
			Update("user_id", "").Error
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "user.removed", "user", userID,
		fmt.Sprintf("Gỡ user %s khỏi tenant", userID), "", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{"message": "user_removed"})
}
