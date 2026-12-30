package handlers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
)

const personalZaloGroupConversationPrefix = "group:"

// What an account's place in a group allows.
const (
	personalZaloGroupReady         = "ready"          // in the group, may serve it
	personalZaloGroupNeedsApproval = "needs_approval" // in the group, not approved in Kênh chat
	personalZaloGroupLeft          = "left"           // no longer in the group
	personalZaloGroupUnverified    = "unverified"     // no recent group list from the account
)

// What an account does in the groups it serves.
const personalZaloGroupModeOff = "off" // else personalZaloChatbotMode or personalZaloInternbotMode

// personalZaloGroupBot is one of the workspace's personal Zalo accounts in a
// group. ZaloGroupID is the number this account knows the group by.
type personalZaloGroupBot struct {
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	ZaloGroupID string `json:"zalo_group_id"`
	Mode        string `json:"mode"`
	Status      string `json:"status"`
	// CanServe says that the account can be put in charge of the group.
	CanServe bool `json:"can_serve"`
}

// personalZaloGroup is one real Zalo group with every account of the
// workspace that is in it. Zalo numbers a group differently for each account,
// so accounts are matched by the shared global ID, or by equal numbers while
// that ID is unknown.
type personalZaloGroup struct {
	Key  string                 `json:"key"`
	Name string                 `json:"name"`
	Bots []personalZaloGroupBot `json:"bots"`

	named         time.Time // when the account that Name comes from listed its groups
	lastMessageAt time.Time
	crm           []models.CRMGroup // also archived ones
}

func (g *personalZaloGroup) bot(channelID string) (personalZaloGroupBot, bool) {
	i := slices.IndexFunc(g.Bots, func(bot personalZaloGroupBot) bool { return bot.ChannelID == channelID })
	if i < 0 {
		return personalZaloGroupBot{}, false
	}
	return g.Bots[i], true
}

func (g *personalZaloGroup) canBeServed() bool {
	return slices.ContainsFunc(g.Bots, func(bot personalZaloGroupBot) bool { return bot.CanServe })
}

type personalZaloSyncedGroup struct {
	ChannelID     string
	Name          string
	ZaloGroupID   string
	LastMessageAt *time.Time
}

// personalZaloAccount is what is known about one account's groups.
type personalZaloAccount struct {
	channel   models.Channel
	mode      string
	roster    personalZaloInternbotGroupSnapshot
	approvals map[string]models.PersonalZaloThreadApproval
	synced    map[string]personalZaloSyncedGroup
}

func (a *personalZaloAccount) bot(groupID string, now time.Time) personalZaloGroupBot {
	bot := personalZaloGroupBot{ChannelID: a.channel.ID, ChannelName: a.channel.Name, ZaloGroupID: groupID, Mode: a.mode}
	approval, decided := a.approvals[groupID]
	_, synced := a.synced[groupID]
	fresh := a.roster.fresh(now)
	// Direct-reply Chatbot needs explicit approval. Import-only accounts and
	// existing Internbot groups can have no decision at all.
	approved := decided && approval.Status == personalZaloApproved ||
		!decided && (!a.channel.PersonalZaloAutoReplyEnabled || a.internbot())
	switch {
	case fresh && !a.roster.contains(groupID), decided && !approval.Present:
		bot.Status = personalZaloGroupLeft
	case !approved:
		bot.Status = personalZaloGroupNeedsApproval
	case fresh:
		bot.Status, bot.CanServe = personalZaloGroupReady, true
	default:
		// Its chat with the group is here, so the account was in it.
		bot.Status, bot.CanServe = personalZaloGroupUnverified, synced
	}
	return bot
}

func (a *personalZaloAccount) internbot() bool {
	config, err := decodePersonalZaloInternbotConfig(a.channel.Metadata)
	return err == nil && config.Mode == personalZaloInternbotMode
}

func personalZaloGroupMode(channel models.Channel) string {
	config, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	if err != nil {
		return personalZaloGroupModeOff
	}
	if config.Mode == personalZaloInternbotMode {
		if config.Enabled {
			return personalZaloInternbotMode
		}
		return personalZaloGroupModeOff
	}
	metadata, err := decodeMetadataObject(channel.Metadata)
	replies, _ := metadata["personal_zalo_group_reply_enabled"].(bool)
	if err != nil || !replies || !channel.PersonalZaloAutoReplyEnabled || !personalZaloDiscoversCRMGroups(channel.Metadata) {
		return personalZaloGroupModeOff
	}
	return personalZaloChatbotMode
}

// loadPersonalZaloAccounts reads the company's active personal accounts. With
// only, it reads that channel and what it knows about that one group.
func loadPersonalZaloAccounts(tx *gorm.DB, tenantID string, only *personalZaloGroupBot) ([]*personalZaloAccount, error) {
	var channels []models.Channel
	query := tx.Select("id", "tenant_id", "name", "external_id", "metadata", "personal_zalo_auto_reply_enabled").
		Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "personal_zalo_import", true)
	if only != nil {
		query = query.Where("id = ?", only.ChannelID)
	}
	if err := query.Order("name, id").Find(&channels).Error; err != nil {
		return nil, err
	}
	// A staff member's own Zalo serves no CRM group, and its groups are theirs.
	if channels = slices.DeleteFunc(channels, models.Channel.StaffZalo); len(channels) == 0 {
		return nil, nil
	}
	accounts := make([]*personalZaloAccount, len(channels))
	byChannel := make(map[string]*personalZaloAccount, len(channels))
	ids := make([]string, len(channels))
	for i, channel := range channels {
		account := &personalZaloAccount{channel: channel, mode: personalZaloGroupMode(channel),
			approvals: map[string]models.PersonalZaloThreadApproval{}, synced: map[string]personalZaloSyncedGroup{}}
		if personalZaloDiscoversCRMGroups(channel.Metadata) {
			roster, err := loadPersonalZaloInternbotRoster(tx, channel)
			if err != nil {
				return nil, err
			}
			account.roster = roster
		}
		accounts[i], byChannel[channel.ID], ids[i] = account, account, channel.ID
	}

	var approvals []models.PersonalZaloThreadApproval
	query = tx.Where("channel_id IN ? AND thread_type = ?", ids, personalZaloThreadGroup)
	if only != nil {
		query = query.Where("thread_id = ?", only.ZaloGroupID)
	}
	if err := query.Find(&approvals).Error; err != nil {
		return nil, err
	}
	for _, approval := range approvals {
		if account := byChannel[approval.ChannelID]; approval.AccountExternalID == account.channel.ExternalID {
			account.approvals[approval.ThreadID] = approval
		}
	}

	var synced []personalZaloSyncedGroup
	query = tx.Table("conversations").
		Select("channel_id, customer_name AS name, SUBSTRING(external_conversation_id, ?) AS zalo_group_id, last_message_at", len(personalZaloGroupConversationPrefix)+1).
		Where("tenant_id = ? AND channel_id IN ?", tenantID, ids)
	if only != nil {
		query = query.Where("external_conversation_id = ?", personalZaloGroupConversationPrefix+only.ZaloGroupID)
	} else {
		query = query.Where("external_conversation_id LIKE ?", personalZaloGroupConversationPrefix+"%")
	}
	if err := query.Scan(&synced).Error; err != nil {
		return nil, err
	}
	for _, group := range synced {
		if personalZaloUIDPattern.MatchString(group.ZaloGroupID) {
			byChannel[group.ChannelID].synced[group.ZaloGroupID] = group
		}
	}
	return accounts, nil
}

// loadPersonalZaloGroups lists every real Zalo group the workspace's personal
// accounts are in or have a CRM group for.
func loadPersonalZaloGroups(tx *gorm.DB, tenantID string) ([]*personalZaloGroup, error) {
	accounts, err := loadPersonalZaloAccounts(tx, tenantID, nil)
	if err != nil {
		return nil, err
	}
	var linked []models.CRMGroup
	if err := tx.Unscoped().Select("id", "name", "channel_id", "zalo_group_id", "zalo_global_id", "archived_at").
		Where("tenant_id = ? AND zalo_group_id <> ''", tenantID).Order("created_at, id").Find(&linked).Error; err != nil {
		return nil, err
	}

	// The global ID behind an account's number for a group. Another account can
	// have the same number for another group, so the number alone (no channel)
	// only counts for an account that has not told the global ID yet.
	type place struct{ channelID, groupID string }
	shared := map[place]string{}
	know := func(channelID, groupID, globalID string) {
		if globalID != "" {
			shared[place{channelID, groupID}], shared[place{"", groupID}] = globalID, globalID
		}
	}
	for _, crm := range linked {
		know(crm.ChannelID, crm.ZaloGroupID, crm.ZaloGlobalID)
	}
	for _, account := range accounts {
		for _, entry := range account.roster.Groups {
			know(account.channel.ID, entry.ID, entry.GlobalID)
		}
	}
	groups := make([]*personalZaloGroup, 0)
	byKey := map[string]*personalZaloGroup{}
	find := func(channelID, groupID string) *personalZaloGroup {
		key := "id:" + groupID
		if global := cmp.Or(shared[place{channelID, groupID}], shared[place{"", groupID}]); global != "" {
			key = "global:" + global
		}
		group := byKey[key]
		if group == nil {
			group = &personalZaloGroup{Key: key, Bots: []personalZaloGroupBot{}}
			byKey[key], groups = group, append(groups, group)
		}
		return group
	}

	now := time.Now()
	byChannel := make(map[string]*personalZaloAccount, len(accounts))
	join := func(account *personalZaloAccount, groupID string) *personalZaloGroup {
		group := find(account.channel.ID, groupID)
		if _, joined := group.bot(account.channel.ID); !joined {
			group.Bots = append(group.Bots, account.bot(groupID, now))
		}
		return group
	}
	for _, account := range accounts {
		byChannel[account.channel.ID] = account
		for _, entry := range account.roster.Groups {
			group := join(account, entry.ID)
			if name := strings.TrimSpace(entry.Name); name != "" && account.roster.CapturedAt.After(group.named) {
				group.Name, group.named = name, account.roster.CapturedAt
			}
		}
	}
	for _, account := range accounts {
		for _, synced := range account.synced {
			group := join(account, synced.ZaloGroupID)
			if group.Name == "" {
				group.Name = strings.TrimSpace(synced.Name)
			}
			if synced.LastMessageAt != nil && synced.LastMessageAt.After(group.lastMessageAt) {
				group.lastMessageAt = *synced.LastMessageAt
			}
		}
	}
	for _, crm := range linked {
		group := find(crm.ChannelID, crm.ZaloGroupID)
		if account := byChannel[crm.ChannelID]; account != nil {
			join(account, crm.ZaloGroupID)
		}
		group.crm = append(group.crm, crm)
	}
	for _, group := range groups {
		if group.Name == "" && len(group.Bots) > 0 {
			group.Name = group.Bots[0].ZaloGroupID
		}
		// An account that left matters only while it is still in charge.
		group.Bots = slices.DeleteFunc(group.Bots, func(bot personalZaloGroupBot) bool {
			return bot.Status == personalZaloGroupLeft &&
				!slices.ContainsFunc(group.crm, func(crm models.CRMGroup) bool { return crm.ChannelID == bot.ChannelID })
		})
		slices.SortStableFunc(group.Bots, comparePersonalZaloGroupBots)
	}
	return groups, nil
}

// comparePersonalZaloGroupBots puts the likely choice first: an account that
// can serve the group, is surely in it, and replies.
func comparePersonalZaloGroupBots(a, b personalZaloGroupBot) int {
	rank := func(bot personalZaloGroupBot) int {
		score := 0
		if !bot.CanServe {
			score += 4
		}
		if bot.Status != personalZaloGroupReady {
			score += 2
		}
		if bot.Mode == personalZaloGroupModeOff {
			score++
		}
		return score
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.ChannelName, b.ChannelName), cmp.Compare(a.ChannelID, b.ChannelID))
}

// unlinkedPersonalZaloGroups lists the groups that have no CRM identity yet
// and an account that can serve them, the latest chats first. An archived
// identity still counts as linked.
func unlinkedPersonalZaloGroups(database *gorm.DB, tenantID, search string, limit int) ([]*personalZaloGroup, error) {
	groups, err := loadPersonalZaloGroups(database, tenantID)
	if err != nil {
		return nil, err
	}
	search = strings.ToLower(search)
	groups = slices.DeleteFunc(groups, func(group *personalZaloGroup) bool {
		return len(group.crm) > 0 || !group.canBeServed() ||
			(!strings.Contains(strings.ToLower(group.Name), search) &&
				!slices.ContainsFunc(group.Bots, func(bot personalZaloGroupBot) bool { return bot.ZaloGroupID == search }))
	})
	slices.SortFunc(groups, func(a, b *personalZaloGroup) int {
		return cmp.Or(b.lastMessageAt.Compare(a.lastMessageAt), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
	})
	return groups[:min(len(groups), limit)], nil
}

// ListUnlinkedPersonalZaloGroups lists the groups that can still be linked,
// each once, with the accounts that are in it.
func ListUnlinkedPersonalZaloGroups(c *gin.Context) {
	search := strings.TrimSpace(c.Query("search"))
	if utf8.RuneCountInString(search) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_search"})
		return
	}
	groups, err := unlinkedPersonalZaloGroups(db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c), search, 50)
	if err != nil {
		log.Printf("[crm] failed to list unlinked personal Zalo groups: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_personal_zalo_groups"})
		return
	}
	c.JSON(http.StatusOK, groups)
}

// personalZaloLinkError is a refusal to link a personal Zalo group, shown to
// staff as it is.
type personalZaloLinkError struct {
	status  int
	code    string
	details string
}

func (e *personalZaloLinkError) Error() string { return e.code }

// writePersonalZaloLinkError answers a failed link or change of bot.
func writePersonalZaloLinkError(c *gin.Context, err error, fallback string) {
	var linkErr *personalZaloLinkError
	if errors.As(err, &linkErr) {
		c.JSON(linkErr.status, gin.H{"error": linkErr.code, "details": linkErr.details})
		return
	}
	log.Printf("[crm] %s: %v", fallback, err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": fallback})
}

// refusePersonalZaloBot tells why an account cannot be in charge of a group,
// or nil.
func refusePersonalZaloBot(bot personalZaloGroupBot) error {
	if bot.CanServe {
		return nil
	}
	if bot.Status == personalZaloGroupNeedsApproval {
		return &personalZaloLinkError{http.StatusConflict, "personal_zalo_group_approval_required",
			fmt.Sprintf("Nhóm Zalo cần được duyệt cho %q trong Kênh chat trước.", bot.ChannelName)}
	}
	return &personalZaloLinkError{http.StatusNotFound, "personal_zalo_group_not_found",
		fmt.Sprintf("Không tìm thấy nhóm trong danh sách nhóm hiện tại của %q. Kiểm tra tài khoản còn kết nối và còn ở trong nhóm.", bot.ChannelName)}
}

// crmGroupOfPersonalZaloGroup finds the CRM groups that already have this real
// Zalo group, under any account's number for it. A CRM group with the same
// number counts whatever its global ID: chats, carts and orders are kept by
// number, so one number belongs to one CRM group.
func crmGroupOfPersonalZaloGroup(tx *gorm.DB, tenantID, zaloGroupID, globalID string) *gorm.DB {
	return tx.Model(&models.CRMGroup{}).
		Where("tenant_id = ? AND (zalo_group_id = ? OR (? <> '' AND zalo_global_id = ?))", tenantID, zaloGroupID, globalID, globalID)
}

// createPersonalZaloCRMGroup links a Zalo group to a new customer or internal
// CRM group and puts the account channelID in charge of it. zaloGroupID is
// that account's number for the group. The Zalo group itself is not changed.
func createPersonalZaloCRMGroup(c *gin.Context, tenantID, channelID, zaloGroupID, name, description string, codes []string, botInternal bool) (models.CRMGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 255 || channelID == "" || len(channelID) > 36 ||
		!personalZaloUIDPattern.MatchString(zaloGroupID) || (botInternal && len(codes) > 0) {
		return models.CRMGroup{}, &personalZaloLinkError{http.StatusBadRequest, "invalid_request", ""}
	}

	var group models.CRMGroup
	var bot personalZaloGroupBot
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// Two accounts can offer the same Zalo group. Serialize links on the
		// tenant first, so the second request sees the first one's CRM group.
		if err := lockCRMGroupIdentity(tx, tenantID); err != nil {
			return err
		}
		var globalID string
		var err error
		bot, globalID, err = lockPersonalZaloGroupBot(tx, tenantID, channelID, zaloGroupID)
		if err != nil {
			return err
		}
		var existing models.CRMGroup
		err = crmGroupOfPersonalZaloGroup(tx.Unscoped(), tenantID, zaloGroupID, globalID).
			Select("id", "name", "archived_at").Take(&existing).Error
		if err == nil {
			details := fmt.Sprintf("Nhóm Zalo này đã thuộc nhóm CRM %q.", existing.Name)
			if existing.ArchivedAt.Valid {
				details += " Hãy khôi phục nhóm CRM đã lưu trữ để tiếp tục sử dụng."
			}
			return &personalZaloLinkError{http.StatusConflict, "crm_group_already_linked", details}
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := refusePersonalZaloBot(bot); err != nil {
			return err
		}

		group = models.CRMGroup{
			ID: uuid.NewString(), TenantID: tenantID, Name: name, Description: description,
			ZaloGroupID: zaloGroupID, ZaloGlobalID: globalID, ChannelID: channelID, BotInternal: botInternal,
		}
		primary := ""
		if len(codes) > 0 {
			primary = codes[0]
			group.CustomerCode = primary
		}
		if err := tx.Create(&group).Error; err != nil {
			return err
		}
		_, err = db.SetGroupCustomerCodes(tx, tenantID, group.ID, codes, primary)
		return err
	})
	if err != nil {
		return models.CRMGroup{}, err
	}

	group.CustomerCodes = codes
	group.Channel = &models.Channel{ID: bot.ChannelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: bot.ChannelName, IsActive: true}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.create", "crm_group", group.ID,
		fmt.Sprintf("Liên kết nhóm Zalo cá nhân %q (bot phụ trách=%s, zalo_group_id=%s, nội bộ=%t, khách=%s)", group.Name, bot.ChannelName, group.ZaloGroupID, group.BotInternal, group.CustomerCode), "", c.ClientIP())
	realtime.Publish(context.WithoutCancel(c.Request.Context()), tenantID, realtime.EventCRMPersonalZaloGroupsUpdated)
	return group, nil
}

// lockPersonalZaloGroupBot reads one account's place in a group and the
// group's global ID, holding the lock that the roster and approval writers
// take. An account that never had the group is a refusal.
func lockPersonalZaloGroupBot(tx *gorm.DB, tenantID, channelID, zaloGroupID string) (personalZaloGroupBot, string, error) {
	notFound := &personalZaloLinkError{http.StatusNotFound, "personal_zalo_group_not_found",
		"Không tìm thấy nhóm trong danh sách hiện tại của tài khoản Zalo cá nhân."}
	if _, err := lockPersonalZaloRosterChannel(tx, tenantID, channelID); errors.Is(err, gorm.ErrRecordNotFound) {
		return personalZaloGroupBot{}, "", notFound
	} else if err != nil {
		return personalZaloGroupBot{}, "", err
	}
	accounts, err := loadPersonalZaloAccounts(tx, tenantID, &personalZaloGroupBot{ChannelID: channelID, ZaloGroupID: zaloGroupID})
	if err != nil {
		return personalZaloGroupBot{}, "", err
	}
	if len(accounts) == 0 {
		return personalZaloGroupBot{}, "", notFound
	}
	entry, listed := accounts[0].roster.find(zaloGroupID)
	if _, synced := accounts[0].synced[zaloGroupID]; !listed && !synced {
		return personalZaloGroupBot{}, "", notFound
	}
	return accounts[0].bot(zaloGroupID, time.Now()), entry.GlobalID, nil
}

// fillCRMGroupGlobalIDs stores the shared ID of the channel's CRM groups that
// do not have it yet.
func fillCRMGroupGlobalIDs(tx *gorm.DB, channel models.Channel, roster personalZaloInternbotGroupSnapshot) error {
	var groups []models.CRMGroup
	if err := tx.Unscoped().Select("id", "zalo_group_id").
		Where("tenant_id = ? AND channel_id = ? AND zalo_group_id <> '' AND zalo_global_id = ''", channel.TenantID, channel.ID).
		Find(&groups).Error; err != nil {
		return err
	}
	for _, group := range groups {
		entry, _ := roster.find(group.ZaloGroupID)
		if entry.GlobalID == "" {
			continue
		}
		if err := tx.Unscoped().Model(&models.CRMGroup{}).Where("id = ?", group.ID).
			UpdateColumn("zalo_global_id", entry.GlobalID).Error; err != nil {
			return err
		}
	}
	return nil
}
