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
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm/clause"
)

const (
	promotionBotOA        = "zalo_oa"
	promotionBotPersonal  = "personal_zalo"
	promotionBotInternbot = "internbot"
	promotionBotKeyPrefix = "b2b_promotions_tool_"
)

var promotionBotModes = []string{promotionBotOA, promotionBotPersonal, promotionBotInternbot}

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
	mode := promotionBotOA
	if permissions.PersonalZalo {
		mode = promotionBotPersonal
		// The draft path signs the Internbot turn prefix even when complaint
		// simulation is off. The same channel can later run in Chatbot mode.
		if strings.HasPrefix(permissions.TurnID, internbotERPReadPrefix) || permissions.Simulate {
			mode = promotionBotInternbot
		}
	}
	access, err := loadPromotionBotAccess(ctx, permissions.TenantID)
	return err == nil && access[mode]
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
	access, err := loadPromotionBotAccess(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mcp_bot_tools_unavailable"})
		return
	}
	bots := make([]mcpBotToolPolicy, 0, len(promotionBotModes))
	for _, mode := range promotionBotModes {
		bots = append(bots, mcpBotToolPolicy{
			Mode:  mode,
			Tools: []mcpBotTool{{Name: agents.ToolB2BPromotions, Enabled: access[mode]}},
		})
	}
	c.JSON(http.StatusOK, gin.H{"bots": bots})
}

func SaveMCPBotTool(c *gin.Context) {
	tool, mode := c.Param("tool"), c.Param("mode")
	if tool != agents.ToolB2BPromotions {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_mcp_bot_tool"})
		return
	}
	if !slices.Contains(promotionBotModes, mode) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_mcp_bot_mode"})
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
		ID: uuid.NewString(), TenantID: tenantID, SettingKey: promotionBotKeyPrefix + mode,
		ValuePlain: value, CreatedAt: now, UpdatedAt: now,
	}
	if err := db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&setting).Error; err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mcp_bot_tools_unavailable"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm.promotions.bot_access",
		"setting", mode, "Tra khuyến mãi B2B qua "+mode+": "+value, "", c.ClientIP())
	c.JSON(http.StatusOK, mcpBotTool{Name: tool, Enabled: *req.Enabled})
}
