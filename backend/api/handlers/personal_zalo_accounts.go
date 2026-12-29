package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func getPersonalZaloImportChannel(c *gin.Context) (models.Channel, bool) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return models.Channel{}, false
	}
	if channel.ChannelType != "personal_zalo_import" {
		c.JSON(http.StatusConflict, gin.H{"error": "channel_type_not_supported"})
		return models.Channel{}, false
	}

	return channel, true
}

func loadTenantUsersByID(tenantID string) (map[string]TenantUserResponse, error) {
	var rows []TenantUserResponse
	if err := db.DB.Table("user_tenants").
		Select("user_tenants.user_id, users.email, users.name, user_tenants.role, user_tenants.permissions").
		Joins("JOIN users ON users.id = user_tenants.user_id").
		Where("user_tenants.tenant_id = ?", tenantID).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	usersByID := make(map[string]TenantUserResponse, len(rows))
	for _, row := range rows {
		usersByID[row.UserID] = row
	}

	return usersByID, nil
}

func decodeMetadataObject(raw string) (map[string]interface{}, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]interface{}{}, nil
	}

	var metadata map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
		return nil, err
	}
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	return metadata, nil
}
