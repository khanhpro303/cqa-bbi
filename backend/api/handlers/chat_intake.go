package handlers

import (
	"context"
	"encoding/json"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The switches of the shared intake (package intake): how every chat channel
// opens a chat before an agent reads it. They sit beside the AI Agents switch
// and ask for the same rights.

type chatIntakeModes struct {
	Session intake.Mode `json:"session"`
}

// chatIntakeChannel is a channel that anyone who writes 1:1 gets an answer
// from once the session rules are on for everyone: it has no opening keyword.
type chatIntakeChannel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"channel_type"`
}

func readChatIntake(ctx context.Context, tenantID string) (chatIntakeModes, error) {
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, intake.SessionSetting)
	return chatIntakeModes{Session: intake.ParseMode(settings[intake.SessionSetting].ValuePlain)}, err
}

func chatIntakeOpenChannels(ctx context.Context, tenantID string) ([]chatIntakeChannel, error) {
	var channels []models.Channel
	if err := db.DB.WithContext(ctx).Select("id", "name", "channel_type", "metadata").
		Where("tenant_id = ? AND channel_type = ?", tenantID, "zalo_oa").Order("name").Find(&channels).Error; err != nil {
		return nil, err
	}
	open := []chatIntakeChannel{}
	for _, channel := range channels {
		var metadata struct {
			SessionKeyword string `json:"session_keyword"`
		}
		_ = json.Unmarshal([]byte(channel.Metadata), &metadata)
		if !intake.HasKeyword(metadata.SessionKeyword) {
			open = append(open, chatIntakeChannel{ID: channel.ID, Name: channel.Name, Type: channel.ChannelType})
		}
	}
	return open, nil
}

func writeChatIntake(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	modes, err := readChatIntake(ctx, tenantID)
	if err != nil {
		agentServerError(c, "read chat intake", err)
		return
	}
	open, err := chatIntakeOpenChannels(ctx, tenantID)
	if err != nil {
		agentServerError(c, "read the channels without a keyword", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"session": modes.Session, "channels_without_keyword": open})
}

// GetChatIntake returns the switches and the channels they would open.
func GetChatIntake(c *gin.Context) { writeChatIntake(c) }

// SaveChatIntake changes the switches that the request names.
func SaveChatIntake(c *gin.Context) {
	var req struct {
		Session *intake.Mode `json:"session"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Session == nil || intake.ParseMode(string(*req.Session)) != *req.Session {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if err := setChatIntake(c.Request.Context(), middleware.GetTenantID(c), intake.SessionSetting, string(*req.Session)); err != nil {
		agentServerError(c, "save chat intake", err)
		return
	}
	log.Printf("[intake] tenant %s: %s is now %s", middleware.GetTenantID(c), intake.SessionSetting, *req.Session)
	logAgentActivity(c, "ai.chat_intake_changed", "settings", intake.SessionSetting, "Opening a chat: "+string(*req.Session))
	writeChatIntake(c)
}

func setChatIntake(ctx context.Context, tenantID, key, value string) error {
	return db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value}).Error
}
