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
// opens a chat, and what it gives the agent to read. They sit beside the AI
// Agents switch and ask for the same rights.

// chatIntakeParts are the switches by the name the app gives them: where each is
// kept, and what the activity log calls it.
var chatIntakeParts = []struct{ name, setting, label string }{
	{"session", intake.SessionSetting, "Opening a chat"},
	{"history", intake.HistorySetting, "Reading the chat"},
}

// chatIntakeChannel is a channel that anyone who writes 1:1 gets an answer
// from once the session rules are on for everyone: it has no opening keyword.
type chatIntakeChannel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"channel_type"`
}

func readChatIntake(ctx context.Context, tenantID string) (map[string]intake.Mode, error) {
	var keys []string
	for _, part := range chatIntakeParts {
		keys = append(keys, part.setting)
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, keys...)
	modes := map[string]intake.Mode{}
	for _, part := range chatIntakeParts {
		modes[part.name] = intake.ParseMode(settings[part.setting].ValuePlain)
	}
	return modes, err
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
	state := gin.H{"channels_without_keyword": open}
	for name, mode := range modes {
		state[name] = mode
	}
	c.JSON(http.StatusOK, state)
}

// GetChatIntake returns the switches and the channels they would open.
func GetChatIntake(c *gin.Context) { writeChatIntake(c) }

// SaveChatIntake changes the one switch that the request names.
func SaveChatIntake(c *gin.Context) {
	var req map[string]intake.Mode
	if err := c.ShouldBindJSON(&req); err != nil || len(req) != 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	for _, part := range chatIntakeParts {
		mode, named := req[part.name]
		if !named {
			continue
		}
		if intake.ParseMode(string(mode)) != mode {
			break
		}
		if err := setChatIntake(c.Request.Context(), middleware.GetTenantID(c), part.setting, string(mode)); err != nil {
			agentServerError(c, "save chat intake", err)
			return
		}
		log.Printf("[intake] tenant %s: %s is now %s", middleware.GetTenantID(c), part.setting, mode)
		logAgentActivity(c, "ai.chat_intake_changed", "settings", part.setting, part.label+": "+string(mode))
		writeChatIntake(c)
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
}

func setChatIntake(ctx context.Context, tenantID, key, value string) error {
	return db.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value}).Error
}
