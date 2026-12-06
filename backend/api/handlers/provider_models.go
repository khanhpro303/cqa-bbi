package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

// ListProviderModels lists the chat models a provider (claude, gemini,
// openai) offers to the tenant's saved key, with readable names, for the
// model dropdowns. The key stays on the server.
//
// It always answers 200 for a known provider so the page can fall back to
// its built-in list: models is empty and reason says why (no_api_key,
// invalid_api_key, provider_error). A stale list (the last good one) comes
// with source "stale" and the reason of the failed refresh.
func ListProviderModels(c *gin.Context) {
	provider := c.Query("provider")
	if !ai.CanListProviderModels(provider) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_provider"})
		return
	}
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "ai_configuration_unavailable"})
		return
	}
	apiKey, baseURL, err := engine.TenantProviderCredentials(middleware.GetTenantID(c), cfg, provider)
	if err != nil {
		if errors.Is(err, engine.ErrLoadTenantAISettings) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "ai_configuration_unavailable"})
			return
		}
		writeProviderModels(c, provider, ai.ProviderModelsResult{}, "decrypt_failed")
		return
	}
	if apiKey == "" {
		writeProviderModels(c, provider, ai.ProviderModelsResult{}, "no_api_key")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	result, err := ai.ProviderModels(ctx, provider, apiKey, baseURL, c.Query("refresh") == "1")
	if err != nil {
		writeProviderModels(c, provider, ai.ProviderModelsResult{}, providerModelsReason(err))
		return
	}
	writeProviderModels(c, provider, result, providerModelsReason(result.Err))
}

func writeProviderModels(c *gin.Context, provider string, result ai.ProviderModelsResult, reason string) {
	models := result.Models
	if models == nil {
		models = []ai.ProviderModel{}
	}
	source := result.Source
	if len(result.Models) == 0 && source == "" {
		source = "none"
	}
	body := gin.H{"provider": provider, "models": models, "source": source}
	if reason != "" {
		body["reason"] = reason
	}
	if !result.FetchedAt.IsZero() {
		body["fetched_at"] = result.FetchedAt.UTC().Format(time.RFC3339)
	}
	c.JSON(http.StatusOK, body)
}

// providerModelsReason names a failure without any provider text, which
// can echo part of a rejected key.
func providerModelsReason(err error) string {
	if err == nil {
		return ""
	}
	var listErr *ai.ProviderModelsError
	if errors.As(err, &listErr) && listErr.InvalidKey() {
		return "invalid_api_key"
	}
	return "provider_error"
}
