package casework

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func linkedAssignee(tx *gorm.DB, item Input) (string, string, error) {
	if item.AssigneeZaloID == "" {
		return "", "", nil
	}
	var channel models.Channel
	if err := tx.Select("metadata").Clauses(clause.Locking{Strength: "SHARE"}).
		Where("tenant_id = ? AND id = ?", item.TenantID, item.ChannelID).Take(&channel).Error; err != nil {
		return "", "", err
	}
	if strings.TrimSpace(channel.Metadata) == "" {
		return "", item.AssigneeName, nil
	}

	var config struct {
		Assignees []struct {
			ZaloUserID string `json:"zalo_user_id"`
			UserID     string `json:"user_id"`
		} `json:"internal_work_assignees"`
		Owners []struct {
			ZaloUserID string `json:"account_external_id"`
			UserID     string `json:"user_id"`
		} `json:"account_owners"`
	}
	if err := json.Unmarshal([]byte(channel.Metadata), &config); err != nil {
		return "", item.AssigneeName, nil
	}
	userID := ""
	for _, mapping := range config.Assignees {
		if mapping.ZaloUserID == item.AssigneeZaloID {
			userID = mapping.UserID
			break
		}
	}
	if userID == "" && item.Source != "zalo_oa" {
		for _, mapping := range config.Owners {
			if mapping.ZaloUserID == item.AssigneeZaloID {
				userID = mapping.UserID
				break
			}
		}
	}
	if userID == "" {
		return "", item.AssigneeName, nil
	}

	var user models.User
	err := tx.Model(&models.User{}).Select("users.id", "users.name", "users.email").
		Joins("JOIN user_tenants ON user_tenants.user_id = users.id AND user_tenants.tenant_id = ?", item.TenantID).
		Where("users.id = ?", userID).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", item.AssigneeName, nil
	}
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(user.Name) == "" {
		return user.ID, user.Email, nil
	}
	return user.ID, user.Name, nil
}
