package engine

import (
	"context"
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// EmbeddingConfig is the subset of settings needed to build an OpenAI-compatible
// EmbeddingsClient. encryptionKey is the AES-256-GCM key used to decrypt
// per-tenant settings stored via the CQA UI.
type EmbeddingConfig struct {
	FallbackAPIKey string // env-derived, used when no tenant key is configured
	Model          string // e.g. "text-embedding-ada-002"
	BaseURL        string // empty => api.openai.com
	EncryptionKey  string
}

// BuildTenantEmbedder returns an EmbeddingsClient using, in order:
//  1. the tenant's `ai_api_key_openai` setting (stored from CQA Settings UI),
//     decrypted with EncryptionKey when ValueEncrypted is present;
//  2. the legacy `ai_api_key` setting (same lookup order as
//     ai.ProviderAPIKeySettingKeys("openai"));
//  3. EmbeddingConfig.FallbackAPIKey (env LANGFLOW_EMBEDDING_API_KEY /
//     OPENAI_API_KEY).
//
// Returns nil when none yield a non-empty key. Callers should treat nil as
// "skip $vector" (degraded write) rather than failing.
func BuildTenantEmbedder(tenantID string, cfg EmbeddingConfig) *ai.EmbeddingsClient {
	apiKey, setting := lookupTenantOpenAIKey(tenantID, cfg.EncryptionKey)
	if apiKey == "" {
		apiKey = cfg.FallbackAPIKey
	}
	if apiKey == "" {
		return nil
	}
	client := ai.NewEmbeddingsClient(apiKey, cfg.Model, cfg.BaseURL)
	// Only what runs on the company's own OpenAI account is theirs to fix.
	if setting == ai.ProviderAPIKeySettingKey("openai") && (cfg.BaseURL == "" || strings.Contains(cfg.BaseURL, "api.openai.com")) {
		watchTenantEmbedder(tenantID, client)
	}
	return client
}

// watchTenantEmbedder has the calls of client, which run in the background,
// show in the tenant's provider status and alert staff like any other AI call.
func watchTenantEmbedder(tenantID string, client *ai.EmbeddingsClient) {
	note := watchAIProvider(tenantID, "openai", client.Model(), AITaskEmbedding)
	client.Watch(func(err error) {
		note(err)
		if err != nil {
			ReportAIFailure(context.Background(), AIFailure{TenantID: tenantID, Task: AITaskEmbedding,
				Provider: "openai", Model: client.Model(), Err: err})
		}
	})
}

// lookupTenantOpenAIKey is the tenant's key and the setting it is saved in.
func lookupTenantOpenAIKey(tenantID, encryptionKey string) (key, setting string) {
	if tenantID == "" || db.DB == nil {
		return "", ""
	}
	for _, key := range ai.ProviderAPIKeySettingKeys("openai") {
		var s models.AppSetting
		if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, key).First(&s).Error; err != nil {
			continue
		}
		if len(s.ValueEncrypted) > 0 {
			if encryptionKey == "" {
				log.Printf("[embed] tenant %s has encrypted key but no encryption key; skipping", tenantID)
				continue
			}
			plain, err := pkg.Decrypt(s.ValueEncrypted, encryptionKey)
			if err != nil {
				log.Printf("[embed] tenant %s decrypt %s failed: %v", tenantID, key, err)
				continue
			}
			if v := string(plain); v != "" {
				return v, key
			}
			continue
		}
		if s.ValuePlain != "" {
			return s.ValuePlain, key
		}
	}
	return "", ""
}
