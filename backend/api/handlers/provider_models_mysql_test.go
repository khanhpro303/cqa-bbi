package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestMySQLListProviderModelsUsesSavedKeyAndFallsBack(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	createFacebookOAuthTenant(t, database, "tenant-models")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_PASSWORD", "test-password")
	ai.ResetProviderModelsCache()
	defer ai.ResetProviderModelsCache()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer openai-key":
			_, _ = io.WriteString(w, `{"data":[{"id":"gpt-5.4-mini","created":2},{"id":"text-embedding-3-small","created":3}]}`)
		case r.URL.Path == "/v1/models" && r.Header.Get("x-api-key") != "":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"message":"invalid x-api-key claude-secret-key"}}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("tenant_id", "tenant-models"); c.Set("tenant_role", "owner") })
	router.PUT("/ai", SaveAISettings)
	router.GET("/ai/models", ListProviderModels)
	save := func(body string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/ai", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("save = %d %s", rec.Code, rec.Body)
		}
	}
	type listBody struct {
		Models []ai.ProviderModel `json:"models"`
		Source string             `json:"source"`
		Reason string             `json:"reason"`
	}
	list := func(provider string, status int) (listBody, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/ai/models?provider="+provider, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("list %s = %d %s", provider, rec.Code, rec.Body)
		}
		var out listBody
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out, rec.Body.String()
	}

	save(`{"provider":"openai","api_key":"openai-key","model":"gpt-5-mini","base_url":"` + server.URL + `/v1"}`)
	save(`{"provider":"claude","api_key":"claude-secret-key","base_url":"` + server.URL + `","credentials_only":true}`)

	got, _ := list("openai", http.StatusOK)
	if got.Source != "live" || len(got.Models) != 1 || got.Models[0].ID != "gpt-5.4-mini" || got.Models[0].Name != "GPT-5.4 Mini" {
		t.Fatalf("openai = %+v", got)
	}
	got, raw := list("claude", http.StatusOK)
	if got.Reason != "invalid_api_key" || len(got.Models) != 0 || got.Source != "none" {
		t.Fatalf("claude = %s", raw)
	}
	if strings.Contains(raw, "secret") {
		t.Fatalf("response leaks the key: %s", raw)
	}
	got, _ = list("gemini", http.StatusOK)
	if got.Reason != "no_api_key" || len(got.Models) != 0 {
		t.Fatalf("gemini = %+v", got)
	}
	list("openrouter", http.StatusBadRequest)
}
