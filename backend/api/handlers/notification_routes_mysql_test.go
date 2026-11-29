package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
)

func TestMySQLNotificationRouteCRUDTenantIsolationAndSecretRetention(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-routes")
	createFacebookOAuthTenant(t, database, "tenant-other")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "test-password")

	router := gin.New()
	tenant := router.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
	})
	tenant.GET("/settings/notification-routes", ListNotificationRoutes)
	tenant.POST("/settings/notification-routes", CreateNotificationRoute)
	tenant.PUT("/settings/notification-routes/:routeId", UpdateNotificationRoute)
	tenant.PATCH("/settings/notification-routes/:routeId", SetNotificationRouteEnabled)
	tenant.GET("/notification-routes/options", ListNotificationRouteOptions)

	request := func(method, path, body string, wantStatus int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != wantStatus {
			t.Fatalf("%s %s = %d %s, want %d", method, path, response.Code, response.Body, wantStatus)
		}
		return response.Body.Bytes()
	}

	createdRaw := request(http.MethodPost, "/tenants/tenant-routes/settings/notification-routes", `{
		"name":"Resend chính","provider":"resend","enabled":true,
		"from":"CQA <notify@example.com>","to":"owner@example.com","secret":"resend-secret"
	}`, http.StatusCreated)
	if strings.Contains(string(createdRaw), "resend-secret") || strings.Contains(string(createdRaw), `"secret":`) {
		t.Fatalf("create response exposed secret: %s", createdRaw)
	}
	var created notifications.NotificationRoute
	if err := json.Unmarshal(createdRaw, &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || !created.Configured || !created.HasSecret {
		t.Fatalf("unexpected created route: %+v", created)
	}

	listRaw := request(http.MethodGet, "/tenants/tenant-routes/settings/notification-routes", "", http.StatusOK)
	if strings.Contains(string(listRaw), "resend-secret") {
		t.Fatalf("list response exposed secret: %s", listRaw)
	}
	optionsRaw := request(http.MethodGet, "/tenants/tenant-routes/notification-routes/options", "", http.StatusOK)
	if strings.Contains(string(optionsRaw), "from") || strings.Contains(string(optionsRaw), "owner@example.com") || strings.Contains(string(optionsRaw), "has_secret") {
		t.Fatalf("options response exposed route details: %s", optionsRaw)
	}

	updatedRaw := request(http.MethodPut, "/tenants/tenant-routes/settings/notification-routes/"+created.ID, `{
		"name":"Resend giao dịch","provider":"resend","enabled":true,
		"from":"CQA <notify@example.com>","to":"new-owner@example.com","secret":""
	}`, http.StatusOK)
	var updated notifications.NotificationRoute
	if err := json.Unmarshal(updatedRaw, &updated); err != nil {
		t.Fatal(err)
	}
	if !updated.HasSecret || !updated.Configured || updated.Name != "Resend giao dịch" {
		t.Fatalf("blank update lost the credential or metadata: %+v", updated)
	}
	loaded, secret, err := notifications.LoadRoute(t.Context(), "tenant-routes", created.ID)
	if err != nil || secret != "resend-secret" || loaded.To != "new-owner@example.com" {
		t.Fatalf("LoadRoute() = %+v, matching secret=%t, err=%v", loaded, secret == "resend-secret", err)
	}
	pausedRaw := request(http.MethodPatch, "/tenants/tenant-routes/settings/notification-routes/"+created.ID, `{"enabled":false}`, http.StatusOK)
	var paused notifications.NotificationRoute
	if err := json.Unmarshal(pausedRaw, &paused); err != nil || paused.Enabled || !paused.HasSecret || paused.To != loaded.To {
		t.Fatalf("toggle must preserve the latest route settings: %+v, error %v", paused, err)
	}
	request(http.MethodPatch, "/tenants/tenant-other/settings/notification-routes/"+created.ID, `{"enabled":true}`, http.StatusNotFound)

	request(http.MethodPut, "/tenants/tenant-routes/settings/notification-routes/"+created.ID,
		`{"name":"Changed","provider":"smtp","enabled":true,"secret":"new"}`, http.StatusBadRequest)
	request(http.MethodPut, "/tenants/tenant-other/settings/notification-routes/"+created.ID,
		`{"name":"Foreign","provider":"resend","enabled":true}`, http.StatusNotFound)
	otherList := request(http.MethodGet, "/tenants/tenant-other/settings/notification-routes", "", http.StatusOK)
	if string(otherList) != `{"routes":[]}` {
		t.Fatalf("tenant isolation list = %s", otherList)
	}
}

func TestNotificationRouteValidationResponses(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "bad provider", body: `{"name":"Bad","provider":"other"}`},
		{name: "bad port", body: `{"name":"SMTP","provider":"smtp","smtp_port":25}`},
		{name: "bad recipient", body: `{"name":"Resend","provider":"resend","to":"invalid"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set("tenant_id", "tenant") })
			router.POST("/routes", CreateNotificationRoute)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/routes", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "invalid_notification_route") {
				t.Fatalf("response = %d %s", response.Code, response.Body.String())
			}
		})
	}
}
