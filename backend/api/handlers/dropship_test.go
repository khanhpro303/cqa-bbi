package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDropshipRoutesMatchTenantCapability(t *testing.T) {
	const bbi = "46061ef9-59a2-4383-a9ad-7b9def4a95e5"
	const other = "02028756-2929-49d4-b055-ced1deb99b56"

	router := gin.New()
	api := router.Group("/api/v1")
	tenant := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", "owner")
	})
	tenant.GET("/me", GetTenantMe)
	RegisterDropshipRoutes(api, tenant, "")

	for _, tc := range []struct {
		name, configured, tenant string
		enabled                  bool
	}{
		{"unset", "", bbi, false},
		{"malformed", "invalid", bbi, false},
		{"different tenant", bbi, other, false},
		{"BBI", bbi, bbi, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tc.configured)
			path := "/api/v1/tenants/" + tc.tenant

			status := httptest.NewRecorder()
			router.ServeHTTP(status, httptest.NewRequest(http.MethodGet, path+"/me", nil))
			var body struct {
				DropshipEnabled *bool `json:"dropship_enabled"`
			}
			if err := json.Unmarshal(status.Body.Bytes(), &body); status.Code != http.StatusOK || err != nil || body.DropshipEnabled == nil || *body.DropshipEnabled != tc.enabled {
				t.Fatalf("unexpected tenant capability: %d %s", status.Code, status.Body)
			}

			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, path+"/dropship/shipments", strings.NewReader("{"))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, request)

			want := http.StatusNotFound
			if tc.enabled {
				want = http.StatusBadRequest
			}
			if response.Code != want {
				t.Fatalf("dropship route status %d, want %d", response.Code, want)
			}
		})
	}
}
