package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestAIEnginePatchPreflightAndAuthentication(t *testing.T) {
	router := SetupRouter(&config.Config{RateLimitPerIP: 500})
	const path = "/api/v1/tenants/test/settings/ai-engines"
	preflight := httptest.NewRequest(http.MethodOptions, path, nil)
	preflight.Header.Set("Origin", "https://example.org")
	preflight.Header.Set("Access-Control-Request-Method", http.MethodPatch)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, preflight)
	if response.Code != http.StatusNoContent || !strings.Contains(response.Header().Get("Access-Control-Allow-Methods"), http.MethodPatch) {
		t.Fatalf("PATCH preflight failed: %d %v", response.Code, response.Header())
	}

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPatch, path, strings.NewReader("{}")))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("PATCH without authentication returned %d", response.Code)
	}
}

func TestSensitiveAIPermissionsMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	previousDB := db.DB
	t.Cleanup(func() { db.DB = previousDB })
	if err := db.Connect(dsn, true); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}

	tenant, other, user := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	channelID, salesTeamID := pkg.NewUUID(), pkg.NewUUID()
	insert := func(row any) {
		t.Helper()
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{tenant, other} {
		insert(&models.Tenant{ID: id, Name: "AI permissions test", Slug: id, Settings: "{}"})
	}
	insert(&models.User{ID: user, Email: user + "@example.test", PasswordHash: "fixture", Name: "AI permission test"})
	insert(&models.UserTenant{UserID: user, TenantID: tenant, Role: "admin", Permissions: "{}"})
	insert(&models.UserTenant{UserID: user, TenantID: other, Role: "admin", Permissions: `{"ai_engines":"rw","ai_configuration":"rw","ai_agent_management":"rw"}`})
	insert(&models.Channel{ID: channelID, TenantID: tenant, Name: "Existing OA channel", ChannelType: "zalo_oa",
		CredentialsEncrypted: []byte("fixture"), Metadata: `{"Langflow_API_Key":"legacy-fixture-secret","langflow_flow_id":"legacy-flow-id","sync_files":false}`})
	insert(&models.AITeam{ID: salesTeamID, TenantID: tenant, Name: "Sales fixture", Kind: "sales", Options: "{}"})
	for k, v := range map[string]string{
		"onboarding_dismissed":       "true",
		"ai_engine_system_prompt":    "workspace-specific prompt",
		"ai_agent_erp_token_private": "fixture-bearer-token",
		"ai_api_key_claude":          "fixture-provider-secret",
		"ai_provider":                "claude",
		"ai_model":                   "claude-test",
		"chatbot_active":             "false",
	} {
		insert(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: k, ValuePlain: v})
	}
	t.Cleanup(func() {
		for _, model := range []any{&models.AppSetting{}, &models.ActivityLog{}, &models.UserTenant{}, &models.Channel{}, &models.AITeam{}} {
			db.DB.Where("tenant_id IN ?", []string{tenant, other}).Delete(model)
		}
		db.DB.Where("id IN ?", []string{tenant, other}).Delete(&models.Tenant{})
		db.DB.Where("id = ?", user).Delete(&models.User{})
	})
	middleware.SetJWTSecret("test-ai-permissions-signing-key")
	token, err := middleware.GenerateAccessToken(user, user+"@example.test", false)
	if err != nil {
		t.Fatal(err)
	}
	router := SetupRouter(&config.Config{RateLimitPerIP: 500})
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, "/api/v1/tenants/"+tenant+path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, response.Code, want, response.Body.String())
		}
		return response
	}
	setGrant := func(role, permissions string) {
		t.Helper()
		err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", tenant, user).
			Updates(map[string]any{"role": role, "permissions": permissions}).Error
		if err != nil {
			t.Fatal(err)
		}
	}
	readSettings := func(want map[string]string, hidden ...string) {
		t.Helper()
		var settings struct {
			Values map[string]string `json:"settings"`
		}
		response := call(http.MethodGet, "/settings", "", http.StatusOK)
		if err := json.Unmarshal(response.Body.Bytes(), &settings); err != nil {
			t.Fatal(err)
		}
		for key, expected := range want {
			if settings.Values[key] != expected {
				t.Errorf("unexpected value for %q", key)
			}
		}
		for _, key := range hidden {
			if _, exists := settings.Values[key]; exists {
				t.Errorf("unexpected access to %q", key)
			}
		}
	}

	readSettings(map[string]string{"onboarding_dismissed": "true"}, "ai_engine_system_prompt", "ai_api_key_claude", "ai_agent_erp_token_private")
	for _, path := range []string{"/ai-agents", "/ai-teams", "/settings/ai-prompts", "/settings/ai/tasks",
		"/settings/ai-agents", "/settings/chat-intake", "/ai-agents/sepay", "/chatbot/health"} {
		call(http.MethodGet, path, "", http.StatusForbidden)
	}
	call(http.MethodPut, "/settings", `{"key":"chatbot_active","value":"true"}`, http.StatusForbidden)
	call(http.MethodPut, "/settings", `{"key":"onboarding_dismissed","value":"true"}`, http.StatusOK)
	call(http.MethodGet, "/chatbot/status", "", http.StatusOK)
	call(http.MethodDelete, "/activity-logs", "", http.StatusForbidden)
	call(http.MethodDelete, "/demo/reset", "", http.StatusForbidden)
	for _, path := range []string{"/channels", "/channels/" + channelID} {
		response := call(http.MethodGet, path, "", http.StatusOK).Body.String()
		if strings.Contains(response, "legacy-fixture-secret") || strings.Contains(response, "legacy-flow-id") ||
			!strings.Contains(response, `"has_legacy_langflow_override":true`) {
			t.Fatal("channel response did not replace legacy Langflow values with status")
		}
	}
	call(http.MethodPut, "/channels/"+channelID, `{"metadata":"{\"Langflow_Flow_ID\":\"changed-flow\"}"}`, http.StatusForbidden)
	call(http.MethodPut, "/channels/"+channelID, `{"metadata":"{\"sync_files\":true}"}`, http.StatusOK)
	var channel models.Channel
	if err := db.DB.Where("id = ?", channelID).Take(&channel).Error; err != nil ||
		!strings.Contains(channel.Metadata, "legacy-fixture-secret") || !strings.Contains(channel.Metadata, "legacy-flow-id") {
		t.Fatalf("ordinary channel edit changed legacy overrides: %v", err)
	}

	setGrant("admin", `{"ai_engines":"r"}`)
	readSettings(map[string]string{"ai_engine_system_prompt": "workspace-specific prompt", "ai_agent_erp_token_private": "••••••••"}, "ai_api_key_claude")
	call(http.MethodGet, "/settings/ai-prompts", "", http.StatusOK)
	call(http.MethodPut, "/settings/ai-engines", "{}", http.StatusForbidden)
	call(http.MethodPatch, "/settings/ai-engines", "{}", http.StatusForbidden)
	call(http.MethodPost, "/ai-agents/sepay/authorize", "{}", http.StatusForbidden)
	call(http.MethodPost, "/knowledge/import-astra", "{}", http.StatusForbidden)
	call(http.MethodGet, "/crm/groups/group-fixture/erp/endpoints", "", http.StatusOK)
	call(http.MethodPut, "/crm/groups/group-fixture/erp/endpoints", "{}", http.StatusForbidden)
	call(http.MethodPost, "/crm/groups/group-fixture/erp/endpoints/toggle", "{}", http.StatusForbidden)

	setGrant("admin", `{"ai_engines":"rw"}`)
	// Editing AI Engines is enough to stop every agent, not to start them.
	call(http.MethodPut, "/settings", `{"key":"chatbot_active","value":"true"}`, http.StatusForbidden)
	call(http.MethodPut, "/settings", `{"key":"chatbot_active","value":"false"}`, http.StatusOK)
	call(http.MethodPatch, "/settings/ai-engines", `{"system_prompt_crm_analysis":"CRM only"}`, http.StatusOK)
	readSettings(map[string]string{"ai_engine_system_prompt": "workspace-specific prompt", "ai_engine_system_prompt_crm_analysis": "CRM only"})
	call(http.MethodPut, "/crm/groups/group-fixture/erp/endpoints", "{}", http.StatusBadRequest)

	setGrant("member", `{"ai_engines":"rw","ai_agent_management":"rw","crm":"rw"}`)
	call(http.MethodPut, "/settings", `{"key":"chatbot_active","value":"true"}`, http.StatusForbidden)
	call(http.MethodPut, "/crm/groups/group-fixture/erp/endpoints", "{}", http.StatusForbidden)
	call(http.MethodGet, "/settings/ai/tasks", "", http.StatusForbidden)

	setGrant("admin", `{"ai_agent_management":"rw"}`)
	call(http.MethodGet, "/ai-agents", "", http.StatusOK)
	call(http.MethodGet, "/settings/ai-agents", "", http.StatusOK)
	call(http.MethodDelete, "/ai-teams/"+salesTeamID, "", http.StatusForbidden)
	call(http.MethodPost, "/ai-agents/test", `{"team_id":"`+salesTeamID+`","message":"fixture","audience":"customer"}`, http.StatusForbidden)
	call(http.MethodGet, "/settings/ai-prompts", "", http.StatusForbidden)
	call(http.MethodPut, "/settings/ai-agents", `{"enabled":true}`, http.StatusForbidden)
	call(http.MethodGet, "/settings/chat-intake", "", http.StatusOK)
	call(http.MethodPut, "/settings/chat-intake", `{"session":"staff"}`, http.StatusForbidden)

	setGrant("admin", `{"ai_agent_management":"rw","ai_engines":"r"}`)
	call(http.MethodPut, "/settings/ai-agents", "{}", http.StatusBadRequest)
	call(http.MethodPut, "/settings/chat-intake", "{}", http.StatusBadRequest)

	setGrant("member", `{"ai_configuration":"rw"}`)
	readSettings(map[string]string{"ai_api_key_claude": "••••••••"}, "ai_engine_system_prompt", "ai_agent_erp_token_private", "onboarding_dismissed")
	call(http.MethodGet, "/settings/ai/tasks", "", http.StatusOK)
	call(http.MethodPut, "/settings", `{"key":"default_ai_model","value":"claude-test"}`, http.StatusOK)
	call(http.MethodGet, "/ai-agents", "", http.StatusForbidden)

	setGrant("member", `{"settings":"rw","ai_agents":"rw","sales_agents":"rw"}`)
	call(http.MethodGet, "/ai-agents", "", http.StatusForbidden)
	call(http.MethodGet, "/settings/ai/tasks", "", http.StatusForbidden)

	setGrant("member", `{"sales_agent_management":"rw"}`)
	call(http.MethodGet, "/ai-teams", "", http.StatusOK)
	call(http.MethodGet, "/settings/ai-agents", "", http.StatusForbidden)
	call(http.MethodDelete, "/ai-teams/"+salesTeamID, "", http.StatusOK)

	setGrant("owner", "{}")
	readSettings(map[string]string{"ai_agent_erp_token_private": "fixture-bearer-token", "ai_api_key_claude": "••••••••"})
	call(http.MethodGet, "/ai-agents", "", http.StatusOK)
	call(http.MethodGet, "/settings/ai/tasks", "", http.StatusOK)
}
