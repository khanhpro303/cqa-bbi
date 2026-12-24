package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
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
	groups, err := loadPersonalZaloGroups(db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c))
	if err != nil {
		log.Printf("[crm] list bots of personal Zalo groups: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_personal_zalo_bots"})
		return
	}
	out := map[string]personalZaloCRMGroupBots{}
	for _, group := range groups {
		if len(group.Bots) == 0 {
			continue
		}
		active := slices.DeleteFunc(group.crm, func(crm models.CRMGroup) bool { return crm.ArchivedAt.Valid })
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

// crmGroupBotChange is a hand-over that is possible now.
type crmGroupBotChange struct {
	group models.CRMGroup
	from  string // name of the account in charge now
	to    personalZaloGroupBot
}

// findCRMGroupBotChange checks that the group can be handed to channelID. In a
// transaction (lock) it holds what the change depends on until the end.
func findCRMGroupBotChange(tx *gorm.DB, tenantID, groupID, channelID string, lock bool) (crmGroupBotChange, error) {
	var change crmGroupBotChange
	query := tx.Where("id = ? AND tenant_id = ?", groupID, tenantID)
	if lock {
		if err := lockCRMGroupIdentity(tx, tenantID); err != nil {
			return change, err
		}
		if _, err := lockPersonalZaloRosterChannel(tx, tenantID, channelID); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return change, err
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
	for _, crm := range groups[at].crm {
		if crm.ID != groupID && crm.ChannelID == channelID && !crm.ArchivedAt.Valid {
			return change, &personalZaloLinkError{http.StatusConflict, "crm_group_already_linked",
				fmt.Sprintf("%q đang phụ trách nhóm Zalo này trong nhóm CRM %q. Hãy lưu trữ một trong hai nhóm CRM.", bot.ChannelName, crm.Name)}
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

// PreviewCRMGroupBotChange tells what stops or needs a look when the group is
// handed to another bot. Codes, members, chats and orders are kept.
func PreviewCRMGroupBotChange(c *gin.Context) {
	tenantID, groupID := middleware.GetTenantID(c), c.Param("id")
	tx := db.DB.WithContext(c.Request.Context())
	change, err := findCRMGroupBotChange(tx, tenantID, groupID, c.Query("channel_id"), false)
	if err != nil {
		writePersonalZaloLinkError(c, err, "failed_to_preview_bot_change")
		return
	}
	preview := struct {
		UnknownStaff []string `json:"unknown_staff"` // the new bot takes them for customers
		Campaigns    []string `json:"campaigns"`     // send through the bot in charge now
		Jobs         []string `json:"jobs"`          // the same
		OpenOrders   int64    `json:"open_orders"`   // unfinished carts and confirmations, cancelled
		OpenWorks    int64    `json:"open_works"`    // their reminders in the group stop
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
			Where("id IN (?)", tx.Model(&models.CampaignSegment{}).Select("campaign_id").Where("group_id = ?", groupID)).
			Order("name").Pluck("name", &preview.Campaigns),
		tx.Model(&models.Job{}).Where("tenant_id = ? AND is_active = ? AND CAST(rules_config AS CHAR) LIKE ?", tenantID, true, "%"+groupID+"%").
			Order("name").Pluck("name", &preview.Jobs),
		tx.Model(&models.OrderCart{}).Where("tenant_id = ? AND zalo_group_id = ? AND status = ?", tenantID, change.group.ZaloGroupID, "open").Count(&carts),
		tx.Model(&models.OrderAction{}).Where("tenant_id = ? AND zalo_group_id = ? AND status = ?", tenantID, change.group.ZaloGroupID, "pending").Count(&actions),
		tx.Model(&models.ManagedInternalWork{}).Where("tenant_id = ? AND delivery_group_id = ?", tenantID, groupID).
			Where("case_id IN (?)", tx.Model(&models.CustomerCase{}).Select("id").Where("tenant_id = ? AND status IN ?", tenantID, []string{"open", "in_progress"})).
			Count(&preview.OpenWorks),
	} {
		if query.Error != nil {
			fail(query.Error)
			return
		}
	}
	preview.OpenOrders = carts + actions
	c.JSON(http.StatusOK, preview)
}

// ChangeCRMGroupBot hands a group to another account that is in it.
func ChangeCRMGroupBot(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			ChannelID string `json:"channel_id" binding:"required,max=36"`
		}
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
			if change, err = findCRMGroupBotChange(tx, tenantID, groupID, req.ChannelID, true); err != nil {
				return err
			}
			moves, err := crmGroupStaffMoves(tx, change.group, req.ChannelID)
			if err != nil {
				return err
			}
			for _, move := range moves {
				if !move.Assigned || move.NewID == "" || move.NewID == move.WhitelistID {
					continue
				}
				if err := tx.Where("group_id = ? AND zalo_whitelist_id = ?", groupID, move.WhitelistID).Delete(&models.CRMGroupEmployee{}).Error; err != nil {
					return err
				}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).
					Create(&models.CRMGroupEmployee{GroupID: groupID, ZaloWhitelistID: move.NewID}).Error; err != nil {
					return err
				}
			}
			// The member list has the old account's numbers for people.
			if err := tx.Where("group_id = ?", groupID).Delete(&models.CRMGroupZaloMember{}).Error; err != nil {
				return err
			}
			return tx.Model(&models.CRMGroup{}).Where("id = ? AND tenant_id = ?", groupID, tenantID).Updates(map[string]any{
				"channel_id": req.ChannelID, "zalo_group_id": change.to.ZaloGroupID, "management_roster_at": nil,
			}).Error
		})
		if err != nil {
			writePersonalZaloLinkError(c, err, "failed_to_change_group_bot")
			return
		}

		background := context.WithoutCancel(ctx)
		stopGroupWork(background, tenantID, change.group.ZaloGroupID, "group_bot_changed")
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.change_bot", "crm_group", groupID,
			fmt.Sprintf("Đổi bot phụ trách nhóm %q: %s → %s", change.group.Name, change.from, change.to.ChannelName), "", c.ClientIP())
		realtime.Publish(background, tenantID, realtime.EventCRMPersonalZaloGroupsUpdated)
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
