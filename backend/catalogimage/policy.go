// Package catalogimage contains the shared catalog-image lookup policy used by
// the MCP server and the bot configuration API.
package catalogimage

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	BotModeZaloOA       = "zalo_oa"
	BotModePersonalZalo = "personal_zalo"
	BotModeInternbot    = "internbot"

	// InternbotTurnPrefix is shared with the Personal Zalo draft audit path.
	InternbotTurnPrefix = "internbot-erp:"

	settingKeyPrefix = "catalog_image_tool_"
)

var botModes = []string{BotModeZaloOA, BotModePersonalZalo, BotModeInternbot}

// BotModes returns the bot modes that can opt in to catalog-image lookup.
func BotModes() []string {
	return append([]string(nil), botModes...)
}

// BotModeForPermission identifies the bot that owns a signed MCP turn.
func BotModeForPermission(permissions *engine.GroupPermissionContext) string {
	if permissions == nil || !permissions.PersonalZalo {
		return BotModeZaloOA
	}
	if permissions.Simulate || strings.HasPrefix(permissions.TurnID, InternbotTurnPrefix) {
		return BotModeInternbot
	}
	return BotModePersonalZalo
}

// SettingKey returns the private AppSetting key for one supported bot mode.
func SettingKey(mode string) (string, bool) {
	for _, supported := range botModes {
		if mode == supported {
			return settingKeyPrefix + mode, true
		}
	}
	return "", false
}

// IsSettingKey reports whether key is an internal bot-tool policy setting.
func IsSettingKey(key string) bool {
	return strings.HasPrefix(key, settingKeyPrefix)
}

// LoadBotAccess loads the opt-in image-search setting for every bot mode.
// Missing settings stay false so a new tool is never enabled implicitly.
func LoadBotAccess(ctx context.Context, tenantID string) (map[string]bool, error) {
	access := make(map[string]bool, len(botModes))
	keys := make([]string, 0, len(botModes))
	for _, mode := range botModes {
		key, _ := SettingKey(mode)
		keys = append(keys, key)
	}
	if db.DB == nil {
		return access, nil
	}
	var settings []models.AppSetting
	if err := db.DB.WithContext(ctx).Select("setting_key", "value_plain").
		Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&settings).Error; err != nil {
		return nil, err
	}
	for _, setting := range settings {
		mode := strings.TrimPrefix(setting.SettingKey, settingKeyPrefix)
		if _, supported := SettingKey(mode); supported {
			access[mode] = setting.ValuePlain == "true"
		}
	}
	return access, nil
}

// BotToolAllowed reports whether the signed turn's bot opted in.
func BotToolAllowed(ctx context.Context, permissions *engine.GroupPermissionContext) bool {
	if permissions == nil || permissions.TenantID == "" {
		return false
	}
	access, err := LoadBotAccess(ctx, permissions.TenantID)
	return err == nil && access[BotModeForPermission(permissions)]
}
