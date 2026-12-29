package handlers

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/realtime"
)

func init() { engine.TogglePersonalChatbot = togglePersonalChatbot }

func togglePersonalChatbot(ctx context.Context, ch models.Channel, enabled bool) (bool, error) {
	cfg, err := decodePersonalZaloInternbotConfig(ch.Metadata)
	if err != nil {
		return false, err
	}
	// "Every Zalo account" of a schedule are the company's.
	if !ch.IsActive || ch.StaffZalo() || cfg.Mode == personalZaloInternbotMode || ch.PersonalZaloAutoReplyEnabled == enabled {
		return false, nil
	}
	_, err = updatePersonalZaloAutoReply(ctx, ch, map[string]any{"personal_zalo_auto_reply_enabled": enabled}, personalZaloInternbotPatch{})
	if err != nil {
		return false, err
	}
	realtime.Publish(ctx, ch.TenantID, realtime.EventPersonalZaloApprovalsUpdated)
	return true, nil
}

func allowChatbotSchedule(c *gin.Context, raw string, saving bool) bool {
	scope, err := engine.ParseChatbotToggleScope(raw)
	var ids []string
	if err != nil || (saving && (json.Unmarshal([]byte(raw), &ids) != nil || len(ids) == 0)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": "Chọn kênh Zalo để đặt lịch chatbot."})
		return false
	}
	if (scope.AllZalo || len(scope.Personal) > 0) && !canManagePersonalZaloBotMode(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "insufficient_role"})
		return false
	}
	return true
}
