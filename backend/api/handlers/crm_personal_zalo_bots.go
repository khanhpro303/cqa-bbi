package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The bot in charge of a personal Zalo group is the account of its CRM
// group's channel: only that one serves the group, the workspace's other
// accounts in it stay silent. These handlers show who is in charge and hand a
// group over to another account that is in it.

// personalZaloCRMGroupBots is what the CRM page shows about one group.
type personalZaloCRMGroupBots struct {
	Bots []personalZaloGroupBot `json:"bots"`
	// Duplicates are other CRM groups for the same real Zalo group. Each has
	// its own bot in charge, so the group gets two answers.
	Duplicates []personalZaloCRMDuplicate `json:"duplicates"`
}

type personalZaloCRMDuplicate struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ChannelID string `json:"channel_id"`
}

// ListPersonalZaloCRMGroupBots maps each CRM group on personal Zalo to the
// workspace's accounts that are in it.
func ListPersonalZaloCRMGroupBots(c *gin.Context) {
	tx, tenantID := db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c)
	groups, err := loadPersonalZaloGroups(tx, tenantID)
	var personal []string // also the channels that are off
	if err == nil {
		err = tx.Model(&models.Channel{}).Where("tenant_id = ? AND channel_type = ?", tenantID, "personal_zalo_import").Pluck("id", &personal).Error
	}
	if err != nil {
		log.Printf("[crm] list bots of personal Zalo groups: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_personal_zalo_bots"})
		return
	}
	out := map[string]personalZaloCRMGroupBots{}
	for _, group := range groups {
		active := slices.DeleteFunc(group.crm, func(crm models.CRMGroup) bool {
			return crm.ArchivedAt.Valid || !slices.Contains(personal, crm.ChannelID)
		})
		for _, crm := range active {
			view := personalZaloCRMGroupBots{Bots: group.Bots, Duplicates: []personalZaloCRMDuplicate{}}
			for _, other := range active {
				if other.ID != crm.ID {
					view.Duplicates = append(view.Duplicates, personalZaloCRMDuplicate{ID: other.ID, Name: other.Name, ChannelID: other.ChannelID})
				}
			}
			out[crm.ID] = view
		}
	}
	c.JSON(http.StatusOK, out)
}

var unfinishedCases = []string{customercases.StatusOpen, customercases.StatusInProgress}

// crmGroupBotChange is a hand-over that is possible now.
type crmGroupBotChange struct {
	group models.CRMGroup
	from  string // name of the account in charge now
	to    personalZaloGroupBot
	// archived are archived CRM groups for the same real group that already
	// have the new account's number for it.
	archived []models.CRMGroup
}

// crmGroupBotChangeRequest names the account that the person saw in charge, so
// an old page does not undo what a colleague just changed.
type crmGroupBotChangeRequest struct {
	ChannelID     string `json:"channel_id" form:"channel_id" binding:"required,max=36"`
	FromChannelID string `json:"from_channel_id" form:"from_channel_id" binding:"required,max=36"`
}

// findCRMGroupBotChange checks that the group can be handed to another account.
// In a transaction (lock) it holds what the change depends on until the end.
func findCRMGroupBotChange(tx *gorm.DB, tenantID, groupID string, req crmGroupBotChangeRequest, lock bool) (crmGroupBotChange, error) {
	channelID := req.ChannelID
	var change crmGroupBotChange
	query := tx.Where("id = ? AND tenant_id = ?", groupID, tenantID)
	if lock {
		if err := lockCRMGroupIdentity(tx, tenantID); err != nil {
			return change, err
		}
		// Both accounts, before the group: a new group list holds its account
		// while it waits for the group.
		accounts := []string{channelID, req.FromChannelID}
		slices.Sort(accounts)
		for _, id := range accounts {
			if _, err := lockPersonalZaloRosterChannel(tx, tenantID, id); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return change, err
			}
		}
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	notFound := &personalZaloLinkError{http.StatusNotFound, "personal_zalo_group_not_found", "Không tìm thấy nhóm Zalo cá nhân này trong CRM."}
	if err := query.Take(&change.group).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return change, notFound
	} else if err != nil {
		return change, err
	}
	var current models.Channel
	if err := tx.Select("id", "name", "channel_type").Where("id = ? AND tenant_id = ?", change.group.ChannelID, tenantID).
		Take(&current).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return change, err
	}
	if current.ChannelType != "personal_zalo_import" {
		return change, notFound
	}
	change.from = current.Name
	if req.FromChannelID != current.ID {
		return change, &personalZaloLinkError{http.StatusConflict, "crm_group_bot_changed",
			fmt.Sprintf("Nhóm này vừa được giao cho %q. Hãy đóng cửa sổ này và mở lại để xem thông tin mới.", current.Name)}
	}
	if channelID == current.ID {
		return change, &personalZaloLinkError{http.StatusConflict, "personal_zalo_bot_already_in_charge",
			fmt.Sprintf("%q đang phụ trách nhóm này rồi.", current.Name)}
	}

	groups, err := loadPersonalZaloGroups(tx, tenantID)
	if err != nil {
		return change, err
	}
	at := slices.IndexFunc(groups, func(group *personalZaloGroup) bool {
		return slices.ContainsFunc(group.crm, func(crm models.CRMGroup) bool { return crm.ID == groupID })
	})
	if at < 0 {
		return change, notFound
	}
	bot, found := groups[at].bot(channelID)
	if !found {
		return change, &personalZaloLinkError{http.StatusNotFound, "personal_zalo_group_not_found",
			"Tài khoản này không ở trong nhóm. Hãy thêm tài khoản vào nhóm trên Zalo trước."}
	}
	if err := refusePersonalZaloBot(bot); err != nil {
		return change, err
	}
	// Hand it only to an account that is surely in the group now.
	if bot.Status != personalZaloGroupReady {
		return change, &personalZaloLinkError{http.StatusConflict, "personal_zalo_group_unverified",
			fmt.Sprintf("Chưa đọc được danh sách nhóm gần đây của %q. Hãy kiểm tra tài khoản còn kết nối rồi thử lại.", bot.ChannelName)}
	}
	for i, group := range groups {
		for _, crm := range group.crm {
			if crm.ID == groupID {
				continue
			}
			// Another bot would stay in charge beside the new one.
			if i == at && !crm.ArchivedAt.Valid {
				return change, &personalZaloLinkError{http.StatusConflict, "crm_group_already_linked",
					fmt.Sprintf("Nhóm Zalo này còn được gắn trong nhóm CRM %q. Hãy lưu trữ một trong hai nhóm CRM trước khi đổi bot.", crm.Name)}
			}
			if crm.ZaloGroupID != bot.ZaloGroupID && (i != at || crm.ChannelID != channelID) {
				continue
			}
			if i != at {
				return change, &personalZaloLinkError{http.StatusConflict, "personal_zalo_group_number_taken",
					fmt.Sprintf("Mã nhóm này ở %q trùng với mã của nhóm CRM %q, nên chưa giao nhóm cho bot này được.", bot.ChannelName, crm.Name)}
			}
			crm.TenantID = tenantID
			change.archived = append(change.archived, crm)
		}
	}
	change.to = bot
	return change, nil
}

type crmGroupStaffMove struct {
	WhitelistID string
	Name        string
	Assigned    bool   // assigned to the group in CRM, else only seen in its chat
	NewID       string // the person's staff record that the new account knows, or ""
}

// crmGroupStaffMoves tells which of the group's staff the new account knows.
// Zalo numbers people differently for each account, so a person is known by
// the same staff record, or by another record of the same CQA user.
func crmGroupStaffMoves(tx *gorm.DB, group models.CRMGroup, channelID string) ([]crmGroupStaffMove, error) {
	var staff []struct {
		WhitelistID, Name, UserID string
		Assigned                  bool
	}
	if err := tx.Raw(`SELECT person.whitelist_id, MAX(person.name) AS name, MAX(person.user_id) AS user_id, MAX(person.assigned) AS assigned FROM (
			SELECT w.id AS whitelist_id, w.name, TRIM(w.user_id) AS user_id, 1 AS assigned
			FROM crm_group_employees e JOIN zalo_whitelist w ON w.id = e.zalo_whitelist_id AND w.status = 'active'
			WHERE e.group_id = ? AND w.tenant_id = ?
			UNION ALL
			SELECT peer.whitelist_id, peer.name, peer.user_id, 0
			FROM crm_group_zalo_members m JOIN (?) AS peer ON peer.peer_id = m.sender_id
			WHERE m.group_id = ? AND m.channel_id = ?
		) AS person GROUP BY person.whitelist_id ORDER BY name, whitelist_id`,
		group.ID, group.TenantID,
		db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: group.TenantID, ChannelID: group.ChannelID}),
		group.ID, group.ChannelID).Scan(&staff).Error; err != nil {
		return nil, err
	}
	var known []struct{ WhitelistID, UserID string }
	if err := tx.Table("(?) AS peer", db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: group.TenantID, ChannelID: channelID})).
		Select("DISTINCT peer.whitelist_id, peer.user_id").Order("peer.whitelist_id").Scan(&known).Error; err != nil {
		return nil, err
	}
	records, byUser := map[string]bool{}, map[string]string{}
	for _, peer := range known {
		records[peer.WhitelistID] = true
		if peer.UserID != "" && byUser[peer.UserID] == "" {
			byUser[peer.UserID] = peer.WhitelistID
		}
	}
	moves := make([]crmGroupStaffMove, len(staff))
	for i, person := range staff {
		moves[i] = crmGroupStaffMove{WhitelistID: person.WhitelistID, Name: person.Name, Assigned: person.Assigned}
		if records[person.WhitelistID] {
			moves[i].NewID = person.WhitelistID
		} else if person.UserID != "" {
			moves[i].NewID = byUser[person.UserID]
		}
	}
	return moves, nil
}

// moveCRMGroupToBot puts a CRM group under another account's number for the
// same real group, together with its staff and what still has to reach it.
func moveCRMGroupToBot(tx *gorm.DB, group models.CRMGroup, channelID, zaloGroupID string) error {
	moves, err := crmGroupStaffMoves(tx, group, channelID)
	if err != nil {
		return err
	}
	for _, move := range moves {
		if !move.Assigned || move.NewID == "" || move.NewID == move.WhitelistID {
			continue
		}
		removed := tx.Where("group_id = ? AND zalo_whitelist_id = ?", group.ID, move.WhitelistID).Delete(&models.CRMGroupEmployee{})
		if removed.Error != nil {
			return removed.Error
		}
		if removed.RowsAffected == 0 {
			continue // Someone just took them out of the group.
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
			Create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: move.NewID}).Error; err != nil {
			return err
		}
	}
	// The member list has the old account's numbers for people.
	if err := tx.Where("group_id = ?", group.ID).Delete(&models.CRMGroupZaloMember{}).Error; err != nil {
		return err
	}
	// Parcel notices still to come, and order notices that wait for the
	// customer's yes, name the account and its number for the group.
	address := map[string]any{"channel_id": channelID, "zalo_group_id": zaloGroupID}
	if err := tx.Model(&models.DropshipShipment{}).Where("tenant_id = ? AND crm_group_id = ?", group.TenantID, group.ID).
		UpdateColumns(address).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.CloudifyOrderConfirmation{}).
		Where("tenant_id = ? AND group_id = ? AND channel_id = ? AND delivered_at IS NOT NULL AND confirmed_at IS NULL", group.TenantID, group.ID, group.ChannelID).
		UpdateColumns(address).Error; err != nil {
		return err
	}
	return tx.Unscoped().Model(&models.CRMGroup{}).Where("id = ? AND tenant_id = ?", group.ID, group.TenantID).Updates(map[string]any{
		"channel_id": channelID, "zalo_group_id": zaloGroupID, "management_roster_at": nil,
	}).Error
}

// personalZaloGroupConfirmed tells whether the account's settings name the
// group as an internal one, which notices and work posts in it need.
func personalZaloGroupConfirmed(tx *gorm.DB, tenantID, channelID, zaloGroupID string) (bool, error) {
	var channel models.Channel
	if err := tx.Select("metadata").Where("id = ? AND tenant_id = ?", channelID, tenantID).Take(&channel).Error; err != nil {
		return false, err
	}
	var settings map[string]any
	if json.Unmarshal([]byte(channel.Metadata), &settings) != nil {
		return false, nil // No valid settings, so nothing was confirmed.
	}
	groups, err := personalzaloalerts.ConfirmedGroups(settings[personalzaloalerts.ConfirmedGroupsKey])
	return err == nil && slices.Contains(groups, zaloGroupID), nil
}

// PreviewCRMGroupBotChange tells what stops or needs a look when the group is
// handed to another bot. Codes, members, chats and orders are kept.
func PreviewCRMGroupBotChange(c *gin.Context) {
	tenantID, groupID := middleware.GetTenantID(c), c.Param("id")
	// Staff alerts reach the group through the bot in charge.
	if refuseIfAlertTarget(c, tenantID, groupID) {
		return
	}
	var req crmGroupBotChangeRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tx := db.DB.WithContext(c.Request.Context())
	change, err := findCRMGroupBotChange(tx, tenantID, groupID, req, false)
	if err != nil {
		writePersonalZaloLinkError(c, err, "failed_to_preview_bot_change")
		return
	}
	preview := struct {
		UnknownStaff []string `json:"unknown_staff"` // the new bot does not know them as staff
		Campaigns    []string `json:"campaigns"`     // send through the bot in charge now
		Jobs         []string `json:"jobs"`          // the same, for who may see them
		HiddenJobs   int      `json:"hidden_jobs"`   // how many, for everyone else
		OpenOrders   int64    `json:"open_orders"`   // unfinished carts and confirmations, cancelled
		OpenWorks    int64    `json:"open_works"`    // their reminders in the group stop
		Unconfirmed  bool     `json:"unconfirmed"`   // the new bot's settings must name it as an internal group
	}{UnknownStaff: []string{}, Campaigns: []string{}, Jobs: []string{}}

	fail := func(err error) {
		log.Printf("[crm] preview bot change of group %s: %v", groupID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_preview_bot_change"})
	}
	moves, err := crmGroupStaffMoves(tx, change.group, change.to.ChannelID)
	if err != nil {
		fail(err)
		return
	}
	for _, move := range moves {
		if move.NewID == "" {
			preview.UnknownStaff = append(preview.UnknownStaff, move.Name)
		}
	}
	var carts, actions int64
	for _, query := range []*gorm.DB{
		tx.Model(&models.Campaign{}).Where("tenant_id = ? AND channel_id = ? AND status IN ?", tenantID, change.group.ChannelID, []string{"active", "paused"}).
			Where("id IN (?) OR id IN (?)", tx.Model(&models.CampaignSegment{}).Select("campaign_id").Where("group_id = ?", groupID),
				tx.Model(&models.CampaignFollowUpDelivery{}).Select("campaign_id").Where("tenant_id = ? AND group_id = ? AND status = ?", tenantID, groupID, "pending")).
			Order("name").Pluck("name", &preview.Campaigns),
		tx.Model(&models.Job{}).Where("tenant_id = ? AND is_active = ? AND CAST(rules_config AS CHAR) LIKE ?", tenantID, true, "%"+groupID+"%").
			Order("name").Pluck("name", &preview.Jobs),
		tx.Model(&models.OrderCart{}).Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ? AND status = ?",
			tenantID, change.group.ChannelID, change.group.ZaloGroupID, "open").Count(&carts),
		tx.Model(&models.OrderAction{}).Where("tenant_id = ? AND channel_id = ? AND zalo_group_id = ? AND status = ?",
			tenantID, change.group.ChannelID, change.group.ZaloGroupID, "pending").Count(&actions),
		// A work with a reminder target of its own reminds the person privately.
		tx.Model(&models.ManagedInternalWork{}).Where("tenant_id = ? AND delivery_group_id = ? AND COALESCE(reminder_target, '') IN ('', 'null')", tenantID, groupID).
			Where("case_id IN (?)", tx.Model(&models.InternalWorkReminderSchedule{}).Select("case_id").Where("tenant_id = ? AND is_active = ?", tenantID, true)).
			Where("case_id IN (?)", tx.Model(&models.CustomerCase{}).Select("id").Where("tenant_id = ? AND status IN ?", tenantID, unfinishedCases)).
			Count(&preview.OpenWorks),
	} {
		if query.Error != nil {
			fail(query.Error)
			return
		}
	}
	if !middleware.HasTenantPermission(c, "jobs", "r") {
		preview.Jobs, preview.HiddenJobs = []string{}, len(preview.Jobs)
	}
	preview.OpenOrders = carts + actions
	confirmed, err := personalZaloGroupConfirmed(tx, tenantID, change.group.ChannelID, change.group.ZaloGroupID)
	if err == nil && confirmed {
		confirmed, err = personalZaloGroupConfirmed(tx, tenantID, change.to.ChannelID, change.to.ZaloGroupID)
		preview.Unconfirmed = !confirmed
	}
	if err != nil {
		fail(err)
		return
	}
	c.JSON(http.StatusOK, preview)
}

// ChangeCRMGroupBot hands a group to another account that is in it.
func ChangeCRMGroupBot(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req crmGroupBotChangeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		ctx, tenantID, groupID := c.Request.Context(), middleware.GetTenantID(c), c.Param("id")
		// Staff alerts reach the group through the bot in charge.
		if refuseIfAlertTarget(c, tenantID, groupID) {
			return
		}
		var change crmGroupBotChange
		err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var err error
			if change, err = findCRMGroupBotChange(tx, tenantID, groupID, req, true); err != nil {
				return err
			}
			// One account's number for a group belongs to one CRM group. An
			// archived one that has the number takes the old account's place,
			// or it would silence the new bot.
			for _, archived := range change.archived {
				if err := moveCRMGroupToBot(tx, archived, change.group.ChannelID, change.group.ZaloGroupID); err != nil {
					return err
				}
			}
			if err := moveCRMGroupToBot(tx, change.group, req.ChannelID, change.to.ZaloGroupID); err != nil {
				return err
			}
			// Unfinished complaints and work from the group's chat stay with
			// it, so the next report joins them instead of opening another.
			return tx.Model(&models.CustomerCase{}).
				Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND status IN ?",
					tenantID, change.group.ChannelID, "group", change.group.ZaloGroupID, unfinishedCases).
				UpdateColumns(map[string]any{"channel_id": req.ChannelID, "subject_id": change.to.ZaloGroupID, "zalo_group_id": change.to.ZaloGroupID}).Error
		})
		if err != nil {
			writePersonalZaloLinkError(c, err, "failed_to_change_group_bot")
			return
		}

		background := context.WithoutCancel(ctx)
		stopGroupWork(background, tenantID, change.group.ChannelID, change.group.ZaloGroupID, "group_bot_changed")
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.change_bot", "crm_group", groupID,
			fmt.Sprintf("Đổi bot phụ trách nhóm %q: %s → %s", change.group.Name, change.from, change.to.ChannelName), "", c.ClientIP())
		realtime.Publish(background, tenantID, realtime.EventCRMPersonalZaloGroupsUpdated)
		realtime.Publish(background, tenantID, realtime.EventCRMGroupMembersUpdated)
		// Until the new list is read, staff who are only in the chat are unknown.
		var groups []personalZaloCRMMemberGroup
		if err := personalZaloCRMMemberGroups(db.DB.WithContext(ctx), tenantID, []string{groupID}).Find(&groups).Error; err != nil {
			log.Printf("[crm] load members after bot change of group %s: %v", groupID, err)
		} else {
			refreshCRMManagementRosters(ctx, cfg, db.DB.WithContext(ctx), tenantID, groups)
		}
		c.JSON(http.StatusOK, gin.H{"channel_id": change.to.ChannelID, "channel_name": change.to.ChannelName})
	}
}
