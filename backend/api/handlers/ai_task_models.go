package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func ListAITaskModels(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	tasks := engine.AITaskModelOptions()
	keys := []string{"ai_provider", "ai_model"}
	for _, task := range tasks {
		keys = append(keys, engine.AITaskModelSettingPrefix+task.Key)
	}
	var settings []models.AppSetting
	if err := db.DB.WithContext(c.Request.Context()).Select("setting_key", "value_plain").
		Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&settings).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_ai_task_models_failed"})
		return
	}
	defaultModel := engine.DefaultAITaskModel(engine.AITaskModel{
		Provider: getSettingValue(settings, "ai_provider", ""),
		Model:    getSettingValue(settings, "ai_model", ""),
	})
	for i, task := range tasks {
		parsed, err := engine.ParseAITaskModelSetting(getSettingValue(settings, engine.AITaskModelSettingPrefix+task.Key, ""))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "invalid_stored_ai_task_model", "task": task.Key})
			return
		}
		parsed.Key = task.Key
		tasks[i].AITaskModelSetting = parsed
	}
	c.JSON(http.StatusOK, gin.H{"tasks": tasks, "default_provider": defaultModel.Provider, "default_model": defaultModel.Model})
}

func SaveAITaskModels(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var req struct {
		Tasks []engine.AITaskModelSetting `json:"tasks" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tasks, invalidKey, err := validateAITaskModelChanges(req.Tasks)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_ai_task_model", "task": invalidKey, "details": err.Error()})
		return
	}

	database := db.DB.WithContext(c.Request.Context())
	var settingRows []models.AppSetting
	keys := []string{"ai_provider", "ai_api_key"}
	for _, provider := range ai.Providers {
		keys = append(keys, ai.ProviderAPIKeySettingKey(provider))
	}
	if err := database.Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).
		Find(&settingRows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_ai_task_models_failed"})
		return
	}
	defaultProvider := engine.DefaultAITaskModel(engine.AITaskModel{
		Provider: getSettingValue(settingRows, "ai_provider", ""),
	}).Provider
	if invalidKey, err := validateEffectiveAITaskProviders(tasks, defaultProvider); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_ai_task_model", "task": invalidKey, "details": err.Error()})
		return
	}
	hasKey := make(map[string]bool, len(settingRows))
	for _, setting := range settingRows {
		hasKey[setting.SettingKey] = len(setting.ValueEncrypted) > 0 || setting.ValuePlain != ""
	}
	for _, task := range tasks {
		models := append([]engine.AITaskModel{}, task.Fallbacks...)
		if task.Provider != "" {
			models = append([]engine.AITaskModel{task.AITaskModel}, models...)
		}
		for _, model := range models {
			canUseLegacyKey := model.Provider == defaultProvider && len(ai.ProviderAPIKeySettingKeys(model.Provider)) > 1 && hasKey["ai_api_key"]
			if !hasKey[ai.ProviderAPIKeySettingKey(model.Provider)] && !canUseLegacyKey {
				c.JSON(http.StatusBadRequest, gin.H{"error": "no_api_key_configured", "task": task.Key, "provider": model.Provider,
					"details": "Hãy lưu khóa API cho nhà cung cấp đã chọn trước khi lưu tác vụ."})
				return
			}
		}
	}

	var replaced []engine.AITaskModel
	err = database.Transaction(func(tx *gorm.DB) error {
		replaced = nil
		for _, task := range tasks {
			key := engine.AITaskModelSettingPrefix + task.Key
			var saved []models.AppSetting
			if err := tx.Where("tenant_id = ? AND setting_key = ?", tenantID, key).Find(&saved).Error; err != nil {
				return err
			}
			old, _ := engine.ParseAITaskModelSetting(getSettingValue(saved, key, ""))
			for _, model := range append(old.Fallbacks, old.AITaskModel) {
				if model != task.AITaskModel && !slices.Contains(task.Fallbacks, model) {
					replaced = append(replaced, model)
				}
			}
			if task.Provider == "" && len(task.Fallbacks) == 0 {
				if err := tx.Where("tenant_id = ? AND setting_key = ?", tenantID, key).Delete(&models.AppSetting{}).Error; err != nil {
					return err
				}
				continue
			}
			value, err := json.Marshal(struct {
				engine.AITaskModel
				Fallbacks []engine.AITaskModel `json:"fallbacks"`
			}{AITaskModel: task.AITaskModel, Fallbacks: task.Fallbacks})
			if err != nil {
				return err
			}
			setting := models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: string(value)}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
				DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
			}).Create(&setting).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_ai_task_models_failed"})
		return
	}
	for _, model := range replaced {
		engine.ForgetAIModelFailures(c.Request.Context(), tenantID, model)
	}
	for _, task := range tasks {
		detail := "Dùng cấu hình AI chung"
		if task.Provider != "" {
			detail = task.Provider + "/" + task.Model
		}
		if task.Key == engine.AITaskAgentReply {
			detail = "Agent không có model dự phòng"
			if len(task.Fallbacks) > 0 {
				detail = "Model dự phòng của agent: " + aiModelNames(task.Fallbacks)
			}
		}
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "ai.task_model_changed", "settings",
			task.Key, detail, "", c.ClientIP())
	}
	ListAITaskModels(c)
}

// aiModelNames writes models as "provider/model, provider/model".
func aiModelNames(models []engine.AITaskModel) string {
	names := make([]string, len(models))
	for i, model := range models {
		names[i] = model.Provider + "/" + model.Model
	}
	return strings.Join(names, ", ")
}

func validateAITaskModelChanges(changes []engine.AITaskModelSetting) ([]engine.AITaskModelSetting, string, error) {
	options := engine.AITaskModelOptions()
	known := make(map[string]bool, len(options))
	for _, option := range options {
		known[option.Key] = true
	}
	for i, change := range changes {
		if !known[change.Key] {
			return nil, change.Key, errors.New("tác vụ không hợp lệ hoặc được gửi lặp")
		}
		delete(known, change.Key)
		value, err := engine.NormalizeAITaskModelSetting(change)
		if err != nil {
			return nil, change.Key, err
		}
		if value.Key == engine.AITaskAgentReply && value.Provider != "" {
			return nil, change.Key, errors.New("model chính của agent chọn trong từng agent, ở đây chỉ chọn model dự phòng")
		}
		changes[i] = value
	}
	slices.SortFunc(changes, func(a, b engine.AITaskModelSetting) int { return strings.Compare(a.Key, b.Key) })
	return changes, "", nil
}

func validateEffectiveAITaskProviders(tasks []engine.AITaskModelSetting, defaultProvider string) (string, error) {
	defaultProvider = strings.ToLower(strings.TrimSpace(defaultProvider))
	for _, task := range tasks {
		// Agents have their own models, whatever the default is.
		if task.Provider != "" || task.Key == engine.AITaskAgentReply {
			continue
		}
		for _, fallback := range task.Fallbacks {
			if fallback.Provider == defaultProvider {
				return task.Key, fmt.Errorf("nhà cung cấp %s bị lặp với cấu hình AI chung ở ưu tiên 1", defaultProvider)
			}
		}
	}
	return "", nil
}
