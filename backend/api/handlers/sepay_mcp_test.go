package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
)

func TestSePayMCPAdminRoutesRequireTenantRole(t *testing.T) {
	router := gin.New()
	tenant := router.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", c.GetHeader("Role"))
		c.Set("tenant_permissions", c.GetHeader("Permissions"))
		c.Set("user_id", "admin-fixture")
	})
	RegisterSePayMCPAdminRoutes(tenant, &config.Config{})
	for _, path := range []struct {
		method string
		suffix string
	}{
		{http.MethodGet, ""},
		{http.MethodPost, "/authorize"},
		{http.MethodPost, "/callback"},
		{http.MethodDelete, ""},
	} {
		request := httptest.NewRequest(path.method, "/tenants/workspace/ai-agents/sepay"+path.suffix, nil)
		request.Header.Set("Role", "member")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, request)
		if result.Code != http.StatusForbidden || result.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s returned status %d, cache-control %q", path.method, path.suffix, result.Code, result.Header().Get("Cache-Control"))
		}
	}
	request := httptest.NewRequest(http.MethodPost, "/tenants/workspace/ai-agents/sepay/callback",
		strings.NewReader(`{"code":"fixture","state":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","iss":"https://other.example.com"}`))
	request.Header.Set("Role", "admin")
	request.Header.Set("Permissions", `{"ai_engines":"rw"}`)
	request.Header.Set("Content-Type", "application/json")
	result := httptest.NewRecorder()
	router.ServeHTTP(result, request)
	if result.Code != http.StatusBadRequest || !strings.Contains(result.Body.String(), "invalid_request") {
		t.Fatalf("callback with a mismatched issuer returned %d", result.Code)
	}
}

func TestSePayMCPRedirectIsPinnedToWorkspaceAndHost(t *testing.T) {
	paths := []struct {
		url  string
		want bool
	}{
		{"https://cqa.example.com/tenant-fixture/ai-agents", true},
		{"http://cqa.example.com/tenant-fixture/ai-agents", false},
		{"https://outside.example.com/tenant-fixture/ai-agents", false},
		{"https://cqa.example.com/other-tenant/ai-agents", false},
		{"https://outside.example.com@cqa.example.com/tenant-fixture/ai-agents", false},
		{"https://cqa.example.com/tenant-fixture/%61i-agents", false},
		{"https://cqa.example.com/tenant-fixture/ai-agents?oauth=1", false},
		{"https://cqa.example.com/tenant-fixture/ai-agents#oauth", false},
		{"https://cqa.example.com/tenant-fixture/ai-agents?", false},
		{"https://cqa.example.com/tenant-fixture/mcp", false},
	}
	for _, path := range paths {
		if got := validSePayMCPRedirect(path.url, "cqa.example.com", "tenant-fixture"); got != path.want {
			t.Errorf("validSePayMCPRedirect(%q) = %t, want %t", path.url, got, path.want)
		}
	}
	if sepayOAuthStateKey("one", "admin", "fixture") == sepayOAuthStateKey("two", "admin", "fixture") ||
		sepayOAuthStateKey("one", "admin", "fixture") == sepayOAuthStateKey("one", "other-admin", "fixture") {
		t.Fatal("OAuth state crossed the workspace or principal boundary")
	}
}
