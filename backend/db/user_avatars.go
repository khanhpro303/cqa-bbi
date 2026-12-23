package db

import (
	"maps"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// UserAvatars is the one rule for the picture of a system user: the avatar they
// chose (models.User.Avatar), else the photo of a Zalo account linked to them in
// the tenant. The Zalo photo is looked up, never copied, so it stays current and
// cannot replace a chosen avatar. Users with neither are left out.
func UserAvatars(tx *gorm.DB, tenantID string, userIDs ...string) (map[string]string, error) {
	avatars, err := LinkedZaloAvatars(tx, tenantID, userIDs...)
	if err != nil {
		return nil, err
	}
	own, err := OwnUserAvatars(tx, userIDs...)
	if err != nil {
		return nil, err
	}
	maps.Copy(avatars, own)
	return avatars, nil
}

// OwnUserAvatars maps users to the avatar they chose.
func OwnUserAvatars(tx *gorm.DB, userIDs ...string) (map[string]string, error) {
	avatars := map[string]string{}
	if len(userIDs) == 0 {
		return avatars, nil
	}
	var users []models.User
	if err := tx.Select("id", "avatar").Where("id IN ? AND avatar <> ''", userIDs).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, user := range users {
		avatars[user.ID] = user.Avatar
	}
	return avatars, nil
}

// LinkedZaloAvatars maps users to the photo of a Zalo account linked to them,
// newest link first. An empty tenantID looks at every company.
func LinkedZaloAvatars(tx *gorm.DB, tenantID string, userIDs ...string) (map[string]string, error) {
	avatars := map[string]string{}
	if len(userIDs) == 0 {
		return avatars, nil
	}
	query := tx.Select("user_id", "avatar").
		Where("user_id IN ? AND status = ? AND avatar LIKE ?", userIDs, "active", "https://%")
	if tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	var linked []models.ZaloWhitelist
	if err := query.Order("created_at DESC, id").Find(&linked).Error; err != nil {
		return nil, err
	}
	for _, account := range linked {
		if avatars[account.UserID] == "" {
			avatars[account.UserID] = account.Avatar
		}
	}
	return avatars, nil
}
