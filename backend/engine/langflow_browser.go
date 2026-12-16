package engine

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// NewBrowserLangflowClient keeps the browser decision envelope and credential
// on the configured endpoint. Browser tasks never follow an upstream redirect.
func NewBrowserLangflowClient(cfg *config.Config) *LangflowClient {
	client := NewLangflowClient(cfg)
	client.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return client
}

// ResolveBrowserLangflowConfig binds an endpoint to the credential configured
// for that tenant. A tenant endpoint cannot inherit the shared server key.
func ResolveBrowserLangflowConfig(settings map[string]models.AppSetting, cfg *config.Config) (LangflowConfig, error) {
	if cfg == nil {
		return LangflowConfig{}, errors.New("browser Langflow server config is unavailable")
	}
	resolved := ResolveTenantLangflowConfig(settings, cfg)
	if resolved.APIKeyWarning != "" {
		return LangflowConfig{}, errors.New("browser Langflow tenant key cannot be decrypted")
	}
	sharedURL := strings.TrimRight(strings.TrimSpace(cfg.LangflowAPIURL), "/")
	if resolved.APIKeySource == LangflowSourceEnv && resolved.APIURL != sharedURL {
		return LangflowConfig{}, errors.New("browser Langflow tenant endpoint requires its own API key")
	}
	return resolved, nil
}

// LoadBrowserLangflowConfig reads a complete settings snapshot and propagates
// database errors instead of silently falling back to shared configuration.
func LoadBrowserLangflowConfig(ctx context.Context, tenantID string, cfg *config.Config) (LangflowConfig, error) {
	if db.DB == nil {
		return LangflowConfig{}, errors.New("browser Langflow settings database is unavailable")
	}
	var rows []models.AppSetting
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key IN ?", tenantID, LangflowSettingKeys).Find(&rows).Error; err != nil {
		return LangflowConfig{}, errors.New("load browser Langflow settings")
	}
	settings := make(map[string]models.AppSetting, len(rows))
	for _, row := range rows {
		settings[row.SettingKey] = row
	}
	return ResolveBrowserLangflowConfig(settings, cfg)
}

// ValidateBrowserFlow requires tenant-owned Langflow credentials and reserves a
// dedicated decision flow. Browser decisions cannot share any chat flow.
func ValidateBrowserFlow(ctx context.Context, tenantID, flowID string, lf LangflowConfig) error {
	flowID = strings.TrimSpace(flowID)
	if tenantID == "" || flowID == "" || strings.ContainsAny(flowID, "/?#%") {
		return errors.New("invalid browser Langflow tenant or flow")
	}
	if lf.APIURL == "" || lf.APIKey == "" || lf.APIURLSource != LangflowSourceTenant ||
		lf.APIKeySource != LangflowSourceTenant || lf.APIKeyWarning != "" {
		return errors.New("browser Langflow requires tenant URL and API key")
	}
	if sameFlow(flowID, lf.FlowID) || sameFlow(flowID, lf.PublicFlowID) {
		return errors.New("browser Langflow flow is already used for chat")
	}
	if db.DB == nil {
		return errors.New("browser Langflow settings database is unavailable")
	}
	var agentFlows []string
	if err := db.DB.WithContext(ctx).Model(&models.AIAgent{}).
		Where("tenant_id = ? AND runtime = ? AND langflow_flow_id <> ''", tenantID, "langflow").
		Pluck("langflow_flow_id", &agentFlows).Error; err != nil {
		return errors.New("load tenant Langflow agent flows")
	}
	for _, chatFlow := range agentFlows {
		if sameFlow(flowID, chatFlow) {
			return errors.New("browser Langflow flow is already used by a chat agent")
		}
	}
	return nil
}

func sameFlow(left, right string) bool {
	return right != "" && strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

// RunBrowserDecision sends one decision request without a chat session,
// customer credentials, or ERP capabilities.
func (l *LangflowClient) RunBrowserDecision(ctx context.Context, baseURL, apiKey, flowID, input string) (LangflowResult, error) {
	endpoint, err := url.Parse(baseURL)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" ||
		(endpoint.Scheme != "https" && endpoint.Scheme != "http") || flowID == "" || strings.ContainsAny(flowID, "/?#%") {
		return LangflowResult{}, errors.New("invalid browser decision flow endpoint")
	}
	return l.sendAndParse(ctx, strings.TrimRight(baseURL, "/")+"/api/v1/run/"+url.PathEscape(flowID)+"?stream=false", apiKey,
		map[string]interface{}{"input_value": input, "input_type": "text", "output_type": "chat"})
}
