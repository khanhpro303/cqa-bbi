package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ZaloWhitelistResponse struct {
	ID          string                `json:"id"`
	TenantID    string                `json:"tenant_id"`
	ChannelID   string                `json:"channel_id"`
	UserID      string                `json:"user_id"`
	UserName    string                `json:"user_name,omitempty"`
	UserEmail   string                `json:"user_email,omitempty"`
	ZaloUserID  string                `json:"zalo_user_id"`
	Name        string                `json:"name"`
	Avatar      string                `json:"avatar"`
	VerifyToken string                `json:"verify_token,omitempty"`
	Status      string                `json:"status"`
	CreatedAt   time.Time             `json:"created_at"`
	UpdatedAt   time.Time             `json:"updated_at"`
	Channel     *zaloWhitelistChannel `json:"channel,omitempty"`
}

type zaloWhitelistChannel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ChannelType string `json:"channel_type"`
	IsActive    bool   `json:"is_active"`
}

// InternalWorkAssigneeOption represents an active Zalo whitelist staff member
// that has been mapped to a tenant system user for internal work assignment.
type InternalWorkAssigneeOption struct {
	WhitelistID string `json:"whitelist_id"`
	UserID      string `json:"user_id"`
	ZaloUserID  string `json:"zalo_user_id"`
	Name        string `json:"name"`
	Avatar      string `json:"avatar,omitempty"`
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name,omitempty"`
	UserName    string `json:"user_name,omitempty"`
	UserEmail   string `json:"user_email,omitempty"`
}

func buildZaloWhitelistResponse(item models.ZaloWhitelist, usersByID map[string]TenantUserResponse) ZaloWhitelistResponse {
	resp := ZaloWhitelistResponse{
		ID:         item.ID,
		TenantID:   item.TenantID,
		ChannelID:  item.ChannelID,
		ZaloUserID: item.ZaloUserID,
		Name:       item.Name,
		Avatar:     item.Avatar,
		Status:     item.Status,
		CreatedAt:  item.CreatedAt,
		UpdatedAt:  item.UpdatedAt,
	}
	if item.Status == "pending" {
		resp.VerifyToken = item.VerifyToken
	}
	if channel := item.Channel; channel != nil {
		resp.Channel = &zaloWhitelistChannel{
			ID: channel.ID, Name: channel.Name, ChannelType: channel.ChannelType, IsActive: channel.IsActive,
		}
	}
	if userID := strings.TrimSpace(item.UserID); userID != "" {
		if user, ok := usersByID[userID]; ok {
			resp.UserID = user.UserID
			resp.UserName = user.Name
			resp.UserEmail = user.Email
		}
	}
	return resp
}

func ListZaloWhitelist(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := strings.TrimSpace(c.Query("channel_id"))
	statusFilter := strings.TrimSpace(c.Query("status"))
	mappedFilter := strings.TrimSpace(c.Query("mapped"))

	var list []models.ZaloWhitelist
	query := db.DB.WithContext(c.Request.Context()).
		Preload("Channel", "tenant_id = ?", tenantID).Where("tenant_id = ?", tenantID)
	if channelID != "" {
		query = query.Where("channel_id = ?", channelID)
	}
	if statusFilter != "" {
		query = query.Where("status = ?", statusFilter)
	}
	if mappedFilter == "true" || mappedFilter == "1" {
		query = query.Where("user_id <> ''")
	}

	if err := query.Order("created_at DESC").Find(&list).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_whitelist"})
		return
	}

	usersByID, err := loadTenantUsersByID(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}

	results := make([]ZaloWhitelistResponse, 0, len(list))
	for _, item := range list {
		resp := buildZaloWhitelistResponse(item, usersByID)
		if (mappedFilter == "true" || mappedFilter == "1") && resp.UserID == "" {
			continue
		}
		if !middleware.IsTenantManager(c) {
			resp.VerifyToken = ""
			resp.UserName = ""
			resp.UserEmail = ""
		}
		results = append(results, resp)
	}

	c.JSON(http.StatusOK, results)
}

func ListInternalWorkAssigneeOptions(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	conn := db.DB.WithContext(ctx)

	var list []models.ZaloWhitelist
	if err := conn.Preload("Channel", "tenant_id = ?", tenantID).
		Where("tenant_id = ? AND status = ? AND user_id <> ''", tenantID, "active").
		Order("name ASC, created_at ASC").
		Find(&list).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_fetch_whitelist"})
		return
	}

	usersByID, err := loadTenantUsersByID(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}

	// Each option is one Zalo account: it keeps that account's photo unless the
	// person chose an avatar of their own.
	ownAvatars, err := db.OwnUserAvatars(conn, slices.Collect(maps.Keys(usersByID))...)
	if err != nil {
		log.Printf("assignee options: tenant=%s: load avatars: %v", tenantID, err)
	}

	options := make([]InternalWorkAssigneeOption, 0, len(list))
	for _, item := range list {
		user, ok := usersByID[strings.TrimSpace(item.UserID)]
		if !ok {
			continue
		}
		channelName := ""
		if item.Channel != nil {
			channelName = item.Channel.Name
		}
		displayName := strings.TrimSpace(item.Name)
		if displayName == "" {
			displayName = strings.TrimSpace(user.Name)
		}
		if displayName == "" {
			displayName = user.Email
		}
		options = append(options, InternalWorkAssigneeOption{
			WhitelistID: item.ID,
			UserID:      user.UserID,
			ZaloUserID:  strings.TrimSpace(item.ZaloUserID),
			Name:        displayName,
			Avatar:      firstNonEmpty(ownAvatars[user.UserID], personalZaloMemberAvatar(item.Avatar)),
			ChannelID:   item.ChannelID,
			ChannelName: channelName,
			UserName:    user.Name,
			UserEmail:   user.Email,
		})
	}
	slices.SortFunc(options, func(a, b InternalWorkAssigneeOption) int {
		if cmp := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.ChannelName, b.ChannelName); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.WhitelistID, b.WhitelistID)
	})

	c.JSON(http.StatusOK, options)
}

func AddZaloWhitelist(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		ZaloUserID string `json:"zalo_user_id" binding:"required"`
		Name       string `json:"name" binding:"required"`
		ChannelID  string `json:"channel_id" binding:"required"`
		UserID     string `json:"user_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	req.ZaloUserID = strings.TrimSpace(req.ZaloUserID)
	req.Name = strings.TrimSpace(req.Name)
	req.ChannelID = strings.TrimSpace(req.ChannelID)
	req.UserID = strings.TrimSpace(req.UserID)
	if req.ZaloUserID == "" || req.Name == "" || req.ChannelID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !validateWhitelistChannel(c, tenantID, req.ChannelID) {
		return
	}

	usersByID, err := loadTenantUsersByID(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}
	if req.UserID != "" {
		if _, ok := usersByID[req.UserID]; !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_user"})
			return
		}
	}

	ctx := c.Request.Context()
	// Check if already whitelisted (active) for this tenant and channel
	var existing models.ZaloWhitelist
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_id = ? AND zalo_user_id = ? AND status = ?", tenantID, req.ChannelID, req.ZaloUserID, "active").First(&existing).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "user_already_whitelisted"})
		return
	}

	avatarURL := bestEffortZaloWhitelistAvatar(ctx, tenantID, req.ChannelID, req.ZaloUserID)
	now := time.Now()
	item := models.ZaloWhitelist{
		ID:         uuid.New().String(),
		TenantID:   tenantID,
		ChannelID:  req.ChannelID,
		UserID:     req.UserID,
		ZaloUserID: req.ZaloUserID,
		Name:       req.Name,
		Avatar:     avatarURL,
		Status:     "active",
		CreatedAt:  now,
		UpdatedAt:  now,
	}

	actor := staffName(c)
	if err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		if req.UserID != "" {
			return backfillInternalWorkForWhitelist(tx, item, usersByID[req.UserID], actor)
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_add_whitelist"})
		return
	}

	realtime.Publish(ctx, tenantID, realtime.EventZaloWhitelistUpdated)
	c.JSON(http.StatusCreated, buildZaloWhitelistResponse(item, usersByID))
}

func InviteZaloWhitelist(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		Name      string `json:"name" binding:"required"`
		ChannelID string `json:"channel_id" binding:"required"`
		UserID    string `json:"user_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.ChannelID = strings.TrimSpace(req.ChannelID)
	req.UserID = strings.TrimSpace(req.UserID)
	if req.Name == "" || req.ChannelID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if !validateWhitelistChannel(c, tenantID, req.ChannelID) {
		return
	}

	usersByID, err := loadTenantUsersByID(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}
	if req.UserID != "" {
		if _, ok := usersByID[req.UserID]; !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_user"})
			return
		}
	}

	// Generate verification token (6 random uppercase alphanumeric characters)
	token := generateVerifyToken()

	now := time.Now()
	item := models.ZaloWhitelist{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		ChannelID:   req.ChannelID,
		UserID:      req.UserID,
		Name:        req.Name,
		VerifyToken: token,
		Status:      "pending",
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	if err := db.DB.WithContext(c.Request.Context()).Create(&item).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_create_invite"})
		return
	}

	realtime.Publish(c.Request.Context(), tenantID, realtime.EventZaloWhitelistUpdated)
	c.JSON(http.StatusCreated, buildZaloWhitelistResponse(item, usersByID))
}

func validateWhitelistChannel(c *gin.Context, tenantID, channelID string) bool {
	var channel models.Channel
	err := db.DB.WithContext(c.Request.Context()).Select("id").
		Where("id = ? AND tenant_id = ?", channelID, tenantID).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_channel"})
		return false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_channel_failed"})
		return false
	}
	return true
}

var errMemoryOwnerUnconfirmed = errors.New("whose personal memories are on this staff record is not known")

func UpdateZaloWhitelistUser(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := strings.TrimSpace(c.Param("id"))

	var req struct {
		UserID string `json:"user_id"`
		// SamePerson: whoever taught the AI on this Zalo before is the person of
		// user_id, so their personal memories come along. Asked for (409) only
		// when there are such memories.
		SamePerson *bool `json:"same_person"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	userID := strings.TrimSpace(req.UserID)

	usersByID, err := loadTenantUsersByID(tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}
	if userID != "" {
		if _, ok := usersByID[userID]; !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_user"})
			return
		}
	}

	ctx := c.Request.Context()
	actor := staffName(c)
	var item models.ZaloWhitelist
	var taught int64
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ?", id, tenantID).First(&item).Error; err != nil {
			return err
		}
		if userID != "" && userID != item.UserID && hasHandlerTable(tx, &models.AgentMemory{}) {
			var err error
			if taught, err = agentmemory.TaughtBeforeLink(ctx, tx, tenantID, item.ID, userID); err != nil {
				return err
			}
			if taught > 0 {
				if req.SamePerson == nil {
					return errMemoryOwnerUnconfirmed
				}
				if err := agentmemory.Relink(ctx, tx, tenantID, item.ID, item.UserID, userID, *req.SamePerson); err != nil {
					return err
				}
			}
		}
		now := time.Now()
		status := item.Status
		if status == models.ZaloWhitelistRevoked && userID != "" {
			status = "active"
			if item.ZaloUserID == "" {
				status = "pending" // the invite was never scanned
			}
		}
		if err := tx.Model(&item).Updates(map[string]any{
			"user_id":    userID,
			"status":     status,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		item.UserID = userID
		item.Status = status
		item.UpdatedAt = now
		if userID != "" && item.Status == "active" {
			if err := backfillInternalWorkForWhitelist(tx, item, usersByID[userID], actor); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "record_not_found"})
		return
	}
	if errors.Is(err, errMemoryOwnerUnconfirmed) {
		c.JSON(http.StatusConflict, gin.H{"error": "memory_owner_unconfirmed", "taught": taught})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_update_whitelist"})
		return
	}
	if taught > 0 {
		agentmemory.Changed(tenantID)
	}

	var channel models.Channel
	if item.ChannelID != "" {
		if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", item.ChannelID, tenantID).First(&channel).Error; err == nil {
			item.Channel = &channel
		}
	}

	detail := fmt.Sprintf("Hủy liên kết người dùng hệ thống cho whitelist %s", item.Name)
	if userID != "" {
		user := usersByID[userID]
		detail = fmt.Sprintf("Liên kết whitelist %s với người dùng %s (%s)", item.Name, user.Name, user.Email)
		if taught > 0 && *req.SamePerson {
			detail += fmt.Sprintf(", kèm %d ghi nhớ cá nhân (cùng một người)", taught)
		} else if taught > 0 {
			detail += fmt.Sprintf(", không kèm %d ghi nhớ cá nhân của người trước", taught)
		}
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "zalo_whitelist.user_mapped", "zalo_whitelist", item.ID, detail, "", c.ClientIP())
	realtime.Publish(ctx, tenantID, realtime.EventZaloWhitelistUpdated)
	c.JSON(http.StatusOK, buildZaloWhitelistResponse(item, usersByID))
}

func DeleteZaloWhitelist(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("id")

	result := db.DB.WithContext(c.Request.Context()).Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.ZaloWhitelist{})
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "record_not_found"})
		return
	}

	realtime.Publish(c.Request.Context(), tenantID, realtime.EventZaloWhitelistUpdated)
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

func backfillInternalWorkForWhitelist(tx *gorm.DB, item models.ZaloWhitelist, user TenantUserResponse, actor string) error {
	if item.ID == "" || item.UserID == "" || item.Status != "active" {
		return nil
	}
	if !hasHandlerTable(tx, &models.CustomerCase{}) {
		return nil
	}
	query := tx.Select("id", "tenant_id", "assignee_zalo_id", "assignee_name").
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND case_kind = ? AND assignee_id = ''", item.TenantID, casework.Kind)

	var matchClauses []string
	var matchArgs []any
	matchClauses = append(matchClauses, "assignee_whitelist_id = ?")
	matchArgs = append(matchArgs, item.ID)

	if zaloID := strings.TrimSpace(item.ZaloUserID); zaloID != "" {
		if strings.TrimSpace(item.ChannelID) != "" {
			matchClauses = append(matchClauses, "((channel_id = ? OR channel_id = '') AND assignee_zalo_id = ?)")
			matchArgs = append(matchArgs, item.ChannelID, zaloID)
		} else {
			matchClauses = append(matchClauses, "assignee_zalo_id = ?")
			matchArgs = append(matchArgs, zaloID)
		}
	}
	if hasHandlerTable(tx, &models.PersonalZaloIdentityLink{}) {
		subquery := tx.Session(&gorm.Session{NewDB: true}).
			Model(&models.PersonalZaloIdentityLink{}).
			Select("1").
			Where("personal_zalo_identity_links.tenant_id = customer_cases.tenant_id").
			Where("personal_zalo_identity_links.channel_id = customer_cases.channel_id").
			Where("personal_zalo_identity_links.kind = ? AND personal_zalo_identity_links.target_id = ?", "staff", item.ID).
			Where("personal_zalo_identity_links.verified_at IS NOT NULL").
			Where("personal_zalo_identity_links.sender_id = customer_cases.assignee_zalo_id")
		matchClauses = append(matchClauses, "EXISTS (?)")
		matchArgs = append(matchArgs, subquery)
	}
	query = query.Where("("+strings.Join(matchClauses, " OR ")+")", matchArgs...)

	var cases []models.CustomerCase
	if err := query.Find(&cases).Error; err != nil {
		return err
	}
	name := firstNonEmpty(strings.TrimSpace(item.Name), strings.TrimSpace(user.Name), user.Email)
	for _, work := range cases {
		if err := tx.Model(&work).UpdateColumns(map[string]any{
			"assignee_id":           user.UserID,
			"assignee_whitelist_id": item.ID,
			"assignee_name":         name,
		}).Error; err != nil {
			return err
		}
		if err := customercases.AddEventTx(tx, work, "assign", actor, "Liên kết người phụ trách: "+name); err != nil {
			return err
		}
	}
	return nil
}

func bestEffortZaloWhitelistAvatar(ctx context.Context, tenantID, channelID, zaloUserID string) string {
	if channelID == "" || zaloUserID == "" {
		return ""
	}
	var channel models.Channel
	if err := db.DB.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?", channelID, tenantID, "zalo_oa", true).
		First(&channel).Error; err != nil {
		return ""
	}
	cfg, err := config.Load()
	if err != nil || cfg == nil || len(cfg.EncryptionKey) == 0 {
		return ""
	}
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return ""
	}
	var creds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &creds); err != nil {
		return ""
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	adapter := zalotoken.NewAdapter(channel.ID, creds, cfg.EncryptionKey)
	profile, err := adapter.FetchUserProfile(fetchCtx, zaloUserID)
	if err != nil || profile == nil {
		return ""
	}
	return personalZaloMemberAvatar(profile.Avatar)
}

func generateVerifyToken() string { return pkg.NewVerifyToken() }
