package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/geo"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CRM Group CRUD

// mergeRequestCustomerCodes combines the legacy single customer_code field with
// the customer_codes[] list into one ordered, de-duplicated set, with the single
// code (or the first list element) as the primary. Blank entries are dropped.
func mergeRequestCustomerCodes(single string, list []string) []string {
	ordered := make([]string, 0, len(list)+1)
	if s := strings.TrimSpace(single); s != "" {
		ordered = append(ordered, s)
	}
	ordered = append(ordered, list...)
	seen := make(map[string]bool, len(ordered))
	out := make([]string, 0, len(ordered))
	for _, c := range ordered {
		v := strings.TrimSpace(c)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
	}
	return out
}

func normalizedCRMCodeSet(codes []string) map[string]struct{} {
	set := make(map[string]struct{}, len(codes))
	for _, code := range codes {
		if code = strings.TrimSpace(code); code != "" {
			set[code] = struct{}{}
		}
	}
	return set
}

func crmCustomerOwnsAllCodes(tx *gorm.DB, tenantID string, customer models.ZaloCustomer, required []string) (bool, error) {
	if len(required) == 0 || customer.ID == "" || customer.TenantID != tenantID || customer.Status != "approved" {
		return false, nil
	}
	var owned []string
	if err := tx.Model(&models.ZaloCustomerCode{}).
		Where("tenant_id = ? AND zalo_customer_id = ?", tenantID, customer.ID).
		Pluck("customer_code", &owned).Error; err != nil {
		return false, err
	}
	if len(owned) == 0 && strings.TrimSpace(customer.CustomerCode) != "" {
		owned = []string{customer.CustomerCode}
	}
	set := normalizedCRMCodeSet(owned)
	for _, code := range required {
		if _, ok := set[strings.TrimSpace(code)]; !ok {
			return false, nil
		}
	}
	return true, nil
}

func crmGroupCodes(tx *gorm.DB, tenantID string, group models.CRMGroup) ([]string, error) {
	var codes []string
	if err := tx.Model(&models.CRMGroupCustomerCode{}).
		Where("tenant_id = ? AND group_id = ?", tenantID, group.ID).
		Order("is_primary DESC, customer_code ASC").
		Pluck("customer_code", &codes).Error; err != nil {
		return nil, err
	}
	if len(codes) == 0 && strings.TrimSpace(group.CustomerCode) != "" {
		codes = []string{group.CustomerCode}
	}
	return mergeRequestCustomerCodes("", codes), nil
}

func linkEligibleCRMGroupCustomers(tx *gorm.DB, tenantID string, group models.CRMGroup, customers []models.ZaloCustomer) (int, error) {
	if group.BotInternal {
		return 0, errors.New("internal group cannot contain customers")
	}
	codes, err := crmGroupCodes(tx, tenantID, group)
	if err != nil {
		return 0, err
	}
	linked := 0
	for _, customer := range customers {
		owns, err := crmCustomerOwnsAllCodes(tx, tenantID, customer, codes)
		if err != nil {
			return linked, err
		}
		if !owns {
			continue
		}
		result := tx.Where("group_id = ? AND zalo_customer_id = ?", group.ID, customer.ID).
			FirstOrCreate(&models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID})
		if result.Error != nil {
			return linked, result.Error
		}
		if result.RowsAffected == 1 {
			linked++
		}
	}
	return linked, nil
}

func ListCRMGroups(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	// ?archived=1 lists the archive (soft-deleted groups) instead of the
	// active groups.
	q := db.DB.Preload("Employees").Preload("Customers").Preload("Channel").Where("tenant_id = ?", tenantID)
	archived := c.Query("archived") == "1"
	if archived {
		q = q.Unscoped().Where("archived_at IS NOT NULL").Order("archived_at DESC")
	}
	var groups []models.CRMGroup
	if err := q.Find(&groups).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_groups"})
		return
	}
	var managed map[string]bool
	if !archived && len(groups) > 0 {
		var err error
		managed, err = db.ManagedCustomerGroupIDs(db.DB.WithContext(c.Request.Context()), tenantID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_groups"})
			return
		}
	}
	var ownerCounts map[string]int
	if !archived && len(groups) > 0 {
		ids := make([]string, len(groups))
		for i := range groups {
			ids[i] = groups[i].ID
		}
		var err error
		if ownerCounts, err = crmowners.Counts(c.Request.Context(), db.DB, tenantID, ids); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_groups"})
			return
		}
	}
	// Enrich with the full mã KH set so the UI can show every shop a group serves
	// and intersect against customers when assigning members.
	for i := range groups {
		groups[i].NeedsManagement = groups[i].NeedsManagementExplicit || managed[groups[i].ID]
		groups[i].OwnerCount = ownerCounts[groups[i].ID]
		// An unread code list must not show the group as having no mã KH.
		codes, err := db.ReadGroupCustomerCodes(c.Request.Context(), tenantID, []string{groups[i].ID})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_groups"})
			return
		}
		groups[i].CustomerCodes = codes
		for j := range groups[i].Customers {
			groups[i].Customers[j].CustomerCodes = db.GetZaloCustomerCodes(tenantID, groups[i].Customers[j].ID, groups[i].Customers[j].CustomerCode)
		}
	}

	c.JSON(http.StatusOK, groups)
}

func CreateCRMGroup(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		Name                   string   `json:"name" binding:"required"`
		Description            string   `json:"description"`
		AssetID                string   `json:"asset_id"`
		ChannelID              string   `json:"channel_id"`
		CustomerCode           string   `json:"customer_code"`
		CustomerCodes          []string `json:"customer_codes"`
		PersonalConversationID string   `json:"personal_conversation_id"`
		PersonalZaloGroupID    string   `json:"personal_zalo_group_id"`
		BotInternal            bool     `json:"bot_internal"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}
	codes := mergeRequestCustomerCodes(req.CustomerCode, req.CustomerCodes)
	if req.BotInternal && len(codes) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": "Nhóm nội bộ không được gắn mã khách hàng."})
		return
	}

	// A page opened before the bot picker names a chat and no bot. Going on
	// would create a new group on Zalo OA instead.
	if req.PersonalConversationID != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "page_outdated", "details": "Trang này đã cũ. Hãy tải lại trang rồi chọn bot phụ trách nhóm."})
		return
	}
	if zaloGroupID := strings.TrimSpace(req.PersonalZaloGroupID); zaloGroupID != "" {
		group, err := createPersonalZaloCRMGroup(c, tenantID, req.ChannelID, zaloGroupID, req.Name, req.Description, codes, req.BotInternal)
		if err != nil {
			writePersonalZaloLinkError(c, err, "failed_to_link_personal_zalo_group")
			return
		}
		c.JSON(http.StatusCreated, group)
		return
	}

	// 1. Fetch active Zalo OA channel
	var channel models.Channel
	var err error
	if req.ChannelID != "" {
		err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", req.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
	} else {
		err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "zalo_oa_not_configured", "details": "Vui lòng kết nối Zalo OA hoạt động trước khi tạo nhóm chat GMF."})
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
		return
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
		return
	}

	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

	// 2. Fetch or select GMF asset_id
	assetID := req.AssetID
	if assetID == "" {
		assets, err := adapter.GetGMFQuota(c.Request.Context())
		if err == nil {
			for _, a := range assets {
				if a.UsedGroup < a.TotalGroup {
					assetID = a.AssetID
					break
				}
			}
		}
		if assetID == "" {
			assetID = os.Getenv("ZALO_OA_GMF_ASSET_ID")
		}
		if assetID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "gmf_package_required", "details": "Không thể tự động tìm thấy gói hạn mức GMF còn trống. Vui lòng chọn gói hoặc cấu hình ZALO_OA_GMF_ASSET_ID."})
			return
		}
	}

	// 3. Find Zalo User IDs as initial members. Zalo GMF requires member_user_ids
	// to contain at least one OA admin and no more than 99 users.
	var activeStaff []models.ZaloWhitelist
	if err := db.DB.
		Where("tenant_id = ? AND (channel_id = ? OR channel_id = '' OR channel_id IS NULL) AND status = ? AND zalo_user_id <> ''", tenantID, channel.ID, "active").
		Order("updated_at DESC").
		Limit(99).
		Find(&activeStaff).Error; err != nil {
		log.Printf("[crm] failed to load active Zalo whitelist members for tenant %s: %v", tenantID, err)
	}
	initialMembers := normalizeZaloWhitelistMemberUserIDs(activeStaff, 99)

	if len(initialMembers) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":   "zalo_member_required",
			"details": "Theo tài liệu Zalo GMF, member_user_ids không được rỗng, không quá 99 người và phải có ít nhất 1 người là admin của OA. Vui lòng liên kết ít nhất 1 nhân viên Zalo có quyền admin OA trước khi tạo nhóm.",
		})
		return
	}

	// 4. Create GMF Group on Zalo
	zGroupID, zGroupLink, err := adapter.CreateGMFGroup(c.Request.Context(), req.Name, req.Description, assetID, initialMembers)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":   "zalo_create_group_failed",
			"details": err.Error(),
		})
		return
	}

	// 5. Save to MySQL
	now := time.Now()
	primary := ""
	if len(codes) > 0 {
		primary = codes[0]
	}
	group := models.CRMGroup{
		ID:            uuid.New().String(),
		TenantID:      tenantID,
		ChannelID:     channel.ID,
		Name:          req.Name,
		Description:   req.Description,
		ZaloGroupID:   zGroupID,
		ZaloGroupLink: zGroupLink,
		ZaloAssetID:   assetID,
		CustomerCode:  primary,
		BotInternal:   req.BotInternal,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	saveContext, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 10*time.Second)
	defer cancel()
	if err := saveZaloOACRMGroup(saveContext, &group, codes); err != nil {
		errorCode := "failed_to_create_group"
		if errors.Is(err, errSetCRMGroupCodes) {
			errorCode = "failed_to_set_group_codes"
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": errorCode})
		return
	}
	realtime.Publish(context.WithoutCancel(c.Request.Context()), tenantID, realtime.EventCRMPersonalZaloGroupsUpdated)

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.create", "crm_group", group.ID,
		fmt.Sprintf("Tạo nhóm GMF '%s' (zalo_group_id=%s, nội bộ=%t, khách=%s)", group.Name, group.ZaloGroupID, group.BotInternal, group.CustomerCode), "", c.ClientIP())

	// Preload associations for response
	db.DB.Preload("Employees").Preload("Customers").Preload("Channel").First(&group, "id = ?", group.ID)

	c.JSON(http.StatusCreated, group)
}

var errSetCRMGroupCodes = errors.New("failed to set CRM group customer codes")

// Every writer that claims a Zalo group ID takes this lock before looking it up.
func lockCRMGroupIdentity(tx *gorm.DB, tenantID string) error {
	var tenant models.Tenant
	return tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&tenant, "id = ?", tenantID).Error
}

func saveZaloOACRMGroup(ctx context.Context, group *models.CRMGroup, codes []string) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockCRMGroupIdentity(tx, group.TenantID); err != nil {
			return err
		}
		var existing models.CRMGroup
		err := tx.Unscoped().Preload("Channel").
			Where("tenant_id = ? AND zalo_group_id = ?", group.TenantID, group.ZaloGroupID).Take(&existing).Error
		if err == nil {
			// Zalo can add the personal account before returning the new GMF ID.
			// Keep the CRM identity and its assigned codes if someone linked it in that gap.
			if existing.Channel == nil || existing.Channel.ChannelType == "personal_zalo_import" {
				existing.Channel = nil
				if err := tx.Unscoped().Model(&existing).Updates(map[string]any{
					"channel_id": group.ChannelID, "zalo_group_link": group.ZaloGroupLink, "zalo_asset_id": group.ZaloAssetID,
				}).Error; err != nil {
					return err
				}
			}
			*group = existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Create(group).Error; err != nil {
			return err
		}
		if _, err := db.SetGroupCustomerCodes(tx, group.TenantID, group.ID, codes, group.CustomerCode); err != nil {
			return errors.Join(errSetCRMGroupCodes, err)
		}
		return nil
	})
}

func UpdateCRMGroup(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var req struct {
		Name          string   `json:"name" binding:"required"`
		Description   string   `json:"description"`
		CustomerCode  string   `json:"customer_code"`
		CustomerCodes []string `json:"customer_codes"`
		BotInternal   bool     `json:"bot_internal"`
		// BotWorkUpdates is left as it is when it is not given. Only an owner or
		// admin may change it (models.CRMGroup.BotWorkUpdates).
		BotWorkUpdates *bool `json:"bot_work_updates"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}
	codes := mergeRequestCustomerCodes(req.CustomerCode, req.CustomerCodes)
	if req.BotInternal && len(codes) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": "Nhóm nội bộ không được gắn mã khách hàng."})
		return
	}

	tx := db.DB.WithContext(c.Request.Context()).Begin()
	defer tx.Rollback()
	var group models.CRMGroup
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	if req.BotInternal {
		var customerLinks, ownerLinks int64
		if err := tx.Model(&models.CRMGroupCustomer{}).Where("group_id = ?", group.ID).Count(&customerLinks).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_validate_group_members"})
			return
		}
		if err := tx.Model(&models.CRMGroupOwner{}).Where("tenant_id = ? AND group_id = ?", tenantID, group.ID).Count(&ownerLinks).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_validate_group_members"})
			return
		}
		if customerLinks > 0 || ownerLinks > 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "internal_group_has_customers", "details": "Gỡ toàn bộ khách hàng và chủ nhóm trước khi chuyển sang nhóm nội bộ."})
			return
		}
	}

	// A group that stops being internal stops taking work updates, and does not
	// start again by itself when it becomes internal once more.
	workUpdates := req.BotInternal && group.BotWorkUpdates
	if req.BotWorkUpdates != nil && *req.BotWorkUpdates != workUpdates {
		if !middleware.IsTenantManager(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "insufficient_role", "details": "Chỉ chủ đơn vị và quản trị viên được đổi mục báo tiến độ việc trong nhóm."})
			return
		}
		if !req.BotInternal {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": "Chỉ nhóm nội bộ mới báo tiến độ việc trong nhóm được."})
			return
		}
		workUpdates = *req.BotWorkUpdates
	}

	previous, err := crmGroupCodes(tx, tenantID, group)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_read_group_codes"})
		return
	}
	scopeChanged := group.BotInternal != req.BotInternal || !slices.Equal(previous, codes)
	group.Name = req.Name
	group.Description = req.Description
	group.BotInternal = req.BotInternal
	group.BotWorkUpdates = workUpdates
	group.UpdatedAt = time.Now()
	if err := tx.Model(&group).Updates(map[string]any{"name": group.Name, "description": group.Description, "bot_internal": group.BotInternal, "bot_work_updates": group.BotWorkUpdates, "updated_at": group.UpdatedAt}).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_update_group"})
		return
	}
	// Rewrite the group's mã KH set (also syncs primary onto CustomerCode).
	primary := ""
	if len(codes) > 0 {
		primary = codes[0]
	}
	if _, err := db.SetGroupCustomerCodes(tx, tenantID, group.ID, codes, primary); err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_set_group_codes"})
		return
	}
	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_update_group"})
		return
	}
	group.CustomerCode = primary
	if scopeChanged && strings.TrimSpace(group.ZaloGroupID) != "" {
		if err := engine.ResetGroupSessionForOpen(c.Request.Context(), group.ZaloGroupID); err != nil {
			log.Printf("[crm] updated group %s but could not clear its session state: %v", group.ID, err)
		}
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.update", "crm_group", group.ID,
		fmt.Sprintf("Cập nhật nhóm GMF '%s' (nội bộ=%t, báo tiến độ việc trong nhóm=%t, khách=%s)", group.Name, group.BotInternal, group.BotWorkUpdates, strings.Join(codes, ", ")), "", c.ClientIP())

	c.JSON(http.StatusOK, group)
}

// ClearCRMGroupSession wipes the live Redis bot-session cache for one GMF group
// (base session key + every flow-state sidecar, across all OA channels) without
// touching the DB. Owner-only: lets the app owner force a clean slate for a
// group whose conversation has gotten stuck on stale pending state, mirroring
// the automatic teardown that happens when a chat ends. Returns the number of
// Redis keys removed.
func ClearCRMGroupSession(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	if strings.TrimSpace(group.ZaloGroupID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_not_linked_to_zalo"})
		return
	}

	cleared, err := engine.ClearGroupSessionState(c.Request.Context(), group.ZaloGroupID)
	if err != nil {
		log.Printf("[crm] failed to clear session cache for GMF group %s (%s): %v", group.Name, group.ZaloGroupID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_clear_session"})
		return
	}

	log.Printf("[crm] cleared %d session key(s) for GMF group %s (%s)", cleared, group.Name, group.ZaloGroupID)
	c.JSON(http.StatusOK, gin.H{"message": "session_cleared", "cleared": cleared})
}

func AddGroupMembers(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var req struct {
		EmployeeIDs []string `json:"employee_ids"`
		CustomerIDs []string `json:"customer_ids"`
		CRMOnly     bool     `json:"crm_only"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	// Verify group exists for this tenant
	tx := db.DB.WithContext(c.Request.Context()).Begin()
	defer tx.Rollback()
	var group models.CRMGroup
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	if group.BotInternal && len(req.CustomerIDs) > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "internal_group_customers_forbidden"})
		return
	}
	var customers []models.ZaloCustomer
	if len(req.CustomerIDs) > 0 {
		groupCodes, err := crmGroupCodes(tx, tenantID, group)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_validate_group_customer_codes"})
			return
		}
		if len(groupCodes) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "customer_group_codes_required"})
			return
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id IN ?", tenantID, req.CustomerIDs).Find(&customers).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_validate_group_customers"})
			return
		}
		if len(customers) != len(normalizedCRMCodeSet(req.CustomerIDs)) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_group_customers"})
			return
		}
		for _, customer := range customers {
			owns, err := crmCustomerOwnsAllCodes(tx, tenantID, customer, groupCodes)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_validate_group_customers"})
				return
			}
			if !owns {
				c.JSON(http.StatusBadRequest, gin.H{"error": "customer_missing_group_codes", "details": "Khách hàng phải được xác thực riêng cho toàn bộ mã khách của nhóm."})
				return
			}
		}
	}

	// Add employees
	for _, empID := range req.EmployeeIDs {
		var count int64
		tx.Model(&models.CRMGroupEmployee{}).Where("group_id = ? AND zalo_whitelist_id = ?", groupID, empID).Count(&count)
		if count == 0 {
			if err := tx.Create(&models.CRMGroupEmployee{GroupID: groupID, ZaloWhitelistID: empID}).Error; err != nil {
				tx.Rollback()
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_add_employee_to_group"})
				return
			}
		}
	}

	for _, customer := range customers {
		member := models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&member).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_add_customer_to_group"})
			return
		}
	}

	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_add_group_members"})
		return
	}

	// Invite customers to Zalo GMF group chat if group has ZaloGroupID
	if !req.CRMOnly && group.ZaloGroupID != "" && len(req.CustomerIDs) > 0 {
		var zaloUserIDs []string
		if err := db.DB.Where("id IN ? AND tenant_id = ? AND zalo_user_id != ''", req.CustomerIDs, tenantID).Find(&customers).Error; err == nil {
			for _, cust := range customers {
				zaloUserIDs = append(zaloUserIDs, cust.ZaloUserID)
			}
		}

		if len(zaloUserIDs) > 0 {
			var channel models.Channel
			var err error
			if group.ChannelID != "" {
				err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
			} else {
				err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
			}
			if err == nil {
				cfg, _ := config.Load()
				if credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey); err == nil {
					var zaloCreds channels.ZaloOACredentials
					if err := json.Unmarshal(credBytes, &zaloCreds); err == nil {
						adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

						if inviteErr := adapter.InviteGMFGroupMembers(c.Request.Context(), group.ZaloGroupID, zaloUserIDs); inviteErr != nil {
							log.Printf("[crm] failed to invite customers %v to Zalo GMF group %s (%s): %v", zaloUserIDs, group.Name, group.ZaloGroupID, inviteErr)
						} else {
							log.Printf("[crm] successfully invited customers %v to Zalo GMF group %s (%s)", zaloUserIDs, group.Name, group.ZaloGroupID)
						}
					}
				}
			}
		}
	}

	if len(req.CustomerIDs) > 0 {
		realtime.Publish(context.WithoutCancel(c.Request.Context()), tenantID, realtime.EventCRMGroupMembersUpdated)
	}
	c.JSON(http.StatusOK, gin.H{"message": "members_added"})
}

func RemoveGroupMembers(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var req struct {
		EmployeeIDs []string `json:"employee_ids"`
		CustomerIDs []string `json:"customer_ids"`
		ZaloUserIDs []string `json:"zalo_user_ids"`
		CRMOnly     bool     `json:"crm_only"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	// Verify group exists for this tenant
	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}

	// 1. Fetch Zalo User IDs of the customers to be removed from Zalo GMF group chat
	var zaloUserIDs []string
	if !req.CRMOnly && group.ZaloGroupID != "" {
		if len(req.CustomerIDs) > 0 {
			var customers []models.ZaloCustomer
			if err := db.DB.Where("id IN ? AND tenant_id = ? AND zalo_user_id != ''", req.CustomerIDs, tenantID).Find(&customers).Error; err == nil {
				for _, cust := range customers {
					zaloUserIDs = append(zaloUserIDs, cust.ZaloUserID)
				}
			}
		}
		for _, uid := range req.ZaloUserIDs {
			trimmed := strings.TrimSpace(uid)
			if trimmed != "" {
				zaloUserIDs = append(zaloUserIDs, trimmed)
			}
		}
	}

	// 2. Call Zalo API to remove members from the real group chat BEFORE local database changes.
	// This ensures we can report Zalo API errors back to the UI and avoid silent failures.
	if len(zaloUserIDs) > 0 {
		var channel models.Channel
		var err error
		if group.ChannelID != "" {
			err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
		} else {
			err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "zalo_oa_not_configured", "details": "Vui lòng cấu hình Zalo OA hoạt động để xoá thành viên khỏi nhóm chat GMF."})
			return
		}

		cfg, _ := config.Load()
		credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
			return
		}
		var zaloCreds channels.ZaloOACredentials
		if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
			return
		}

		adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

		if removeErr := adapter.RemoveGMFGroupMembers(c.Request.Context(), group.ZaloGroupID, zaloUserIDs); removeErr != nil {
			log.Printf("[crm] failed to remove customers %v from Zalo GMF group %s (%s): %v", zaloUserIDs, group.Name, group.ZaloGroupID, removeErr)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_remove_zalo_members", "details": removeErr.Error()})
			return
		}
		log.Printf("[crm] successfully removed customers %v from Zalo GMF group %s (%s)", zaloUserIDs, group.Name, group.ZaloGroupID)
	}

	// 3. Update local database
	tx := db.DB.Begin()
	// Remove employees
	if len(req.EmployeeIDs) > 0 {
		if err := tx.Where("group_id = ? AND zalo_whitelist_id IN ?", groupID, req.EmployeeIDs).Delete(&models.CRMGroupEmployee{}).Error; err != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_remove_employees"})
			return
		}
	}

	// Remove customers
	if len(req.CustomerIDs) > 0 {
		if err := tx.Where("group_id = ? AND zalo_customer_id IN ?", groupID, req.CustomerIDs).Delete(&models.CRMGroupCustomer{}).Error; err != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_remove_customers"})
			return
		}
	}

	// Remove customers by Zalo User IDs
	if len(req.ZaloUserIDs) > 0 {
		var customers []models.ZaloCustomer
		if err := tx.Where("zalo_user_id IN ? AND tenant_id = ?", req.ZaloUserIDs, tenantID).Find(&customers).Error; err == nil {
			var dbCustIDs []string
			for _, cust := range customers {
				dbCustIDs = append(dbCustIDs, cust.ID)
			}
			if len(dbCustIDs) > 0 {
				if err := tx.Where("group_id = ? AND zalo_customer_id IN ?", groupID, dbCustIDs).Delete(&models.CRMGroupCustomer{}).Error; err != nil {
					tx.Rollback()
					c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_remove_customers"})
					return
				}
			}
		}
	}

	tx.Commit()

	c.JSON(http.StatusOK, gin.H{"message": "members_removed"})
}

// Zalo Customer Management

func ListZaloCustomers(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	status := c.Query("status")

	var customers []models.ZaloCustomer
	query := db.DB.Where("tenant_id = ?", tenantID)
	if status != "" {
		query = query.Where("status = ?", status)
	}

	if err := query.Order("created_at DESC").Find(&customers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_customers"})
		return
	}

	if len(customers) > 0 {
		ids := make([]string, 0, len(customers))
		for _, customer := range customers {
			ids = append(ids, customer.ID)
		}
		inherited, err := db.ManagedViaGroupCustomerIDs(db.DB.WithContext(c.Request.Context()), tenantID, ids)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_customers"})
			return
		}
		for i := range customers {
			customers[i].ManagedViaGroup = inherited[customers[i].ID]
		}
	}
	// Enrich with the full mã KH set (owners of multiple shops) so the UI shows
	// every shop and can intersect against a group's codes when assigning members.
	for i := range customers {
		customers[i].CustomerCodes = db.GetZaloCustomerCodes(tenantID, customers[i].ID, customers[i].CustomerCode)
	}

	// Try to sync Zalo profile details (avatar, correct name) for active customers if missing or placeholder
	var channel models.Channel
	if err := db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error; err == nil {
		cfg, _ := config.Load()
		if credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey); err == nil {
			var zaloCreds channels.ZaloOACredentials
			if json.Unmarshal(credBytes, &zaloCreds) == nil {
				adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

				for i := range customers {
					if customers[i].ZaloUserID != "" && (customers[i].Avatar == "" || customers[i].Name == "Marketing") {
						if profile, err := adapter.FetchUserProfile(c.Request.Context(), customers[i].ZaloUserID); err == nil {
							updatedFields := map[string]interface{}{}
							if profile.Avatar != "" && customers[i].Avatar != profile.Avatar {
								customers[i].Avatar = profile.Avatar
								updatedFields["avatar"] = profile.Avatar
							}
							if profile.DisplayName != "" && customers[i].Name != profile.DisplayName {
								customers[i].Name = profile.DisplayName
								updatedFields["name"] = profile.DisplayName
							}
							if len(updatedFields) > 0 {
								db.DB.Model(&customers[i]).Updates(updatedFields)
							}
						}
					}
				}
			}
		}
	}

	c.JSON(http.StatusOK, customers)
}

func InviteZaloCustomer(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		Name        string `json:"name" binding:"required"`
		PhoneNumber string `json:"phone_number"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	// Generate verification token (6 random uppercase alphanumeric characters)
	token := crmGenerateVerifyToken()

	now := time.Now()
	customer := models.ZaloCustomer{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		Name:        req.Name,
		PhoneNumber: req.PhoneNumber,
		VerifyToken: token,
		Status:      "pending_verify",
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	if err := db.DB.Create(&customer).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_create_customer_invite"})
		return
	}

	c.JSON(http.StatusCreated, customer)
}

func ApproveZaloCustomer(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("id")

	// Accept either a single customer_code (legacy) or a customer_codes[] list
	// (a store owner with several shops). The first code is the primary.
	var req struct {
		CustomerCode  string   `json:"customer_code"`
		CustomerCodes []string `json:"customer_codes"`
		GroupIDs      []string `json:"group_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}
	codes := mergeRequestCustomerCodes(req.CustomerCode, req.CustomerCodes)
	if len(codes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": "customer_code or customer_codes is required"})
		return
	}

	var customer models.ZaloCustomer
	if err := db.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&customer).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "customer_not_found"})
		return
	}
	tx := db.DB.WithContext(c.Request.Context()).Begin()
	defer tx.Rollback()
	if len(req.GroupIDs) > 0 {
		var selectedGroups []models.CRMGroup
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id IN ?", tenantID, req.GroupIDs).Find(&selectedGroups).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_validate_customer_groups"})
			return
		}
		if len(selectedGroups) != len(normalizedCRMCodeSet(req.GroupIDs)) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_customer_groups"})
			return
		}
		owned := normalizedCRMCodeSet(codes)
		for _, group := range selectedGroups {
			if group.BotInternal {
				c.JSON(http.StatusBadRequest, gin.H{"error": "internal_group_customers_forbidden"})
				return
			}
			groupCodes, err := crmGroupCodes(tx, tenantID, group)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_validate_customer_groups"})
				return
			}
			if len(groupCodes) == 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "customer_group_codes_required"})
				return
			}
			for _, code := range groupCodes {
				if _, ok := owned[strings.TrimSpace(code)]; !ok {
					c.JSON(http.StatusBadRequest, gin.H{"error": "customer_missing_group_codes", "details": "Mã xác thực của khách chưa bao phủ toàn bộ mã khách của nhóm."})
					return
				}
			}
		}
	}

	customer.Status = "approved"
	customer.UpdatedAt = time.Now()

	if err := tx.Model(&customer).Where("tenant_id = ?", tenantID).
		Select("status", "updated_at").Updates(&customer).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_approve_customer"})
		return
	}

	// Replace the customer's full mã KH set (also syncs the primary onto
	// ZaloCustomer.CustomerCode for backward-compat).
	if _, err := db.SetZaloCustomerCodes(tx, tenantID, customer.ID, codes, codes[0]); err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_set_customer_codes"})
		return
	}
	customer.CustomerCode = codes[0]

	// Add to groups if provided
	linkedToGroup := false
	for _, groupID := range req.GroupIDs {
		var grp models.CRMGroup
		if err := tx.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&grp).Error; err == nil {
			var count int64
			tx.Model(&models.CRMGroupCustomer{}).Where("group_id = ? AND zalo_customer_id = ?", groupID, customer.ID).Count(&count)
			if count == 0 {
				if err := tx.Create(&models.CRMGroupCustomer{GroupID: groupID, ZaloCustomerID: customer.ID}).Error; err != nil {
					tx.Rollback()
					c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_link_customer_to_groups"})
					return
				}
				linkedToGroup = true
			}
		}
	}

	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_approve_customer"})
		return
	}

	// Invite customer to the selected Zalo GMF groups if they have a linked Zalo account
	if customer.ZaloUserID != "" && len(req.GroupIDs) > 0 {
		for _, groupID := range req.GroupIDs {
			var grp models.CRMGroup
			if err := db.DB.Where("id = ? AND tenant_id = ? AND bot_internal = ?", groupID, tenantID, false).First(&grp).Error; err == nil && grp.ZaloGroupID != "" {
				var channel models.Channel
				var err error
				if grp.ChannelID != "" {
					err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", grp.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
				} else {
					err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
				}
				if err == nil {
					cfg, _ := config.Load()
					if credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey); err == nil {
						var zaloCreds channels.ZaloOACredentials
						if err := json.Unmarshal(credBytes, &zaloCreds); err == nil {
							adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

							if inviteErr := adapter.InviteGMFGroupMembers(c.Request.Context(), grp.ZaloGroupID, []string{customer.ZaloUserID}); inviteErr != nil {
								log.Printf("[crm] failed to invite customer %s to Zalo GMF group %s (%s): %v", customer.ID, grp.Name, grp.ZaloGroupID, inviteErr)
							} else {
								log.Printf("[crm] successfully invited customer %s to Zalo GMF group %s (%s)", customer.ID, grp.Name, grp.ZaloGroupID)
							}
						}
					}
				}
			}
		}
	}

	if linkedToGroup {
		realtime.Publish(context.WithoutCancel(c.Request.Context()), tenantID, realtime.EventCRMGroupMembersUpdated)
	}
	c.JSON(http.StatusOK, customer)
}

func DeleteZaloCustomer(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("id")

	tx := db.DB.Begin()
	// Delete group references
	if err := tx.Where("zalo_customer_id = ?", id).Delete(&models.CRMGroupCustomer{}).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_delete_group_links"})
		return
	}
	if err := tx.Where("tenant_id = ? AND zalo_customer_id = ?", tenantID, id).Delete(&models.CRMGroupOwner{}).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_delete_group_links"})
		return
	}

	result := tx.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.ZaloCustomer{})
	if result.Error != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_delete_customer"})
		return
	}
	if result.RowsAffected == 0 {
		tx.Rollback()
		c.JSON(http.StatusNotFound, gin.H{"error": "customer_not_found"})
		return
	}

	tx.Commit()
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

func getAIClientForTenant(ctx context.Context, tenantID, task string) (ai.AIProvider, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, task)
	if err != nil {
		return nil, err
	}
	if resolved.Client == nil {
		return nil, fmt.Errorf("API key not configured for provider %s", resolved.Provider)
	}
	return resolved.Client, nil
}

// AnalyzeZaloCustomerChat queries the chat history from Astra DB for a customer and runs AI analysis.
func AnalyzeZaloCustomerChat(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	customerID := c.Param("id")

	// 1. Fetch customer from database
	var customer models.ZaloCustomer
	if err := db.DB.Where("tenant_id = ? AND id = ?", tenantID, customerID).First(&customer).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "customer_not_found"})
		return
	}

	if customer.ZaloUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "customer_has_no_zalo_user_id"})
		return
	}

	// 2. Load Astra DB credentials
	cfg, _ := config.Load()
	apiEndpoint := cfg.AstraDBAPIEndpoint
	token := cfg.AstraDBToken
	keyspace := "cqa_bbi"
	if cfg.AstraDBKeyspace != "" {
		keyspace = cfg.AstraDBKeyspace
	}
	collection := "zalo_history"
	if cfg.AstraDBProductCollection != "" {
		collection = cfg.AstraDBProductCollection
	}

	// Fallback to database settings
	var endpointSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_api_endpoint").First(&endpointSetting).Error; err == nil && endpointSetting.ValuePlain != "" {
		apiEndpoint = endpointSetting.ValuePlain
	}
	var tokenSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_token").First(&tokenSetting).Error; err == nil {
		if len(tokenSetting.ValueEncrypted) > 0 {
			if decrypted, err := pkg.Decrypt(tokenSetting.ValueEncrypted, cfg.EncryptionKey); err == nil {
				token = string(decrypted)
			}
		} else if tokenSetting.ValuePlain != "" {
			token = tokenSetting.ValuePlain
		}
	}
	var keyspaceSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_keyspace").First(&keyspaceSetting).Error; err == nil && keyspaceSetting.ValuePlain != "" {
		keyspace = keyspaceSetting.ValuePlain
	}
	var collectionSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_product_collection").First(&collectionSetting).Error; err == nil && collectionSetting.ValuePlain != "" {
		collection = collectionSetting.ValuePlain
	}

	if apiEndpoint == "" || token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "astradb_not_configured"})
		return
	}

	// 3. Query chat history from Astra DB
	url := fmt.Sprintf("%s/api/json/v1/%s/%s", apiEndpoint, keyspace, collection)

	payload := map[string]interface{}{
		"find": map[string]interface{}{
			"filter": map[string]interface{}{
				"metadata.zalo_user_id": customer.ZaloUserID,
			},
			"options": map[string]interface{}{
				"limit": 1000,
			},
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "marshal_payload_failed", "details": err.Error()})
		return
	}

	req, err := http.NewRequestWithContext(c.Request.Context(), "POST", url, bytes.NewBuffer(bodyBytes))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "create_request_failed", "details": err.Error()})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Token", token)

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "astradb_request_failed", "details": err.Error()})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("astradb_http_status_%d", resp.StatusCode)})
		return
	}

	var astraResp struct {
		Data struct {
			Documents []struct {
				PageContent string `json:"page_content"`
				Metadata    struct {
					Role      string `json:"role"`
					CreatedAt int64  `json:"created_at"`
				} `json:"metadata"`
			} `json:"documents"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&astraResp); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "decode_response_failed", "details": err.Error()})
		return
	}

	if len(astraResp.Errors) > 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "astradb_error", "details": astraResp.Errors[0].Message})
		return
	}

	docs := astraResp.Data.Documents
	if len(docs) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"analysis": "Không tìm thấy lịch sử chat nào trong database của khách hàng này để phân tích.",
			"empty":    true,
		})
		return
	}

	// 4. Sort messages chronologically by created_at (ascending)
	for i := 0; i < len(docs); i++ {
		for j := i + 1; j < len(docs); j++ {
			if docs[i].Metadata.CreatedAt > docs[j].Metadata.CreatedAt {
				docs[i], docs[j] = docs[j], docs[i]
			}
		}
	}

	// 5. Construct conversation transcript
	var sb strings.Builder
	for _, doc := range docs {
		roleLabel := "Nhân viên/AI"
		if doc.Metadata.Role == "user" {
			roleLabel = "Khách hàng"
		}
		sb.WriteString(fmt.Sprintf("%s: %s\n", roleLabel, doc.PageContent))
	}
	transcript := sb.String()

	// 6. Get active AI client
	resolved, err := engine.ResolveTaskClient(tenantID, engine.AITaskCRMAnalysis)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed_to_initialize_ai_client", "details": err.Error()})
		return
	}

	// 7. System prompt: the AI Engine edit, else the default shown there.
	var promptSetting models.AppSetting
	systemPrompt := engine.DefaultCRMAnalysisPrompt
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, engine.CRMAnalysisPromptSettingKey).First(&promptSetting).Error; err == nil && strings.TrimSpace(promptSetting.ValuePlain) != "" {
		systemPrompt = promptSetting.ValuePlain
	}

	// 8. Analyze with AI
	aiResp, err := resolved.Client.AnalyzeChat(c.Request.Context(), systemPrompt, transcript)
	engine.RecordAITask(engine.WithAIUsageScope(c.Request.Context(), engine.AIUsageScope{Source: "job"}), tenantID, engine.AITaskCRMAnalysis, resolved, aiResp, err)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "ai_analysis_failed", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"analysis": aiResp.Content,
		"model":    aiResp.Model,
		"provider": aiResp.Provider,
	})
}

// PostgreSQL Profiles Dropdown

func ListCustomerCodes(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)

		// Prefer the local MySQL cache (cached_customers, tenant-scoped). Fall back
		// to the reference Postgres only when the cache is empty (e.g. the daily
		// erp_customer_cache job has not run yet for this tenant).
		var codes []string
		if err := db.DB.Model(&models.CachedCustomer{}).
			Where("tenant_id = ?", tenantID).
			Order("ma asc").
			Pluck("ma", &codes).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_cached_customer_codes", "details": err.Error()})
			return
		}

		if len(codes) == 0 {
			fallbackCodes, err := db.GetCustomerCodes(cfg.PostgresURL)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_postgres_customer_codes", "details": err.Error()})
				return
			}
			codes = fallbackCodes
		}

		c.JSON(http.StatusOK, codes)
	}
}

func ListCloudifyCustomers(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)

		// 1. Fetch Cloudify customer profiles from the local MySQL cache
		//    (cached_customers, tenant-scoped, includes Miền/region). Fall back to
		//    the reference Postgres only when the cache is empty for this tenant.
		var cached []models.CachedCustomer
		if err := db.DB.Where("tenant_id = ?", tenantID).Order("ma asc").Find(&cached).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_cached_customers", "details": err.Error()})
			return
		}

		profiles := make([]db.CloudifyCustomerProfile, 0, len(cached))
		for _, cc := range cached {
			province := cachedProvince(cc.Province)
			profiles = append(profiles, db.CloudifyCustomerProfile{
				CustomerCode: cc.MA,
				Name:         cc.HO_VA_TEN,
				Address:      cc.DIA_CHI,
				Region:       cc.REGION,
				Province:     province,
				ProvinceCode: cachedProvinceCode(province, cc.ProvinceCode),
				PhoneNumber:  cc.DIEN_THOAI,
			})
		}

		if len(profiles) == 0 {
			fallbackProfiles, err := db.GetCloudifyCustomerProfiles(cfg.PostgresURL)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_cloudify_customers", "details": err.Error()})
				return
			}
			profiles = fallbackProfiles
		}

		// 2. Fetch all local ZaloCustomer records from MySQL for this tenant
		var localCustomers []models.ZaloCustomer
		if err := db.DB.Where("tenant_id = ?", tenantID).Find(&localCustomers).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_local_customers", "details": err.Error()})
			return
		}

		// Map local customers by customer_code
		localMap := make(map[string]models.ZaloCustomer)
		for _, lc := range localCustomers {
			if lc.CustomerCode != "" {
				localMap[lc.CustomerCode] = lc
			}
		}

		// 3. Merge profiles with local database info
		type MergedCustomerProfile struct {
			CustomerCode  string `json:"customer_code"`
			Name          string `json:"name"`
			Address       string `json:"address"`
			Region        string `json:"region"`
			Province      string `json:"province"`
			ProvinceCode  string `json:"province_code"`
			CloudifyPhone string `json:"cloudify_phone"`
			CqaPhone      string `json:"cqa_phone"`
			ZaloUserID    string `json:"zalo_user_id"`
			Status        string `json:"status"`
			VerifyToken   string `json:"verify_token"`
			Avatar        string `json:"avatar"`
			CustomerID    string `json:"customer_id"`
		}

		var response []MergedCustomerProfile
		for _, p := range profiles {
			merged := MergedCustomerProfile{
				CustomerCode:  p.CustomerCode,
				Name:          p.Name,
				Address:       p.Address,
				Region:        p.Region,
				Province:      p.Province,
				ProvinceCode:  p.ProvinceCode,
				CloudifyPhone: p.PhoneNumber,
			}

			// If mapped locally
			if lc, found := localMap[p.CustomerCode]; found {
				merged.CqaPhone = lc.PhoneNumber
				merged.ZaloUserID = lc.ZaloUserID
				merged.Status = lc.Status
				merged.VerifyToken = lc.VerifyToken
				merged.Avatar = lc.Avatar
				merged.CustomerID = lc.ID
			}

			response = append(response, merged)
		}

		c.JSON(http.StatusOK, response)
	}
}

func AssignCloudifyCustomerPhone(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)

		var req struct {
			CustomerCode string `json:"customer_code" binding:"required"`
			PhoneNumber  string `json:"phone_number" binding:"required"`
			Name         string `json:"name" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
			return
		}

		// Clean phone number (strip whitespace)
		req.PhoneNumber = strings.TrimSpace(req.PhoneNumber)

		var customer models.ZaloCustomer
		err := db.DB.Where("tenant_id = ? AND customer_code = ?", tenantID, req.CustomerCode).First(&customer).Error

		now := time.Now()
		if err != nil {
			// Not found - create new pre-approved ZaloCustomer record
			token := crmGenerateVerifyToken()
			customer = models.ZaloCustomer{
				ID:           uuid.New().String(),
				TenantID:     tenantID,
				CustomerCode: req.CustomerCode,
				Name:         req.Name,
				PhoneNumber:  req.PhoneNumber,
				VerifyToken:  token,
				Status:       "approved", // Pre-approved so it's ready to be added to groups and shown in dropdowns
				CreatedAt:    now,
				UpdatedAt:    now,
			}
			if err := db.DB.Create(&customer).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_create_customer_mapping", "details": err.Error()})
				return
			}
		} else {
			// Found - update phone number, name, and ensure status is approved
			customer.PhoneNumber = req.PhoneNumber
			customer.Name = req.Name
			customer.Status = "approved"
			customer.UpdatedAt = now
			if err := db.DB.Model(&customer).Where("tenant_id = ?", tenantID).
				Select("phone_number", "name", "status", "updated_at").Updates(&customer).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_update_customer_mapping", "details": err.Error()})
				return
			}
		}

		c.JSON(http.StatusOK, customer)
	}
}

func crmGenerateVerifyToken() string { return pkg.NewVerifyToken() }

func normalizeZaloWhitelistMemberUserIDs(staff []models.ZaloWhitelist, limit int) []string {
	if limit <= 0 {
		return []string{}
	}

	seen := make(map[string]bool, len(staff))
	members := make([]string, 0, len(staff))
	for _, item := range staff {
		userID := strings.TrimSpace(item.ZaloUserID)
		if userID == "" || seen[userID] {
			continue
		}
		seen[userID] = true
		members = append(members, userID)
		if len(members) >= limit {
			break
		}
	}
	return members
}

func ListGMFPackages(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Query("channel_id")

	var channel models.Channel
	var err error
	if channelID != "" {
		err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", channelID, tenantID, "zalo_oa", true).First(&channel).Error
	} else {
		err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
	}
	if err != nil {
		c.JSON(http.StatusOK, []interface{}{}) // Return empty if no Zalo OA
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
		return
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
		return
	}

	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

	assets, err := adapter.GetGMFQuota(c.Request.Context())
	if err != nil {
		envAsset := os.Getenv("ZALO_OA_GMF_ASSET_ID")
		if envAsset != "" {
			c.JSON(http.StatusOK, []channels.GMFAssetInfo{
				{
					AssetID:    envAsset,
					AssetType:  "Mặc định (ENV)",
					TotalGroup: 999,
					UsedGroup:  0,
				},
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_gmf_packages", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, assets)
}

func InviteGMFGroupCustomer(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var req struct {
		CustomerID string `json:"customer_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}

	// 1. Fetch group
	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	if group.BotInternal {
		c.JSON(http.StatusBadRequest, gin.H{"error": "internal_group"})
		return
	}
	if group.ZaloGroupLink == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_has_no_zalo_link"})
		return
	}

	// 2. Fetch customer
	var customer models.ZaloCustomer
	if err := db.DB.Where("id = ? AND tenant_id = ?", req.CustomerID, tenantID).First(&customer).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "customer_not_found"})
		return
	}
	if customer.ZaloUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "customer_not_linked_zalo"})
		return
	}

	// 3. Send message via Zalo OA
	var channel models.Channel
	var err error
	if group.ChannelID != "" {
		err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
	} else {
		err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "zalo_oa_channel_not_found"})
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
		return
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
		return
	}

	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

	inviteMsg := fmt.Sprintf("Mời quý khách tham gia nhóm chat hỗ trợ: %s\nLiên kết tham gia: %s", group.Name, group.ZaloGroupLink)
	if err := adapter.SendMessage(c.Request.Context(), customer.ZaloUserID, inviteMsg); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_send_invite_message", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "invite_sent"})
}

func ListGroupMembers(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	// 1. Fetch group
	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}

	if group.ZaloGroupID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_not_linked_to_zalo"})
		return
	}

	// 2. Fetch credentials
	var channel models.Channel
	var err error
	if group.ChannelID != "" {
		err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
	} else {
		err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "zalo_oa_not_configured"})
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
		return
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
		return
	}

	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

	// Parse query params for pagination
	offsetStr := c.DefaultQuery("offset", "0")
	countStr := c.DefaultQuery("count", "50")
	offset, _ := strconv.Atoi(offsetStr)
	count, _ := strconv.Atoi(countStr)
	if count > 50 {
		count = 50
	}

	// 3. Fetch members from Zalo GMF
	zaloMembers, err := adapter.GetGMFGroupMembers(c.Request.Context(), group.ZaloGroupID, offset, count)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_zalo_members", "details": err.Error()})
		return
	}

	// 4. Fetch all active staff in the tenant to identify who is an employee
	var staff []models.ZaloWhitelist
	if err := db.DB.Where("tenant_id = ? AND status = ? AND zalo_user_id <> ''", tenantID, "active").Find(&staff).Error; err != nil {
		log.Printf("[crm] failed to fetch whitelist: %v", err)
	}

	staffMap := make(map[string]bool)
	for _, s := range staff {
		staffMap[strings.TrimSpace(s.ZaloUserID)] = true
	}

	// Fetch all approved customers in this tenant to match their customer_code
	var customers []models.ZaloCustomer
	if err := db.DB.Where("tenant_id = ? AND status = ? AND zalo_user_id <> ''", tenantID, "approved").Find(&customers).Error; err != nil {
		log.Printf("[crm] failed to fetch customers: %v", err)
	}

	customerMap := make(map[string]models.ZaloCustomer)
	for _, cust := range customers {
		customerMap[strings.TrimSpace(cust.ZaloUserID)] = cust
	}

	// Categorize members
	var responseEmployees []interface{}
	var responseCustomers []interface{}

	for _, member := range zaloMembers {
		// If it's the OA itself (has oa_id), categorize it as employee/admin.
		// Since OA is not a customer, we should exclude it from customers. Let's classify it as employee.
		if member.OAID != "" {
			responseEmployees = append(responseEmployees, gin.H{
				"oa_id":       member.OAID,
				"name":        member.Name,
				"avatar":      member.Avatar,
				"is_oa":       true,
				"is_employee": true,
			})
			continue
		}

		uID := strings.TrimSpace(member.UserID)
		if uID == "" {
			continue
		}

		// Check if it is an employee
		if staffMap[uID] {
			responseEmployees = append(responseEmployees, gin.H{
				"zalo_user_id": uID,
				"name":         member.Name,
				"avatar":       member.Avatar,
				"is_employee":  true,
			})
		} else {
			// Check if we have this customer in database to append customer_code
			customerCode := ""
			dbCustomerID := ""
			if cust, ok := customerMap[uID]; ok {
				customerCode = cust.CustomerCode
				dbCustomerID = cust.ID
			}

			responseCustomers = append(responseCustomers, gin.H{
				"zalo_user_id":  uID,
				"id":            dbCustomerID, // use DB customer ID so actions like remove still work
				"name":          member.Name,
				"avatar":        member.Avatar,
				"customer_code": customerCode,
				"is_employee":   false,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"employees": responseEmployees,
		"customers": responseCustomers,
	})
}

func ListGroupPendingInvites(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	// 1. Fetch group
	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}

	if group.ZaloGroupID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_not_linked_to_zalo"})
		return
	}
	if group.BotInternal {
		c.JSON(http.StatusBadRequest, gin.H{"error": "internal_group_customers_forbidden"})
		return
	}

	// 2. Fetch credentials
	var channel models.Channel
	var err error
	if group.ChannelID != "" {
		err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
	} else {
		err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "zalo_oa_not_configured"})
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
		return
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
		return
	}

	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

	// Parse query params for pagination
	offsetStr := c.DefaultQuery("offset", "0")
	countStr := c.DefaultQuery("count", "50")
	offset, _ := strconv.Atoi(offsetStr)
	count, _ := strconv.Atoi(countStr)
	if count > 50 {
		count = 50
	}

	// Fetch pending invites
	pendingInvites, err := adapter.GetGMFGroupPendingInvites(c.Request.Context(), group.ZaloGroupID, offset, count)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_pending_invites", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, pendingInvites)
}

func AcceptGroupPendingInvite(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var req struct {
		MemberUserIDs []string `json:"member_user_ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	// 1. Fetch group
	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}
	if group.BotInternal {
		c.JSON(http.StatusBadRequest, gin.H{"error": "internal_group_customers_forbidden"})
		return
	}

	if group.ZaloGroupID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_not_linked_to_zalo"})
		return
	}

	// 2. Fetch credentials
	var channel models.Channel
	var err error
	if group.ChannelID != "" {
		err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
	} else {
		err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "zalo_oa_not_configured"})
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
		return
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
		return
	}

	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

	if err := adapter.AcceptGMFGroupPendingInvites(c.Request.Context(), group.ZaloGroupID, req.MemberUserIDs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_accept_invite", "details": err.Error()})
		return
	}

	// Link only customers whose independently verified shops already cover the
	// group's full scope. Accepting a native Zalo invite never grants a code.
	var customers []models.ZaloCustomer
	if err := db.DB.Where("zalo_user_id IN ? AND tenant_id = ? AND status = ?", req.MemberUserIDs, tenantID, "approved").Find(&customers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_link_group_customers"})
		return
	}
	tx := db.DB.WithContext(c.Request.Context()).Begin()
	defer tx.Rollback()
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ? AND bot_internal = ?", tenantID, group.ID, false).Take(&group).Error; err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "group_changed"})
		return
	}
	if _, err := linkEligibleCRMGroupCustomers(tx, tenantID, group, customers); err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_link_group_customers"})
		return
	}
	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_link_group_customers"})
		return
	}

	realtime.Publish(context.WithoutCancel(c.Request.Context()), tenantID, realtime.EventCRMGroupMembersUpdated)
	c.JSON(http.StatusOK, gin.H{"message": "invite_accepted"})
}

func RejectGroupPendingInvite(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	groupID := c.Param("id")

	var req struct {
		MemberUserIDs []string `json:"member_user_ids" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	// 1. Fetch group
	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "group_not_found"})
		return
	}

	if group.ZaloGroupID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_not_linked_to_zalo"})
		return
	}

	// 2. Fetch credentials
	var channel models.Channel
	var err error
	if group.ChannelID != "" {
		err = db.DB.Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", group.ChannelID, tenantID, "zalo_oa", true).First(&channel).Error
	} else {
		err = db.DB.Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true).First(&channel).Error
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "zalo_oa_not_configured"})
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_decrypt_channel_credentials"})
		return
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_parse_channel_credentials"})
		return
	}

	adapter := zalotoken.NewAdapter(channel.ID, zaloCreds, cfg.EncryptionKey)

	if err := adapter.RejectGMFGroupPendingInvites(c.Request.Context(), group.ZaloGroupID, req.MemberUserIDs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_reject_invite", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "invite_rejected"})
}

// GetListTenNhomVthh - GET /crm/list-ten-nhom-vthh
// Returns the list of unique product groups from the product cache.
// Returns HTTP 400 Bad Request with error: "product_cache_not_synced" if cache not found.
func GetListTenNhomVthh(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	refresh := c.Query("refresh") == "true"

	if !refresh {
		var s models.AppSetting
		err := db.DB.Where("tenant_id = ? AND setting_key = 'list_ten_nhom_vthh'", tenantID).First(&s).Error
		if err == nil && s.ValuePlain != "" {
			var groups []string
			if err := json.Unmarshal([]byte(s.ValuePlain), &groups); err == nil {
				c.JSON(http.StatusOK, groups)
				return
			}
			// Fallback split by comma if not valid JSON
			parts := strings.Split(s.ValuePlain, ",")
			var cleanedParts []string
			for _, p := range parts {
				trimmed := strings.TrimSpace(p)
				if trimmed != "" {
					cleanedParts = append(cleanedParts, trimmed)
				}
			}
			if len(cleanedParts) > 0 {
				c.JSON(http.StatusOK, cleanedParts)
				return
			}
		}
	}

	// Dynamic fallback: query unique groups directly from Astra DB product cache
	uniqueGroups, err := fetchUniqueGroupsFromAstraDB(c.Request.Context(), tenantID)
	if err == nil && len(uniqueGroups) > 0 {
		// Save to app_settings cache for faster future lookups
		groupJSON, errMarshal := json.Marshal(uniqueGroups)
		if errMarshal == nil {
			var setting models.AppSetting
			errFind := db.DB.Where("tenant_id = ? AND setting_key = 'list_ten_nhom_vthh'", tenantID).First(&setting).Error
			if errFind == nil {
				db.DB.Model(&setting).Updates(map[string]interface{}{
					"value_plain": string(groupJSON),
					"updated_at":  time.Now(),
				})
			} else {
				db.DB.Create(&models.AppSetting{
					ID:         pkg.NewUUID(),
					TenantID:   tenantID,
					SettingKey: "list_ten_nhom_vthh",
					ValuePlain: string(groupJSON),
					CreatedAt:  time.Now(),
					UpdatedAt:  time.Now(),
				})
			}
		}

		c.JSON(http.StatusOK, uniqueGroups)
		return
	}

	c.JSON(http.StatusBadRequest, gin.H{
		"error":   "product_cache_not_synced",
		"message": "Danh mục sản phẩm chưa được đồng bộ. Vui lòng chạy Job đồng bộ danh mục sản phẩm trước.",
	})
}

// GetListNhanHieu - GET /crm/list-nhan-hieu
// Returns the list of unique brands (nhãn hiệu) from the local product cache —
// the same source (cached_products) the brand boundary filter matches against,
// so the admin's options always align with what is actually filterable.
// Returns HTTP 400 with error "product_cache_not_synced" when the cache is empty.
func GetListNhanHieu(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	refresh := c.Query("refresh") == "true"

	if !refresh {
		var s models.AppSetting
		err := db.DB.Where("tenant_id = ? AND setting_key = 'list_nhan_hieu'", tenantID).First(&s).Error
		if err == nil && s.ValuePlain != "" {
			var brands []string
			if err := json.Unmarshal([]byte(s.ValuePlain), &brands); err == nil {
				c.JSON(http.StatusOK, brands)
				return
			}
		}
	}

	var brands []string
	err := db.DB.WithContext(c.Request.Context()).
		Model(&models.CachedProduct{}).
		Distinct("nhan_hieu_name").
		Where("tenant_id = ? AND nhan_hieu_name <> ''", tenantID).
		Order("nhan_hieu_name ASC").
		Pluck("nhan_hieu_name", &brands).Error
	if err == nil && len(brands) > 0 {
		if brandJSON, errMarshal := json.Marshal(brands); errMarshal == nil {
			var setting models.AppSetting
			if errFind := db.DB.Where("tenant_id = ? AND setting_key = 'list_nhan_hieu'", tenantID).First(&setting).Error; errFind == nil {
				db.DB.Model(&setting).Updates(map[string]interface{}{
					"value_plain": string(brandJSON),
					"updated_at":  time.Now(),
				})
			} else {
				db.DB.Create(&models.AppSetting{
					ID:         pkg.NewUUID(),
					TenantID:   tenantID,
					SettingKey: "list_nhan_hieu",
					ValuePlain: string(brandJSON),
					CreatedAt:  time.Now(),
					UpdatedAt:  time.Now(),
				})
			}
		}
		c.JSON(http.StatusOK, brands)
		return
	}

	c.JSON(http.StatusBadRequest, gin.H{
		"error":   "product_cache_not_synced",
		"message": "Danh mục sản phẩm chưa được đồng bộ. Vui lòng chạy Job đồng bộ danh mục sản phẩm trước.",
	})
}

// fetchUniqueGroupsFromAstraDB queries unique product groups cached in Astra DB.
func fetchUniqueGroupsFromAstraDB(ctx context.Context, tenantID string) ([]string, error) {
	// 1. Load Astra DB credentials
	cfg, _ := config.Load()
	apiEndpoint := cfg.AstraDBAPIEndpoint
	token := cfg.AstraDBToken

	keyspace := "cache_product"
	if cfg.AstraDBKeyspace != "" {
		keyspace = cfg.AstraDBKeyspace
	}

	collection := "erp_product_bbi"
	if cfg.AstraDBProductCollection != "" {
		collection = cfg.AstraDBProductCollection
	}

	var endpointSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_api_endpoint").First(&endpointSetting).Error; err == nil && endpointSetting.ValuePlain != "" {
		apiEndpoint = endpointSetting.ValuePlain
	}
	var tokenSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_token").First(&tokenSetting).Error; err == nil {
		if len(tokenSetting.ValueEncrypted) > 0 {
			if decrypted, err := pkg.Decrypt(tokenSetting.ValueEncrypted, cfg.EncryptionKey); err == nil {
				token = string(decrypted)
			}
		} else if tokenSetting.ValuePlain != "" {
			token = tokenSetting.ValuePlain
		}
	}
	var keyspaceSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_keyspace").First(&keyspaceSetting).Error; err == nil && keyspaceSetting.ValuePlain != "" {
		keyspace = keyspaceSetting.ValuePlain
	}
	var collectionSetting models.AppSetting
	if err := db.DB.Where("tenant_id = ? AND setting_key = ?", tenantID, "astradb_product_collection").First(&collectionSetting).Error; err == nil && collectionSetting.ValuePlain != "" {
		collection = collectionSetting.ValuePlain
	}

	if apiEndpoint == "" || token == "" {
		return nil, fmt.Errorf("Astra DB is not configured")
	}

	url := fmt.Sprintf("%s/api/json/v1/%s/%s", apiEndpoint, keyspace, collection)

	groupMap := make(map[string]bool)
	var uniqueGroups []string
	pageState := ""

	// Loop to fetch all pages (limit to 100 pages / 100k items safety cap)
	for page := 0; page < 100; page++ {
		options := map[string]interface{}{
			"limit": 1000,
		}
		if pageState != "" {
			options["pageState"] = pageState
		}

		payload := map[string]interface{}{
			"find": map[string]interface{}{
				"filter": map[string]interface{}{},
				"projection": map[string]interface{}{
					"LIST_TEN_NHOM_VTHH": 1,
					"list_ten_nhom_vthh": 1,
				},
				"options": options,
			},
		}

		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal payload: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(bodyBytes))
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Token", token)

		client := &http.Client{Timeout: 15 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("execute HTTP post: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			return nil, fmt.Errorf("HTTP status %d", resp.StatusCode)
		}

		var astraResp struct {
			Data struct {
				Documents     []map[string]interface{} `json:"documents"`
				NextPageState string                   `json:"nextPageState"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&astraResp); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}

		if len(astraResp.Errors) > 0 {
			return nil, fmt.Errorf("Astra DB error: %s", astraResp.Errors[0].Message)
		}

		// Process this page of documents
		for _, doc := range astraResp.Data.Documents {
			val, ok := doc["LIST_TEN_NHOM_VTHH"]
			if !ok || val == nil {
				val, ok = doc["list_ten_nhom_vthh"]
			}
			if ok && val != nil {
				var listTenNhomVthh string
				switch v := val.(type) {
				case string:
					listTenNhomVthh = v
				case []interface{}:
					if len(v) > 1 {
						if s, ok := v[1].(string); ok {
							listTenNhomVthh = s
						}
					} else if len(v) > 0 {
						listTenNhomVthh = fmt.Sprintf("%v", v[0])
					}
				default:
					listTenNhomVthh = fmt.Sprintf("%v", val)
				}

				if listTenNhomVthh != "" {
					parts := strings.Split(listTenNhomVthh, ",")
					for _, part := range parts {
						trimmed := strings.TrimSpace(part)
						if trimmed != "" && !groupMap[trimmed] {
							groupMap[trimmed] = true
							uniqueGroups = append(uniqueGroups, trimmed)
						}
					}
				}
			}
		}

		pageState = astraResp.Data.NextPageState
		if pageState == "" {
			break
		}
	}

	return uniqueGroups, nil
}

func cachedProvince(province *string) string {
	if province == nil {
		return ""
	}
	return *province
}

// cachedProvinceCode is the national code of a cached province. Rows cached
// before codes were stored get it from the directory by name.
func cachedProvinceCode(province, code string) string {
	if code != "" || province == "" {
		return code
	}
	if known, ok := geo.ProvinceByName(province); ok {
		return known.CodeString()
	}
	return ""
}
