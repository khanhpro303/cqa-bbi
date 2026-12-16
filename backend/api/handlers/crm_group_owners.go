package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// crmGroupOwnerView is one owner with the ways CQA can reach them 1:1.
type crmGroupOwnerView struct {
	crmowners.Owner
	// Reach lists how the private notice can go out: "Zalo OA" and the names
	// of personal Zalo Chatbot accounts the owner verified on. Empty means
	// staff are alerted instead.
	Reach []string `json:"reach"`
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
	byGroup, err := crmowners.ByGroup(ctx, db.DB, tenantID, []string{group.ID})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_owners"})
		return
	}
	owners := make([]crmGroupOwnerView, 0, len(byGroup[group.ID]))
	for _, owner := range byGroup[group.ID] {
		owners = append(owners, crmGroupOwnerView{Owner: owner, Reach: ownerReach(ctx, db.DB, tenantID, owner)})
	}
	status := gin.H{}
	if settings, err := cloudifyorders.LoadSettings(db.DB.WithContext(ctx), tenantID); err == nil {
		status = gin.H{
			"watch_enabled":        settings.WatchEnabled,
			"owner_notify_enabled": settings.OwnerNotifyEnabled,
			"updated_notices":      settings.Notifies(cloudifyorders.KindUpdated),
			"payment_qr":           !settings.PaymentAccount.IsEmpty(),
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"owners": owners,
		"max":    crmowners.MaxOwnersPerGroup,
		"prefix": cloudifyorders.OwnerNoticePrefix,
		"status": status,
	})
}

// SetCRMGroupOwners replaces the owners of a CRM group. Owners must be
// verified customers; an empty list removes them, and the group sees prices
// again.
func SetCRMGroupOwners(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	var req struct {
		CustomerIDs []string `json:"customer_ids"`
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
	err := crmowners.Set(ctx, db.DB, tenantID, group.ID, req.CustomerIDs, middleware.GetUserID(c))
	switch {
	case errors.Is(err, crmowners.ErrInternalGroup):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Nhóm nội bộ không được gắn chủ nhóm là khách hàng."})
		return
	case errors.Is(err, crmowners.ErrTooMany):
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Mỗi nhóm có tối đa %d chủ nhóm.", crmowners.MaxOwnersPerGroup)})
		return
	case errors.Is(err, crmowners.ErrNotVerified):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Chủ nhóm phải là khách hàng đã xác thực."})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_save_owners"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.owners", "crm_group", group.ID,
		fmt.Sprintf("Đặt %d chủ nhóm cho nhóm %s", len(req.CustomerIDs), group.Name), "", c.ClientIP())
	GetCRMGroupOwners(c)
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
