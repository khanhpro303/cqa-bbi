package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// crmGroupOwnerView is one owner with the ways CQA can reach them 1:1.
type crmGroupOwnerView struct {
	crmowners.Owner
	PrivateOnly bool     `json:"private_only"`
	Reach       []string `json:"reach"`
}

type crmGroupOwnerCandidate struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	CustomerCode string `json:"customer_code,omitempty"`
	PrivateOnly  bool   `json:"private_only"`
}

// GetCRMGroupOwners lists the owners of a CRM group, how each one can be
// reached, and whether the order notices that use them are switched on.
func GetCRMGroupOwners(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	var group models.CRMGroup
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).Take(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	writeCRMGroupOwners(c, group, true)
}

func freshCRMGroupOwnerRoster(group models.CRMGroup) bool {
	return group.ManagementRosterAt != nil && time.Since(*group.ManagementRosterAt) <= db.CRMGroupOwnerRosterMaxAge
}

func refreshCRMGroupOwnerRoster(ctx context.Context, cfg *config.Config, database *gorm.DB, group models.CRMGroup, channel models.Channel) bool {
	if freshCRMGroupOwnerRoster(group) {
		return true
	}
	if cfg == nil || !channel.IsActive || channel.ExternalID == "" || group.ZaloGroupID == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	database = database.WithContext(ctx)
	switch channel.ChannelType {
	case "zalo_oa":
		if _, err := oaAdapterFor(cfg, channel, channel.ExternalID); err != nil {
			return false
		}
		group.Channel = &channel
		complete, err := refreshCRMManagementOARoster(ctx, cfg, database, group.TenantID, group)
		if err != nil || !complete {
			return false
		}
	case "personal_zalo_import":
		refreshCRMManagementRosters(ctx, cfg, database, group.TenantID, []personalZaloCRMMemberGroup{{
			ID: group.ID, ChannelID: channel.ID, ZaloGroupID: group.ZaloGroupID, AccountExternalID: channel.ExternalID,
		}})
	default:
		return false
	}
	if err := database.Select("management_roster_at").Take(&group, "id = ? AND tenant_id = ?", group.ID, group.TenantID).Error; err != nil {
		return false
	}
	return freshCRMGroupOwnerRoster(group)
}

func writeCRMGroupOwners(c *gin.Context, group models.CRMGroup, refresh bool) {
	ctx, tenantID := c.Request.Context(), group.TenantID
	database := db.DB.WithContext(ctx)
	byGroup, err := crmowners.ByGroup(ctx, db.DB, tenantID, []string{group.ID})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_owners"})
		return
	}
	candidates := make([]crmGroupOwnerCandidate, 0)
	if err := database.Model(&models.ZaloCustomer{}).Select("id, name, customer_code").
		Where("tenant_id = ? AND status = ?", tenantID, crmowners.Approved).Order("name, id").Find(&candidates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_owner_candidates"})
		return
	}
	var members []db.CRMGroupOwnerRosterMember
	var channel models.Channel
	status := gin.H{}
	if group.ChannelID != "" && group.ZaloGroupID != "" {
		database.Take(&channel, "id = ? AND tenant_id = ?", group.ChannelID, tenantID)
		fresh := freshCRMGroupOwnerRoster(group)
		if refresh && !fresh {
			cfg, _ := config.Load()
			fresh = refreshCRMGroupOwnerRoster(ctx, cfg, database, group, channel)
		}
		status["guest_roster_unavailable"] = !fresh
		if fresh {
			members, err = db.CRMGroupOwnerRoster(database, tenantID, group.ID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_owner_candidates"})
				return
			}
		}
	}
	listedGuests := make(map[string]bool, len(members))
	for _, member := range members {
		guest := member.Guest
		if member.Approved || !personalZaloUIDPattern.MatchString(guest.SenderID) {
			continue
		}
		id := crmowners.GuestID(guest)
		listedGuests[id] = true
		candidates = append(candidates, crmGroupOwnerCandidate{ID: id, Name: firstNonEmpty(guest.Name, guest.SenderID), PrivateOnly: true})
	}
	owners := make([]crmGroupOwnerView, 0, len(byGroup[group.ID]))
	for _, owner := range byGroup[group.ID] {
		view := crmGroupOwnerView{Owner: owner, PrivateOnly: owner.Guest.SenderID != "", Reach: []string{}}
		if view.PrivateOnly {
			view.Name = firstNonEmpty(owner.Name, owner.Guest.SenderID)
			if !listedGuests[owner.CustomerID] {
				candidates = append(candidates, crmGroupOwnerCandidate{ID: owner.CustomerID, Name: view.Name, PrivateOnly: true})
			}
			if ownerGuestChannelAvailable(channel, owner.Guest) && crmowners.GuestInRoster(owner.Guest, members) {
				if channel.ChannelType == "zalo_oa" {
					view.Reach = append(view.Reach, "Zalo OA")
				} else {
					view.Reach = append(view.Reach, "Zalo cá nhân: "+channel.Name)
				}
			}
		} else {
			view.Reach = ownerReach(ctx, database, tenantID, owner)
		}
		owners = append(owners, view)
	}
	var preview map[string]string
	if settings, err := cloudifyorders.LoadSettings(database, tenantID); err == nil {
		previewCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		preview, err = cloudifyorders.PreviewOwnerNotices(previewCtx, settings, group.Name, time.Now())
		cancel()
		status["preview_unavailable"] = err != nil
		status["watch_enabled"] = settings.WatchEnabled
		status["owner_notify_enabled"] = settings.OwnerNotifyEnabled
		status["updated_notices"] = settings.Notifies(cloudifyorders.KindUpdated)
		status["payment_qr"] = !settings.PaymentAccount.IsEmpty()
	} else {
		status["preview_unavailable"] = true
	}
	c.JSON(http.StatusOK, gin.H{
		"owners": owners, "candidates": candidates,
		"max": crmowners.MaxOwnersPerGroup, "preview": preview, "status": status,
	})
}

// SetCRMGroupOwners replaces the approved customers and private-only guests.
func SetCRMGroupOwners(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	var req struct {
		CustomerIDs []string `json:"customer_ids"`
		GuestIDs    []string `json:"guest_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.CustomerIDs == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "customer_ids is required"})
		return
	}
	var group models.CRMGroup
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).Take(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	err := crmowners.SetRecipients(ctx, db.DB, tenantID, group.ID, req.CustomerIDs, req.GuestIDs, middleware.GetUserID(c))
	switch {
	case errors.Is(err, crmowners.ErrTooMany):
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Mỗi nhóm có tối đa %d chủ nhóm.", crmowners.MaxOwnersPerGroup)})
		return
	case errors.Is(err, crmowners.ErrNotVerified):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Chủ nhóm phải là khách hàng đã xác thực."})
		return
	case errors.Is(err, crmowners.ErrGuestUnavailable):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Không tìm thấy người nhận riêng trong danh sách thành viên Zalo của nhóm."})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_save_owners"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.owners", "crm_group", group.ID,
		fmt.Sprintf("Đặt %d chủ nhóm cho nhóm %s", len(req.CustomerIDs)+len(req.GuestIDs), group.Name), "", c.ClientIP())
	writeCRMGroupOwners(c, group, false)
}

// ownerReach names the 1:1 routes that can carry the owner's private notice:
// the OA (they follow it) and each personal Zalo Chatbot account they
// verified on.
func ownerReach(ctx context.Context, database *gorm.DB, tenantID string, owner crmowners.Owner) []string {
	reach := []string{}
	if strings.TrimSpace(owner.ZaloUserID) != "" {
		reach = append(reach, "Zalo OA")
	}
	var channelIDs []string
	database.WithContext(ctx).Model(&models.PersonalZaloIdentityLink{}).
		Where("tenant_id = ? AND kind = ? AND target_id = ? AND verified_at IS NOT NULL AND sender_id IS NOT NULL",
			tenantID, personalZaloCustomerIdentity, owner.CustomerID).
		Distinct().Pluck("channel_id", &channelIDs)
	if len(channelIDs) == 0 {
		return reach
	}
	var channels []models.Channel
	database.WithContext(ctx).Where("tenant_id = ? AND id IN ? AND channel_type = ?", tenantID, channelIDs, "personal_zalo_import").
		Order("name").Find(&channels)
	sender := &ownerNoticeSender{database: database}
	for _, channel := range channels {
		if _, ok := sender.personalZaloSender(ctx, channel, owner.CustomerID); ok {
			reach = append(reach, "Zalo cá nhân: "+channel.Name)
		}
	}
	return reach
}
