package handlers

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/contracts"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const personalZaloAccountOwnersKey = "account_owners"

func GetPersonalZaloAccountOwners(c *gin.Context) {
	channel, ok := getPersonalZaloImportChannel(c)
	if !ok {
		return
	}

	usersByID, err := loadTenantUsersByID(channel.TenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}

	owners, err := decodePersonalZaloAccountOwners(channel.Metadata)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "invalid_channel_metadata", "details": err.Error()})
		return
	}

	owners, err = normalizePersonalZaloAccountOwners(presentPersonalZaloAccountOwners(owners, usersByID), usersByID)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "invalid_account_owners", "details": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"account_owners":      owners,
		"staff_account":       channel.StaffZalo(),
		"account_external_id": channel.ExternalID,
	})
}

// PutPersonalZaloAccountOwners is for the Owner and admins (router): whoever
// names the owner of an account decides who writes to customers with it.

func PutPersonalZaloAccountOwners(c *gin.Context) {
	channel, ok := getPersonalZaloImportChannel(c)
	if !ok {
		return
	}

	var req contracts.UpdatePersonalZaloAccountOwnersRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "details": err.Error()})
		return
	}

	usersByID, err := loadTenantUsersByID(channel.TenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}

	owners, err := normalizePersonalZaloAccountOwners(req.AccountOwners, usersByID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_account_owners", "details": err.Error()})
		return
	}

	var latest models.Channel
	if err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var err error
		if latest, err = lockPersonalZaloRosterChannel(tx, channel.TenantID, channel.ID); err != nil {
			return err
		}
		owners = bindPersonalZaloAccountOwner(owners, latest.ExternalID)
		staff := latest.StaffZalo()
		if req.StaffAccount != nil {
			staff = *req.StaffAccount
		}
		if staff && !ownsPersonalZaloAccount(owners, latest.ExternalID) {
			return errStaffZaloNeedsOwner
		}
		if staff && !latest.StaffZalo() {
			if bot, err := personalZaloBotRuns(latest); err != nil || bot {
				return cmp.Or(err, errStaffZaloRunsBot)
			}
		}
		if latest.Metadata, err = encodePersonalZaloAccountOwners(latest.Metadata, owners); err != nil {
			return err
		}
		if latest.Metadata, err = markStaffZalo(latest.Metadata, staff); err != nil {
			return err
		}
		return tx.Model(&latest).Update("metadata", latest.Metadata).Error
	}); err != nil {
		switch {
		case errors.Is(err, errStaffZaloNeedsOwner):
			c.JSON(http.StatusBadRequest, gin.H{"error": "staff_account_needs_owner", "details": "Chọn nhân viên là chủ của Zalo này."})
		case errors.Is(err, errStaffZaloRunsBot):
			c.JSON(http.StatusConflict, gin.H{"error": "staff_account_runs_bot", "details": staffZaloRunsBot})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "update_channel_failed"})
		}
		return
	}

	detail := fmt.Sprintf("Updated personal Zalo account owners for channel: %s", channel.Name)
	if latest.StaffZalo() != channel.StaffZalo() {
		detail += fmt.Sprintf(" (staff_account %v→%v)", channel.StaffZalo(), latest.StaffZalo())
	}
	db.LogActivity(
		channel.TenantID,
		middleware.GetUserID(c),
		middleware.GetUserEmail(c),
		"channel.personal_zalo_account_owners.update",
		"channel",
		channel.ID,
		detail,
		"",
		c.ClientIP(),
	)

	c.JSON(http.StatusOK, gin.H{
		"message":             "updated",
		"account_owners":      owners,
		"staff_account":       latest.StaffZalo(),
		"account_external_id": latest.ExternalID,
	})
}

const staffZaloRunsBot = "Zalo này đang là bot của công ty. Tắt bot trước khi chuyển thành Zalo riêng của nhân viên."

var (
	errStaffZaloNeedsOwner = errors.New("a staff member's own Zalo needs its owner")
	errStaffZaloRunsBot    = errors.New("a bot runs on this Zalo account")
	// errStaffZaloNoBot refuses to start a bot on a staff member's own Zalo.
	errStaffZaloNoBot = errors.New("no bot runs on a staff member's own Zalo")
)

// personalZaloBotRuns reports whether the account answers by itself, or is set
// to be an Internbot.
func personalZaloBotRuns(channel models.Channel) (bool, error) {
	config, err := decodePersonalZaloInternbotConfig(channel.Metadata)
	return channel.PersonalZaloAutoReplyEnabled || config.Enabled || config.Mode == personalZaloInternbotMode, err
}

// refuseAccountOwnersMetadata answers the request, and reports true, when it
// writes with the channel's other settings whose Zalo the account is: that has
// its own route, for the Owner and admins.
func refuseAccountOwnersMetadata(c *gin.Context, incoming map[string]any) bool {
	for _, key := range []string{personalZaloAccountOwnersKey, models.StaffZaloKey} {
		if _, exists := incoming[key]; exists {
			c.JSON(http.StatusForbidden, gin.H{"error": "reserved_metadata_key"})
			return true
		}
	}
	return false
}

func markStaffZalo(raw string, staff bool) (string, error) {
	metadata, err := decodeMetadataObject(raw)
	if err != nil {
		return "", err
	}
	delete(metadata, models.StaffZaloKey)
	if staff {
		metadata[models.StaffZaloKey] = true
	}
	encoded, err := json.Marshal(metadata)
	return string(encoded), err
}

// presentPersonalZaloAccountOwners leaves out the owners who left the workspace,
// as db.ZaloAccountOwners does: their accounts go on importing without an owner.
func presentPersonalZaloAccountOwners(owners []contracts.PersonalZaloAccountOwner, usersByID map[string]TenantUserResponse) []contracts.PersonalZaloAccountOwner {
	return slices.DeleteFunc(owners, func(owner contracts.PersonalZaloAccountOwner) bool {
		_, present := usersByID[strings.TrimSpace(owner.UserID)]
		return !present
	})
}

// bindPersonalZaloAccountOwner gives an owner named before the account was
// known the account the channel has by now.
func bindPersonalZaloAccountOwner(owners []contracts.PersonalZaloAccountOwner, accountID string) []contracts.PersonalZaloAccountOwner {
	if accountID == "" || slices.ContainsFunc(owners, func(owner contracts.PersonalZaloAccountOwner) bool { return owner.AccountExternalID == accountID }) {
		return owners
	}
	for i := range owners {
		if owners[i].AccountExternalID == "" {
			owners[i].AccountExternalID = accountID
		}
	}
	return owners
}

func ownsPersonalZaloAccount(owners []contracts.PersonalZaloAccountOwner, accountID string) bool {
	return slices.ContainsFunc(owners, func(owner contracts.PersonalZaloAccountOwner) bool { return owner.AccountExternalID == accountID })
}

func getPersonalZaloImportChannel(c *gin.Context) (models.Channel, bool) {
	tenantID := middleware.GetTenantID(c)
	channelID := c.Param("channelId")

	var channel models.Channel
	if err := db.DB.Where("id = ? AND tenant_id = ?", channelID, tenantID).First(&channel).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return models.Channel{}, false
	}
	if channel.ChannelType != "personal_zalo_import" {
		c.JSON(http.StatusConflict, gin.H{"error": "channel_type_not_supported"})
		return models.Channel{}, false
	}

	return channel, true
}

func loadTenantUsersByID(tenantID string) (map[string]TenantUserResponse, error) {
	var rows []TenantUserResponse
	if err := db.DB.Table("user_tenants").
		Select("user_tenants.user_id, users.email, users.name, user_tenants.role, user_tenants.permissions").
		Joins("JOIN users ON users.id = user_tenants.user_id").
		Where("user_tenants.tenant_id = ?", tenantID).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	usersByID := make(map[string]TenantUserResponse, len(rows))
	for _, row := range rows {
		usersByID[row.UserID] = row
	}

	return usersByID, nil
}

func decodePersonalZaloAccountOwners(raw string) ([]contracts.PersonalZaloAccountOwner, error) {
	metadata, err := decodeMetadataObject(raw)
	if err != nil {
		return nil, err
	}

	value, ok := metadata[personalZaloAccountOwnersKey]
	if !ok || value == nil {
		return nil, nil
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}

	var owners []contracts.PersonalZaloAccountOwner
	if err := json.Unmarshal(encoded, &owners); err != nil {
		return nil, err
	}
	return owners, nil
}

func encodePersonalZaloAccountOwners(raw string, owners []contracts.PersonalZaloAccountOwner) (string, error) {
	metadata, err := decodeMetadataObject(raw)
	if err != nil {
		return "", err
	}

	if len(owners) == 0 {
		delete(metadata, personalZaloAccountOwnersKey)
	} else {
		metadata[personalZaloAccountOwnersKey] = owners
	}

	encoded, err := json.Marshal(metadata)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func resolvePersonalZaloAccountOwner(tenantID string, channel *models.Channel, accountExternalID string) (*contracts.PersonalZaloAccountOwner, string, error) {
	if channel == nil || channel.ChannelType != "personal_zalo_import" {
		return nil, "", nil
	}

	owners, err := decodePersonalZaloAccountOwners(channel.Metadata)
	if err != nil {
		return nil, "", err
	}
	if len(owners) == 0 {
		return nil, "", nil
	}

	usersByID, err := loadTenantUsersByID(tenantID)
	if err != nil {
		return nil, "", err
	}

	owners, err = normalizePersonalZaloAccountOwners(presentPersonalZaloAccountOwners(owners, usersByID), usersByID)
	if err != nil {
		return nil, "", err
	}

	accountExternalID = strings.TrimSpace(accountExternalID)
	exactIdx := -1
	bootstrapIdx := -1
	for i, owner := range owners {
		switch {
		case owner.AccountExternalID == accountExternalID && accountExternalID != "":
			exactIdx = i
		case owner.AccountExternalID == "":
			bootstrapIdx = i
		}
	}

	if exactIdx >= 0 {
		resolved := owners[exactIdx]
		return &resolved, "", nil
	}
	if bootstrapIdx < 0 || accountExternalID == "" {
		return nil, "", nil
	}

	owners[bootstrapIdx].AccountExternalID = accountExternalID
	updatedMetadata, err := encodePersonalZaloAccountOwners(channel.Metadata, owners)
	if err != nil {
		return nil, "", err
	}

	resolved := owners[bootstrapIdx]
	return &resolved, updatedMetadata, nil
}

func normalizePersonalZaloAccountOwners(owners []contracts.PersonalZaloAccountOwner, usersByID map[string]TenantUserResponse) ([]contracts.PersonalZaloAccountOwner, error) {
	if len(owners) == 0 {
		return nil, nil
	}

	normalized := make([]contracts.PersonalZaloAccountOwner, 0, len(owners))
	seenAccounts := make(map[string]struct{}, len(owners))
	blankAccounts := 0

	for _, owner := range owners {
		owner.UserID = strings.TrimSpace(owner.UserID)
		owner.AccountExternalID = strings.TrimSpace(owner.AccountExternalID)
		if owner.UserID == "" {
			return nil, errors.New("user_id is required")
		}

		user, ok := usersByID[owner.UserID]
		if !ok {
			return nil, fmt.Errorf("user %s is not in tenant", owner.UserID)
		}

		if owner.AccountExternalID == "" {
			blankAccounts++
			if blankAccounts > 1 {
				return nil, errors.New("only one bootstrap mapping without account_external_id is allowed")
			}
		} else {
			accountKey := strings.ToLower(owner.AccountExternalID)
			if _, exists := seenAccounts[accountKey]; exists {
				return nil, fmt.Errorf("duplicate account_external_id %s", owner.AccountExternalID)
			}
			seenAccounts[accountKey] = struct{}{}
		}

		owner.UserName = user.Name
		owner.UserEmail = user.Email
		normalized = append(normalized, owner)
	}

	return normalized, nil
}

func decodeMetadataObject(raw string) (map[string]interface{}, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]interface{}{}, nil
	}

	var metadata map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
		return nil, err
	}
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	return metadata, nil
}
