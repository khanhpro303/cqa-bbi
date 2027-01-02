package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestListAITaskModelsMatchesInternalWorkRuntimeDefault(t *testing.T) {
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:1)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = previous; _ = pool.Close() })

	var settings []models.AppSetting
	if err := database.Callback().Query().After("gorm:query").Register("fixture:ai-task-default", func(tx *gorm.DB) {
		if dest, ok := tx.Statement.Dest.(*[]models.AppSetting); ok {
			for _, row := range settings {
				if slices.Contains(tx.Statement.Vars, any(row.SettingKey)) {
					*dest = append(*dest, row)
				}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, provider, model string }{
		{name: "no saved default"},
		{name: "legacy provider only", provider: "openai"},
		{name: "explicit default", provider: "openai", model: "gpt-5-mini"},
		{name: "changed model on the same provider", provider: "openai", model: "gpt-4o-mini"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings = []models.AppSetting{{
				SettingKey: engine.AITaskModelSettingPrefix + engine.PromptGroupClassifier,
				ValuePlain: `{"provider":"9router","model":"cx/gpt-6-luna"}`,
			}}
			if tc.provider != "" {
				settings = append(settings, models.AppSetting{SettingKey: "ai_provider", ValuePlain: tc.provider})
			}
			if tc.model != "" {
				settings = append(settings, models.AppSetting{SettingKey: "ai_model", ValuePlain: tc.model})
			}
			runtime, err := engine.ResolveTenantAIProvider("tenant-1", &config.Config{}, engine.PromptInternalWork)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/settings/ai/tasks", nil)
			c.Set("tenant_id", "tenant-1")
			ListAITaskModels(c)
			var response struct {
				Provider string `json:"default_provider"`
				Model    string `json:"default_model"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("list task models: %d %s (%v)", rec.Code, rec.Body, err)
			}
			if response.Provider == "" || response.Model == "" || response.Provider != runtime.Provider || response.Model != runtime.Model {
				t.Fatalf("task settings default %s/%s, runtime default %s/%s", response.Provider, response.Model, runtime.Provider, runtime.Model)
			}
			if (tc.provider != "" && response.Provider != tc.provider) || (tc.model != "" && response.Model != tc.model) {
				t.Fatalf("task settings default %s/%s did not honor saved setting %s/%s", response.Provider, response.Model, tc.provider, tc.model)
			}
		})
	}
}

func TestAITaskModelChangesValidateBeforeSaving(t *testing.T) {
	tests := []struct {
		name   string
		values []engine.AITaskModelSetting
		valid  bool
	}{
		{"clear override", []engine.AITaskModelSetting{{Key: engine.AITaskQC}}, true},
		{"valid custom model", []engine.AITaskModelSetting{{Key: engine.PromptImageReader, AITaskModel: engine.AITaskModel{Provider: " OpenRouter ", Model: "vendor/model:free"}}}, true},
		{"valid inherited primary with fallback", []engine.AITaskModelSetting{{Key: engine.AITaskQC, Fallbacks: []engine.AITaskModel{{Provider: "openrouter", Model: "vendor/model:free"}}}}, true},
		{"duplicate fallback provider", []engine.AITaskModelSetting{{Key: engine.AITaskQC, AITaskModel: engine.AITaskModel{Provider: "openrouter", Model: "vendor/model:free"}, Fallbacks: []engine.AITaskModel{{Provider: "openrouter", Model: "vendor/backup"}}}}, false},
		{"empty fallback", []engine.AITaskModelSetting{{Key: engine.AITaskQC, Fallbacks: []engine.AITaskModel{{}}}}, false},
		{"unknown task", []engine.AITaskModelSetting{{Key: "ai_api_key"}}, false},
		{"duplicate task", []engine.AITaskModelSetting{{Key: engine.AITaskQC}, {Key: engine.AITaskQC}}, false},
		{"provider without model", []engine.AITaskModelSetting{{Key: engine.AITaskQC, AITaskModel: engine.AITaskModel{Provider: "openai"}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := validateAITaskModelChanges(tt.values)
			if (err == nil) != tt.valid {
				t.Fatalf("validation error = %v, want valid = %v", err, tt.valid)
			}
		})
	}
}

func TestAITaskFallbackRejectsInheritedDefaultProvider(t *testing.T) {
	tasks := []engine.AITaskModelSetting{{
		Key:       engine.AITaskQC,
		Fallbacks: []engine.AITaskModel{{Provider: "openai", Model: "gpt-5-mini"}},
	}}
	if key, err := validateEffectiveAITaskProviders(tasks, " OpenAI "); err == nil || key != engine.AITaskQC {
		t.Fatalf("effective duplicate = key %q error %v", key, err)
	}
	tasks[0].Fallbacks[0].Provider = "openrouter"
	if key, err := validateEffectiveAITaskProviders(tasks, "openai"); err != nil || key != "" {
		t.Fatalf("distinct fallback = key %q error %v", key, err)
	}
}

func TestDescribeAIFlowRestrictsSharedTenantsAndDetectsSharedRoles(t *testing.T) {
	const id = "3d84ec54-8bba-43fd-a5ce-086b14cec342"
	config := engine.LangflowConfig{
		APIURL: "https://private-langflow.example", APIURLSource: engine.LangflowSourceTenant,
		APIKeySource: engine.LangflowSourceTenant, FlowID: id, FlowIDSource: engine.LangflowSourceTenant,
	}
	view := describeAIFlow(config, nil, "public")
	if !view.Managed || view.FlowID != id || !slices.Equal(view.SharedRoles, []string{"internal", "public"}) {
		t.Fatalf("public fallback role = %+v", view)
	}
	view = describeAIFlow(config, []engine.LangflowConfig{{APIURL: "http://langflow:7860", PublicFlowID: id}}, "internal")
	if view.Managed || view.ManagementProblem == "" {
		t.Fatalf("cross-tenant shared flow must be read-only: %+v", view)
	}
	config.APIKeySource = engine.LangflowSourceEnv
	view = describeAIFlow(config, nil, "internal")
	if view.Managed || view.ManagementProblem == "" {
		t.Fatalf("environment key must make the flow read-only: %+v", view)
	}
}

func TestMySQLAITaskModelsUseScopedProviderCredentials(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ActivityLog{}, &models.AIProviderStatus{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-a")
	createFacebookOAuthTenant(t, database, "tenant-b")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "test-password")
	t.Setenv("CQA_MESSENGER_JOURNEY_ENABLED", "false")
	router := gin.New()
	tenant := router.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		// Provider keys and base URLs are owner-only.
		c.Set("tenant_role", "owner")
	})
	tenant.PUT("/settings/ai", middleware.RequirePermission("settings", "w"), SaveAISettings)
	tenant.PUT("/settings/ai/tasks", middleware.RequirePermission("settings", "w"), SaveAITaskModels)
	save := func(tenantID, path, jsonBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/tenants/"+tenantID+"/settings/ai"+path, strings.NewReader(jsonBody))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer test-proxy-key" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "vendor/test-model" {
			t.Errorf("task called the wrong model or endpoint")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":4,"cost":0.002}}`)
	}))
	defer proxy.Close()

	if rec := save("tenant-a", "", `{"provider":"openai","api_key":"test-default-key","model":"gpt-5-mini"}`); rec.Code != http.StatusOK {
		t.Fatalf("save default AI settings: %d %s", rec.Code, rec.Body)
	}
	options := `{"provider":"openrouter","api_key":"test-proxy-key","base_url":"` + proxy.URL + `","credentials_only":true}`
	if rec := save("tenant-a", "", options); rec.Code != http.StatusOK {
		t.Fatalf("save provider credentials: %d %s", rec.Code, rec.Body)
	}
	if rec := save("tenant-a", "", `{"provider":"9router","api_key":"test-9router-key","base_url":"https://9router.test/v1","credentials_only":true}`); rec.Code != http.StatusOK {
		t.Fatalf("save fallback provider credentials: %d %s", rec.Code, rec.Body)
	}
	override := `{"tasks":[{"key":"qc_analysis","provider":"openrouter","model":"vendor/test-model","fallbacks":[{"provider":"9router","model":"gpt-5.1"}]}]}`
	if rec := save("tenant-a", "/tasks", override); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"default_model":"gpt-5-mini"`) {
		t.Fatalf("save task override: %d %s", rec.Code, rec.Body)
	}
	stored, err := engine.ParseAITaskModelSetting(getPlainSetting("tenant-a", engine.AITaskModelSettingPrefix+engine.AITaskQC))
	if err != nil || len(stored.Fallbacks) != 1 || stored.Fallbacks[0] != (engine.AITaskModel{Provider: "9router", Model: "gpt-5.1"}) {
		t.Fatalf("stored task fallback = %+v: %v", stored, err)
	}
	if rec := save("tenant-b", "/tasks", override); rec.Code != http.StatusBadRequest {
		t.Fatalf("tenant-b cannot reuse tenant-a provider credentials: %d %s", rec.Code, rec.Body)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := engine.ResolveTenantAIProvider("tenant-a", cfg, engine.AITaskQC)
	if err != nil || resolved.Client == nil || resolved.Provider != "openrouter" || resolved.Model != "vendor/test-model" {
		t.Fatalf("resolve task override = %s/%s: %v", resolved.Provider, resolved.Model, err)
	}
	reply, err := resolved.Client.AnalyzeChat(context.Background(), "system", "prompt")
	if err != nil || reply.UsageCostUSD() != 0.002 {
		t.Fatalf("proxy reply cost = %v: %v", reply.UsageCostUSD(), err)
	}
	duplicateDefault := `{"tasks":[{"key":"qc_analysis","provider":"","model":"","fallbacks":[{"provider":"openai","model":"gpt-5-mini"}]}]}`
	if rec := save("tenant-a", "/tasks", duplicateDefault); rec.Code != http.StatusBadRequest {
		t.Fatalf("inherited default cannot be repeated as fallback: %d %s", rec.Code, rec.Body)
	}
	fallbackOnly := `{"tasks":[{"key":"qc_analysis","provider":"","model":"","fallbacks":[{"provider":"openrouter","model":"vendor/test-model"}]}]}`
	if rec := save("tenant-a", "/tasks", fallbackOnly); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"fallbacks":[{"provider":"openrouter","model":"vendor/test-model"}]`) {
		t.Fatalf("save fallback-only task setting: %d %s", rec.Code, rec.Body)
	}
	stored, err = engine.ParseAITaskModelSetting(getPlainSetting("tenant-a", engine.AITaskModelSettingPrefix+engine.AITaskQC))
	if err != nil || stored.Provider != "" || len(stored.Fallbacks) != 1 ||
		stored.Fallbacks[0] != (engine.AITaskModel{Provider: "openrouter", Model: "vendor/test-model"}) {
		t.Fatalf("stored fallback-only task setting = %+v: %v", stored, err)
	}
	// An agent's own model is set in the agent; here it only gets backups,
	// the company's default provider among them.
	if rec := save("tenant-a", "/tasks", `{"tasks":[{"key":"agent_reply","provider":"openai","model":"gpt-5-mini"}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("agents took a shared model: %d %s", rec.Code, rec.Body)
	}
	if rec := save("tenant-a", "/tasks", `{"tasks":[{"key":"agent_reply","provider":"","model":"","fallbacks":[{"provider":"openai","model":"gpt-5-mini"}]}]}`); rec.Code != http.StatusOK ||
		!slices.Equal(engine.AgentBackupModels("tenant-a"), []engine.AITaskModel{{Provider: "openai", Model: "gpt-5-mini"}}) {
		t.Fatalf("backup models of agents: %d %s", rec.Code, rec.Body)
	}
	// A model nobody picks any more takes its failure along.
	now := time.Now()
	for _, model := range []string{"gpt-5-mini", "gpt-5.4"} {
		if err := database.Save(&models.AIProviderStatus{TenantID: "tenant-a", Provider: "openai", Model: model, Failures: 1, Kind: "model", LastErrorAt: &now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if rec := save("tenant-a", "/tasks", `{"tasks":[{"key":"agent_reply","provider":"","model":"","fallbacks":[]}]}`); rec.Code != http.StatusOK {
		t.Fatalf("remove the backup models: %d %s", rec.Code, rec.Body)
	}
	rows, err := engine.AIProviderStatuses(t.Context(), "tenant-a")
	rows = slices.DeleteFunc(rows, func(row models.AIProviderStatus) bool { return row.Failures == 0 })
	if err != nil || len(rows) != 1 || rows[0].Model != "gpt-5.4" {
		t.Fatalf("status after the backup was removed = %+v, %v", rows, err)
	}
	clear := `{"tasks":[{"key":"qc_analysis","provider":"","model":""}]}`
	if rec := save("tenant-a", "/tasks", clear); rec.Code != http.StatusOK {
		t.Fatalf("clear task override: %d %s", rec.Code, rec.Body)
	}
	resolved, err = engine.ResolveTenantAIProvider("tenant-a", cfg, engine.AITaskQC)
	if err != nil || resolved.Provider != "openai" || resolved.Model != "gpt-5-mini" {
		t.Fatalf("resolve inherited model = %s/%s: %v", resolved.Provider, resolved.Model, err)
	}
}

func TestMySQLOpenRouterSettingsTestAndSaveSelectedModel(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ActivityLog{}, &models.AIProviderStatus{}); err != nil {
		t.Fatal(err)
	}
	const tenantID = "tenant-a"
	createFacebookOAuthTenant(t, database, tenantID)
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "test-password")
	t.Setenv("CQA_MESSENGER_JOURNEY_ENABLED", "false")

	const retiredModel = "meta-llama/llama-3.3-70b-instruct:free"
	const paidModel = "meta-llama/llama-3.3-70b-instruct"
	modelCalls := make(chan string, 10)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer openrouter-test-key" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Errorf("OpenRouter test called an unexpected endpoint or sent invalid credentials or payload")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		modelCalls <- body.Model
		if body.Model == retiredModel {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"message":"This model is unavailable for free; use `+paidModel+`","code":404}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	t.Cleanup(proxy.Close)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("tenant_role", "owner")
	})
	router.PUT("/ai", SaveAISettings)
	router.POST("/ai/test", TestAIKey)
	request := func(method, path string, body map[string]any, wantStatus int) string {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(string(payload)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s: status %d, want %d: %s", method, path, rec.Code, wantStatus, rec.Body)
		}
		return rec.Body.String()
	}
	checkModelCall := func(want string) {
		t.Helper()
		select {
		case model := <-modelCalls:
			if model != want || len(modelCalls) != 0 {
				t.Fatalf("OpenRouter called %q, want exactly one call to %q", model, want)
			}
		default:
			t.Fatalf("OpenRouter did not receive a call to %q", want)
		}
	}
	request(http.MethodPut, "/ai", map[string]any{"provider": "openai", "api_key": "openai-test-key", "model": "gpt-5-mini"}, http.StatusOK)
	request(http.MethodPut, "/ai", map[string]any{
		"provider": "openrouter", "api_key": "openrouter-test-key", "base_url": proxy.URL, "credentials_only": true,
	}, http.StatusOK)
	request(http.MethodPost, "/ai/test", map[string]any{"provider": "openrouter"}, http.StatusOK)
	checkModelCall("openrouter/free")
	response := request(http.MethodPost, "/ai/test", map[string]any{"provider": "openrouter", "model": retiredModel}, http.StatusBadRequest)
	checkModelCall(retiredModel)
	if !strings.Contains(response, retiredModel) || !strings.Contains(response, "unavailable for free") {
		t.Fatalf("missing model context in OpenRouter error: %s", response)
	}
	if !strings.Contains(response, "OpenRouter không có model đang chọn") || !strings.Contains(response, "Cần làm: chọn lại model của OpenRouter") {
		t.Fatalf("the key test does not say what to do: %s", response)
	}
	// The status page: the kind and code of the last failure, which a passed
	// test of the saved key clears.
	now := time.Now()
	if err := database.Save(&models.AIProviderStatus{TenantID: tenantID, Provider: "openrouter", Model: paidModel, Failures: 2, Kind: "refused",
		Code: "HTTP 401", Task: engine.AITaskAgentReply, FailingSince: &now, LastErrorAt: &now}).Error; err != nil {
		t.Fatal(err)
	}
	router.GET("/ai/status", GetAIProviderStatus)
	status := request(http.MethodGet, "/ai/status", nil, http.StatusOK)
	for _, want := range []string{`"failing":1`, `"state":"error"`, `"needs_person":true`, `"kind":"refused"`, `"task_label":"Agent trả lời"`, `{"provider":"gemini","state":"no_key","models":[]}`} {
		if !strings.Contains(status, want) {
			t.Errorf("AI status lacks %s: %s", want, status)
		}
	}
	request(http.MethodPost, "/ai/test", map[string]any{"provider": "openrouter", "model": " " + paidModel + " "}, http.StatusOK)
	checkModelCall(paidModel)
	if status := request(http.MethodGet, "/ai/status", nil, http.StatusOK); !strings.Contains(status, `"failing":0`) {
		t.Errorf("a passed key test left the failure: %s", status)
	}
	request(http.MethodPut, "/ai", map[string]any{
		"provider": "openrouter", "api_key": "••••••••", "base_url": proxy.URL, "model": " " + paidModel + " ", "credentials_only": true,
	}, http.StatusOK)
	if getPlainSetting(tenantID, "ai_model") != "gpt-5-mini" || getPlainSetting(tenantID, "ai_provider") != "openai" {
		t.Fatal("saving OpenRouter settings changed the tenant default provider or model")
	}
	request(http.MethodPost, "/ai/test", map[string]any{"provider": "openrouter"}, http.StatusOK)
	checkModelCall(paidModel)

	request(http.MethodPut, "/ai", map[string]any{"provider": "openrouter", "model": retiredModel, "model_only": true}, http.StatusOK)
	request(http.MethodPut, "/ai", map[string]any{
		"provider": "openrouter", "api_key": "••••••••", "base_url": proxy.URL, "model": "openrouter/free", "credentials_only": true,
	}, http.StatusOK)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, engine.AITaskQC)
	if err != nil || resolved.Client == nil || resolved.Provider != "openrouter" || resolved.Model != "openrouter/free" {
		t.Fatalf("resolve inherited OpenRouter model = %s/%s: %v", resolved.Provider, resolved.Model, err)
	}
	request(http.MethodPost, "/ai/test", nil, http.StatusOK)
	checkModelCall("openrouter/free")
}
