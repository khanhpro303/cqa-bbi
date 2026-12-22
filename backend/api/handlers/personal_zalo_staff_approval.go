package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// The gateway records the peer as both IDs in a direct thread and stores the
// sender UID on incoming messages. Use that evidence before granting staff access.
func personalZaloStaffConversations(database *gorm.DB, channel models.Channel) *gorm.DB {
	return database.Model(&models.Conversation{}).
		Where("conversations.tenant_id = ? AND conversations.channel_id = ?", channel.TenantID, channel.ID).
		Where("JSON_UNQUOTE(JSON_EXTRACT(conversations.metadata, '$.account_external_id')) = ?", channel.ExternalID).
		Where("JSON_UNQUOTE(JSON_EXTRACT(conversations.metadata, '$.thread_type')) = ?", personalZaloThreadUser).
		Where("conversations.external_user_id REGEXP ? AND conversations.external_user_id <> ?",
			personalZaloUIDPattern.String(), channel.ExternalID).
		Where("conversations.external_conversation_id = CONCAT(?, conversations.external_user_id)", personalZaloThreadUser+":").
		Where(`EXISTS (SELECT 1 FROM messages AS incoming
			WHERE incoming.conversation_id = conversations.id AND incoming.tenant_id = conversations.tenant_id
			AND incoming.sender_type = 'customer'
			AND JSON_UNQUOTE(JSON_EXTRACT(incoming.raw_data, '$.sender_uid')) = conversations.external_user_id
			AND JSON_UNQUOTE(JSON_EXTRACT(incoming.raw_data, '$.thread_id')) = conversations.external_user_id)`)
}

func ListPersonalZaloStaffConversations(c *gin.Context) {
	channel, ok := personalZaloIdentityAdminChannel(c)
	if !ok {
		return
	}
	if !personalZaloUIDPattern.MatchString(channel.ExternalID) {
		c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_account_not_bound"})
		return
	}
	type result struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		SenderID string `json:"sender_id"`
	}
	conversations := make([]result, 0)
	query := personalZaloStaffConversations(db.DB.WithContext(c.Request.Context()), channel)
	if search := strings.TrimSpace(c.Query("q")); search != "" {
		if len(search) > 512 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search)
		query = query.Where("conversations.customer_name LIKE ? ESCAPE '!' OR conversations.external_user_id = ?",
			"%"+escaped+"%", search)
	}
	err := query.Select("conversations.id, conversations.customer_name AS name, conversations.external_user_id AS sender_id").
		Order("conversations.last_message_at DESC, conversations.id").Limit(30).Scan(&conversations).Error
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_identity_unavailable"})
		return
	}
	c.JSON(http.StatusOK, conversations)
}

// personalZaloGroupSenderWindow bounds how far back group messages count as
// evidence of a sender, which also keeps the admin search cheap.
const personalZaloGroupSenderWindow = 180 * 24 * time.Hour

const personalZaloGroupSenderUID = "JSON_UNQUOTE(JSON_EXTRACT(messages.raw_data, '$.sender_uid'))"

// Staff often never chat 1:1 with the account but talk in customer groups.
// The gateway stores the sender UID of every incoming group message, so a
// person seen there can be linked to a whitelist profile by an admin too.
func personalZaloGroupSenders(database *gorm.DB, channel models.Channel, now time.Time) *gorm.DB {
	return database.Table("messages").
		Joins("JOIN conversations ON conversations.id = messages.conversation_id AND conversations.tenant_id = messages.tenant_id").
		Where("conversations.tenant_id = ? AND conversations.channel_id = ?", channel.TenantID, channel.ID).
		Where("JSON_UNQUOTE(JSON_EXTRACT(conversations.metadata, '$.account_external_id')) = ?", channel.ExternalID).
		Where("JSON_UNQUOTE(JSON_EXTRACT(conversations.metadata, '$.thread_type')) = ?", personalZaloThreadGroup).
		Where("messages.sender_type = ? AND messages.sent_at >= ?", "customer", now.Add(-personalZaloGroupSenderWindow)).
		Where(personalZaloGroupSenderUID+" REGEXP ? AND "+personalZaloGroupSenderUID+" <> ?",
			personalZaloUIDPattern.String(), channel.ExternalID)
}

func ListPersonalZaloGroupSenders(c *gin.Context) {
	channel, ok := personalZaloIdentityAdminChannel(c)
	if !ok {
		return
	}
	if !personalZaloUIDPattern.MatchString(channel.ExternalID) {
		c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_account_not_bound"})
		return
	}
	type result struct {
		SenderID  string `json:"sender_id"`
		Name      string `json:"name"`
		GroupName string `json:"group_name"`
	}
	senders := make([]result, 0)
	query := personalZaloGroupSenders(db.DB.WithContext(c.Request.Context()), channel, time.Now().UTC())
	if search := strings.TrimSpace(c.Query("q")); search != "" {
		if len(search) > 512 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search)
		query = query.Where("messages.sender_name LIKE ? ESCAPE '!' OR "+personalZaloGroupSenderUID+" = ?",
			"%"+escaped+"%", search)
	}
	err := query.Select(personalZaloGroupSenderUID + " AS sender_id, MAX(messages.sender_name) AS name, " +
		"MAX(conversations.customer_name) AS group_name, MAX(messages.sent_at) AS last_seen").
		Group("sender_id").Order("last_seen DESC, sender_id").Limit(30).Scan(&senders).Error
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_identity_unavailable"})
		return
	}
	c.JSON(http.StatusOK, senders)
}

func ApprovePersonalZaloStaffLink(c *gin.Context) {
	approvePersonalZaloIdentity(c, personalZaloStaffIdentity)
}

func ApprovePersonalZaloCustomerLink(c *gin.Context) {
	approvePersonalZaloIdentity(c, personalZaloCustomerIdentity)
}

func approvePersonalZaloIdentity(c *gin.Context, kind string) {
	// One source of evidence: a synced 1:1 chat, a sender seen in a group, or a
	// contact the connected account sees (in one of its groups, if named).
	var req struct {
		ConversationID string `json:"conversation_id" binding:"omitempty,max=36"`
		GroupSenderID  string `json:"group_sender_id" binding:"omitempty,max=64"`
		ContactID      string `json:"contact_id" binding:"omitempty,max=64"`
		ContactGroupID string `json:"contact_group_id" binding:"omitempty,max=64,excluded_without=ContactID"`
		TargetID       string `json:"target_id" binding:"required,max=36"`
	}
	err := c.ShouldBindJSON(&req)
	evidence := 0
	for _, value := range []string{req.ConversationID, req.GroupSenderID, req.ContactID} {
		if value != "" {
			evidence++
		}
	}
	if err != nil || evidence != 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	channel, ok := personalZaloIdentityAdminChannel(c)
	if !ok {
		return
	}
	if !personalZaloUIDPattern.MatchString(channel.ExternalID) {
		c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_account_not_bound"})
		return
	}
	if req.ContactID != "" {
		// Ask the gateway before the transaction: it may have to read Zalo.
		found, err := personalZaloContactExists(c.Request.Context(), channel, req.ContactID, req.ContactGroupID)
		if err != nil {
			writePersonalZaloContactsError(c, channel.ID, err)
			return
		}
		if !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "personal_zalo_identity_conversation_not_found"})
			return
		}
	}
	var (
		link      models.PersonalZaloIdentityLink
		errorCode = "personal_zalo_identity_target_not_found"
	)
	now := time.Now().UTC()
	err = db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if _, err := loadPersonalZaloIdentitySource(tx, channel, kind, req.TargetID); err != nil {
			return err
		}
		senderID := req.ContactID
		if senderID == "" {
			var err error
			senderID, err = personalZaloStaffEvidence(tx, channel, req.ConversationID, req.GroupSenderID, now)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				errorCode = "personal_zalo_identity_conversation_not_found"
				return err
			}
			if err != nil {
				return err
			}
		}
		if kind == personalZaloCustomerIdentity {
			// Staff access always wins, so this link would never take effect.
			staffID, err := engine.ZaloStaffIDTx(tx, channel, senderID)
			if err != nil {
				return err
			}
			if staffID != "" {
				return errPersonalZaloSenderIsStaff
			}
		}
		var localStaff models.ZaloWhitelist
		err := tx.Select("id").Where("tenant_id = ? AND channel_id = ? AND zalo_user_id = ? AND status = ?",
			channel.TenantID, channel.ID, senderID, "active").Take(&localStaff).Error
		if err == nil && localStaff.ID != req.TargetID {
			return gorm.ErrDuplicatedKey
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var changed bool
		link, changed, err = savePersonalZaloIdentityApproval(tx, channel, kind, req.TargetID, senderID, now)
		if err != nil || !changed {
			return err
		}
		return tx.Create(&models.ActivityLog{
			ID: uuid.NewString(), TenantID: channel.TenantID, UserID: middleware.GetUserID(c), UserEmail: middleware.GetUserEmail(c),
			Action: "personal_zalo." + kind + "_approved", ResourceType: "channel", ResourceID: channel.ID, Detail: link.ID,
			IPAddress: c.ClientIP(), CreatedAt: now,
		}).Error
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": errorCode})
	case errors.Is(err, errPersonalZaloSenderIsStaff):
		c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_identity_sender_is_staff"})
	case personalZaloDuplicateIdentity(err):
		c.JSON(http.StatusConflict, gin.H{"error": "personal_zalo_staff_approval_conflict"})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "personal_zalo_identity_unavailable"})
	default:
		c.JSON(http.StatusOK, link)
	}
}

// personalZaloStaffEvidence returns the sender UID the gateway recorded for
// the chosen 1:1 chat or group sender, or gorm.ErrRecordNotFound.
func personalZaloStaffEvidence(tx *gorm.DB, channel models.Channel, conversationID, groupSenderID string, now time.Time) (string, error) {
	var senderID string
	if conversationID != "" {
		var conversation models.Conversation
		err := personalZaloStaffConversations(tx, channel).Select("conversations.external_user_id").
			Where("conversations.id = ?", conversationID).Take(&conversation).Error
		if err != nil {
			return "", err
		}
		senderID = conversation.ExternalUserID
	} else {
		if !personalZaloUIDPattern.MatchString(groupSenderID) {
			return "", gorm.ErrRecordNotFound
		}
		var seen []string
		err := personalZaloGroupSenders(tx, channel, now).Where(personalZaloGroupSenderUID+" = ?", groupSenderID).
			Select(personalZaloGroupSenderUID + " AS sender_id").Limit(1).Scan(&seen).Error
		if err != nil {
			return "", err
		}
		if len(seen) == 0 {
			return "", gorm.ErrRecordNotFound
		}
		senderID = groupSenderID
	}
	if !personalZaloUIDPattern.MatchString(senderID) {
		return "", gorm.ErrRecordNotFound
	}
	return senderID, nil
}

func savePersonalZaloIdentityApproval(tx *gorm.DB, channel models.Channel, kind, targetID, senderID string, now time.Time) (models.PersonalZaloIdentityLink, bool, error) {
	var link models.PersonalZaloIdentityLink
	err := personalZaloIdentityLinks(tx, channel).Where("kind = ? AND target_id = ?", kind, targetID).Take(&link).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		link = models.PersonalZaloIdentityLink{
			ID: uuid.NewString(), TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			Kind: kind, TargetID: targetID, SenderID: &senderID, VerifiedAt: &now, ExpiresAt: now, CreatedAt: now,
		}
		err := tx.Create(&link).Error
		return link, err == nil, err
	}
	if err != nil {
		return link, false, err
	}
	if link.VerifiedAt != nil {
		if link.SenderID == nil || *link.SenderID != senderID {
			return link, false, gorm.ErrDuplicatedKey
		}
		return link, false, nil
	}
	// Consume any pending code for this profile when the admin approves the person.
	updated := personalZaloIdentityLinks(tx, channel).Where("id = ? AND verified_at IS NULL", link.ID).Updates(map[string]any{
		"sender_id": senderID, "verified_at": now, "invite_digest": nil,
	})
	if updated.Error != nil {
		return link, false, updated.Error
	}
	if updated.RowsAffected != 1 {
		return link, false, gorm.ErrDuplicatedKey
	}
	link.SenderID, link.VerifiedAt, link.InviteDigest = &senderID, &now, nil
	return link, true, nil
}
