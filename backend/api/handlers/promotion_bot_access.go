package handlers

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm/clause"
)

const (
	promotionBotOA        = catalogimage.BotModeZaloOA
	promotionBotPersonal  = catalogimage.BotModePersonalZalo
	promotionBotInternbot = catalogimage.BotModeInternbot
	promotionBotKeyPrefix = "b2b_promotions_tool_"
)

var promotionBotModes = catalogimage.BotModes()

func isB2BPromotionTool(tool erpMCPTool) bool {
	return tool.Name == agents.ToolB2BPromotions
}

func loadPromotionBotAccess(ctx context.Context, tenantID string) (map[string]bool, error) {
	access := make(map[string]bool, len(promotionBotModes))
	keys := make([]string, 0, len(promotionBotModes))
	for _, mode := range promotionBotModes {
		// Keep the existing lookup available until an administrator opts out.
		access[mode] = true
		keys = append(keys, promotionBotKeyPrefix+mode)
	}
	var settings []models.AppSetting
	if err := db.DB.WithContext(ctx).Select("setting_key", "value_plain").
		Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&settings).Error; err != nil {
		return nil, err
	}
	for _, setting := range settings {
		access[strings.TrimPrefix(setting.SettingKey, promotionBotKeyPrefix)] = setting.ValuePlain == "true"
	}
	return access, nil
}

func promotionToolAllowedForBot(ctx context.Context, permissions *engine.GroupPermissionContext) bool {
	access, err := loadPromotionBotAccess(ctx, permissions.TenantID)
	return err == nil && access[catalogimage.BotModeForPermission(permissions)]
}

type mcpBotTool struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type mcpBotToolPolicy struct {
	Mode  string       `json:"mode"`
	Tools []mcpBotTool `json:"tools"`
}

func GetMCPBotTools(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	access, err := loadPromotionBotAccess(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mcp_bot_tools_unavailable"})
		return
	}
	catalogAccess, err := catalogimage.LoadBotAccess(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mcp_bot_tools_unavailable"})
		return
	}
	cfg, err := config.Load()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mcp_bot_tools_unavailable"})
		return
	}
	catalogConfigured := catalogimage.Configured(cfg, tenantID)
	bots := make([]mcpBotToolPolicy, 0, len(promotionBotModes))
	for _, mode := range promotionBotModes {
		tools := []mcpBotTool{{Name: agents.ToolB2BPromotions, Enabled: access[mode]}}
		if catalogConfigured {
			tools = append(tools, mcpBotTool{Name: agents.ToolSearchProductByImage, Enabled: catalogAccess[mode]})
		}
		bots = append(bots, mcpBotToolPolicy{
			Mode: mode, Tools: tools,
		})
	}
	c.JSON(http.StatusOK, gin.H{"bots": bots})
}

func SaveMCPBotTool(c *gin.Context) {
	tool, mode := c.Param("tool"), c.Param("mode")
	if !slices.Contains(promotionBotModes, mode) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_mcp_bot_mode"})
		return
	}
	settingKey := ""
	activity := ""
	activityEvent := ""
	switch tool {
	case agents.ToolB2BPromotions:
		settingKey = promotionBotKeyPrefix + mode
		activity = "Tra khuyến mãi B2B qua " + mode
		activityEvent = "crm.promotions.bot_access"
	case agents.ToolSearchProductByImage:
		cfg, err := config.Load()
		if err != nil || !catalogimage.Configured(cfg, middleware.GetTenantID(c)) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "catalog_image_tool_unavailable"})
			return
		}
		settingKey, _ = catalogimage.SettingKey(mode)
		activity = "Tìm sản phẩm bằng ảnh qua " + mode
		activityEvent = "mcp.catalog_image.bot_access"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_mcp_bot_tool"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var req struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	value := strconv.FormatBool(*req.Enabled)
	now := time.Now()
	setting := models.AppSetting{
		ID: uuid.NewString(), TenantID: tenantID, SettingKey: settingKey,
		ValuePlain: value, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&setting).Error; err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mcp_bot_tools_unavailable"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), activityEvent,
		"setting", mode, activity+": "+value, "", c.ClientIP())
	c.JSON(http.StatusOK, mcpBotTool{Name: tool, Enabled: *req.Enabled})
}
