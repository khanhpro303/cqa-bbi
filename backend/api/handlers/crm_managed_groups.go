package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// crmZaloProfileBatch is how many IDs the gateway accepts in one request.
const crmZaloProfileBatch = 100

func SetCRMGroupManagement(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			GroupIDs        []string `json:"group_ids"`
			NeedsManagement *bool    `json:"needs_management"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
		if c.ShouldBindJSON(&req) != nil || req.NeedsManagement == nil || !validCRMManagementGroupIDs(req.GroupIDs) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		slices.Sort(req.GroupIDs)
		groupIDs := slices.Compact(req.GroupIDs)
		ctx := c.Request.Context()
		tenantID := middleware.GetTenantID(c)
		database := db.DB.WithContext(ctx)
		err := database.Transaction(func(tx *gorm.DB) error {
			var matched []string
			if err := tx.Model(&models.CRMGroup{}).Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("tenant_id = ? AND id IN ?", tenantID, groupIDs).Order("id").Pluck("id", &matched).Error; err != nil {
				return err
			}
			if len(matched) != len(groupIDs) {
				return gorm.ErrRecordNotFound
			}
			return tx.Model(&models.CRMGroup{}).Where("tenant_id = ? AND id IN ?", tenantID, groupIDs).
				Update("needs_management", *req.NeedsManagement).Error
		})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "crm_group_not_found"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_update_group_management"})
			return
		}
		// Saving the designation is independent of Zalo list availability.
		// Count reads retry synchronization even if there were no customers yet.
		pendingRoster := 0
		if *req.NeedsManagement {
			var syncs errgroup.Group
			personalPending, oaPending := 0, 0
			syncs.Go(func() error {
				var groups []personalZaloCRMMemberGroup
				if err := personalZaloCRMMemberGroups(database, tenantID, groupIDs).Find(&groups).Error; err != nil {
					return err
				}
				_, personalPending = refreshCRMManagementRosters(ctx, cfg, database, tenantID, groups)
				return nil
			})
			syncs.Go(func() error {
				var err error
				oaPending, err = refreshCRMManagementOARosters(ctx, cfg, database, tenantID, groupIDs)
				return err
			})
			if err := syncs.Wait(); err != nil {
				log.Printf("[crm-management] load group rosters: %v", err)
				pendingRoster = len(groupIDs)
			} else {
				pendingRoster = personalPending + oaPending
			}
		}
		c.JSON(http.StatusOK, gin.H{"updated": len(groupIDs), "pending_roster": pendingRoster})
	}
}

func validCRMManagementGroupIDs(ids []string) bool {
	if len(ids) == 0 || len(ids) > personalZaloCRMMemberBatch {
		return false
	}
	for _, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != id {
			return false
		}
	}
	return true
}

func RefreshCRMGroupManagement(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			GroupIDs []string `json:"group_ids"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
		if c.ShouldBindJSON(&req) != nil || !validCRMManagementGroupIDs(req.GroupIDs) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		ctx := c.Request.Context()
		pending, err := refreshCRMManagementOARosters(ctx, cfg, db.DB.WithContext(ctx), middleware.GetTenantID(c), req.GroupIDs)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed_to_load_group_members"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"pending_roster": pending})
	}
}

func refreshCRMManagementOARosters(ctx context.Context, cfg *config.Config, database *gorm.DB, tenantID string, ids []string) (int, error) {
	var groups []models.CRMGroup
	if err := database.
		Joins("JOIN channels ON channels.id = crm_groups.channel_id AND channels.tenant_id = crm_groups.tenant_id").
		Where("crm_groups.tenant_id = ? AND crm_groups.id IN ? AND crm_groups.zalo_group_id <> '' AND channels.channel_type = ? AND channels.is_active = ?",
			tenantID, ids, "zalo_oa", true).
		Preload("Channel", "tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).
		Find(&groups).Error; err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	pending := make(chan bool, len(groups))
	var syncs errgroup.Group
	syncs.SetLimit(3)
	for _, group := range groups {
		syncs.Go(func() error {
			complete, err := refreshCRMManagementOARoster(ctx, cfg, database, tenantID, group)
			if err != nil {
				log.Printf("[crm-management] refresh Zalo OA roster: %v", err)
			}
			pending <- !complete || err != nil
			return nil
		})
	}
	_ = syncs.Wait()
	close(pending)
	count := 0
	for incomplete := range pending {
		if incomplete {
			count++
		}
	}
	return count, nil
}

func refreshCRMManagementOARoster(ctx context.Context, cfg *config.Config, database *gorm.DB, tenantID string, group models.CRMGroup) (bool, error) {
	if group.Channel == nil || group.Channel.ExternalID == "" {
		return false, nil
	}
	secret, err := pkg.Decrypt(group.Channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return false, errors.New("Zalo OA credentials unavailable")
	}
	var credentials channels.ZaloOACredentials
	if err := json.Unmarshal(secret, &credentials); err != nil {
		return false, errors.New("invalid Zalo OA credentials")
	}
	adapter := zalotoken.NewAdapter(group.Channel.ID, credentials, cfg.EncryptionKey)
	capturedAt := time.Now().UTC()
	members := make([]models.CRMGroupZaloMember, 0)
	seen := make(map[string]bool)
	const pageSize = 50
	for offset := 0; offset < personalZaloCRMMemberLimit; offset += pageSize {
		page, err := adapter.GetGMFGroupMembers(ctx, group.ZaloGroupID, offset, pageSize)
		if err != nil || page == nil {
			return false, errors.New("could not read Zalo OA group members")
		}
		for _, member := range page {
			id := strings.TrimSpace(member.UserID)
			if member.OAID != "" || !personalZaloUIDPattern.MatchString(id) || seen[id] {
				continue
			}
			seen[id] = true
			members = append(members, models.CRMGroupZaloMember{
				SenderID: id, Name: crmManagedRosterName(member.Name), Avatar: personalZaloMemberAvatar(member.Avatar),
			})
		}
		if len(page) < pageSize {
			err := db.SaveCRMGroupZaloMembers(database.WithContext(ctx), tenantID, group.ID, group.ZaloGroupID,
				group.Channel.ID, group.Channel.ExternalID, capturedAt, true, members)
			return err == nil, err
		}
	}
	return false, nil
}

func ListCRMManagedUnverifiedCustomers(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		tenantID := middleware.GetTenantID(c)
		database := db.DB.WithContext(ctx)
		customers, err := db.ListManagedUnverifiedCustomers(database, tenantID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_customers"})
			return
		}
		loadCRMUnverifiedProfiles(ctx, cfg.PersonalZaloGatewayBaseURL, database, tenantID, customers)
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"customers": customers})
	}
}

// loadCRMUnverifiedProfiles fills in the Zalo name and photo of people seen by a
// personal Zalo account, whose member lists carry bare IDs. The gateway keeps
// recent answers. Without it the list shows what was stored before.
func loadCRMUnverifiedProfiles(ctx context.Context, baseURL string, database *gorm.DB, tenantID string, customers []db.ManagedUnverifiedCustomer) {
	byChannel := make(map[string][]*db.ManagedUnverifiedCustomer)
	for i := range customers {
		if customer := &customers[i]; customer.ChannelType == "personal_zalo_import" && personalZaloUIDPattern.MatchString(customer.ZaloUserID) {
			byChannel[customer.ChannelID] = append(byChannel[customer.ChannelID], customer)
		}
	}
	if baseURL == "" || len(byChannel) == 0 {
		return
	}
	gatewayCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	accounts, err := listPersonalZaloGatewayAccountsContext(gatewayCtx, baseURL)
	if err != nil {
		log.Printf("[crm-management] list Zalo accounts for member profiles: %v", personalZaloGatewayErrorCause(err))
		return
	}
	var reads errgroup.Group
	reads.SetLimit(4)
	for channelID, people := range byChannel {
		account := findPersonalZaloGatewayAccount(accounts, tenantID, channelID)
		externalID := people[0].AccountExternalID
		if account == nil || account.ID == "" || account.ZaloUID != externalID {
			continue
		}
		for batch := range slices.Chunk(people, crmZaloProfileBatch) {
			reads.Go(func() error {
				ids := make([]string, len(batch))
				for i, person := range batch {
					ids[i] = person.ZaloUserID
				}
				profiles, err := readPersonalZaloProfiles(gatewayCtx, baseURL, account.ID, externalID, ids)
				if err != nil {
					log.Printf("[crm-management] read member profiles of channel %s: %v", channelID, personalZaloGatewayErrorCause(err))
					return nil
				}
				for _, profile := range profiles {
					index := slices.Index(ids, profile.ID)
					if index < 0 {
						continue
					}
					person := batch[index]
					name, avatar := crmManagedRosterName(profile.Name), personalZaloMemberAvatar(profile.Avatar)
					if name == "" {
						name = person.Name
					}
					if avatar == "" {
						avatar = person.Avatar
					}
					if name == person.Name && avatar == person.Avatar {
						continue
					}
					person.Name, person.Avatar = name, avatar
					if err := db.SaveCRMZaloMemberProfile(database, channelID, externalID, profile.ID, name, avatar); err != nil {
						log.Printf("[crm-management] save member profile: %v", err)
					}
				}
				return nil
			})
		}
	}
	_ = reads.Wait()
}

type personalZaloProfile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

// readPersonalZaloProfiles asks the gateway for the Zalo name and photo of at
// most crmZaloProfileBatch people. An answer for another account is dropped.
func readPersonalZaloProfiles(ctx context.Context, baseURL, accountID, externalID string, ids []string) ([]personalZaloProfile, error) {
	var response struct {
		AccountExternalID string                `json:"account_external_id"`
		Profiles          []personalZaloProfile `json:"profiles"`
	}
	path := "/api/v1/accounts/" + url.PathEscape(accountID) + "/profiles?" + url.Values{"ids": {strings.Join(ids, ",")}}.Encode()
	if err := personalZaloGatewayJSONContext(ctx, baseURL, http.MethodGet, path, nil, &response); err != nil {
		return nil, err
	}
	if response.AccountExternalID != externalID {
		return nil, nil
	}
	return response.Profiles, nil
}

func refreshCRMManagementRosters(ctx context.Context, cfg *config.Config, database *gorm.DB, tenantID string, groups []personalZaloCRMMemberGroup) (map[string]personalZaloGatewayMemberSnapshot, int) {
	snapshots := loadPersonalZaloCRMMemberSnapshots(ctx, cfg.PersonalZaloGatewayBaseURL, tenantID, groups, "members")
	pending := 0
	for _, group := range groups {
		snapshot := snapshots[group.ID]
		if snapshot.CapturedAt == nil || snapshot.Total == nil ||
			(snapshot.Status != "ready" && snapshot.Status != "partial") {
			pending++
			continue
		}
		members := make([]models.CRMGroupZaloMember, 0, len(snapshot.Members))
		seen := make(map[string]bool, len(snapshot.Members))
		for _, member := range snapshot.Members {
			if !personalZaloUIDPattern.MatchString(member.ID) || seen[member.ID] {
				continue
			}
			seen[member.ID] = true
			if member.ID != group.AccountExternalID {
				members = append(members, models.CRMGroupZaloMember{SenderID: member.ID, Name: crmManagedRosterName(member.Name)})
			}
		}
		if len(seen) > *snapshot.Total {
			pending++
			continue
		}
		complete := snapshot.Status == "ready" && len(seen) == *snapshot.Total
		if !complete && len(seen) == 0 {
			pending++
			continue
		}
		err := db.SaveCRMGroupZaloMembers(database, tenantID, group.ID, group.ZaloGroupID, group.ChannelID, group.AccountExternalID,
			*snapshot.CapturedAt, complete, members)
		if err != nil {
			log.Printf("[crm-management] refresh group roster: %v", err)
		}
		if !complete || err != nil {
			pending++
		}
	}
	return snapshots, pending
}

func crmManagedRosterName(value string) string {
	name := strings.TrimSpace(value)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 {
		return ""
	}
	return name
}
