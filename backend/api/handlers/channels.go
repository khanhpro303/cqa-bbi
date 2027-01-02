package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/contracts"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/messengerjourney"
	"github.com/vietbui/chat-quality-agent/messengerlabels"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Shared HTTP client with timeout for external API calls
var httpClientWithTimeout = &http.Client{Timeout: 30 * time.Second}

type CreateChannelRequest struct {
	ChannelType string          `json:"channel_type" binding:"required,oneof=zalo_oa facebook personal_zalo_import instagram shopee"`
	Name        string          `json:"name" binding:"required,min=2,max=255"`
	Credentials json.RawMessage `json:"credentials"` // JSON: varies by type
	Metadata    string          `json:"metadata"`
}

type ChannelResponse struct {
	ID                        string                               `json:"id"`
	TenantID                  string                               `json:"tenant_id"`
	ChannelType               string                               `json:"channel_type"`
	Name                      string                               `json:"name"`
	ExternalID                string                               `json:"external_id"`
	AvatarURL                 string                               `json:"avatar_url,omitempty"`
	IsActive                  bool                                 `json:"is_active"`
	SupportsAutoReply         bool                                 `json:"supports_auto_reply"`
	AutoReplyEnabled          bool                                 `json:"auto_reply_enabled"`
	HasLegacyLangflowOverride bool                                 `json:"has_legacy_langflow_override,omitempty"`
	Metadata                  string                               `json:"metadata"`
	LastSyncAt                *time.Time                           `json:"last_sync_at"`
	LastSyncStatus            string                               `json:"last_sync_status"`
	ConversationCount         int64                                `json:"conversation_count"`
	ImportEndpoint            string                               `json:"import_endpoint,omitempty"`
	ImportEndpointInternal    string                               `json:"import_endpoint_internal,omitempty"`
	ImportSecret              string                               `json:"import_secret,omitempty"`
	ImportSecretMasked        string                               `json:"import_secret_masked,omitempty"`
	AccountOwners             []contracts.PersonalZaloAccountOwner `json:"account_owners,omitempty"`
	// StaffAccount: the account is a staff member's own Zalo, StaffOwner's.
	StaffAccount bool      `json:"staff_account,omitempty"`
	StaffOwner   string    `json:"staff_owner,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

func ListChannels(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	var channels []models.Channel
	db.DB.Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&channels)

	// Get conversation counts per channel
	type countResult struct {
		ChannelID string
		Count     int64
	}
	var counts []countResult
	db.DB.Model(&models.Conversation{}).
		Select("channel_id, COUNT(*) as count").
		Where("tenant_id = ?", tenantID).
		Group("channel_id").
		Scan(&counts)
	countMap := make(map[string]int64)
	for _, c := range counts {
		countMap[c.ChannelID] = c.Count
	}

	staffOwners, err := db.StaffZaloOwners(db.DB.WithContext(c.Request.Context()), channels...)
	if err != nil {
		log.Printf("channels: tenant=%s: load the owners of staff accounts: %v", tenantID, err)
	}
	ownerNames := loadAgentTaskUserNames(c.Request.Context(), slices.Collect(maps.Values(staffOwners)))

	results := make([]ChannelResponse, len(channels))
	for i, ch := range channels {
		results[i] = channelToResponse(ch)
		results[i].StaffOwner = ownerNames[staffOwners[ch.ID]]
		if ch.ChannelType == "personal_zalo_import" && !canReadPersonalZaloSalesAssignment(c) {
			results[i].Metadata = redactPersonalZaloSalesAssignmentMetadata(results[i].Metadata)
		}
		results[i].ConversationCount = countMap[ch.ID]
	}
	if cfg, err := config.Load(); err == nil {
		enrichPersonalZaloAvatars(c.Request.Context(), tenantID, results, cfg.PersonalZaloGatewayBaseURL)
		facebookPageAvatars.enrich(c.Request.Context(), cfg, channels, results)
	}
	c.JSON(http.StatusOK, results)
}

const personalZaloListAvatarTimeout = 2 * time.Second

func enrichPersonalZaloAvatars(ctx context.Context, tenantID string, channels []ChannelResponse, gatewayBaseURL string) {
	var channelIDs []string
	for _, ch := range channels {
		if ch.ChannelType == "personal_zalo_import" {
			channelIDs = append(channelIDs, ch.ID)
		}
	}
	avatars := personalZaloChannelAvatars(ctx, tenantID, channelIDs, gatewayBaseURL)
	for i := range channels {
		if avatar := avatars[channels[i].ID]; avatar != "" {
			channels[i].AvatarURL = avatar
		}
	}
}

func personalZaloChannelAvatars(ctx context.Context, tenantID string, channelIDs []string, gatewayBaseURL string) map[string]string {
	if len(channelIDs) == 0 || strings.TrimSpace(gatewayBaseURL) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	lookupCtx, cancel := context.WithTimeout(ctx, personalZaloListAvatarTimeout)
	defer cancel()

	accounts, err := listPersonalZaloGatewayAccountsContext(lookupCtx, gatewayBaseURL)
	if err != nil {
		log.Printf("[channels] list personal Zalo avatars failed: %v", err)
		return nil
	}

	avatars := make(map[string]string, len(channelIDs))
	for _, id := range channelIDs {
		if account := findPersonalZaloGatewayAccount(accounts, tenantID, id); account != nil {
			if avatar := strings.TrimSpace(account.AvatarURL); avatar != "" {
				avatars[id] = avatar
			}
		}
	}
	return avatars
}

func CreateChannel(c *gin.Context) {
	var req CreateChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	tenantID := middleware.GetTenantID(c)
	if req.Metadata != "" {
		metadata, err := decodeMetadataObject(req.Metadata)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_metadata"})
			return
		}
		if !mayWriteLegacyChannelLangflow(c, metadata) || refuseAccountOwnersMetadata(c, metadata) {
			return
		}
		if _, exists := metadata[personalzaloalerts.ConfirmedGroupsKey]; exists {
			c.JSON(http.StatusBadRequest, gin.H{"error": "personal_zalo_alert_confirmation_required"})
			return
		}
		if req.ChannelType == "personal_zalo_import" || req.ChannelType == "zalo_oa" {
			if err := validateChannelZaloRecipients(c.Request.Context(), tenantID, metadata); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_zalo_notification_recipient", "details": err.Error()})
				return
			}
		}
		if req.ChannelType == "personal_zalo_import" && !validPersonalZaloSyncInterval(metadata) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_sync_interval"})
			return
		}
		patch, err := checkPersonalZaloInternbotMetadata(req.ChannelType, metadata)
		if err != nil || (patch.Enabled != nil && *patch.Enabled) || (patch.SupervisorGroupID != nil && *patch.SupervisorGroupID != "") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_personal_zalo_internbot_settings"})
			return
		}
		if patch.present() && !canManagePersonalZaloBotMode(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "insufficient_role"})
			return
		}
		if patch.present() {
			config, err := planPersonalZaloInternbotUpdate(personalZaloInternbotConfig{Mode: personalZaloChatbotMode}, patch, true, false)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_personal_zalo_internbot_settings"})
				return
			}
			writePersonalZaloInternbotConfig(metadata, config)
			encoded, _ := json.Marshal(metadata)
			req.Metadata = string(encoded)
		}
	}

	if req.ChannelType != "personal_zalo_import" && len(req.Credentials) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "credentials_required"})
		return
	}
	if req.ChannelType == "personal_zalo_import" && len(req.Credentials) == 0 {
		req.Credentials = json.RawMessage(`{}`)
	}

	normalizedCreds, err := normalizeCreateChannelCredentials(req.ChannelType, req.Credentials)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_credentials", "details": err.Error()})
		return
	}
	req.Credentials = normalizedCreds

	// Encrypt credentials
	cfg, _ := config.Load()
	encrypted, err := pkg.Encrypt([]byte(req.Credentials), cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "encryption_failed"})
		return
	}

	// For Facebook: exchange user/system token for Page Access Token
	credentialsToStore := encrypted
	externalID := ""
	channelName := req.Name

	if req.ChannelType == "facebook" {
		var fbCreds struct {
			PageID      string `json:"page_id"`
			AccessToken string `json:"access_token"`
		}
		if err := json.Unmarshal(req.Credentials, &fbCreds); err == nil && fbCreds.AccessToken != "" {
			// Try to exchange for page token via /me/accounts
			// If PageID provided, find that specific page; otherwise first page
			pageID, pageToken, pageName, exchangeErr := getFBPageToken(fbCreds.AccessToken, fbCreds.PageID)
			if exchangeErr == nil {
				// Exchange succeeded — use the page token
				fbCreds.PageID = pageID
				fbCreds.AccessToken = pageToken
				if pageName != "" {
					channelName = pageName
				}
				externalID = pageID

				updatedCreds, _ := json.Marshal(fbCreds)
				credentialsToStore, err = pkg.Encrypt(updatedCreds, cfg.EncryptionKey)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "encryption_failed"})
					return
				}
			} else if fbCreds.PageID != "" {
				// Exchange failed but PageID provided — token might already be a Page Token
				log.Printf("[channels] getFBPageToken failed for page %s, using token as-is: %v", fbCreds.PageID, exchangeErr)
				externalID = fbCreds.PageID
			} else {
				// No PageID and exchange failed — cannot proceed
				c.JSON(http.StatusBadRequest, gin.H{"error": exchangeErr.Error()})
				return
			}
		}
	}

	if channels.IsPancake(req.ChannelType) {
		creds, stored, ok := pancakePageCredentials(c, cfg, tenantID, req.ChannelType, "", req.Credentials)
		if !ok {
			return
		}
		externalID, credentialsToStore = creds.PageID, stored
	}

	now := time.Now()
	channel := models.Channel{
		ID:                   pkg.NewUUID(),
		TenantID:             tenantID,
		ChannelType:          req.ChannelType,
		Name:                 channelName,
		ExternalID:           externalID,
		CredentialsEncrypted: credentialsToStore,
		IsActive:             true,
		Metadata: func() string {
			if req.Metadata != "" {
				return req.Metadata
			}
			return "{}"
		}(),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if channel.ChannelType == "zalo_oa" {
		// The form that connects an OA has no keyword field: start with the
		// system's, so that a new OA never answers strangers unasked.
		channel.Metadata, _ = engine.WithOpeningKeyword(channel.Metadata, cfg.ChatbotSessionKeyword)
	}
	if channel.ChannelType == "personal_zalo_import" {
		reserved, err := containsPersonalZaloSalesAssignmentMetadata(channel.Metadata)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_metadata", "details": err.Error()})
			return
		}
		if reserved {
			c.JSON(http.StatusForbidden, gin.H{"error": "reserved_metadata_key"})
			return
		}
	}

	if err := db.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&channel).Error; err != nil || !channels.IsPancake(channel.ChannelType) {
			return err
		}
		return pancakelabels.ConnectPage(tx, channel)
	}); err != nil {
		if channels.IsPancake(channel.ChannelType) && isMySQLDuplicateEntry(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "pancake_page_connected", "details": pancakePageTaken})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "create_channel_failed"})
		return
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "channel.create", "channel", channel.ID,
		fmt.Sprintf("Tạo kênh '%s' (loại: %s)", channel.Name, channel.ChannelType), "", c.ClientIP())

	resp := channelToResponse(channel)
	if channel.ChannelType == "personal_zalo_import" && !canReadPersonalZaloSalesAssignment(c) {
		resp.Metadata = redactPersonalZaloSalesAssignmentMetadata(resp.Metadata)
	}
	enrichPersonalZaloImportResponse(c, &resp, channel, cfg, true)
	c.JSON(http.StatusCreated, resp)
}

func GetChannel(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}

	resp := channelToResponse(channel)
	if channel.ChannelType == "personal_zalo_import" && !canReadPersonalZaloSalesAssignment(c) {
		resp.Metadata = redactPersonalZaloSalesAssignmentMetadata(resp.Metadata)
	}
	cfg, _ := config.Load()
	enrichPersonalZaloImportResponse(c, &resp, channel, cfg, true)
	if cfg != nil && channel.ChannelType == "facebook" {
		results := []ChannelResponse{resp}
		facebookPageAvatars.enrich(c.Request.Context(), cfg, []models.Channel{channel}, results)
		resp.AvatarURL = results[0].AvatarURL
	}
	var convCount int64
	db.DB.Model(&models.Conversation{}).Where("channel_id = ? AND tenant_id = ?", channelID, tenantID).Count(&convCount)
	resp.ConversationCount = convCount
	c.JSON(http.StatusOK, resp)
}

func UpdateChannel(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}

	var req struct {
		Name             string `json:"name" binding:"omitempty,min=2,max=255"`
		IsActive         *bool  `json:"is_active"`
		AutoReplyEnabled *bool  `json:"auto_reply_enabled"`
		Metadata         string `json:"metadata"`
		// PageToken is a new token to the same Page, for the channels CQA has
		// through Pancake.
		PageToken string `json:"page_access_token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	updates := map[string]interface{}{"updated_at": time.Now()}
	if req.Name != "" {
		updates["name"] = req.Name
	}
	if req.IsActive != nil {
		updates["is_active"] = *req.IsActive
	}
	autoReplyColumn := "auto_reply_enabled"
	if channel.ChannelType == "personal_zalo_import" {
		autoReplyColumn = "personal_zalo_auto_reply_enabled"
	}
	if req.AutoReplyEnabled != nil {
		if !channelSupportsAutoReply(channel.ChannelType) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "auto_reply_not_supported"})
			return
		}
		updates[autoReplyColumn] = *req.AutoReplyEnabled
	}
	// A deactivated channel must never auto-reply: deactivating forces auto-reply off.
	// Reactivating does not auto-enable it (must be turned on explicitly).
	if req.IsActive != nil && !*req.IsActive {
		updates[autoReplyColumn] = false
	}
	if req.PageToken != "" {
		if !channels.IsPancake(channel.ChannelType) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		cfg, err := config.Load()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "configuration unavailable"})
			return
		}
		raw, _ := json.Marshal(channels.PancakeCredentials{PageID: channel.ExternalID, PageToken: req.PageToken})
		_, stored, ok := pancakePageCredentials(c, cfg, tenantID, channel.ChannelType, channel.ID, raw)
		if !ok {
			return
		}
		updates["credentials_encrypted"] = stored
	}
	var internbotPatch personalZaloInternbotPatch
	if req.Metadata != "" {
		incoming, err := decodeMetadataObject(req.Metadata)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_metadata", "details": err.Error()})
			return
		}
		if !mayWriteLegacyChannelLangflow(c, incoming) || refuseAccountOwnersMetadata(c, incoming) {
			return
		}
		if _, reserved := incoming[personalZaloSalesAssignmentKey]; reserved {
			c.JSON(http.StatusForbidden, gin.H{"error": "reserved_metadata_key"})
			return
		}
		internbotPatch, err = checkPersonalZaloInternbotMetadata(channel.ChannelType, incoming)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_personal_zalo_internbot_settings"})
			return
		}
		if channel.ChannelType == "personal_zalo_import" || channel.ChannelType == "zalo_oa" {
			if err := validateChannelZaloRecipients(c.Request.Context(), tenantID, incoming); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_zalo_notification_recipient", "details": err.Error()})
				return
			}
		}
		metadata := req.Metadata
		switch channel.ChannelType {
		case "personal_zalo_import":
			if !validPersonalZaloSyncInterval(incoming) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_sync_interval"})
				return
			}
			merged, err := mergeChannelMetadata(channel.Metadata, req.Metadata)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_metadata", "details": err.Error()})
				return
			}
			if err := validatePersonalZaloChatbotMetadata(c.Request.Context(), channel, merged); err != nil {
				code := "invalid_personal_zalo_chatbot_settings"
				switch {
				case errors.Is(err, personalzaloalerts.ErrGroupUnavailable):
					code = "personal_zalo_alert_group_unavailable"
				case errors.Is(err, personalzaloalerts.ErrConfirmationRequired):
					code = "personal_zalo_alert_confirmation_required"
				}
				c.JSON(http.StatusBadRequest, gin.H{"error": code, "details": err.Error()})
				return
			}

			if errKey, err := normalizeInternalWorkAlertMetadata(c.Request.Context(), channel, merged); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": errKey, "details": err.Error()})
				return
			}
			if err := normalizePersonalZaloAlertConfirmations(channel, merged, canManagePersonalZaloBotMode(c)); err != nil {
				if errors.Is(err, errPersonalZaloAlertConfirmationForbidden) {
					c.JSON(http.StatusForbidden, gin.H{"error": "personal_zalo_alert_confirmation_forbidden"})
				} else {
					c.JSON(http.StatusBadRequest, gin.H{"error": "personal_zalo_alert_confirmation_required"})
				}
				return
			}
			out, _ := json.Marshal(merged)
			metadata = string(out)
		case "zalo_oa":
			// Merge incoming keys over existing so the campaign-alert config
			// (campaign_alerts_enabled / campaign_alert_group_id) never clobbers
			// other zalo_oa metadata.
			merged, err := mergeChannelMetadata(channel.Metadata, req.Metadata)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_metadata", "details": err.Error()})
				return
			}
			if gid, _ := merged["campaign_alert_group_id"].(string); strings.TrimSpace(gid) != "" {
				if err := validateAlertGroup(tenantID, strings.TrimSpace(gid), channel.ID); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_alert_group", "details": err.Error()})
					return
				}
			}
			if gid, _ := merged["handover_alert_group_id"].(string); strings.TrimSpace(gid) != "" {
				if _, _, err := engine.ResolveInternalAlertGroup(c.Request.Context(), channel, strings.TrimSpace(gid), "", "", merged); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_handover_alert_group", "details": err.Error()})
					return
				}
			}
			if err := validateColleagueQuiet(merged); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_colleague_quiet_minutes", "details": err.Error()})
				return
			}
			if errKey, err := normalizeComplaintSettings(c.Request.Context(), channel, merged); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": errKey, "details": err.Error()})
				return
			}
			if errKey, err := normalizeInternalWorkAlertMetadata(c.Request.Context(), channel, merged); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": errKey, "details": err.Error()})
				return
			}
			out, _ := json.Marshal(merged)
			metadata = string(out)
		default:
			// The other channels replace metadata. Keep omitted legacy
			// Langflow fields, which responses deliberately omit.
			existing, err := decodeMetadataObject(channel.Metadata)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_metadata", "details": err.Error()})
				return
			}
			provided := make(map[string]bool)
			for key := range incoming {
				if legacy := canonicalLegacyChannelLangflowKey(key); legacy != "" {
					provided[legacy] = true
				}
			}
			for key, value := range existing {
				if legacy := canonicalLegacyChannelLangflowKey(key); legacy != "" && !provided[legacy] {
					incoming[key] = value
				}
			}
			out, _ := json.Marshal(incoming)
			metadata = string(out)
		}
		updates["metadata"] = metadata
	}

	chatbotOn := req.AutoReplyEnabled != nil && *req.AutoReplyEnabled && !channelAutoReplyEnabled(channel)
	if channel.ChannelType == "personal_zalo_import" {
		if (req.AutoReplyEnabled != nil || internbotPatch.present()) && !canManagePersonalZaloBotMode(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "insufficient_role"})
			return
		}
		internbotOn := internbotPatch.Enabled != nil && *internbotPatch.Enabled && channelBot(channel) != personalZaloInternbotMode
		if (chatbotOn || internbotOn) && refuseWhileAgentsOff(c) {
			return
		}
		ctx := c.Request.Context()
		changed, err := updatePersonalZaloAutoReply(ctx, channel, updates, internbotPatch)
		switch {
		case errors.Is(err, errInvalidPersonalZaloInternbotSettings):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_personal_zalo_internbot_settings"})
			return
		case errors.Is(err, errStaffZaloNoBot):
			c.JSON(http.StatusConflict, gin.H{"error": "staff_account_no_bot", "details": "Đây là Zalo riêng của nhân viên nên không bật bot được. Chuyển về Zalo công ty trước ở trang chi tiết kênh."})
			return
		case errors.Is(err, errPersonalZaloInternbotEnableSeparately):
			c.JSON(http.StatusConflict, gin.H{"error": "internbot_enable_separately"})
			return
		case errors.Is(err, errPersonalZaloInternbotGroupUnavailable):
			c.JSON(http.StatusConflict, gin.H{"error": "internbot_supervisor_unavailable"})
			return
		case errors.Is(err, errPersonalZaloRosterConflict):
			c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_roster_conflict"})
			return
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
			return
		case err != nil:
			log.Printf("[personal-zalo] auto-reply update for channel %s failed: %v", channelID, err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_roster_unavailable"})
			return
		}
		if changed || req.AutoReplyEnabled != nil || req.IsActive != nil || internbotPatch.Mode != nil ||
			(req.Name != "" && req.Name != channel.Name) {
			realtime.Publish(ctx, tenantID, realtime.EventPersonalZaloApprovalsUpdated)
		}
	} else {
		if chatbotOn && refuseWhileAgentsOff(c) {
			return
		}
		result := db.DB.Model(&models.Channel{}).Where("id = ? AND tenant_id = ?", channelID, tenantID).Updates(updates)
		if result.RowsAffected == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
			return
		}
	}
	if req.PageToken != "" {
		if err := pancakelabels.ConnectPage(db.DB.WithContext(c.Request.Context()), channel); err != nil {
			// Only what is new waits for the next channel sync.
			log.Printf("[channels] Pancake page of channel %s: %v", channelID, err)
		}
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "channel.credentials_updated", "channel", channelID,
			fmt.Sprintf("Đổi Page access token Pancake của kênh '%s'", channel.Name), "", c.ClientIP())
	}

	// Audit: ghi lại thay đổi toggle (cũ→mới). `channel` vẫn giữ giá trị cũ vì Updates dùng map.
	uid, uemail, ip := middleware.GetUserID(c), middleware.GetUserEmail(c), c.ClientIP()
	if req.IsActive != nil && *req.IsActive != channel.IsActive {
		db.LogActivity(tenantID, uid, uemail, "channel.toggle_active", "channel", channelID,
			fmt.Sprintf("Channel '%s': is_active %v→%v", channel.Name, channel.IsActive, *req.IsActive), "", ip)
	}
	// auto_reply có thể đổi trực tiếp hoặc bị ép tắt khi vô hiệu hóa kênh (xem nhánh ở trên).
	oldAutoReply := channelAutoReplyEnabled(channel)
	newAutoReply := oldAutoReply
	if enabled, ok := updates[autoReplyColumn].(bool); ok {
		newAutoReply = enabled
	}
	if newAutoReply != oldAutoReply {
		db.LogActivity(tenantID, uid, uemail, "channel.toggle_auto_reply", "channel", channelID,
			fmt.Sprintf("Channel '%s': auto_reply %v→%v", channel.Name, oldAutoReply, newAutoReply), "", ip)
	}

	c.JSON(http.StatusOK, gin.H{"message": "updated"})
}

// mergeChannelMetadata decodes existing + incoming channel metadata JSON and
// returns the merge with incoming keys winning. Either side may be empty.
func mergeChannelMetadata(existingRaw, incomingRaw string) (map[string]interface{}, error) {
	existing, err := decodeMetadataObject(existingRaw)
	if err != nil {
		return nil, fmt.Errorf("existing metadata: %w", err)
	}
	incoming, err := decodeMetadataObject(incomingRaw)
	if err != nil {
		return nil, fmt.Errorf("incoming metadata: %w", err)
	}
	for k, v := range incoming {
		existing[k] = v
	}
	return existing, nil
}

// normalizeComplaintSettings checks the complaint case settings in merged
// Zalo channel metadata: complaint_resolved_days is a whole number of days
// (1-90) and every complaint stream is valid and alerts a usable group.
func normalizeComplaintSettings(ctx context.Context, channel models.Channel, merged map[string]interface{}) (string, error) {
	if v, ok := merged[customercases.MetaResolvedDays]; ok && v != nil {
		days, isNum := v.(float64)
		if !isNum || days != float64(int(days)) || days < 1 || days > customercases.MaxResolvedDays {
			return "invalid_complaint_resolved_days", fmt.Errorf("complaint_resolved_days must be 1-%d", customercases.MaxResolvedDays)
		}
	}
	if raw, ok := merged[customercases.MetaStreams]; ok {
		streams, err := customercases.NormalizeStreams(raw)
		if err != nil {
			return "invalid_complaint_streams", err
		}
		for _, s := range streams {
			if s.AlertGroupID == "" && s.PersonalZaloGroupID == "" {
				continue
			}
			if _, err := customercases.ResolveComplaintGroup(ctx, channel, s.AlertGroupID, s.PersonalZaloGroupID, "", merged); err != nil {
				return "invalid_complaint_stream_group", fmt.Errorf("%s: %w", s.Name, err)
			}
		}
		if streams == nil {
			streams = []customercases.Stream{}
		}
		merged[customercases.MetaStreams] = streams
	}
	fallbackGroup, err := normalizeOptionalMetadataID(merged, customercases.MetaFallbackGroup, 36)
	if err != nil {
		return "invalid_complaint_fallback_group", err
	}
	fallbackPersonalGroup, err := normalizeOptionalMetadataID(merged, customercases.MetaFallbackPersonalGroup, 64)
	if err != nil {
		return "invalid_complaint_fallback_group", err
	}
	if fallbackGroup != "" && fallbackPersonalGroup != "" {
		return "invalid_complaint_fallback_group", errors.New("choose one complaint fallback group")
	}
	if fallbackGroup != "" || fallbackPersonalGroup != "" {
		if _, err := customercases.ResolveComplaintGroup(ctx, channel, fallbackGroup, fallbackPersonalGroup, "", merged); err != nil {
			return "invalid_complaint_fallback_group", err
		}
	}
	return "", nil
}

func normalizeOptionalMetadataID(metadata map[string]interface{}, key string, maxLen int) (string, error) {
	raw, exists := metadata[key]
	if !exists {
		return "", nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%s must be text up to %d characters", key, maxLen)
	}
	value = strings.TrimSpace(value)
	if len(value) > maxLen {
		return "", fmt.Errorf("%s must be text up to %d characters", key, maxLen)
	}
	metadata[key] = value
	return value, nil
}

// validateAlertGroup ensures the campaign-alert recipient group exists for the
// tenant and is linked to a Zalo group, so alerts can actually be delivered.
func validateAlertGroup(tenantID, groupID, channelID string) error {
	var group models.CRMGroup
	if err := db.DB.Where("id = ? AND tenant_id = ?", groupID, tenantID).First(&group).Error; err != nil {
		return fmt.Errorf("alert group not found")
	}
	if channelID != "" && group.ChannelID != "" && group.ChannelID != channelID {
		return fmt.Errorf("alert group belongs to another channel")
	}
	if strings.TrimSpace(group.ZaloGroupID) == "" {
		return fmt.Errorf("alert group has no linked Zalo group")
	}
	return db.CheckInternalZaloGroup(db.DB, tenantID, group.ZaloGroupID)
}

func DeleteChannel(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}

	// Cascade inside one transaction and surface failures: a swallowed FK error
	// used to return "deleted" while the channel row survived, so it came back
	// on reload.
	var convIDs []string
	var paused []models.Campaign
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		if paused, err = pauseChannelCampaigns(tx, tenantID, channelID); err != nil {
			return fmt.Errorf("pause campaigns: %w", err)
		}
		convIDs, err = deleteChannelCascade(tx, tenantID, channelID)
		return err
	})
	if err != nil {
		log.Printf("[channels] delete channel %s failed: %v", channelID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "channel_delete_failed", "message": "Không xoá được kênh, vui lòng thử lại"})
		return
	}
	// Local attachment files go only after the DB commit succeeded.
	for _, convID := range convIDs {
		os.RemoveAll(filepath.Join("/var/lib/cqa/files", tenantID, convID))
	}

	// A personal Zalo channel's gateway account would otherwise keep
	// listening and posting imports for a channel that no longer exists.
	// Best effort: the channel is already gone, and an unreachable gateway
	// now pauses the orphaned account itself on the first rejected import.
	if channel.ChannelType == "personal_zalo_import" {
		realtime.Publish(c.Request.Context(), tenantID, realtime.EventPersonalZaloApprovalsUpdated)
		if cfg, err := config.Load(); err == nil && cfg.PersonalZaloGatewayBaseURL != "" {
			if n, err := deletePersonalZaloGatewayAccounts(cfg.PersonalZaloGatewayBaseURL, tenantID, channelID); err != nil {
				log.Printf("[channels] delete channel %s: removing personal Zalo gateway accounts failed after %d: %v", channelID, n, err)
			} else if n > 0 {
				log.Printf("[channels] delete channel %s: removed %d personal Zalo gateway account(s)", channelID, n)
			}
		}
	}

	if len(paused) > 0 {
		reloadCampaignScheduler()
	}
	for _, campaign := range paused {
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "campaign.auto_paused", "campaign", campaign.ID,
			fmt.Sprintf("Chiến dịch '%s' tự chuyển sang tạm dừng: kênh gửi đã bị xoá", campaign.Name), "", c.ClientIP())
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "channel.delete", "channel", channelID, "Deleted channel: "+channel.Name, "", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// pauseChannelCampaigns pauses the active campaigns that send through the
// channel and returns them. They keep their settings, so another channel can be
// picked before they are turned on again.
func pauseChannelCampaigns(tx *gorm.DB, tenantID, channelID string) ([]models.Campaign, error) {
	var campaigns []models.Campaign
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "name").
		Where("tenant_id = ? AND channel_id = ? AND status = ?", tenantID, channelID, "active").
		Find(&campaigns).Error; err != nil || len(campaigns) == 0 {
		return nil, err
	}
	ids := make([]string, len(campaigns))
	for i := range campaigns {
		ids[i] = campaigns[i].ID
	}
	return campaigns, tx.Model(&models.Campaign{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).
		Update("status", "paused").Error
}

// deleteChannelCascade removes a channel and every row that references it, in
// FK-safe order. CRM groups survive with channel_id cleared; OA-bound employee
// whitelist entries (zalo_user_id is per-OA) are removed with their group links.
func deleteChannelCascade(tx *gorm.DB, tenantID, channelID string) ([]string, error) {
	if err := eraseChannelJourneySubjects(tx, tenantID, channelID, "cqa_channel_delete"); err != nil {
		return nil, fmt.Errorf("erase Messenger journeys: %w", err)
	}
	if err := tx.Where("tenant_id = ? AND channel_id = ?", tenantID, channelID).Delete(&models.MessengerIntakeAttribution{}).Error; err != nil {
		return nil, fmt.Errorf("delete Messenger intake attribution: %w", err)
	}
	var convIDs []string
	if err := tx.Model(&models.Conversation{}).Where("channel_id = ? AND tenant_id = ?", channelID, tenantID).Pluck("id", &convIDs).Error; err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	if len(convIDs) > 0 {
		if err := tx.Where("conversation_id IN ? AND tenant_id = ?", convIDs, tenantID).Delete(&models.Message{}).Error; err != nil {
			return nil, fmt.Errorf("delete messages: %w", err)
		}
	}
	if err := tx.Where("channel_id = ? AND tenant_id = ?", channelID, tenantID).Delete(&models.Conversation{}).Error; err != nil {
		return nil, fmt.Errorf("delete conversations: %w", err)
	}
	if err := forgetInbox(tx, tenantID, convIDs); err != nil {
		return nil, fmt.Errorf("delete inbox: %w", err)
	}
	if err := tx.Unscoped().Model(&models.CRMGroup{}).Where("channel_id = ? AND tenant_id = ?", channelID, tenantID).Update("channel_id", nil).Error; err != nil {
		return nil, fmt.Errorf("detach crm groups: %w", err)
	}
	whitelistIDs := tx.Model(&models.ZaloWhitelist{}).Select("id").Where("channel_id = ? AND tenant_id = ?", channelID, tenantID)
	if err := tx.Where("zalo_whitelist_id IN (?)", whitelistIDs).Delete(&models.CRMGroupEmployee{}).Error; err != nil {
		return nil, fmt.Errorf("delete crm group employees: %w", err)
	}
	if err := tx.Where("channel_id = ? AND tenant_id = ?", channelID, tenantID).Delete(&models.ZaloWhitelist{}).Error; err != nil {
		return nil, fmt.Errorf("delete zalo whitelist: %w", err)
	}
	res := tx.Where("id = ? AND tenant_id = ?", channelID, tenantID).Delete(&models.Channel{})
	if res.Error != nil {
		return nil, fmt.Errorf("delete channel: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, fmt.Errorf("delete channel: no row deleted")
	}
	return convIDs, nil
}

func eraseChannelJourneySubjects(tx *gorm.DB, tenantID, channelID, source string) error {
	type journeySubject struct {
		PageID string
		PSID   string `gorm:"column:psid"`
	}
	subjects := make(map[string]journeySubject)
	addSubject := func(pageID, psid string) {
		pageID, psid = strings.TrimSpace(pageID), strings.TrimSpace(psid)
		if pageID == "" || psid == "" {
			return
		}
		subjects[pageID+"\x00"+psid] = journeySubject{PageID: pageID, PSID: psid}
	}

	var canonical []journeySubject
	if err := tx.Model(&models.MessengerJourneyEvent{}).Select("subject_id,page_id,psid").
		Where("tenant_id = ? AND channel_id = ? AND psid <> ''", tenantID, channelID).
		Group("subject_id,page_id,psid").Scan(&canonical).Error; err != nil {
		return err
	}
	for _, subject := range canonical {
		addSubject(subject.PageID, subject.PSID)
	}

	// Legacy-only customers may never have reached the canonical journal. They
	// still need a redacted tombstone so downstream replicas can erase them.
	var intake []journeySubject
	if err := tx.Model(&models.MessengerIntakeAttribution{}).Select("page_id,psid").
		Where("tenant_id = ? AND channel_id = ? AND psid <> ''", tenantID, channelID).
		Group("page_id,psid").Scan(&intake).Error; err != nil {
		return err
	}
	for _, subject := range intake {
		addSubject(subject.PageID, subject.PSID)
	}

	var channel models.Channel
	channelErr := tx.Select("id,tenant_id,channel_type,external_id").Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error
	if channelErr != nil && channelErr != gorm.ErrRecordNotFound {
		return channelErr
	}
	if channelErr == nil && channel.ChannelType == "facebook" && strings.TrimSpace(channel.ExternalID) != "" {
		var snapshots []models.MessengerLabelSnapshot
		if err := tx.Select("psid").Where("tenant_id = ? AND channel_id = ? AND psid <> ''", tenantID, channelID).Find(&snapshots).Error; err != nil {
			return err
		}
		for _, snapshot := range snapshots {
			addSubject(channel.ExternalID, snapshot.PSID)
		}
		var pancakeSnapshots []models.PancakeLabelSnapshot
		if err := tx.Select("psid").Where("tenant_id = ? AND channel_id = ? AND psid <> ''", tenantID, channelID).Find(&pancakeSnapshots).Error; err != nil {
			return err
		}
		for _, snapshot := range pancakeSnapshots {
			addSubject(channel.ExternalID, snapshot.PSID)
		}
		var conversations []models.Conversation
		if err := tx.Select("id,tenant_id,channel_id,metadata").Where("tenant_id = ? AND channel_id = ?", tenantID, channelID).Find(&conversations).Error; err != nil {
			return err
		}
		for _, conversation := range conversations {
			addSubject(channel.ExternalID, messengerlabels.ParticipantPSID(conversation, channel.ExternalID))
		}
	}

	now := time.Now().UTC()
	subjectKeys := make([]string, 0, len(subjects))
	for key := range subjects {
		subjectKeys = append(subjectKeys, key)
	}
	sort.Strings(subjectKeys)
	for _, key := range subjectKeys {
		subject := subjects[key]
		_, err := messengerjourney.EraseSubject(context.Background(), tx, messengerjourney.EraseInput{
			EventID: "cqa_erase_" + pkg.NewUUID(), TenantID: tenantID, PageID: subject.PageID,
			PSID: subject.PSID, Source: source, ObservedAt: now,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func tenantJourneyChannelIDs(tx *gorm.DB, tenantID string) ([]string, error) {
	ids := make(map[string]struct{})
	collect := func(model any, column string) error {
		var values []string
		if err := tx.Model(model).Where("tenant_id = ? AND "+column+" <> ''", tenantID).Distinct(column).Pluck(column, &values).Error; err != nil {
			return err
		}
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" {
				ids[value] = struct{}{}
			}
		}
		return nil
	}
	for _, source := range []struct {
		model  any
		column string
	}{
		{&models.Channel{}, "id"},
		{&models.MessengerJourneyEvent{}, "channel_id"},
		{&models.MessengerIntakeAttribution{}, "channel_id"},
		{&models.MessengerLabelSnapshot{}, "channel_id"},
		{&models.PancakeLabelSnapshot{}, "channel_id"},
		{&models.Conversation{}, "channel_id"},
	} {
		if err := collect(source.model, source.column); err != nil {
			return nil, err
		}
	}
	result := make([]string, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	sort.Strings(result)
	return result, nil
}

// PurgeChannelConversations deletes all conversations, messages, and evaluation results
// for a channel while keeping the channel itself. Resets last_sync_at so next sync
// fetches everything from scratch.
func PurgeChannelConversations(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}

	var convIDs []string
	var messagesDeleted, convsDeleted int64
	err := db.DB.Transaction(func(tx *gorm.DB) error {
		if err := eraseChannelJourneySubjects(tx, tenantID, channelID, "cqa_channel_purge"); err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND channel_id = ?", tenantID, channelID).Delete(&models.MessengerIntakeAttribution{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Conversation{}).Where("channel_id = ? AND tenant_id = ?", channelID, tenantID).Pluck("id", &convIDs).Error; err != nil {
			return err
		}
		if len(convIDs) > 0 {
			if err := tx.Where("conversation_id IN ? AND tenant_id = ?", convIDs, tenantID).Delete(&models.JobResult{}).Error; err != nil {
				return err
			}
			result := tx.Where("conversation_id IN ? AND tenant_id = ?", convIDs, tenantID).Delete(&models.Message{})
			if result.Error != nil {
				return result.Error
			}
			messagesDeleted = result.RowsAffected
		}
		result := tx.Where("channel_id = ? AND tenant_id = ?", channelID, tenantID).Delete(&models.Conversation{})
		if result.Error != nil {
			return result.Error
		}
		convsDeleted = result.RowsAffected
		if err := forgetInbox(tx, tenantID, convIDs); err != nil {
			return err
		}
		return tx.Model(&channel).Updates(map[string]interface{}{
			"last_sync_at": nil, "last_sync_status": nil, "last_sync_error": "", "sync_retry_state": nil, "updated_at": time.Now(),
		}).Error
	})
	if err != nil {
		log.Printf("[channels] purge channel %s failed: %v", channelID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "channel_purge_failed", "message": "Không xoá được dữ liệu kênh, vui lòng thử lại"})
		return
	}
	for _, convID := range convIDs {
		dir := filepath.Join("/var/lib/cqa/files", tenantID, convID)
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("[sync] failed to remove files dir %s: %v", dir, err)
		}
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c),
		"channel.purge_conversations", "channel", channelID,
		fmt.Sprintf("Purged all conversations: %s (%d conversations, %d messages)", channel.Name, convsDeleted, messagesDeleted),
		"", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{
		"message":               "purged",
		"conversations_deleted": convsDeleted,
		"messages_deleted":      messagesDeleted,
	})
}

func TestChannelConnection(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}

	if channels.IsExternallyManagedImport(channel.ChannelType) {
		testPersonalZaloGatewayConnection(c, channel)
		return
	}

	// Decrypt credentials
	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "decrypt_failed"})
		return
	}

	adapter, err := newChannelAdapterForHealthCheck(channel, credBytes, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Real API round-trip: an expired Zalo access token is rotated here exactly
	// as during sync, so a dead refresh token fails the test instead of the sync.
	ctx, cancel := context.WithTimeout(c.Request.Context(), channelHealthCheckTimeout)
	defer cancel()
	if err := adapter.HealthCheck(ctx); err != nil {
		log.Printf("[channels] health check failed for channel %s (%s): %v", channel.ID, channel.ChannelType, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("Kết nối thất bại: %v", err)})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok", "message": "connection_successful"})
}

const channelHealthCheckTimeout = 30 * time.Second

// newChannelAdapterForHealthCheck builds the adapter used by the connection
// test. Zalo adapters go through the channel token store so a token rotation
// triggered by the test is persisted like any other.
func newChannelAdapterForHealthCheck(channel models.Channel, credBytes []byte, encryptionKey string) (channels.ChannelAdapter, error) {
	if channel.ChannelType != "zalo_oa" {
		return channels.NewAdapter(channel.ChannelType, credBytes)
	}
	var zaloCreds channels.ZaloOACredentials
	if err := json.Unmarshal(credBytes, &zaloCreds); err != nil {
		return nil, fmt.Errorf("invalid zalo_oa credentials: %w", err)
	}
	return zalotoken.NewAdapter(channel.ID, zaloCreds, encryptionKey), nil
}

// signOAuthState creates an HMAC-signed state parameter: "tenantId:channelId:hmac"
func signOAuthState(tenantID, channelID, secret string) string {
	payload := tenantID + ":" + channelID
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))[:16] // short sig
	return payload + ":" + sig
}

// verifyOAuthState verifies an HMAC-signed state parameter. Returns tenantID, channelID or error.
func verifyOAuthState(state, secret string) (string, string, error) {
	parts := strings.SplitN(state, ":", 3)
	if len(parts) != 3 {
		return "", "", fmt.Errorf("invalid state format")
	}
	tenantID, channelID, sig := parts[0], parts[1], parts[2]
	payload := tenantID + ":" + channelID
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))[:16]
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return "", "", fmt.Errorf("invalid state signature")
	}
	return tenantID, channelID, nil
}

// ZaloOAuthCallback handles the OAuth callback from Zalo after user authorizes.
func ZaloOAuthCallback(c *gin.Context) {
	code := c.Query("code")
	state := c.Query("state")

	if code == "" || state == "" {
		redirectWithError(c, "", "Missing code or state")
		return
	}

	cfg, _ := config.Load()
	tenantID, channelID, err := verifyOAuthState(state, cfg.JWTSecret)
	if err != nil {
		log.Printf("[security] invalid OAuth state: %v", err)
		redirectWithError(c, "", "Authorization failed")
		return
	}

	// Load channel to get app_id and app_secret
	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		redirectWithError(c, tenantID, "Channel not found")
		return
	}

	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		log.Printf("[error] decrypt channel %s credentials: %v", channelID, err)
		redirectWithError(c, tenantID, "Authorization failed")
		return
	}

	var creds map[string]string
	if err := json.Unmarshal(credBytes, &creds); err != nil {
		log.Printf("[error] unmarshal channel %s credentials: %v", channelID, err)
		redirectWithError(c, tenantID, "Authorization failed")
		return
	}

	appID := creds["app_id"]
	appSecret := creds["app_secret"]

	// Exchange code for tokens
	callbackURL := fmt.Sprintf("%s/api/v1/channels/zalo/callback", getBaseURL(c))
	tokenResp, err := exchangeZaloCode(code, appID, appSecret, callbackURL)
	if err != nil {
		log.Printf("[error] zalo token exchange for channel %s: %v", channelID, err)
		redirectWithError(c, tenantID, "Token exchange failed")
		return
	}

	// Update channel credentials with tokens
	creds["access_token"] = tokenResp.AccessToken
	creds["refresh_token"] = tokenResp.RefreshToken

	// Fetch OA info to know which OA this token belongs to
	oaID := ""
	if oaInfo, err := fetchZaloOAInfo(tokenResp.AccessToken); err == nil {
		creds["oa_id"] = oaInfo.OAID
		creds["oa_name"] = oaInfo.OAName
		oaID = oaInfo.OAID
	}

	updatedCreds, _ := json.Marshal(creds)
	encrypted, err := pkg.Encrypt(updatedCreds, cfg.EncryptionKey)
	if err != nil {
		redirectWithError(c, tenantID, "Encrypt failed")
		return
	}

	updates := map[string]interface{}{
		"credentials_encrypted": encrypted,
		"updated_at":            time.Now(),
	}
	if oaID != "" {
		updates["external_id"] = oaID
	}
	db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Updates(updates)

	db.LogActivity(tenantID, "", "system", "channel.credentials_updated", "channel", channelID,
		"Đã làm mới token Zalo OA (OAuth callback)", "", c.ClientIP())

	// Redirect back to channel detail page with success
	c.Redirect(http.StatusFound, fmt.Sprintf("/%s/channels/%s?zalo_auth=success", tenantID, channelID))
}

type zaloTokenResponse struct {
	AccessToken  string          `json:"access_token"`
	RefreshToken string          `json:"refresh_token"`
	ExpiresIn    json.RawMessage `json:"expires_in"` // Zalo returns string or int
	Error        json.RawMessage `json:"error"`      // can be int or string
	Message      string          `json:"message"`
}

func (z *zaloTokenResponse) hasError() bool {
	if len(z.Error) == 0 {
		return false
	}
	s := string(z.Error)
	return s != "0" && s != `"0"` && s != ""
}

func exchangeZaloCode(code, appID, appSecret, redirectURI string) (*zaloTokenResponse, error) {
	data := url.Values{}
	data.Set("code", code)
	data.Set("app_id", appID)
	data.Set("grant_type", "authorization_code")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", "https://oauth.zaloapp.com/v4/oa/access_token", strings.NewReader(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("secret_key", appSecret)

	resp, err := httpClientWithTimeout.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	var tokenResp zaloTokenResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return nil, fmt.Errorf("parse token response: %w", err)
	}
	if tokenResp.hasError() {
		return nil, fmt.Errorf("zalo error %s: %s", string(tokenResp.Error), tokenResp.Message)
	}
	if tokenResp.AccessToken == "" {
		return nil, fmt.Errorf("empty access token")
	}

	return &tokenResp, nil
}

type zaloOAInfo struct {
	OAID   string
	OAName string
}

func fetchZaloOAInfo(accessToken string) (*zaloOAInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://openapi.zalo.me/v2.0/oa/getoa", nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("access_token", accessToken)

	resp, err := httpClientWithTimeout.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	var result struct {
		Error   int    `json:"error"`
		Message string `json:"message"`
		Data    struct {
			OAID string `json:"oa_id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	if result.Error != 0 {
		return nil, fmt.Errorf("zalo getoa error %d: %s", result.Error, result.Message)
	}
	return &zaloOAInfo{OAID: result.Data.OAID, OAName: result.Data.Name}, nil
}

func getBaseURL(c *gin.Context) string {
	scheme := "http"
	forwardedProto := strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Proto"), ",")[0])
	if c.Request.TLS != nil || strings.EqualFold(forwardedProto, "https") {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, c.Request.Host)
}

func getInternalBaseURL(c *gin.Context, cfg *config.Config) string {
	if cfg != nil && cfg.AppInternalBaseURL != "" {
		return strings.TrimRight(cfg.AppInternalBaseURL, "/")
	}
	return getBaseURL(c)
}

// ReauthChannel generates an OAuth redirect URL for re-authorizing an existing channel.
func ReauthChannel(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
		return
	}

	cfg, _ := config.Load()
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Decrypt failed"})
		return
	}

	var creds map[string]string
	if err := json.Unmarshal(credBytes, &creds); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Invalid credentials"})
		return
	}

	baseURL := getBaseURL(c)
	state := signOAuthState(tenantID, channelID, cfg.JWTSecret)

	var redirectURL string
	switch channel.ChannelType {
	case "zalo_oa":
		appID := creds["app_id"]
		callbackURL := baseURL + "/api/v1/channels/zalo/callback"
		redirectURL = fmt.Sprintf("https://oauth.zaloapp.com/v4/oa/permission?app_id=%s&redirect_uri=%s&state=%s",
			appID, url.QueryEscape(callbackURL), state)
	case "facebook":
		appID := creds["app_id"]
		pageOAuth := NewFacebookPageOAuthHandler(cfg)
		if pageOAuth.enabled() && strings.TrimSpace(appID) == strings.TrimSpace(cfg.FacebookAppID) {
			pageOAuth.Start(c)
			return
		}
		callbackURL := baseURL + "/api/v1/channels/facebook/callback"
		redirectURL = fmt.Sprintf("https://www.facebook.com/v21.0/dialog/oauth?client_id=%s&redirect_uri=%s&state=%s&scope=pages_show_list,pages_messaging,pages_read_engagement,pages_manage_metadata",
			appID, url.QueryEscape(callbackURL), state)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Channel type does not support re-auth"})
		return
	}

	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "channel.reauth", "channel", channelID,
		fmt.Sprintf("Khởi tạo cấp quyền lại kênh '%s' (loại: %s)", channel.Name, channel.ChannelType), "", c.ClientIP())

	c.JSON(http.StatusOK, gin.H{"redirect_url": redirectURL})
}

func redirectWithError(c *gin.Context, tenantID, message string) {
	path := "/login"
	if tenantID != "" {
		path = fmt.Sprintf("/%s/channels", tenantID)
	}
	c.Redirect(http.StatusFound, fmt.Sprintf("%s?zalo_auth=error&message=%s", path, url.QueryEscape(message)))
}

func SyncChannelNow(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")
	userID := middleware.GetUserID(c)
	userEmail := middleware.GetUserEmail(c)
	clientIP := c.ClientIP()

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}
	if !channel.IsActive {
		c.JSON(http.StatusForbidden, gin.H{
			"error":   "channel_is_inactive",
			"message": "Kênh chat đã tạm dừng hoạt động.",
		})
		return
	}
	if channels.IsExternallyManagedImport(channel.ChannelType) {
		c.JSON(http.StatusConflict, gin.H{
			"error":   "sync_managed_externally",
			"message": "This channel is synced by the personal-zalo gateway.",
		})
		return
	}

	// Mark channel as syncing immediately
	db.DB.Model(&channel).Updates(map[string]interface{}{
		"last_sync_status": "syncing",
		"last_sync_error":  "",
		"updated_at":       time.Now(),
	})

	db.LogActivity(tenantID, userID, userEmail, "channel.sync_now", "channel", channelID,
		fmt.Sprintf("Kích hoạt đồng bộ thủ công kênh '%s'", channel.Name), "", clientIP)

	// Run sync in background to avoid Nginx/proxy gateway timeout
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[security] panic in sync goroutine for channel %s: %v", channel.Name, r)
				db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Updates(map[string]interface{}{
					"last_sync_status": "error",
					"last_sync_error":  fmt.Sprintf("panic: %v", r),
					"updated_at":       time.Now(),
				})
			}
		}()

		cfg, _ := config.Load()
		syncEng := engine.NewSyncEngine(cfg)

		ctx := context.WithValue(context.Background(), "manual_sync", true)
		ctx = context.WithValue(ctx, "user_id", userID)
		ctx = context.WithValue(ctx, "user_email", userEmail)
		ctx = context.WithValue(ctx, "client_ip", clientIP)

		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if err := syncEng.SyncChannel(ctx, channel); err != nil {
			log.Printf("[error] sync channel %s failed: %v", channelID, err)
		}
	}()

	c.JSON(http.StatusAccepted, gin.H{"message": "sync_started"})
}

// FacebookOAuthCallback handles the OAuth callback from Facebook after user authorizes.
func FacebookOAuthCallback(c *gin.Context) {
	code := c.Query("code")
	state := c.Query("state")

	if code == "" || state == "" {
		redirectWithError(c, "", "Missing code or state")
		return
	}

	cfg, _ := config.Load()
	tenantID, channelID, err := verifyOAuthState(state, cfg.JWTSecret)
	if err != nil {
		log.Printf("[security] invalid Facebook OAuth state: %v", err)
		redirectWithError(c, "", "Authorization failed")
		return
	}

	// Load channel to get app_id and app_secret
	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		redirectWithError(c, tenantID, "Channel not found")
		return
	}
	credBytes, err := pkg.Decrypt(channel.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		log.Printf("[error] decrypt channel %s credentials: %v", channelID, err)
		redirectWithError(c, tenantID, "Authorization failed")
		return
	}

	var creds map[string]string
	if err := json.Unmarshal(credBytes, &creds); err != nil {
		log.Printf("[error] unmarshal channel %s credentials: %v", channelID, err)
		redirectWithError(c, tenantID, "Authorization failed")
		return
	}

	appID := creds["app_id"]
	appSecret := creds["app_secret"]

	// Step 1: Exchange code for short-lived user access token
	callbackURL := fmt.Sprintf("%s/api/v1/channels/facebook/callback", getBaseURL(c))
	userToken, err := exchangeFacebookCode(code, appID, appSecret, callbackURL)
	if err != nil {
		log.Printf("[error] facebook token exchange for channel %s: %v", channelID, err)
		redirectWithError(c, tenantID, "Token exchange failed")
		return
	}

	// Step 2: Exchange short-lived token for long-lived user token
	longLivedToken, err := getLongLivedFBToken(appID, appSecret, userToken)
	if err != nil {
		log.Printf("[error] facebook long-lived token for channel %s: %v", channelID, err)
		redirectWithError(c, tenantID, "Token exchange failed")
		return
	}

	// Step 3: Get user's pages and find the page access token
	targetPageID := strings.TrimSpace(channel.ExternalID)
	if targetPageID == "" {
		targetPageID = strings.TrimSpace(creds["page_id"])
	}
	if targetPageID == "" {
		log.Printf("[security] Facebook reauth rejected channel without bound page: channel=%s", channelID)
		redirectWithError(c, tenantID, "Page binding missing")
		return
	}
	pageID, pageToken, pageName, err := getFBPageToken(longLivedToken, targetPageID)
	if err != nil {
		log.Printf("[error] facebook get page token for channel %s: %v", channelID, err)
		redirectWithError(c, tenantID, "Page token retrieval failed")
		return
	}

	// Update channel credentials with page token
	creds["access_token"] = pageToken
	creds["page_id"] = pageID

	updatedCreds, _ := json.Marshal(creds)
	encrypted, err := pkg.Encrypt(updatedCreds, cfg.EncryptionKey)
	if err != nil {
		redirectWithError(c, tenantID, "Encrypt failed")
		return
	}

	db.DB.Model(&models.Channel{}).Where("id = ?", channelID).Updates(map[string]interface{}{
		"credentials_encrypted": encrypted,
		"external_id":           pageID,
		"name":                  pageName,
		"updated_at":            time.Now(),
	})

	db.LogActivity(tenantID, "", "system", "channel.credentials_updated", "channel", channelID,
		"Đã làm mới token Facebook Page (OAuth callback)", "", c.ClientIP())

	// Redirect back to channel detail page with success
	c.Redirect(http.StatusFound, fmt.Sprintf("/%s/channels/%s?fb_auth=success", tenantID, channelID))
}

func exchangeFacebookCode(code, appID, appSecret, redirectURI string) (string, error) {
	apiURL := "https://graph.facebook.com/v21.0/oauth/access_token"
	formData := url.Values{
		"client_id":     {appID},
		"client_secret": {appSecret},
		"redirect_uri":  {redirectURI},
		"code":          {code},
	}

	resp, err := httpClientWithTimeout.PostForm(apiURL, formData)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	if errObj, ok := result["error"].(map[string]interface{}); ok {
		msg, _ := errObj["message"].(string)
		return "", fmt.Errorf("facebook error: %s", msg)
	}
	token, _ := result["access_token"].(string)
	if token == "" {
		return "", fmt.Errorf("empty access token")
	}
	return token, nil
}

func getLongLivedFBToken(appID, appSecret, shortToken string) (string, error) {
	apiURL := fmt.Sprintf("https://graph.facebook.com/v21.0/oauth/access_token?grant_type=fb_exchange_token&client_id=%s&client_secret=%s&fb_exchange_token=%s",
		appID, appSecret, shortToken)

	resp, err := httpClientWithTimeout.Get(apiURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("parse response: %w", err)
	}
	if errObj, ok := result["error"].(map[string]interface{}); ok {
		msg, _ := errObj["message"].(string)
		return "", fmt.Errorf("facebook error: %s", msg)
	}
	token, _ := result["access_token"].(string)
	if token == "" {
		return "", fmt.Errorf("empty long-lived token")
	}
	return token, nil
}

// getFBPageToken exchanges a user token for a page token via /me/accounts.
// If targetPageID is provided, it finds that specific page; otherwise returns the first page.
func getFBPageToken(userToken string, targetPageID string) (pageID, pageToken, pageName string, err error) {
	apiURL := fmt.Sprintf("https://graph.facebook.com/v21.0/me/accounts?access_token=%s&fields=id,name,access_token", userToken)

	resp, err := httpClientWithTimeout.Get(apiURL)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", "", fmt.Errorf("read response: %w", err)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", "", "", fmt.Errorf("parse response: %w", err)
	}
	if errObj, ok := result["error"].(map[string]interface{}); ok {
		msg, _ := errObj["message"].(string)
		return "", "", "", fmt.Errorf("facebook error: %s", msg)
	}

	data, ok := result["data"].([]interface{})
	if !ok || len(data) == 0 {
		return "", "", "", fmt.Errorf("no pages found - make sure you have admin access to a Facebook Page")
	}

	// If targetPageID specified, find that specific page
	if targetPageID != "" {
		for _, item := range data {
			page, _ := item.(map[string]interface{})
			id, _ := page["id"].(string)
			if id == targetPageID {
				pageToken, _ = page["access_token"].(string)
				pageName, _ = page["name"].(string)
				return id, pageToken, pageName, nil
			}
		}
		return "", "", "", fmt.Errorf("page %s not found in your account - make sure you have admin access to this page", targetPageID)
	}

	// No target: use first page
	page, _ := data[0].(map[string]interface{})
	pageID, _ = page["id"].(string)
	pageToken, _ = page["access_token"].(string)
	pageName, _ = page["name"].(string)

	return pageID, pageToken, pageName, nil
}

var legacyChannelLangflowKeys = []string{
	"langflow_api_url", "langflow_api_key", "langflow_flow_id", "langflow_public_flow_id",
}

// Legacy channel runtime settings are decoded into a struct by encoding/json,
// which compares JSON field names case-insensitively.
func canonicalLegacyChannelLangflowKey(key string) string {
	for _, legacy := range legacyChannelLangflowKeys {
		if strings.EqualFold(key, legacy) {
			return legacy
		}
	}
	return ""
}

func mayWriteLegacyChannelLangflow(c *gin.Context, metadata map[string]interface{}) bool {
	if middleware.GetTenantRole(c) == "owner" {
		return true
	}
	for key := range metadata {
		if canonicalLegacyChannelLangflowKey(key) != "" {
			c.JSON(http.StatusForbidden, gin.H{"error": "owner_required_for_legacy_langflow"})
			return false
		}
	}
	return true
}

func channelToResponse(ch models.Channel) ChannelResponse {
	supportsAutoReply := channelSupportsAutoReply(ch.ChannelType) && !ch.StaffZalo()
	metadata := "{}"
	hasLegacyOverride := false
	if parsed, err := decodeMetadataObject(ch.Metadata); err == nil {
		for key, raw := range parsed {
			if canonicalLegacyChannelLangflowKey(key) == "" {
				continue
			}
			if value, ok := raw.(string); ok && strings.TrimSpace(value) != "" {
				hasLegacyOverride = true
			}
			delete(parsed, key)
		}
		clean, _ := json.Marshal(parsed)
		metadata = string(clean)
	}
	return ChannelResponse{
		ID:                        ch.ID,
		TenantID:                  ch.TenantID,
		ChannelType:               ch.ChannelType,
		Name:                      ch.Name,
		ExternalID:                ch.ExternalID,
		IsActive:                  ch.IsActive,
		SupportsAutoReply:         supportsAutoReply,
		StaffAccount:              ch.StaffZalo(),
		AutoReplyEnabled:          supportsAutoReply && channelAutoReplyEnabled(ch),
		HasLegacyLangflowOverride: hasLegacyOverride,
		Metadata:                  metadata,
		LastSyncAt:                ch.LastSyncAt,
		LastSyncStatus:            ch.LastSyncStatus,
		CreatedAt:                 ch.CreatedAt,
	}
}

func channelSupportsAutoReply(channelType string) bool {
	return channelType == "zalo_oa" || channelType == "personal_zalo_import"
}

func channelAutoReplyEnabled(ch models.Channel) bool {
	if ch.ChannelType == "personal_zalo_import" {
		return ch.PersonalZaloAutoReplyEnabled
	}
	return ch.AutoReplyEnabled
}

func normalizeCreateChannelCredentials(channelType string, raw json.RawMessage) (json.RawMessage, error) {
	if channelType != "personal_zalo_import" {
		return raw, nil
	}

	var creds contracts.PersonalZaloImportCredentials
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &creds); err != nil {
			return nil, err
		}
	}
	if creds.ImportSecret == "" {
		secret, err := pkg.GenerateRandomString(32)
		if err != nil {
			return nil, err
		}
		creds.ImportSecret = secret
	}

	normalized, err := json.Marshal(creds)
	if err != nil {
		return nil, err
	}
	return normalized, nil
}

func enrichPersonalZaloImportResponse(c *gin.Context, resp *ChannelResponse, ch models.Channel, cfg *config.Config, includeSecret bool) {
	if resp == nil || ch.ChannelType != "personal_zalo_import" || cfg == nil {
		return
	}

	credBytes, err := pkg.Decrypt(ch.CredentialsEncrypted, cfg.EncryptionKey)
	if err != nil {
		return
	}

	var creds contracts.PersonalZaloImportCredentials
	if err := json.Unmarshal(credBytes, &creds); err != nil || creds.ImportSecret == "" {
		return
	}

	resp.ImportEndpoint = getBaseURL(c) + "/api/internal/imports/personal-zalo"
	resp.ImportEndpointInternal = getInternalBaseURL(c, cfg) + "/api/internal/imports/personal-zalo"
	resp.ImportSecretMasked = pkg.MaskSecret(creds.ImportSecret)
	if includeSecret && canManageChannelCredentials(c) {
		resp.ImportSecret = creds.ImportSecret
	}
	usersByID, err := loadTenantUsersByID(ch.TenantID)
	if err != nil {
		return
	}
	accountOwners, err := decodePersonalZaloAccountOwners(ch.Metadata)
	if err != nil {
		return
	}
	accountOwners, err = normalizePersonalZaloAccountOwners(presentPersonalZaloAccountOwners(accountOwners, usersByID), usersByID)
	if err != nil {
		return
	}
	resp.AccountOwners = accountOwners
}

func canManageChannelCredentials(c *gin.Context) bool {
	if c == nil {
		return false
	}
	role := middleware.GetTenantRole(c)
	if role == "owner" || role == "admin" {
		return true
	}
	var permissions map[string]string
	if err := json.Unmarshal([]byte(c.GetString("tenant_permissions")), &permissions); err != nil {
		return false
	}
	for _, permission := range permissions["channels"] {
		if permission == 'w' {
			return true
		}
	}
	return false
}

func GetChannelSyncHistory(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "10"))
	statusFilter := c.DefaultQuery("status", "")
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 10
	}

	query := db.DB.Model(&models.ActivityLog{}).
		Where("tenant_id = ? AND resource_type = 'channel' AND resource_id = ?", tenantID, channelID).
		Where("action LIKE 'sync.%' OR action LIKE 'import.personal_zalo%'")

	switch statusFilter {
	case "error":
		query = query.Where("action LIKE '%.error%'")
	case "success":
		query = query.Where("action NOT LIKE '%.error%'")
	}

	var total int64
	query.Count(&total)

	var logs []models.ActivityLog
	query.Order("created_at DESC").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&logs)

	c.JSON(http.StatusOK, gin.H{
		"data":     logs,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}
