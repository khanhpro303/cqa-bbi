package handlers

import (
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type complaintChannel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ChannelType string `json:"channel_type"`
	ExternalID  string `json:"-"`
	Metadata    string `json:"-"`
}

type complaintStreamOption struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	ChannelID string `json:"channel_id"`
}

type customerCaseView struct {
	models.CustomerCase
	ChannelName     string     `json:"channel_name,omitempty"`
	StreamName      string     `json:"stream_name,omitempty"`
	SourceGroupName string     `json:"source_group_name,omitempty"`
	ConversationID  string     `json:"conversation_id,omitempty"`
	AssigneeAvatar  string     `json:"assignee_avatar,omitempty"`
	DueAt           *time.Time `json:"due_at,omitempty"`
	DueSource       string     `json:"due_source,omitempty"`
	DueLevel        string     `json:"due_level,omitempty"`
	DueReason       string     `json:"due_reason,omitempty"`
}

func listComplaintChannels(conn *gorm.DB, tenantID string) ([]complaintChannel, error) {
	channels := make([]complaintChannel, 0)
	err := conn.Model(&models.Channel{}).Select("id, name, channel_type, external_id, metadata").
		Where("tenant_id = ? AND channel_type IN ?", tenantID, []string{"zalo_oa", "personal_zalo_import"}).
		Order("name, id").Find(&channels).Error
	return channels, err
}

func complaintStreamOptions(channel complaintChannel) []complaintStreamOption {
	streams := customercases.ParseSettings(channel.Metadata).Streams
	options := make([]complaintStreamOption, 0, len(streams))
	for _, stream := range streams {
		options = append(options, complaintStreamOption{Key: stream.Key, Name: stream.Name, ChannelID: channel.ID})
	}
	return options
}

func listComplaintStreamFilters(conn *gorm.DB, tenantID, channelID string, channels []complaintChannel) ([]complaintStreamOption, error) {
	options := make([]complaintStreamOption, 0)
	if channelID == "" {
		return options, nil
	}
	for _, channel := range channels {
		if channel.ID == channelID {
			options = complaintStreamOptions(channel)
			break
		}
	}
	// Retired streams remain filterable while staff can only move a ticket
	// to a stream present in the current channel settings.
	var history []string
	if err := conn.Model(&models.CustomerCase{}).Where("tenant_id = ? AND case_kind = ? AND channel_id = ? AND stream <> ''", tenantID, customercases.CaseKindComplaint, channelID).
		Distinct().Order("stream").Pluck("stream", &history).Error; err != nil {
		return nil, err
	}
	configured := make(map[string]bool, len(options))
	for _, option := range options {
		configured[option.Key] = true
	}
	for _, stream := range history {
		if !configured[stream] {
			options = append(options, complaintStreamOption{Key: stream, Name: stream, ChannelID: channelID})
		}
	}
	return options, nil
}

type caseConversationRef struct {
	channelID  string
	externalID string
}

func customerCaseConversationRef(row models.CustomerCase, channelType string) caseConversationRef {
	threadType, externalID := "user", firstNonEmpty(row.ZaloUserID, row.SubjectID)
	if groupID := row.ZaloGroupID; groupID != "" || row.SubjectType == "group" {
		threadType, externalID = "group", firstNonEmpty(groupID, row.SubjectID)
	}
	if externalID != "" && channelType == "personal_zalo_import" {
		externalID = composeImportConversationID(threadType, externalID)
	}
	return caseConversationRef{row.ChannelID, externalID}
}

func buildCustomerCaseViews(conn *gorm.DB, tenantID string, rows []models.CustomerCase, channels []complaintChannel) ([]customerCaseView, error) {
	channelsByID := make(map[string]complaintChannel, len(channels))
	settingsByID := make(map[string]customercases.Settings, len(channels))
	for _, channel := range channels {
		channelsByID[channel.ID] = channel
		settingsByID[channel.ID] = customercases.ParseSettings(channel.Metadata)
	}
	views := make([]customerCaseView, 0, len(rows))
	conversationRefs := make([]caseConversationRef, 0, len(rows))
	conversationPairs := make([][]string, 0, len(rows))
	groupPairs := make([][]string, 0, len(rows))
	for _, row := range rows {
		if row.ZaloGroupID == "" && row.SubjectType == "group" {
			row.ZaloGroupID = row.SubjectID
		}
		channel := channelsByID[row.ChannelID]
		views = append(views, customerCaseView{CustomerCase: row, ChannelName: channel.Name,
			StreamName: customercases.StreamLabel(settingsByID[row.ChannelID], row.Stream)})
		if row.ZaloGroupID != "" && row.ChannelID != "" {
			groupPairs = append(groupPairs, []string{row.ChannelID, row.ZaloGroupID})
		}
		ref := customerCaseConversationRef(row, channel.ChannelType)
		conversationRefs = append(conversationRefs, ref)
		if ref.channelID != "" && ref.externalID != "" {
			conversationPairs = append(conversationPairs, []string{ref.channelID, ref.externalID})
		}
	}
	conversations := make(map[caseConversationRef]models.Conversation)
	if len(conversationPairs) > 0 {
		var matched []models.Conversation
		if err := conn.Select("id, channel_id, external_conversation_id, customer_name").Where("tenant_id = ?", tenantID).
			Where("(channel_id, external_conversation_id) IN ?", conversationPairs).Find(&matched).Error; err != nil {
			return nil, err
		}
		for _, conversation := range matched {
			conversations[caseConversationRef{conversation.ChannelID, conversation.ExternalConversationID}] = conversation
		}
	}
	groupNames := make(map[caseConversationRef]string)
	if len(groupPairs) > 0 {
		var groups []models.CRMGroup
		if err := conn.Unscoped().Select("name, channel_id, zalo_group_id").Where("tenant_id = ?", tenantID).
			Where("(channel_id, zalo_group_id) IN ?", groupPairs).Order("archived_at DESC, updated_at, id").Find(&groups).Error; err != nil {
			return nil, err
		}
		for _, group := range groups {
			groupNames[caseConversationRef{group.ChannelID, group.ZaloGroupID}] = group.Name
		}
	}
	for i := range views {
		view := &views[i]
		conversation := conversations[conversationRefs[i]]
		view.ConversationID = conversation.ID
		if view.ZaloGroupID != "" {
			view.SourceGroupName = firstNonEmpty(conversation.CustomerName, groupNames[caseConversationRef{view.ChannelID, view.ZaloGroupID}])
			if view.SourceGroupName == "" && view.SubjectType == "group" {
				view.SourceGroupName = view.CustomerName
			}
		}
	}
	if err := resolveCaseAssigneeAvatars(conn, tenantID, views, channelsByID); err != nil {
		return nil, err
	}
	return views, nil
}

func resolveCaseAssigneeAvatars(conn *gorm.DB, tenantID string, views []customerCaseView, channelsByID map[string]complaintChannel) error {
	if len(views) == 0 {
		return nil
	}
	// An avatar the assignee chose wins over every Zalo photo below.
	var assigneeIDs []string
	for _, view := range views {
		if view.AssigneeID != "" && !slices.Contains(assigneeIDs, view.AssigneeID) {
			assigneeIDs = append(assigneeIDs, view.AssigneeID)
		}
	}
	ownAvatars, err := db.OwnUserAvatars(conn, assigneeIDs...)
	if err != nil {
		return err
	}
	for i := range views {
		views[i].AssigneeAvatar = ownAvatars[views[i].AssigneeID]
	}

	needsLookup := false
	personalSenderIDs := make([]string, 0)
	seenSenders := make(map[string]struct{})
	for _, view := range views {
		if view.AssigneeAvatar != "" {
			continue
		}
		if view.AssigneeWhitelistID != "" || view.AssigneeZaloID != "" || view.AssigneeID != "" {
			needsLookup = true
		}
		if view.AssigneeWhitelistID == "" && view.AssigneeZaloID != "" &&
			channelsByID[view.ChannelID].ChannelType == "personal_zalo_import" {
			if _, ok := seenSenders[view.AssigneeZaloID]; !ok {
				seenSenders[view.AssigneeZaloID] = struct{}{}
				personalSenderIDs = append(personalSenderIDs, view.AssigneeZaloID)
			}
		}
	}
	if !needsLookup || !hasHandlerTable(conn, &models.ZaloWhitelist{}) {
		return nil
	}

	var staff []models.ZaloWhitelist
	if err := conn.Select("id", "channel_id", "user_id", "zalo_user_id", "avatar", "updated_at").
		Where("tenant_id = ? AND status = ?", tenantID, "active").
		Order("updated_at DESC, id ASC").
		Find(&staff).Error; err != nil {
		return err
	}
	if len(staff) == 0 {
		return nil
	}

	byID := make(map[string]models.ZaloWhitelist, len(staff))
	byUserID := make(map[string][]models.ZaloWhitelist)
	byChannelZaloID := make(map[caseConversationRef]models.ZaloWhitelist)
	byZaloID := make(map[string][]models.ZaloWhitelist)
	for _, item := range staff {
		item.Avatar = personalZaloMemberAvatar(item.Avatar)
		byID[item.ID] = item
		if uid := strings.TrimSpace(item.UserID); uid != "" {
			byUserID[uid] = append(byUserID[uid], item)
		}
		if zid := strings.TrimSpace(item.ZaloUserID); zid != "" {
			key := caseConversationRef{item.ChannelID, zid}
			if _, exists := byChannelZaloID[key]; !exists {
				byChannelZaloID[key] = item
			}
			byZaloID[zid] = append(byZaloID[zid], item)
		}
	}

	type personalStaffLinkKey struct {
		channelID         string
		accountExternalID string
		senderID          string
	}
	personalTargets := make(map[personalStaffLinkKey]string)
	if len(personalSenderIDs) > 0 && hasHandlerTable(conn, &models.PersonalZaloIdentityLink{}) {
		var links []models.PersonalZaloIdentityLink
		if err := conn.Select("channel_id", "account_external_id", "target_id", "sender_id").
			Where("tenant_id = ? AND kind = ? AND verified_at IS NOT NULL AND sender_id IN ?",
				tenantID, personalZaloStaffIdentity, personalSenderIDs).
			Find(&links).Error; err != nil {
			return err
		}
		for _, link := range links {
			if link.SenderID != nil && *link.SenderID != "" {
				personalTargets[personalStaffLinkKey{link.ChannelID, link.AccountExternalID, *link.SenderID}] = link.TargetID
			}
		}
	}

	pickAvatar := func(candidates []models.ZaloWhitelist, channelID string) string {
		for _, candidate := range candidates {
			if candidate.ChannelID == channelID && candidate.Avatar != "" {
				return candidate.Avatar
			}
		}
		for _, candidate := range candidates {
			if candidate.Avatar != "" {
				return candidate.Avatar
			}
		}
		return ""
	}

	for i := range views {
		view := &views[i]
		if view.AssigneeAvatar != "" {
			continue
		}
		if view.AssigneeWhitelistID != "" {
			if matched, ok := byID[view.AssigneeWhitelistID]; ok && matched.Avatar != "" {
				view.AssigneeAvatar = matched.Avatar
				continue
			}
		}
		if view.AssigneeZaloID != "" {
			channel := channelsByID[view.ChannelID]
			if channel.ChannelType == "personal_zalo_import" {
				if local, ok := byChannelZaloID[caseConversationRef{view.ChannelID, view.AssigneeZaloID}]; ok && local.Avatar != "" {
					view.AssigneeAvatar = local.Avatar
					continue
				}
				if targetID, ok := personalTargets[personalStaffLinkKey{view.ChannelID, channel.ExternalID, view.AssigneeZaloID}]; ok {
					if linked, ok := byID[targetID]; ok && linked.Avatar != "" {
						view.AssigneeAvatar = linked.Avatar
						continue
					}
				}
			} else {
				if exact, ok := byChannelZaloID[caseConversationRef{view.ChannelID, view.AssigneeZaloID}]; ok && exact.Avatar != "" {
					view.AssigneeAvatar = exact.Avatar
					continue
				}
				if global, ok := byChannelZaloID[caseConversationRef{"", view.AssigneeZaloID}]; ok && global.Avatar != "" {
					view.AssigneeAvatar = global.Avatar
					continue
				}
				if avatar := pickAvatar(byZaloID[view.AssigneeZaloID], view.ChannelID); avatar != "" {
					view.AssigneeAvatar = avatar
					continue
				}
			}
		}
		if view.AssigneeID != "" {
			if avatar := pickAvatar(byUserID[view.AssigneeID], view.ChannelID); avatar != "" {
				view.AssigneeAvatar = avatar
			}
		}
	}
	return nil
}

func hasHandlerTable(tx *gorm.DB, model any) bool {
	if tx == nil {
		return false
	}
	if tx.DryRun {
		return true
	}
	return tx.Migrator().HasTable(model)
}
