package handlers

import (
	"fmt"
	"log"
	"slices"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// drawAICostPeople gives the people of the spend the photos CQA has of them.
// It asks no provider, so the chart waits for none, and without a photo a
// person keeps their initials.
func drawAICostPeople(database *gorm.DB, tenantID, by string, rows []aiCostRow) {
	if by != "employee" {
		return
	}
	keys := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Key != "" {
			keys = append(keys, row.Key)
		}
	}
	avatars, err := aiCostPeopleAvatars(database, tenantID, keys)
	if err != nil {
		log.Printf("[ai-cost] photos of people: tenant=%s: %v", tenantID, err)
		return
	}
	for i := range rows {
		rows[i].Avatar = avatars[rows[i].Key]
	}
}

// aiCostPeopleAvatars maps the keys of the employee split to photos: those of
// this company's members by the rule of db.UserAvatars, and those of Zalo
// accounts as they were saved with its groups, customers and staff.
func aiCostPeopleAvatars(database *gorm.DB, tenantID string, keys []string) (map[string]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	// The key may come from an address: another company's people have no photo here.
	var members []string
	if err := database.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id IN ?", tenantID, keys).Pluck("user_id", &members).Error; err != nil {
		return nil, fmt.Errorf("members: %w", err)
	}
	avatars, err := db.UserAvatars(database, tenantID, members...)
	if err != nil {
		return nil, fmt.Errorf("member avatars: %w", err)
	}
	accounts := slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return slices.Contains(members, key) })
	if len(accounts) == 0 {
		return avatars, nil
	}
	// The last one that has a photo of someone wins: staff, customers, groups.
	for _, saved := range []*gorm.DB{
		database.Model(&models.CRMGroupZaloMember{}).Select("crm_group_zalo_members.sender_id AS id", "crm_group_zalo_members.avatar").
			Joins("JOIN channels ON channels.id = crm_group_zalo_members.channel_id AND channels.tenant_id = ?", tenantID).
			Where("crm_group_zalo_members.sender_id IN ? AND crm_group_zalo_members.avatar <> ''", accounts),
		database.Model(&models.ZaloCustomer{}).Select("zalo_user_id AS id", "avatar").
			Where("tenant_id = ? AND zalo_user_id IN ? AND avatar <> ''", tenantID, accounts),
		database.Model(&models.ZaloWhitelist{}).Select("zalo_user_id AS id", "avatar").
			Where("tenant_id = ? AND zalo_user_id IN ? AND status = ? AND avatar <> ''", tenantID, accounts, "active"),
	} {
		var people []struct{ ID, Avatar string }
		if err := saved.Scan(&people).Error; err != nil {
			return nil, fmt.Errorf("saved Zalo photos: %w", err)
		}
		for _, person := range people {
			if url := personalZaloMemberAvatar(person.Avatar); url != "" {
				avatars[person.ID] = url
			}
		}
	}
	return avatars, nil
}
