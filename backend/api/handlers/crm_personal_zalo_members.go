package handlers

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

const (
	personalZaloCRMMemberBatch = 20
	personalZaloCRMMemberLimit = 1000
)

type personalZaloCRMMemberGroup struct {
	ID                           string
	ZaloGroupID                  string
	ChannelID                    string
	AccountExternalID            string
	ChannelMetadata              string
	PersonalZaloAutoReplyEnabled bool
}

type personalZaloCRMMemberSummary struct {
	GroupID    string     `json:"group_id"`
	Total      *int       `json:"total"`
	CapturedAt *time.Time `json:"captured_at,omitempty"`
	Status     string     `json:"status"`
}

type personalZaloCRMMember struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Avatar string `json:"avatar,omitempty"`
}

type personalZaloCRMMemberDetail struct {
	personalZaloCRMMemberSummary
	StaffCount      int                     `json:"staff_count"`
	CustomerCount   int                     `json:"customer_count"`
	UnverifiedCount int                     `json:"unverified_count"`
	Members         []personalZaloCRMMember `json:"members"`
}

type personalZaloGatewayMemberSnapshot struct {
	personalZaloCRMMemberSummary
	Avatar        string `json:"avatar"` // the group's own photo
	AccountAvatar string `json:"-"`
	Members       []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Avatar string `json:"avatar"`
	} `json:"members"`
}

func ListPersonalZaloCRMMemberCounts(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		ids := strings.Split(c.Query("ids"), ",")
		if len(ids) > personalZaloCRMMemberBatch {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_group_ids"})
			return
		}
		for _, id := range ids {
			parsed, err := uuid.Parse(id)
			if err != nil || parsed.String() != id {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_group_ids"})
				return
			}
		}

		ctx := c.Request.Context()
		tenantID := middleware.GetTenantID(c)
		var groups []personalZaloCRMMemberGroup
		if err := personalZaloCRMMemberGroups(db.DB.WithContext(ctx), tenantID, ids).Find(&groups).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_personal_zalo_groups"})
			return
		}
		snapshots, _ := refreshCRMManagementRosters(ctx, cfg, db.DB.WithContext(ctx), tenantID, groups)
		result := make([]personalZaloCRMMemberSummary, 0, len(groups))
		for _, group := range groups {
			result = append(result, snapshots[group.ID].personalZaloCRMMemberSummary)
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"groups": result})
	}
}

func GetPersonalZaloCRMMembers(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		tenantID := middleware.GetTenantID(c)
		var groups []personalZaloCRMMemberGroup
		if err := personalZaloCRMMemberGroups(db.DB.WithContext(ctx), tenantID, []string{c.Param("id")}).Find(&groups).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_load_personal_zalo_group"})
			return
		}
		if len(groups) == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "personal_zalo_group_not_found"})
			return
		}
		group := groups[0]
		snapshot := loadPersonalZaloCRMMemberSnapshots(ctx, cfg.PersonalZaloGatewayBaseURL, tenantID, groups, "details")[group.ID]
		detail, err := classifyPersonalZaloCRMMembers(db.DB.WithContext(ctx), models.Channel{
			ID: group.ChannelID, TenantID: tenantID, ExternalID: group.AccountExternalID,
			Metadata: group.ChannelMetadata, PersonalZaloAutoReplyEnabled: group.PersonalZaloAutoReplyEnabled,
		}, snapshot)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_member_identity_unavailable"})
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, detail)
	}
}

func personalZaloCRMMemberGroups(database *gorm.DB, tenantID string, ids []string) *gorm.DB {
	return database.Table("crm_groups AS crm_group").
		Select(`crm_group.id, crm_group.zalo_group_id, crm_group.channel_id,
			channel.external_id AS account_external_id, channel.metadata AS channel_metadata, channel.personal_zalo_auto_reply_enabled`).
		Joins("JOIN channels AS channel ON channel.id = crm_group.channel_id AND channel.tenant_id = crm_group.tenant_id").
		Where("crm_group.tenant_id = ? AND crm_group.id IN ? AND crm_group.archived_at IS NULL", tenantID, ids).
		Where("crm_group.zalo_group_id <> '' AND channel.channel_type = ? AND channel.is_active = ?", "personal_zalo_import", true)
}

func loadPersonalZaloCRMMemberSnapshots(ctx context.Context, baseURL, tenantID string, groups []personalZaloCRMMemberGroup, mode string) map[string]personalZaloGatewayMemberSnapshot {
	result := make(map[string]personalZaloGatewayMemberSnapshot, len(groups))
	byChannel := make(map[string][]personalZaloCRMMemberGroup)
	for _, group := range groups {
		result[group.ID] = personalZaloGatewayMemberSnapshot{personalZaloCRMMemberSummary: personalZaloCRMMemberSummary{
			GroupID: group.ID, Status: "unavailable",
		}}
		if personalZaloUIDPattern.MatchString(group.AccountExternalID) && personalZaloUIDPattern.MatchString(group.ZaloGroupID) {
			byChannel[group.ChannelID] = append(byChannel[group.ChannelID], group)
		}
	}
	if baseURL == "" || len(byChannel) == 0 {
		return result
	}

	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, baseURL)
	if err != nil {
		return result
	}
	type channelResponse struct {
		requested     map[string][]string
		snapshots     []personalZaloGatewayMemberSnapshot
		accountAvatar string
	}
	replies := make(chan channelResponse, len(byChannel))
	var parallel errgroup.Group
	parallel.SetLimit(4)
	for channelID, channelGroups := range byChannel {
		account := findPersonalZaloGatewayAccount(accounts, tenantID, channelID)
		externalID := channelGroups[0].AccountExternalID
		if account == nil || account.ID == "" || account.AccountExternalID != externalID || account.ZaloUID != externalID {
			continue
		}
		parallel.Go(func() error {
			ids := make([]string, 0, len(channelGroups))
			requested := make(map[string][]string, len(channelGroups))
			for _, group := range channelGroups {
				if _, exists := requested[group.ZaloGroupID]; !exists {
					ids = append(ids, group.ZaloGroupID)
				}
				requested[group.ZaloGroupID] = append(requested[group.ZaloGroupID], group.ID)
			}
			params := url.Values{"ids": {strings.Join(ids, ",")}}
			if mode != "" {
				params.Set(mode, "1")
			}
			path := "/api/v1/accounts/" + url.PathEscape(account.ID) + "/group-memberships?" + params.Encode()
			var response struct {
				AccountExternalID string                              `json:"account_external_id"`
				Groups            []personalZaloGatewayMemberSnapshot `json:"groups"`
			}
			err := personalZaloGatewayJSONContext(ctx, baseURL, http.MethodGet, path, nil, &response)
			if err == nil && response.AccountExternalID == externalID {
				replies <- channelResponse{requested: requested, snapshots: response.Groups, accountAvatar: account.AvatarURL}
			}
			return nil
		})
	}
	_ = parallel.Wait()
	close(replies)
	for response := range replies {
		for _, snapshot := range response.snapshots {
			for _, groupID := range response.requested[snapshot.GroupID] {
				bound := snapshot
				bound.GroupID = groupID
				bound.AccountAvatar = response.accountAvatar
				result[groupID] = normalizePersonalZaloCRMMemberSnapshot(bound)
			}
		}
	}
	return result
}

func normalizePersonalZaloCRMMemberSnapshot(snapshot personalZaloGatewayMemberSnapshot) personalZaloGatewayMemberSnapshot {
	switch snapshot.Status {
	case "ready", "partial", "stale":
		if snapshot.Total != nil && *snapshot.Total >= 0 && snapshot.CapturedAt != nil &&
			len(snapshot.Members) <= personalZaloCRMMemberLimit {
			if snapshot.Status == "stale" {
				snapshot.Members = nil
			}
			return snapshot
		}
	}
	return personalZaloGatewayMemberSnapshot{personalZaloCRMMemberSummary: personalZaloCRMMemberSummary{
		GroupID: snapshot.GroupID, Status: "unavailable",
	}}
}

func classifyPersonalZaloCRMMembers(database *gorm.DB, channel models.Channel, snapshot personalZaloGatewayMemberSnapshot) (personalZaloCRMMemberDetail, error) {
	detail := personalZaloCRMMemberDetail{
		personalZaloCRMMemberSummary: snapshot.personalZaloCRMMemberSummary,
		Members:                      make([]personalZaloCRMMember, 0, len(snapshot.Members)),
	}
	if snapshot.Status != "ready" && snapshot.Status != "partial" {
		return detail, nil
	}
	ids := make([]string, 0, len(snapshot.Members))
	profileAvatars := make(map[string]string, len(snapshot.Members))
	for _, member := range snapshot.Members {
		if _, seen := profileAvatars[member.ID]; !seen && personalZaloUIDPattern.MatchString(member.ID) {
			profileAvatars[member.ID] = member.Avatar
			ids = append(ids, member.ID)
			detail.Members = append(detail.Members, personalZaloCRMMember{
				ID: member.ID, Name: member.Name, Role: "unverified",
			})
		}
	}
	if len(ids) > *detail.Total {
		detail.Status = "partial"
		detail.Members = detail.Members[:0]
		return detail, nil
	}
	if len(ids) != *detail.Total {
		detail.Status = "partial"
	}
	if len(ids) == 0 {
		return detail, nil
	}

	identities, err := loadPersonalZaloCRMMemberIdentities(database, channel, ids)
	if err != nil {
		return detail, err
	}
	bot, configErr := decodePersonalZaloInternbotConfig(channel.Metadata)
	botEnabled := configErr == nil &&
		((bot.Mode == personalZaloChatbotMode && channel.PersonalZaloAutoReplyEnabled) ||
			(bot.Mode == personalZaloInternbotMode && bot.Enabled))
	for i := range detail.Members {
		member := &detail.Members[i]
		identity, ok := identities[member.ID]
		if ok {
			member.Role = identity.Role
			if identity.Name != "" {
				member.Name = identity.Name
			}
		}
		// The gateway already verified the bound Zalo account. Count it in
		// the CRM display only when the roster actually contains that UID.
		if botEnabled && member.ID == channel.ExternalID {
			member.Role = personalZaloStaffIdentity
		}
		member.Avatar = personalZaloMemberAvatar(profileAvatars[member.ID])
		switch member.Role {
		case personalZaloStaffIdentity:
			detail.StaffCount++
			if member.Avatar == "" {
				member.Avatar = personalZaloMemberAvatar(identity.Avatar)
			}
			if member.Avatar == "" && member.ID == channel.ExternalID {
				member.Avatar = personalZaloMemberAvatar(snapshot.AccountAvatar)
			}
		case personalZaloCustomerIdentity:
			detail.CustomerCount++
		case models.PersonalZaloSiblingIdentity:
			// Another account of ours: neither staff nor a customer.
		default:
			detail.UnverifiedCount++
		}
	}
	return detail, nil
}

func personalZaloMemberAvatar(candidates ...string) string {
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if len(candidate) > 2048 {
			continue
		}
		parsed, err := url.Parse(candidate)
		if err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil {
			return candidate
		}
	}
	return ""
}

func loadPersonalZaloCRMMemberIdentities(database *gorm.DB, channel models.Channel, ids []string) (map[string]personalZaloCRMMember, error) {
	// Personal Zalo IDs are compared within the connected account. An OA UID
	// becomes usable here through a verified link to an active whitelist record.
	var localStaff []personalZaloCRMMember
	if err := database.Model(&models.ZaloWhitelist{}).
		Select("zalo_user_id AS id, name, avatar").
		Where("tenant_id = ? AND channel_id = ? AND status = ? AND zalo_user_id IN ?", channel.TenantID, channel.ID, "active", ids).
		Scan(&localStaff).Error; err != nil {
		return nil, err
	}
	var linked []personalZaloCRMMember
	staff := personalZaloStaffOptions(database, channel).Select("zalo_whitelist.id, zalo_whitelist.name, zalo_whitelist.avatar")
	customers := personalZaloCustomerOptions(database, channel.TenantID).Select("id, name")
	if err := personalZaloIdentityLinks(database, channel).
		Select("sender_id AS id, kind AS role, COALESCE(staff.name, customer.name) AS name, COALESCE(staff.avatar, '') AS avatar").
		Joins("LEFT JOIN (?) AS staff ON kind = ? AND staff.id = target_id", staff, personalZaloStaffIdentity).
		Joins("LEFT JOIN (?) AS customer ON kind = ? AND customer.id = target_id", customers, personalZaloCustomerIdentity).
		Where("verified_at IS NOT NULL AND sender_id IN ? AND (staff.id IS NOT NULL OR customer.id IS NOT NULL)", ids).
		Order("CASE WHEN kind = 'customer' THEN 0 ELSE 1 END").
		Scan(&linked).Error; err != nil {
		return nil, err
	}
	var siblings []personalZaloCRMMember
	if err := personalZaloIdentityLinks(database, channel).
		Select("sender_id AS id, kind AS role, account.account_name AS name").
		Joins("JOIN (?) AS account ON account.account_id = target_id",
			db.PersonalZaloBotChannels(database, channel.TenantID).Select("id AS account_id, name AS account_name")).
		Where("kind = ? AND sender_id IN ?", models.PersonalZaloSiblingIdentity, ids).
		Scan(&siblings).Error; err != nil {
		return nil, err
	}
	ownZalos, err := loadOwnZaloMembers(database, channel, ids)
	if err != nil {
		return nil, err
	}
	// As the bot takes them (db.ZaloStaffPeers): a staff link over the owner of
	// the Zalo, and either over a customer.
	identities := make(map[string]personalZaloCRMMember, len(siblings)+len(linked)+len(localStaff))
	for _, row := range append(siblings, linked...) {
		identities[row.ID] = row
	}
	for _, row := range ownZalos {
		if identities[row.ID].Role != personalZaloStaffIdentity {
			identities[row.ID] = row
		}
	}
	for _, row := range localStaff {
		row.Role = personalZaloStaffIdentity
		identities[row.ID] = row
	}
	return identities, nil
}

// loadOwnZaloMembers are the staff among ids who are in the chat with a Zalo of
// their own that is another channel of the workspace. Their staff record names
// them; someone without one goes by the name of their CQA account.
func loadOwnZaloMembers(database *gorm.DB, channel models.Channel, ids []string) ([]personalZaloCRMMember, error) {
	owners, err := db.StaffZaloSenders(database, channel, ids...)
	if err != nil || len(owners) == 0 {
		return nil, err
	}
	var records, users []personalZaloCRMMember
	if err := database.Table("(?) AS peer", db.ZaloStaffPeers(database, db.ZaloStaffScope{TenantID: channel.TenantID, ChannelID: channel.ID, OwnZalo: true})).
		Select("peer.peer_id AS id, record.name, record.avatar").Joins("JOIN zalo_whitelist AS record ON record.id = peer.whitelist_id").
		Where("peer.link_account = ? AND peer.peer_id IN ?", channel.ExternalID, slices.Collect(maps.Keys(owners))).
		Scan(&records).Error; err != nil {
		return nil, err
	}
	if err := database.Model(&models.User{}).Select("id, name").Where("id IN ?", slices.Collect(maps.Values(owners))).
		Scan(&users).Error; err != nil {
		return nil, err
	}
	var members []personalZaloCRMMember
	for sender, owner := range owners {
		if owner == "" {
			continue
		}
		member := personalZaloCRMMember{}
		if i := slices.IndexFunc(users, func(u personalZaloCRMMember) bool { return u.ID == owner }); i >= 0 {
			member = users[i]
		}
		if i := slices.IndexFunc(records, func(r personalZaloCRMMember) bool { return r.ID == sender }); i >= 0 {
			member = records[i]
		}
		member.ID, member.Role = sender, personalZaloStaffIdentity
		members = append(members, member)
	}
	return members, nil
}
