package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Plain IDs, [] and "global" historically changed OA only. A personal account
// needs an explicit opt-in, even if its ID appeared in an old schedule.
type ChatbotToggleScope struct {
	OA, Personal   []string
	AllOA, AllZalo bool
}

func ParseChatbotToggleScope(raw string) (ChatbotToggleScope, error) {
	var ids []string
	var scope ChatbotToggleScope
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return scope, err
	}
	if len(ids) == 0 || len(ids) == 1 && (ids[0] == "global" || ids[0] == "global_zalo") {
		scope.AllOA = true
		scope.AllZalo = len(ids) == 1 && ids[0] == "global_zalo"
		return scope, nil
	}
	for _, value := range ids {
		id, personal := strings.CutPrefix(value, "personal:")
		if strings.TrimSpace(id) == "" || id == "global" || id == "global_zalo" || strings.Contains(id, ":") {
			return ChatbotToggleScope{}, errors.New("invalid chatbot channel selection")
		}
		if personal {
			scope.Personal = append(scope.Personal, id)
		} else {
			scope.OA = append(scope.OA, id)
		}
	}
	return scope, nil
}

// Registered by the API alongside the personal account roster checks.
var TogglePersonalChatbot func(context.Context, models.Channel, bool) (bool, error)

func applyChatbotToggle(ctx context.Context, database *gorm.DB, tenantID, raw string, enabled bool) (int64, error) {
	scope, err := ParseChatbotToggleScope(raw)
	if err != nil {
		return 0, err
	}
	active := database.WithContext(ctx).Model(&models.Channel{}).Where("tenant_id = ? AND is_active = ?", tenantID, true).Session(&gorm.Session{})
	var affected int64
	var failures []error
	if scope.AllOA || len(scope.OA) > 0 {
		q := active.Where("channel_type = ?", "zalo_oa")
		if !scope.AllOA {
			q = q.Where("id IN ?", scope.OA)
		}
		result := q.Update("auto_reply_enabled", enabled)
		if result.Error != nil {
			return 0, result.Error
		}
		affected = result.RowsAffected
	}
	if scope.AllZalo || len(scope.Personal) > 0 {
		if TogglePersonalChatbot == nil {
			return affected, errors.New("personal chatbot unavailable")
		}
		q := active.Where("channel_type = ?", "personal_zalo_import")
		if !scope.AllZalo {
			q = q.Where("id IN ?", scope.Personal)
		}
		var accounts []models.Channel
		if err := q.Find(&accounts).Error; err != nil {
			return affected, err
		}
		for _, ch := range accounts {
			if enabled && !scope.AllZalo && ch.StaffZalo() {
				failures = append(failures, fmt.Errorf("%s: đây là Zalo riêng của nhân viên nên không bật bot được", ch.Name))
				continue
			}
			changed, err := TogglePersonalChatbot(ctx, ch, enabled)
			if err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", ch.Name, err))
			} else if changed {
				affected++
			}
		}
	}
	return affected, errors.Join(failures...)
}
