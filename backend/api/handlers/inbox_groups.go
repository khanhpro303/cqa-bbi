package handlers

import (
	"cmp"
	"encoding/json"
	"log"
	"strings"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// The kinds of Zalo groups on the Messages page, the same as in CRM's directory.
const (
	inboxGroupInternal = "internal" // marked as staff only in CRM
	inboxGroupCRM      = "crm"      // has a customer code in CRM
	inboxGroupOther    = "other"    // not in CRM, archived there, or in it without a customer code
)

// inboxGroupKinds tells the kind of each group conversation of the workspace, by
// the conversation's ID. A chat with one person has none.
//
// CRM knows a group by the number of the account in charge. Every other account
// has a number of its own for the same group, so those are found by the ID that
// all accounts share. The number alone counts for a group whose shared ID is not
// known yet, as in loadPersonalZaloGroups. A group of a Zalo OA is known by the
// OA alone, and is told from a chat with one person as in inbox.ZaloOA. A group that CRM also has as not
// internal is never internal, as in db.CheckInternalZaloGroup.
func inboxGroupKinds(conn *gorm.DB, tenantID string) (map[string]string, error) {
	type place struct{ channelID, groupID string }
	var chats []struct{ ID, ChannelID, ExternalConversationID, Metadata string }
	oa := conn.Model(&models.Channel{}).Select("id").Where("tenant_id = ? AND channel_type = 'zalo_oa'", tenantID)
	if err := conn.Model(&models.Conversation{}).Select("id, channel_id, external_conversation_id, COALESCE(metadata, '') AS metadata").
		Where("tenant_id = ? AND (external_conversation_id LIKE ? OR (channel_id IN (?) AND external_conversation_id <> '' AND external_conversation_id <> COALESCE(external_user_id, '')))",
			tenantID, personalZaloGroupConversationPrefix+"%", oa).Scan(&chats).Error; err != nil || len(chats) == 0 {
		return nil, err
	}
	type crmGroup struct {
		ChannelID, ZaloGroupID, ZaloGlobalID string
		BotInternal, HasCode                 bool
	}
	var linked []crmGroup
	if err := conn.Model(&models.CRMGroup{}).Select(`channel_id, zalo_group_id, zalo_global_id, bot_internal,
		(COALESCE(TRIM(customer_code), '') <> '' OR EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)) AS has_code`).
		Where("tenant_id = ? AND zalo_group_id <> ''", tenantID).Scan(&linked).Error; err != nil {
		return nil, err
	}
	var rosters []models.PersonalZaloInternbotRoster
	if err := conn.Joins("JOIN channels ON channels.id = personal_zalo_internbot_rosters.channel_id AND channels.external_id = personal_zalo_internbot_rosters.account_external_id").
		Where("channels.tenant_id = ?", tenantID).Find(&rosters).Error; err != nil {
		return nil, err
	}

	shared := map[place]string{}
	for _, roster := range rosters {
		var groups []personalZaloInternbotGroup
		if err := json.Unmarshal([]byte(roster.Groups), &groups); err != nil {
			// Its groups are then known by their number, as before a roster is read.
			log.Printf("[inbox] group roster of channel %s: %v", roster.ChannelID, err)
			continue
		}
		for _, group := range groups {
			shared[place{roster.ChannelID, group.ID}] = group.GlobalID
		}
	}
	byNumber, byShared := map[string][]crmGroup{}, map[string][]crmGroup{}
	for _, crm := range linked {
		crm.ZaloGroupID = strings.TrimSpace(crm.ZaloGroupID)
		crm.ZaloGlobalID = cmp.Or(crm.ZaloGlobalID, shared[place{crm.ChannelID, crm.ZaloGroupID}])
		byNumber[crm.ZaloGroupID] = append(byNumber[crm.ZaloGroupID], crm)
		if crm.ZaloGlobalID != "" {
			byShared[crm.ZaloGlobalID] = append(byShared[crm.ZaloGlobalID], crm)
		}
	}

	kinds := make(map[string]string, len(chats))
	for _, chat := range chats {
		groupID, personal := strings.CutPrefix(chat.ExternalConversationID, personalZaloGroupConversationPrefix)
		global := shared[place{chat.ChannelID, groupID}]
		var customer, internal, outside bool
		is := func(crm crmGroup) {
			customer = customer || crm.HasCode
			internal = internal || crm.BotInternal
			outside = outside || !crm.BotInternal
		}
		for _, crm := range byNumber[groupID] {
			if crm.ChannelID == chat.ChannelID || personal && (global == "" || crm.ZaloGlobalID == "") {
				is(crm)
			}
		}
		if global != "" {
			for _, crm := range byShared[global] {
				is(crm)
			}
		}
		if !personal && !customer && !internal && !outside {
			var metadata struct {
				Group string `json:"zalo_group_id"`
			}
			_ = json.Unmarshal([]byte(chat.Metadata), &metadata)
			if metadata.Group != groupID {
				continue
			}
		}
		switch {
		case customer:
			kinds[chat.ID] = inboxGroupCRM
		case internal && !outside:
			kinds[chat.ID] = inboxGroupInternal
		default:
			kinds[chat.ID] = inboxGroupOther
		}
	}
	return kinds, nil
}
