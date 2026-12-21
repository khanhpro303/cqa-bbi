package handlers

import (
	"encoding/json"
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
	tenant.GET("/me", GetTenantMe)
	RegisterDropshipRoutes(api, tenant, "")

	for _, tc := range []struct {
		name, configured, tenant string
		accounting               bool
	}{
		{"unset", "", bbi, false},
		{"malformed", "invalid", bbi, false},
		{"different tenant", bbi, other, false},
		{"legacy ID alone does not enable accounting", bbi, bbi, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", tc.configured)
			path := "/api/v1/tenants/" + tc.tenant

			status := httptest.NewRecorder()
			router.ServeHTTP(status, httptest.NewRequest(http.MethodGet, path+"/me", nil))
			var body struct {
				Accounting *bool `json:"dropship_accounting"`
			}
			if err := json.Unmarshal(status.Body.Bytes(), &body); status.Code != http.StatusOK || err != nil || body.Accounting == nil || *body.Accounting != tc.accounting {
				t.Fatalf("unexpected tenant capability: %d %s", status.Code, status.Body)
			}

			// Every tenant reaches the shipping API; a bad body is the only refusal.
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, path+"/dropship/shipments", strings.NewReader("{"))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("dropship route status %d, want %d", response.Code, http.StatusBadRequest)
			}
		})
	}
}
