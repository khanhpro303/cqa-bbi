package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestResolveBrowserLangflowConfigBindsTenantEndpointAndKey(t *testing.T) {
	cfg := &config.Config{LangflowAPIURL: "https://shared.example.com/", LangflowAPIKey: "shared-key"}

	shared, err := ResolveBrowserLangflowConfig(nil, cfg)
	if err != nil || shared.APIURL != "https://shared.example.com" || shared.APIKey != "shared-key" {
		t.Fatalf("shared config = %+v, %v", shared, err)
	}

	tenantURL := map[string]models.AppSetting{
		"ai_engine_langflow_url": {ValuePlain: "https://tenant.example.com"},
	}
	if _, err := ResolveBrowserLangflowConfig(tenantURL, cfg); err == nil || !strings.Contains(err.Error(), "own API key") {
		t.Fatalf("tenant endpoint inherited shared key: %v", err)
	}

	tenantURL["ai_engine_langflow_token"] = models.AppSetting{ValuePlain: "tenant-key"}
	tenant, err := ResolveBrowserLangflowConfig(tenantURL, cfg)
	if err != nil || tenant.APIKey != "tenant-key" || tenant.APIKeySource != LangflowSourceTenant {
		t.Fatalf("tenant config = %+v, %v", tenant, err)
	}
}

func TestResolveBrowserLangflowConfigRejectsBrokenStoredKey(t *testing.T) {
	cfg := &config.Config{
		LangflowAPIURL: "https://shared.example.com",
		LangflowAPIKey: "shared-key",
		EncryptionKey:  "0123456789abcdef",
	}
	settings := map[string]models.AppSetting{
		"ai_engine_langflow_url":   {ValuePlain: "https://tenant.example.com"},
		"ai_engine_langflow_token": {ValueEncrypted: []byte("invalid")},
	}
	if _, err := ResolveBrowserLangflowConfig(settings, cfg); err == nil || !strings.Contains(err.Error(), "cannot be decrypted") {
		t.Fatalf("broken tenant key should stop browser Langflow: %v", err)
	}
}

func TestValidateBrowserFlowRequiresTenantCredentialsAndDedicatedFlow(t *testing.T) {
	tenant := LangflowConfig{
		APIURL: "https://tenant.example.com", APIKey: "tenant-key",
		APIURLSource: LangflowSourceTenant, APIKeySource: LangflowSourceTenant,
		FlowID: "Private-Chat", PublicFlowID: "Public-Chat",
	}
	if err := ValidateBrowserFlow(t.Context(), "tenant", "private-chat", tenant); err == nil || !strings.Contains(err.Error(), "used for chat") {
		t.Fatalf("private flow conflict = %v", err)
	}
	if err := ValidateBrowserFlow(t.Context(), "tenant", "PUBLIC-CHAT", tenant); err == nil || !strings.Contains(err.Error(), "used for chat") {
		t.Fatalf("public flow conflict = %v", err)
	}
	shared := tenant
	shared.APIURLSource, shared.APIKeySource = LangflowSourceEnv, LangflowSourceEnv
	if err := ValidateBrowserFlow(t.Context(), "tenant", "browser-flow", shared); err == nil || !strings.Contains(err.Error(), "tenant URL and API key") {
		t.Fatalf("shared credential validation = %v", err)
	}
}

func TestMySQLValidateBrowserFlowRejectsAgentChatFlow(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.AIAgent{}); err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previous
		sql, _ := database.DB()
		_ = sql.Close()
	})
	tenantID := uuid.NewString()
	agent := models.AIAgent{
		ID: uuid.NewString(), TenantID: tenantID, Key: "chat", Name: "Chat",
		Runtime: "langflow", LangflowFlowID: "Agent-Chat-Flow", Tools: "[]", KnowledgeTags: "[]", Options: "{}", IsActive: true,
	}
	if err := database.Create(&agent).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Where("tenant_id = ?", tenantID).Delete(&models.AIAgent{}) })
	lf := LangflowConfig{
		APIURL: "https://tenant.example.com", APIKey: "tenant-key",
		APIURLSource: LangflowSourceTenant, APIKeySource: LangflowSourceTenant,
		FlowID: "private-chat", PublicFlowID: "public-chat",
	}
	if err := ValidateBrowserFlow(t.Context(), tenantID, "agent-chat-flow", lf); err == nil || !strings.Contains(err.Error(), "chat agent") {
		t.Fatalf("agent flow conflict = %v", err)
	}
	if err := ValidateBrowserFlow(t.Context(), tenantID, "browser-flow", lf); err != nil {
		t.Fatalf("dedicated browser flow = %v", err)
	}
}

func TestBrowserLangflowClientDoesNotForwardCredentialAcrossRedirect(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		if r.Header.Get("x-api-key") != "" || r.Header.Get("Authorization") != "" {
			t.Error("redirect target received Langflow credentials")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "tenant-key" {
			t.Error("configured endpoint did not receive tenant credential")
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	client := NewBrowserLangflowClient(&config.Config{})
	_, err := client.RunBrowserDecision(context.Background(), origin.URL, "tenant-key", "browser-flow", "{}")
	if err == nil {
		t.Fatal("redirect response should fail the browser decision call")
	}
	if redirected.Load() != 0 {
		t.Fatalf("redirect target requests = %d, want 0", redirected.Load())
	}
}
