package handlers

import (
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Secrets (provider API keys, ERP/Langflow/Astra credentials, and the URLs
// those credentials are sent to) are owner-only. An admin who could repoint
// a URL could have the app send the stored key to a server they control.

const ownerRequiredMessage = "Chỉ owner được đổi khóa bí mật (API key, mật khẩu, token) và địa chỉ máy chủ dùng chúng."

// requireOwnerForSecrets writes 403 and returns false when changed is true
// and the caller is not an owner.
func requireOwnerForSecrets(c *gin.Context, changed bool, what string) bool {
	if !changed || middleware.GetTenantRole(c) == "owner" {
		return true
	}
	log.Printf("[security] secret change denied: user=%s role=%s tenant=%s what=%s", middleware.GetUserID(c), middleware.GetTenantRole(c), middleware.GetTenantID(c), what)
	c.JSON(http.StatusForbidden, gin.H{"error": "owner_required", "message": ownerRequiredMessage})
	return false
}

// secretSettingChanged reports whether saving value would replace or clear
// the stored secret. The mask the API hands out means "keep".
func secretSettingChanged(tenantID, key, value string) bool {
	v := strings.TrimSpace(value)
	if isMaskedSecret(v) {
		return false
	}
	if v != "" {
		return true
	}
	var count int64
	err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", tenantID, key).Count(&count).Error
	return err != nil || count > 0
}

// plainSettingChanged reports whether a submitted connection value (URL,
// database, username) would point stored credentials somewhere new. It
// compares with the stored value, or fallback when nothing is stored,
// ignoring spaces and a trailing slash. An empty submission clears the
// override, so compare the resulting fallback with the current endpoint.
func plainSettingChanged(tenantID, key, value, fallback string) bool {
	submitted := normalizeSettingValue(value)
	if submitted == "" {
		submitted = normalizeSettingValue(fallback)
	}
	stored := getPlainSetting(tenantID, key)
	if stored == "" {
		stored = fallback
	}
	return submitted != normalizeSettingValue(stored)
}

func normalizeSettingValue(v string) string {
	return strings.TrimRight(strings.TrimSpace(v), "/")
}
