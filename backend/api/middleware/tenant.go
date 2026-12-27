package middleware

import (
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// TenantContext extracts tenant_id from URL param and verifies user has access.
//
//go:noinline
func TenantContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		if p := probeOf(c); p != nil {
			p.enter(c)
			return
		}
		tenantID := c.Param("tenantId")
		if tenantID == "" {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "tenant_id_required"})
			return
		}

		userID := GetUserID(c)
		if userID == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authorization_required"})
			return
		}

		// Check user has access to this tenant
		var ut models.UserTenant
		result := db.DB.Where("user_id = ? AND tenant_id = ?", userID, tenantID).First(&ut)
		if result.Error != nil {
			log.Printf("[security] tenant access denied: user=%s tenant=%s ip=%s", userID, tenantID, c.ClientIP())
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "tenant_access_denied"})
			return
		}

		c.Set("tenant_id", tenantID)
		c.Set("tenant_role", ut.Role)
		c.Set("tenant_permissions", ut.Permissions)
		c.Next()
	}
}

// GetTenantID extracts tenant ID from gin context.
func GetTenantID(c *gin.Context) string {
	if v, exists := c.Get("tenant_id"); exists {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// GetTenantRole extracts tenant role from gin context.
func GetTenantRole(c *gin.Context) string {
	if v, exists := c.Get("tenant_role"); exists {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// RequireRole checks that the user has at least the specified role.
//
//go:noinline
func RequireRole(roles ...string) gin.HandlerFunc {
	roleMap := make(map[string]bool)
	for _, r := range roles {
		roleMap[r] = true
	}
	return func(c *gin.Context) {
		role := GetTenantRole(c)
		if !roleMap[role] {
			denied(c, "RBAC denied: user=%s role=%s required=%v path=%s", GetUserID(c), role, roles, c.Request.URL.Path)
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "insufficient_role"})
			return
		}
		pass(c)
	}
}

// HasPermission evaluates a workspace grant (models.HasMemberPermission):
// Admin bypasses ordinary permissions; protected AI resources require an
// explicit grant for both Admin and Member.
func HasPermission(role, permissions, resource, action string) bool {
	return models.HasMemberPermission(role, permissions, resource, action)
}

// HasTenantPermission checks the permission for the tenant resolved by
// TenantContext on this request.
func HasTenantPermission(c *gin.Context, resource, action string) bool {
	return HasPermission(GetTenantRole(c), c.GetString("tenant_permissions"), resource, action)
}

// IsTenantManager reports whether the request's tenant role is owner or admin.
func IsTenantManager(c *gin.Context) bool {
	role := GetTenantRole(c)
	return role == "owner" || role == "admin"
}

// RequirePermission protects a route with the same policy as handler-level checks.
//
//go:noinline
func RequirePermission(resource, action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !HasTenantPermission(c, resource, action) {
			denied(c, "permission denied: user=%s resource=%s action=%s path=%s", GetUserID(c), resource, action, c.Request.URL.Path)
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
			return
		}
		pass(c)
	}
}

// RequireAnyPermission passes when any one of the "resource:action" pairs is
// granted, e.g. RequireAnyPermission("settings:r", "channels:r"). Use it for
// read endpoints that several pages share.
//
//go:noinline
func RequireAnyPermission(pairs ...string) gin.HandlerFunc {
	type grant struct{ resource, action string }
	grants := make([]grant, 0, len(pairs))
	for _, pair := range pairs {
		resource, action, ok := strings.Cut(pair, ":")
		if !ok || resource == "" || action == "" {
			panic("RequireAnyPermission: invalid pair " + pair)
		}
		grants = append(grants, grant{resource, action})
	}
	return func(c *gin.Context) {
		for _, g := range grants {
			if HasTenantPermission(c, g.resource, g.action) {
				pass(c)
				return
			}
		}
		denied(c, "permission denied: user=%s required_any=%v path=%s", GetUserID(c), pairs, c.Request.URL.Path)
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
	}
}
