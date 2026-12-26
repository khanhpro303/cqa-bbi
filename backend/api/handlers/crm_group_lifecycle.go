package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// CRM group lifecycle: archive → (restore | permanent delete).
//
// Archiving is the everyday "remove": the group gets archived_at (GORM soft
// delete), so every normal query stops seeing it and the bot, scheduled
// campaign sends, staff alerts, ERP scopes and order notifications skip it.
// Members, mã KH, ERP settings and all chat/order history stay in place, the
// real Zalo group is left alone, and the group can be restored.
//
// Permanent delete is owner-only, works only on an archived group, removes
// every config row that points at the group, and dissolves the Zalo group
// only when asked. Chat history, summaries, profiles, carts, order actions and
// order events are history keyed by Zalo group ID and mã KH: they are never
// removed with a group.

// crmGroupAlertChannels lists the channels that send staff alerts (handover
// or campaign failure) to this group. Archiving or deleting such a group would
// make those alerts fail silently, so callers refuse until it is changed.
func crmGroupAlertChannels(tenantID, groupID string) ([]string, error) {
	var chans []models.Channel
	if err := db.DB.Select("id, name, metadata").Where("tenant_id = ?", tenantID).Find(&chans).Error; err != nil {
		return nil, err
	}
	var names []string
	for _, ch := range chans {
		if channelAlertsToGroup(ch.Metadata, groupID) {
			names = append(names, ch.Name)
		}
	}
	return names, nil
}

// channelAlertsToGroup reports whether a channel's metadata routes handover
// alerts or (enabled) campaign alerts to the group. Pure for unit tests.
func channelAlertsToGroup(metadata, groupID string) bool {
	if strings.TrimSpace(metadata) == "" || groupID == "" {
		return false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(metadata), &m); err != nil {
		return false
	}
	for _, key := range []string{
		engine.MetaStaffRequestZaloRecipient, engine.MetaAIFailureZaloRecipient, engine.MetaSessionIssueZaloRecipient,
	} {
		recipient, _, err := engine.ParseZaloStaffRecipient(m[key])
		if err == nil && recipient.Kind == "group" && recipient.ID == groupID {
			return true
		}
	}
	var handoverGroup, campaignGroup string
	var campaignEnabled bool
	_ = json.Unmarshal(m["handover_alert_group_id"], &handoverGroup)
	_ = json.Unmarshal(m["campaign_alerts_enabled"], &campaignEnabled)
	_ = json.Unmarshal(m["campaign_alert_group_id"], &campaignGroup)
	return strings.TrimSpace(handoverGroup) == groupID || (campaignEnabled && strings.TrimSpace(campaignGroup) == groupID)
}

func refuseIfAlertTarget(c *gin.Context, tenantID, groupID string) bool {
	names, err := crmGroupAlertChannels(tenantID, groupID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_check_alert_channels"})
		return true
	}
	if len(names) > 0 {
		c.JSON(http.StatusConflict, gin.H{
			"error":    "group_is_alert_target",
			"details":  "Nhóm đang nhận cảnh báo cho kênh: " + strings.Join(names, ", ") + ". Hãy đổi nhóm nhận cảnh báo trong cài đặt kênh trước.",
			"channels": names,
		})
		return true
	}
	return false
}

// stopGroupWork ends the bot's live work in a group: it cancels open carts,
// declines order actions still waiting for confirmation, and wipes the Redis
// session cache. History rows stay. Errors are logged, never fatal: the group
// is already out of every bot lookup by the time this runs. With a channelID
// only orders taken through that channel stop. reason is kept on the declined
// actions.
func stopGroupWork(ctx context.Context, tenantID, channelID, zaloGroupID, reason string) {
	if strings.TrimSpace(zaloGroupID) == "" {
		return
	}
	orders := db.DB.Where("tenant_id = ? AND zalo_group_id = ?", tenantID, zaloGroupID)
	if channelID != "" {
		orders = orders.Where("channel_id = ?", channelID)
	}
	orders = orders.Session(&gorm.Session{})
	if err := orders.Model(&models.OrderCart{}).Where("status = ?", "open").
		Updates(map[string]any{"status": "cancelled", "open_key": nil, "updated_at": time.Now()}).Error; err != nil {
		log.Printf("[crm] cancel open carts for group %s: %v", zaloGroupID, err)
	}
	if err := orders.Model(&models.OrderAction{}).Where("status = ?", "pending").
		Updates(map[string]any{"status": "declined", "error": reason, "updated_at": time.Now()}).Error; err != nil {
		log.Printf("[crm] decline pending order actions for group %s: %v", zaloGroupID, err)
	}
	if _, err := engine.ClearGroupSessionState(ctx, zaloGroupID); err != nil {
		log.Printf("[crm] clear session cache for group %s: %v", zaloGroupID, err)
	}
}

var errKeptCRMGroupArchived = errors.New("the CRM group to keep is archived")

// ArchiveCRMGroup moves a group to the archive (soft delete). Reversible.
// ?keep=<id> names the CRM group that stays in charge of the same Zalo group:
// if a colleague has archived that one, nothing is archived, or no bot would
// be left.
func ArchiveCRMGroup(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	if refuseIfAlertTarget(c, tenantID, groupID) {
		return
	}
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		if keep := c.Query("keep"); keep != "" {
			if err := lockCRMGroupIdentity(tx, tenantID); err != nil {
				return err
			}
			var kept int64
			if err := tx.Model(&models.CRMGroup{}).Where("id = ? AND tenant_id = ? AND id <> ?", keep, tenantID, groupID).Count(&kept).Error; err != nil {
				return err
			}
			if kept == 0 {
				return errKeptCRMGroupArchived
			}
		}
		return tx.Where("id = ? AND tenant_id = ?", groupID, tenantID).Delete(&models.CRMGroup{}).Error
	})
	if errors.Is(err, errKeptCRMGroupArchived) {
		c.JSON(http.StatusConflict, gin.H{"error": "kept_group_archived",
			"details": "Nhóm CRM bạn muốn giữ vừa được lưu trữ, nên nhóm CRM này không bị lưu trữ theo. Hãy tải lại trang."})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_archive_group"})
		return
	}
	stopGroupWork(c.Request.Context(), tenantID, "", group.ZaloGroupID, "group_archived")

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.archive", "crm_group", groupID,
		fmt.Sprintf("Lưu trữ nhóm '%s' (zalo_group_id=%s, khách=%s)", group.Name, group.ZaloGroupID, group.CustomerCode), "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"message": "archived"})
}

// RestoreCRMGroup brings an archived group back with its members and settings.
func RestoreCRMGroup(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var group models.CRMGroup
	if err := db.DB.Unscoped().Where("id = ? AND tenant_id = ? AND archived_at IS NOT NULL", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "archived_group_not_found"})
		return
	}
	// A Zalo group can back only one active CRM group: the bot resolves the
	// group by its Zalo ID.
	if zid := strings.TrimSpace(group.ZaloGroupID); zid != "" {
		var other models.CRMGroup
		if err := crmGroupOfPersonalZaloGroup(db.DB, tenantID, zid, group.ZaloGlobalID).Where("id <> ?", groupID).First(&other).Error; err == nil {
			c.JSON(http.StatusConflict, gin.H{
				"error":   "zalo_group_in_use",
				"details": fmt.Sprintf("Nhóm Zalo này đang thuộc nhóm CRM '%s'.", other.Name),
			})
			return
		}
	}
	if err := db.DB.Unscoped().Model(&models.CRMGroup{}).Where("id = ? AND tenant_id = ?", groupID, tenantID).
		Updates(map[string]any{"archived_at": nil, "updated_at": time.Now()}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_restore_group"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.restore", "crm_group", groupID,
		fmt.Sprintf("Khôi phục nhóm '%s' (zalo_group_id=%s)", group.Name, group.ZaloGroupID), "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"message": "restored"})
}

// DeleteCRMGroup permanently deletes an ARCHIVED group and every config row
// that points at it. ?dissolve_zalo=true also dissolves the real Zalo group,
// which cannot be undone. Chat and order history is kept.
func DeleteCRMGroup(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")
	dissolve := c.Query("dissolve_zalo") == "true"

	var group models.CRMGroup
	if err := db.DB.Unscoped().Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	if !group.ArchivedAt.Valid {
		c.JSON(http.StatusConflict, gin.H{"error": "group_not_archived", "details": "Hãy lưu trữ nhóm trước khi xoá vĩnh viễn."})
		return
	}
	if refuseIfAlertTarget(c, tenantID, groupID) {
		return
	}

	if dissolve && strings.TrimSpace(group.ZaloGroupID) != "" {
		if err := dissolveZaloGroup(c.Request.Context(), tenantID, group); err != nil {
			log.Printf("[crm] failed to dissolve Zalo GMF group %s (%s): %v", group.Name, group.ZaloGroupID, err)
			c.JSON(http.StatusBadGateway, gin.H{"error": "failed_to_delete_zalo_group", "details": err.Error()})
			return
		}
		log.Printf("[crm] dissolved Zalo GMF group %s (%s)", group.Name, group.ZaloGroupID)
	}

	if err := db.DB.Transaction(func(tx *gorm.DB) error {
		return purgeCRMGroupConfig(tx, tenantID, groupID)
	}); err != nil {
		log.Printf("[crm] permanent delete of group %s failed: %v", groupID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_delete_group"})
		return
	}
	stopGroupWork(c.Request.Context(), tenantID, "", group.ZaloGroupID, "group_archived")

	detail := fmt.Sprintf("Xoá vĩnh viễn nhóm '%s' (zalo_group_id=%s, khách=%s)", group.Name, group.ZaloGroupID, group.CustomerCode)
	if dissolve {
		detail += ", đã giải tán nhóm Zalo"
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.delete", "crm_group", groupID, detail, "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"message": "deleted", "zalo_dissolved": dissolve && group.ZaloGroupID != ""})
}

// purgeCRMGroupConfig removes the group row and every config row keyed on its
// ID. Campaign run history keeps its rows (they carry the segment ID only).
func purgeCRMGroupConfig(tx *gorm.DB, tenantID, groupID string) error {
	steps := []struct {
		name string
		run  func() error
	}{
		{"employees", func() error { return tx.Where("group_id = ?", groupID).Delete(&models.CRMGroupEmployee{}).Error }},
		{"customers", func() error { return tx.Where("group_id = ?", groupID).Delete(&models.CRMGroupCustomer{}).Error }},
		{"owners", func() error {
			return tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Delete(&models.CRMGroupOwner{}).Error
		}},
		{"customer_codes", func() error {
			return tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Delete(&models.CRMGroupCustomerCode{}).Error
		}},
		{"erp_endpoints", func() error {
			return tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Delete(&models.ERPEndpoint{}).Error
		}},
		{"erp_rate_limits", func() error {
			return tx.Where("tenant_id = ? AND group_id = ?", tenantID, groupID).Delete(&models.ERPGroupRateLimit{}).Error
		}},
		{"campaign_segments", func() error {
			return tx.Where("group_id = ? AND campaign_id IN (?)", groupID,
				tx.Model(&models.Campaign{}).Select("id").Where("tenant_id = ?", tenantID)).Delete(&models.CampaignSegment{}).Error
		}},
		{"group", func() error {
			return tx.Unscoped().Where("id = ? AND tenant_id = ?", groupID, tenantID).Delete(&models.CRMGroup{}).Error
		}},
	}
	for _, s := range steps {
		if err := s.run(); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return nil
}

// dissolveZaloGroup disbands the real Zalo GMF group through the group's OA
// channel. Unlike the old delete path it fails loudly when the channel or its
// credentials cannot be loaded, so the owner never believes a group was
// dissolved when it was not.
func dissolveZaloGroup(ctx context.Context, tenantID string, group models.CRMGroup) error {
	var channel models.Channel
	q := db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true)
	if group.ChannelID != "" {
		q = q.Where("id = ?", group.ChannelID)
	}
	if err := q.First(&channel).Error; err != nil {
		return errors.New("không tìm thấy kênh Zalo OA đang hoạt động của nhóm")
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return errors.New("không giải mã được thông tin kênh Zalo OA")
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &creds); err != nil {
		return errors.New("thông tin kênh Zalo OA không hợp lệ")
	}
	return zalotoken.NewAdapter(channel.ID, creds, cfg.EncryptionKey).DeleteGMFGroup(ctx, group.ZaloGroupID)
}
