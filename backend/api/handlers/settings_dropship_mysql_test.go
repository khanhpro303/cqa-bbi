package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/dropship"
)

// An admin turns shipping on from General settings, and the tenant's menu
// and API follow at once, with no server variable.
func TestGeneralSettingsSwitchDropshipMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	t.Setenv("CQA_DROPSHIP_BBI_TENANT_ID", "")
	tenant := uuid.NewString()
	if err := database.Create(&models.Tenant{ID: tenant, Name: "Công ty mới", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("tenant_role", "admin")
		c.Next()
	})
	router.GET("/settings", GetSettings)
	router.PUT("/settings/general", SaveGeneralSettings)
	router.GET("/me", GetTenantMe)

	read := func(path string) map[string]any {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, recorder.Code, recorder.Body.String())
		}
		var body map[string]any
		_ = json.Unmarshal(recorder.Body.Bytes(), &body)
		return body
	}
	save := func(payload string) {
		t.Helper()
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPut, "/settings/general", strings.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("PUT general = %d %s", recorder.Code, recorder.Body.String())
		}
	}

	if read("/me")["dropship_enabled"] != false {
		t.Fatal("a new tenant starts without shipping")
	}
	save(`{"company_name":"Công ty mới","dropship_enabled":true}`)
	if read("/me")["dropship_enabled"] != true || !dropship.TenantEnabled(tenant) {
		t.Fatal("the switch turns shipping on for the tenant")
	}
	settings := read("/settings")["settings"].(map[string]any)
	if settings[dropship.ModuleSettingKey] != "true" || settings["dropship_locked"] != "false" {
		t.Fatalf("settings show the switch: %v", settings)
	}
	save(`{"company_name":"Công ty mới"}`)
	if !dropship.TenantEnabled(tenant) {
		t.Fatal("a save without the switch keeps shipping as it was")
	}
	save(`{"company_name":"Công ty mới","dropship_enabled":false}`)
	if read("/me")["dropship_enabled"] != false {
		t.Fatal("the switch turns shipping off again")
	}
}
