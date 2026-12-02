package casework

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type workAssignee struct {
	userID string
	zaloID string
	name   string
}

func linkedAssignee(tx *gorm.DB, item Input) (workAssignee, error) {
	if item.AssigneeZaloID == "" {
		return workAssignee{}, nil
	}
	var channel models.Channel
	if err := tx.Select("id", "tenant_id", "external_id", "channel_type", "metadata").Clauses(clause.Locking{Strength: "SHARE"}).
		Where("tenant_id = ? AND id = ?", item.TenantID, item.ChannelID).Take(&channel).Error; err != nil {
		return workAssignee{}, err
	}

	assignee := workAssignee{zaloID: item.AssigneeZaloID, name: item.AssigneeName}
	if userID := configuredAssigneeUserID(channel.Metadata, item); userID != "" {
		var user models.User
		err := tx.Model(&models.User{}).Select("users.id", "users.name", "users.email").
			Joins("JOIN user_tenants ON user_tenants.user_id = users.id AND user_tenants.tenant_id = ?", item.TenantID).
			Where("users.id = ?", userID).Take(&user).Error
		if err == nil {
			assignee.userID = user.ID
			assignee.name = user.Name
			if strings.TrimSpace(assignee.name) == "" {
				assignee.name = user.Email
			}
			return assignee, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return workAssignee{}, err
		}
	}

	// OA resolves active whitelist mentions at ingestion. For Personal Zalo,
	// verify the AI-selected native UID here before persisting a Zalo-only assignee.
	if item.Source == "zalo_oa" {
		return assignee, nil
	}
	if channel.ChannelType != "personal_zalo_import" {
		return workAssignee{}, nil
	}
	verified, err := verifiedPersonalWorkAssignee(tx, channel, assignee.zaloID)
	if err != nil || !verified {
		return workAssignee{}, err
	}
	return assignee, nil
}

func configuredAssigneeUserID(metadata string, item Input) string {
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
	if err := json.Unmarshal([]byte(metadata), &config); err != nil {
		return ""
	}
	for _, mapping := range config.Assignees {
		if mapping.ZaloUserID == item.AssigneeZaloID && mapping.UserID != "" {
			return mapping.UserID
		}
	}
	if item.Source != "zalo_oa" {
		for _, mapping := range config.Owners {
			if mapping.ZaloUserID == item.AssigneeZaloID {
				return mapping.UserID
			}
		}
	}
	return ""
}

func verifiedPersonalWorkAssignee(tx *gorm.DB, channel models.Channel, zaloID string) (bool, error) {
	// OA-scoped IDs can identify a Personal Zalo user only through an existing
	// verified link from the receiving personal account to the staff profile.
	staffLink := tx.Model(&models.PersonalZaloIdentityLink{}).Select("1").
		Where("tenant_id = ? AND channel_id = ? AND account_external_id = ?", channel.TenantID, channel.ID, channel.ExternalID).
		Where("kind = ? AND sender_id = ? AND verified_at IS NOT NULL AND target_id = zalo_whitelist.id", "staff", zaloID)
	var staff models.ZaloWhitelist
	err := tx.Select("zalo_whitelist.id").
		Joins("JOIN channels AS source ON source.id = zalo_whitelist.channel_id AND source.tenant_id = zalo_whitelist.tenant_id").
		Where("zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ? AND zalo_whitelist.zalo_user_id <> ''", channel.TenantID, "active").
		Where(`((source.id = ? AND zalo_whitelist.zalo_user_id = ?)
			OR ((source.id = ? OR source.channel_type = ?) AND EXISTS (?)))`, channel.ID, zaloID, channel.ID, "zalo_oa", staffLink).
		Take(&staff).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}
