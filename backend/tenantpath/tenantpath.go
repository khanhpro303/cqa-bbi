// Package tenantpath decides the first segment of a company's page addresses,
// such as "bbi" in https://crm.example/bbi/dropship. The web app and every link
// the backend sends use it, so both always show the same address.
package tenantpath

import (
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// reserved are the first path segments that the server or the web app already
// uses. TestReservedCoversEveryRoute fails when a new route is missing here.
var reserved = []string{
	"assets", "guides", "health", "login", "maps", "mcp", "oauth", "privacy-policy", "setup",
}

// Usable reports whether slug can stand in an address: not a page or endpoint
// of the app, and not shaped like a company ID, which is looked up as one.
func Usable(slug string) bool {
	// The server answers every path starting with "/api" itself.
	if slug == "" || strings.HasPrefix(slug, "api") || slices.Contains(reserved, slug) {
		return false
	}
	_, err := uuid.Parse(slug)
	return err != nil
}

// Of is the address segment of a loaded company: its slug, else its ID.
func Of(tenant models.Tenant) string {
	if Usable(tenant.Slug) {
		return tenant.Slug
	}
	return tenant.ID
}

// For is Of for callers that only have the company ID. When the company cannot
// be read it returns the ID, which the web app also opens.
func For(tenantID string) string {
	if db.DB == nil || tenantID == "" {
		return tenantID
	}
	var tenant models.Tenant
	if err := db.DB.Select("id", "slug").Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
		return tenantID
	}
	return Of(tenant)
}
