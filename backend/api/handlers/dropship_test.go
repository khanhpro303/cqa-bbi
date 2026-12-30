package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDropshipRoutesOpenToEveryTenant(t *testing.T) {
	const bbi = "46061ef9-59a2-4383-a9ad-7b9def4a95e5"
	const other = "02028756-2929-49d4-b055-ced1deb99b56"

	router := gin.New()
	api := router.Group("/api/v1")
	tenant := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", "owner")
	})
	RegisterDropshipRoutes(api, tenant, "")

	for _, tc := range []struct {
		name, configured, tenant string
	}{
		{"unset", "", bbi},
		{"malformed", "invalid", bbi},
		{"different tenant", bbi, other},
		{"former BBI tenant", bbi, bbi},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tc.configured)

			// Every tenant reaches the shipping API; a bad body is the only refusal.
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/api/v1/tenants/"+tc.tenant+"/dropship/shipments", strings.NewReader("{"))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("dropship route status %d, want %d", response.Code, http.StatusBadRequest)
			}
		})
	}
}

// Shipping has a right of its own: Orders neither opens it nor is needed, and
// the money and connection routes stay with the owner and admins.
func TestDropshipRoutesFollowTheirOwnRight(t *testing.T) {
	gin.SetMode(gin.TestMode)
	grants := ""
	router := gin.New()
	api := router.Group("/api/v1")
	tenant := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", "member")
		c.Set("tenant_permissions", grants)
	})
	RegisterDropshipRoutes(api, tenant, "")
	call := func(permissions, method, path string) int {
		grants = permissions
		response := httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/v1/tenants/t1/dropship"+path, strings.NewReader("{"))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(response, request)
		return response.Code
	}
	const book, look = "/shipments", "/catalog" // a bad body is refused after the right is checked
	for _, tc := range []struct {
		permissions string
		read, write int
	}{
		{`{"orders":"rw"}`, http.StatusForbidden, http.StatusForbidden},
		{`{"dropship":"r"}`, http.StatusOK, http.StatusForbidden},
		{`{"dropship":"rw"}`, http.StatusOK, http.StatusBadRequest},
	} {
		if got := call(tc.permissions, http.MethodGet, look); got != tc.read {
			t.Errorf("%s reads: %d, want %d", tc.permissions, got, tc.read)
		}
		if got := call(tc.permissions, http.MethodPost, book); got != tc.write {
			t.Errorf("%s books: %d, want %d", tc.permissions, got, tc.write)
		}
	}
	for method, path := range map[string]string{http.MethodPut: "/accounting", http.MethodPost: "/shipments/s1/paid"} {
		if got := call(`{"dropship":"rw","orders":"rw"}`, method, path); got != http.StatusForbidden {
			t.Errorf("a member reaches %s %s: %d", method, path, got)
		}
	}
}
