package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestDropshipAccountingAccessMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	first, second := uuid.NewString(), uuid.NewString()
	router := gin.New()
	api := router.Group("/api/v1")
	tenant := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", c.GetHeader("Test-Role"))
		c.Set("tenant_permissions", `{"orders":"rw"}`)
	})
	RegisterDropshipRoutes(api, tenant, "")
	tenant.GET("/me", GetTenantMe)
	request := func(role, id, method, path, body string, status int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/tenants/"+id+path, strings.NewReader(body))
		req.Header.Set("Test-Role", role)
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		var result map[string]any
		if resp.Code != status || json.Unmarshal(resp.Body.Bytes(), &result) != nil {
			t.Fatalf("%s %s as %s: %d %s", method, path, role, resp.Code, resp.Body)
		}
		return result
	}
	const path = "/dropship/accounting"
	on := `{"enabled":true,"branch_field":"DON_VI_ID","branch_id":17,"tenant_id":"` + second + `"}`
	request("member", first, "PUT", path, on, 403)
	request("admin", first, "PUT", path, on, 200)
	request("owner", first, "PUT", path, `{}`, 400)
	request("owner", first, "PUT", path, `{"enabled":null}`, 400)
	request("owner", first, "PUT", path, `{"enabled":true}`, 400)
	if got := request("owner", first, "GET", path, "", 200); got["enabled"] != true || got["branch_id"] != float64(17) || got["branch_field"] != "DON_VI_ID" {
		t.Fatalf("manager settings = %v", got)
	}
	if got := request("member", first, "GET", path, "", 200); len(got) != 1 || got["enabled"] != true {
		t.Fatalf("reader settings = %v", got)
	}
	if got := request("admin", second, "GET", path, "", 200); got["enabled"] != false || got["branch_id"] != float64(0) {
		t.Fatalf("another company's settings = %v", got)
	}
	if got := request("owner", first, "GET", "/me", "", 200); got["dropship_accounting"] != true {
		t.Fatalf("missing accounting capability = %v", got)
	}
	request("owner", first, "PUT", path, `{"enabled":false}`, 200)
	if got := request("owner", first, "GET", "/me", "", 200); got["dropship_accounting"] != false {
		t.Fatalf("stale accounting capability = %v", got)
	}
}
