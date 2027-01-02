package handlers

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/plainerr"
)

// aiModelStatus is one model as its last calls left it.
type aiModelStatus struct {
	models.AIProviderStatus
	Failing bool `json:"failing"`
	// NeedsPerson: the failure stays until someone changes a setting.
	NeedsPerson bool   `json:"needs_person"`
	TaskLabel   string `json:"task_label"`
}

// aiProviderStatus is one AI provider of the company.
type aiProviderStatus struct {
	Provider string `json:"provider"`
	// State is "error", "ok", "unknown" (a key, but no recent call) or "no_key".
	State  string          `json:"state"`
	Models []aiModelStatus `json:"models"`
}

// GetAIProviderStatus reports how the last calls to each AI provider ended,
// those of background jobs included. It calls no provider, and holds only the
// kind and the short code of an error.
func GetAIProviderStatus(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	rows, err := engine.AIProviderStatuses(c.Request.Context(), tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_ai_status_failed"})
		return
	}
	var saved []models.AppSetting
	keys := []string{"ai_provider", "ai_api_key"}
	for _, provider := range ai.Providers {
		keys = append(keys, ai.ProviderAPIKeySettingKey(provider))
	}
	if err := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&saved).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_ai_status_failed"})
		return
	}
	defaultProvider := engine.DefaultAITaskModel(engine.AITaskModel{Provider: getSettingValue(saved, "ai_provider", "")}).Provider
	hasKey := func(provider string) bool {
		names := []string{ai.ProviderAPIKeySettingKey(provider)}
		if provider == defaultProvider {
			names = ai.ProviderAPIKeySettingKeys(provider)
		}
		return slices.ContainsFunc(saved, func(s models.AppSetting) bool {
			return slices.Contains(names, s.SettingKey) && (len(s.ValueEncrypted) > 0 || s.ValuePlain != "")
		})
	}
	out := make([]aiProviderStatus, 0, len(ai.Providers))
	failing := 0
	for _, provider := range ai.Providers {
		item := aiProviderStatus{Provider: provider, State: "no_key", Models: []aiModelStatus{}}
		if hasKey(provider) {
			item.State = "unknown"
		}
		for _, row := range rows {
			if row.Provider != provider {
				continue
			}
			state := aiModelStatus{AIProviderStatus: row, Failing: engine.AIStatusFailing(row), NeedsPerson: plainerr.KindOf(row.Kind).NeedsPerson()}
			if row.Task != "" {
				state.TaskLabel = engine.AITaskLabel(row.Task)
			}
			item.Models = append(item.Models, state)
			if state.Failing {
				item.State = "error"
			} else if item.State != "error" && engine.AIStatusAnswering(row) {
				item.State = "ok"
			}
		}
		if item.State == "error" {
			failing++
		}
		out = append(out, item)
	}
	c.JSON(http.StatusOK, gin.H{"providers": out, "failing": failing})
}
