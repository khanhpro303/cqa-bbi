package engine

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// TenantAIProvider is the tenant's configured AI provider for small internal
// LLM calls (intent classification, chat-memory summaries).
type TenantAIProvider struct {
	Client   ai.AIProvider
	Provider string // claude | gemini | openai | openrouter
	Model    string
}

// ResolveTenantAIProvider uses a task override when present. It returns a nil
// Client when the inherited settings have no key, so callers can skip the call.
func ResolveTenantAIProvider(tenantID string, cfg *config.Config, task string) (TenantAIProvider, error) {
	return resolveTenantAIProvider(tenantID, cfg, task, AITaskModel{}, true)
}

// ResolveTenantAIProviderWithTenantKey resolves task settings using credentials
// configured by the tenant, including for tenant-configured provider URLs.
func ResolveTenantAIProviderWithTenantKey(tenantID string, cfg *config.Config, task string) (TenantAIProvider, error) {
	return resolveTenantAIProvider(tenantID, cfg, task, AITaskModel{}, false)
}

func resolveTenantAIProvider(tenantID string, cfg *config.Config, task string, fallback AITaskModel, useLegacyOpenAIKey bool) (TenantAIProvider, error) {
	taskKey := AITaskModelSettingPrefix + task
	byKey, err := loadTenantAISettings(tenantID, taskKey)
	if err != nil {
		return TenantAIProvider{}, err
	}
	setting, err := ParseAITaskModelSetting(byKey[taskKey].ValuePlain)
	if err != nil {
		return TenantAIProvider{}, fmt.Errorf("AI task %s: %w", task, err)
	}
	primary, primaryErr := buildTenantAIProvider(tenantID, byKey, cfg, task, setting.AITaskModel, fallback, useLegacyOpenAIKey)
	return withBackupModels(task, primary, primaryErr, setting.Fallbacks, func(backup AITaskModel) (TenantAIProvider, error) {
		return buildTenantAIProvider(tenantID, byKey, cfg, task, backup, fallback, useLegacyOpenAIKey)
	})
}

// withBackupModels puts the backup models of a task behind its own model. One
// that has no usable key is left out while another can answer.
func withBackupModels(task string, primary TenantAIProvider, primaryErr error, backups []AITaskModel, build func(AITaskModel) (TenantAIProvider, error)) (TenantAIProvider, error) {
	if len(backups) == 0 {
		return primary, primaryErr
	}
	var candidates []ai.ProviderCandidate
	var resolveErrors []error
	addCandidate := func(resolved TenantAIProvider, err error) {
		if err != nil {
			resolveErrors = append(resolveErrors, fmt.Errorf("%s: %w", resolved.Provider, err))
		} else if resolved.Client != nil {
			candidates = append(candidates, ai.ProviderCandidate{Client: resolved.Client, Provider: resolved.Provider, Model: resolved.Model, Task: task})
		}
	}
	addCandidate(primary, primaryErr)
	for _, backup := range backups {
		// An inherited tenant default may have moved to this provider after
		// saving; an agent may run on it already.
		if backup.Provider != primary.Provider {
			addCandidate(build(backup))
		}
	}
	if len(candidates) == 0 {
		return primary, errors.Join(resolveErrors...)
	}
	return TenantAIProvider{
		Client: ai.NewFallbackProvider(candidates), Provider: candidates[0].Provider, Model: candidates[0].Model,
	}, nil
}

// ResolveTenantAIModel builds a client for an explicit provider and model
// with the tenant's key for that provider, exactly as a task override would
// pick it (the tenant's default gateway URL only for the default provider).
// The native agent runtime uses it for each agent's own model. The backup
// models saved for agents (AITaskAgentReply) answer when that model fails; by
// default there are none. A missing key is an error when no backup can answer.
func ResolveTenantAIModel(tenantID string, cfg *config.Config, provider, model string) (TenantAIProvider, error) {
	return resolveTenantAgentModel(tenantID, cfg, provider, model, true)
}

// CheckTenantAIModel says why the tenant cannot call an agent's own model,
// whether or not a backup model would answer in its place.
func CheckTenantAIModel(tenantID string, cfg *config.Config, provider, model string) error {
	_, err := ResolveTenantOwnAIModel(tenantID, cfg, provider, model)
	return err
}

// ResolveTenantOwnAIModel is ResolveTenantAIModel without the backup models,
// for whoever tries out a model before choosing it.
func ResolveTenantOwnAIModel(tenantID string, cfg *config.Config, provider, model string) (TenantAIProvider, error) {
	return resolveTenantAgentModel(tenantID, cfg, provider, model, false)
}

// AgentBackupModels are the models that answer when an agent's own fails.
func AgentBackupModels(tenantID string) []AITaskModel {
	taskKey := AITaskModelSettingPrefix + AITaskAgentReply
	byKey, err := loadTenantAISettings(tenantID, taskKey)
	if err != nil {
		return nil
	}
	setting, _ := ParseAITaskModelSetting(byKey[taskKey].ValuePlain)
	return setting.Fallbacks
}

func resolveTenantAgentModel(tenantID string, cfg *config.Config, provider, model string, backups bool) (TenantAIProvider, error) {
	override, err := NormalizeAITaskModel(AITaskModel{Provider: provider, Model: model})
	if err != nil {
		return TenantAIProvider{}, err
	}
	if override.Provider == "" {
		return TenantAIProvider{}, fmt.Errorf("AI provider not set")
	}
	taskKey := AITaskModelSettingPrefix + AITaskAgentReply
	byKey, err := loadTenantAISettings(tenantID, taskKey)
	if err != nil {
		return TenantAIProvider{}, err
	}
	build := func(choice AITaskModel) (TenantAIProvider, error) {
		return buildTenantAIProvider(tenantID, byKey, cfg, AITaskAgentReply, choice, AITaskModel{Provider: "claude"}, false)
	}
	own, ownErr := build(override)
	if !backups {
		return own, ownErr
	}
	setting, err := ParseAITaskModelSetting(byKey[taskKey].ValuePlain)
	if err != nil {
		// The agent's own model does not depend on the backups.
		log.Printf("[ai] tenant %s: backup models of agents: %v", tenantID, err)
	}
	return withBackupModels(AITaskAgentReply, own, ownErr, setting.Fallbacks, build)
}

// ErrLoadTenantAISettings wraps a failed read of the tenant's AI settings:
// a database problem, unlike a missing key, that may pass.
var ErrLoadTenantAISettings = errors.New("load tenant AI settings")

// loadTenantAISettings reads the tenant's AI provider settings (and extra
// keys) by key.
func loadTenantAISettings(tenantID string, extra ...string) (map[string]models.AppSetting, error) {
	var settings []models.AppSetting
	keys := append([]string{"ai_provider", "ai_model", "ai_base_url", "ai_api_key"}, extra...)
	for _, provider := range ai.Providers {
		keys = append(keys, ai.ProviderAPIKeySettingKey(provider), ai.ProviderBaseURLSettingKey(provider))
	}
	if err := db.DB.Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&settings).Error; err != nil {
		return nil, fmt.Errorf("%w: %w", ErrLoadTenantAISettings, err)
	}
	byKey := make(map[string]models.AppSetting, len(settings))
	for _, setting := range settings {
		byKey[setting.SettingKey] = setting
	}
	return byKey, nil
}

// buildTenantAIProvider picks the model, URL and key from the tenant's
// settings: override when set, else the tenant default (fallback when that
// is unset). task names the caller in errors and in the provider status,
// which hears how every call of the client ends.
func buildTenantAIProvider(tenantID string, byKey map[string]models.AppSetting, cfg *config.Config, task string, override, fallback AITaskModel, useLegacyOpenAIKey bool) (TenantAIProvider, error) {
	selection, baseURL, keyNames := selectTaskAIModel(override, fallback,
		AITaskModel{Provider: byKey["ai_provider"].ValuePlain, Model: byKey["ai_model"].ValuePlain},
		byKey["ai_base_url"].ValuePlain)
	if scopedURL, ok := byKey[ai.ProviderBaseURLSettingKey(selection.Provider)]; ok {
		baseURL = scopedURL.ValuePlain
	}
	out := TenantAIProvider{Provider: selection.Provider, Model: selection.Model}
	apiKey := ""
	for _, key := range keyNames {
		setting, ok := byKey[key]
		if !ok {
			continue
		}
		if len(setting.ValueEncrypted) > 0 {
			decrypted, err := pkg.Decrypt(setting.ValueEncrypted, cfg.EncryptionKey)
			if err != nil {
				return out, fmt.Errorf("failed to decrypt API key: %w", err)
			}
			apiKey = string(decrypted)
		} else {
			apiKey = setting.ValuePlain
		}
		if apiKey != "" {
			break
		}
	}
	if apiKey == "" && selection.Provider == "openai" && override == (AITaskModel{}) && useLegacyOpenAIKey {
		apiKey = cfg.LangflowAPIKey
	}
	if apiKey == "" {
		if override != (AITaskModel{}) {
			return out, fmt.Errorf("API key not configured for AI task %s (%s)", task, selection.Provider)
		}
		return out, nil
	}

	client, err := ai.NewProvider(selection.Provider, apiKey, selection.Model, baseURL, cfg.AIMaxTokens)
	if err != nil {
		return out, err
	}
	ai.Watch(client, watchAIProvider(tenantID, selection.Provider, selection.Model, task))
	out.Client = client
	return out, nil
}

// DefaultAITaskModel fills missing tenant defaults for task settings and runtime.
func DefaultAITaskModel(tenantDefault AITaskModel) AITaskModel {
	if tenantDefault.Provider == "" {
		tenantDefault.Provider = "claude"
	}
	if tenantDefault.Model == "" {
		tenantDefault.Model = ai.DefaultModel(tenantDefault.Provider)
	}
	return tenantDefault
}

// TenantDefaultAIModel is the provider and model the tenant's AI runs on when
// nothing else is chosen.
func TenantDefaultAIModel(tenantID string) (AITaskModel, error) {
	byKey, err := loadTenantAISettings(tenantID)
	if err != nil {
		return AITaskModel{}, err
	}
	return DefaultAITaskModel(AITaskModel{Provider: byKey["ai_provider"].ValuePlain, Model: byKey["ai_model"].ValuePlain}), nil
}

func selectTaskAIModel(override, fallback, tenantDefault AITaskModel, baseURL string) (AITaskModel, string, []string) {
	if tenantDefault.Provider == "" {
		tenantDefault.Provider = fallback.Provider
	}
	if tenantDefault.Model == "" && fallback.Provider != "" && tenantDefault.Provider == fallback.Provider {
		tenantDefault.Model = fallback.Model
	}
	tenantDefault = DefaultAITaskModel(tenantDefault)
	if override.Provider == "" {
		return tenantDefault, baseURL, ai.ProviderAPIKeySettingKeys(tenantDefault.Provider)
	}
	if override.Provider == tenantDefault.Provider {
		return override, baseURL, ai.ProviderAPIKeySettingKeys(override.Provider)
	}
	// A legacy key or a custom gateway for the default provider may be valid
	// only with that provider. A different vendor uses its own key and URL.
	return override, "", []string{ai.ProviderAPIKeySettingKey(override.Provider)}
}

// TenantProviderCredentials returns the tenant's saved key and gateway URL
// for one provider, picked exactly as a task override of that provider
// would pick them: the provider's own key, plus the legacy key and default
// gateway URL only when it is the tenant's default provider. An empty key
// means none is saved.
func TenantProviderCredentials(tenantID string, cfg *config.Config, provider string) (apiKey, baseURL string, err error) {
	byKey, err := loadTenantAISettings(tenantID)
	if err != nil {
		return "", "", err
	}
	_, baseURL, keyNames := selectTaskAIModel(AITaskModel{Provider: provider, Model: ai.DefaultModel(provider)}, AITaskModel{Provider: "claude"},
		AITaskModel{Provider: byKey["ai_provider"].ValuePlain, Model: byKey["ai_model"].ValuePlain},
		byKey["ai_base_url"].ValuePlain)
	if scopedURL, ok := byKey[ai.ProviderBaseURLSettingKey(provider)]; ok {
		baseURL = scopedURL.ValuePlain
	}
	for _, key := range keyNames {
		setting, ok := byKey[key]
		if !ok {
			continue
		}
		if len(setting.ValueEncrypted) > 0 {
			decrypted, err := pkg.Decrypt(setting.ValueEncrypted, cfg.EncryptionKey)
			if err != nil {
				return "", "", fmt.Errorf("failed to decrypt API key: %w", err)
			}
			apiKey = string(decrypted)
		} else {
			apiKey = setting.ValuePlain
		}
		if apiKey != "" {
			break
		}
	}
	return apiKey, strings.TrimSpace(baseURL), nil
}
