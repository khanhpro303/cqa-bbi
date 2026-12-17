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
		{"BBI", bbi, bbi, true},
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

func TestDropshipRequestOriginTrustsTheBrowserScheme(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, tc := range map[string]struct{ origin, referer, want string }{
		"proxy dropped X-Forwarded-Proto": {origin: "https://cqa.bbi.vn", want: "https://cqa.bbi.vn"},
		"page GET sends only a referer":   {referer: "https://cqa.bbi.vn/t/1/dropship", want: "https://cqa.bbi.vn"},
		"another site cannot steer it":    {origin: "https://evil.example", want: "http://cqa.bbi.vn"},
		"never downgrades to http":        {origin: "http://cqa.bbi.vn", want: "http://cqa.bbi.vn"},
		"no browser headers":              {want: "http://cqa.bbi.vn"},
	} {
		request := httptest.NewRequest(http.MethodGet, "http://internal/", nil)
		request.Host = "cqa.bbi.vn"
		if tc.origin != "" {
			request.Header.Set("Origin", tc.origin)
		}
		if tc.referer != "" {
			request.Header.Set("Referer", tc.referer)
		}
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = request
		if got := dropshipRequestOrigin(ctx); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
