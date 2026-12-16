package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const personalZaloGroupConversationPrefix = "group:"

type personalZaloCRMConversation struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	ZaloGroupID string `json:"-"`
}

func personalZaloCRMConversations(database *gorm.DB, tenantID string) *gorm.DB {
	return database.Table("conversations AS conversation").
		Select("conversation.id, conversation.customer_name AS name, channel.id AS channel_id, channel.name AS channel_name, SUBSTRING(conversation.external_conversation_id, ?) AS zalo_group_id", len(personalZaloGroupConversationPrefix)+1).
		Joins("JOIN channels AS channel ON channel.id = conversation.channel_id AND channel.tenant_id = conversation.tenant_id").
		Where("conversation.tenant_id = ? AND channel.channel_type = ? AND channel.is_active = ?", tenantID, "personal_zalo_import", true).
		Where("REGEXP_LIKE(conversation.external_conversation_id, ?, 'c')", "^"+personalZaloGroupConversationPrefix+"[0-9]{1,64}$")
}

// withPersonalZaloCRMGroupApproval uses the current account's decision when
// one exists. Direct-reply Chatbot needs explicit approval. Import-only channels
// and existing Internbot groups can have a roster entry without an approval row.
func withPersonalZaloCRMGroupApproval(query *gorm.DB, groupID any) *gorm.DB {
	return query.Joins(`LEFT JOIN personal_zalo_thread_approvals AS approval
		ON approval.channel_id = channel.id
		AND approval.account_external_id = channel.external_id
		AND approval.thread_type = ? AND approval.thread_id = ?`, personalZaloThreadGroup, groupID).
		Where(`((approval.status = ? AND approval.present = ?)
			OR (approval.channel_id IS NULL AND (
				channel.personal_zalo_auto_reply_enabled = ?
				OR COALESCE(JSON_UNQUOTE(JSON_EXTRACT(channel.metadata, '$.chatbot_mode')), '') = ?
			)))`, personalZaloApproved, true, false, personalZaloInternbotMode)
}

// ListUnlinkedPersonalZaloCRMConversations lists eligible synced groups that
// do not have a CRM identity. An archived identity still counts as linked.
func ListUnlinkedPersonalZaloCRMConversations(c *gin.Context) {
	search := strings.TrimSpace(c.Query("search"))
	if utf8.RuneCountInString(search) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_search"})
		return
	}
	if c.Query("roster") == "1" {
		listUnlinkedPersonalZaloRosterGroups(c, search)
		return
	}
	conversations, err := unlinkedPersonalZaloConversations(db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c), search, 50)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_personal_zalo_conversations"})
		return
	}
	c.JSON(http.StatusOK, conversations)
}

// unlinkedPersonalZaloConversations lists eligible synced personal Zalo group
// chats with no CRM identity, newest first.
func unlinkedPersonalZaloConversations(database *gorm.DB, tenantID, search string, limit int) ([]personalZaloCRMConversation, error) {
	query := withPersonalZaloCRMGroupApproval(personalZaloCRMConversations(database, tenantID), clause.Expr{
		SQL: "SUBSTRING(conversation.external_conversation_id, ?)", Vars: []any{len(personalZaloGroupConversationPrefix) + 1},
	}).Where(`NOT EXISTS (
			SELECT 1 FROM crm_groups AS crm_group
			WHERE crm_group.tenant_id = conversation.tenant_id
			AND crm_group.zalo_group_id = SUBSTRING(conversation.external_conversation_id, ?)
		)`, len(personalZaloGroupConversationPrefix)+1)
	if search != "" {
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search) + "%"
		query = query.Where("conversation.customer_name LIKE ? ESCAPE '!' OR conversation.external_conversation_id = ?", pattern, personalZaloGroupConversationPrefix+search)
	}
	conversations := make([]personalZaloCRMConversation, 0)
	if err := query.Order("conversation.last_message_at DESC, conversation.id").Limit(limit).Find(&conversations).Error; err != nil {
		return nil, err
	}
	for i := range conversations {
		if strings.TrimSpace(conversations[i].Name) == "" {
			conversations[i].Name = conversations[i].ZaloGroupID
		}
	}
	return conversations, nil
}

type personalZaloCRMRosterGroup struct {
	ZaloGroupID string `json:"zalo_group_id"`
	Name        string `json:"name"`
	ChannelID   string `json:"channel_id"`
	ChannelName string `json:"channel_name"`
}

func listUnlinkedPersonalZaloRosterGroups(c *gin.Context, search string) {
	groups, err := unlinkedPersonalZaloRosterGroups(db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c), search, 50)
	if err != nil {
		log.Printf("[crm] failed to list unlinked personal Zalo groups: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_personal_zalo_groups"})
		return
	}
	c.JSON(http.StatusOK, groups)
}

// unlinkedPersonalZaloRosterGroups lists eligible groups from the tenant's
// fresh personal Zalo rosters that have no CRM identity.
func unlinkedPersonalZaloRosterGroups(database *gorm.DB, tenantID, search string, limit int) ([]personalZaloCRMRosterGroup, error) {
	ranked := database.Table("personal_zalo_internbot_rosters AS roster").
		Select(`pg.zalo_group_id, COALESCE(NULLIF(pg.name, ''), pg.zalo_group_id) AS name,
			channel.id AS channel_id, channel.name AS channel_name,
			ROW_NUMBER() OVER (PARTITION BY pg.zalo_group_id
				ORDER BY (pg.name IS NULL OR pg.name = ''), roster.captured_at DESC, channel.id) AS group_rank`).
		Joins("JOIN channels AS channel ON channel.id = roster.channel_id AND channel.external_id = roster.account_external_id").
		Joins("CROSS JOIN JSON_TABLE(roster.`groups`, '$[*]' COLUMNS (zalo_group_id VARCHAR(64) PATH '$.id', name VARCHAR(255) PATH '$.name')) AS pg").
		Where("channel.tenant_id = ? AND channel.channel_type = ? AND channel.is_active = ?", tenantID, "personal_zalo_import", true).
		Where("COALESCE(JSON_UNQUOTE(JSON_EXTRACT(channel.metadata, '$.sync_scope')), '') <> 'direct'").
		Where("roster.captured_at >= ?", time.Now().UTC().Add(-internbotRosterMaxAge)).
		Where(`NOT EXISTS (SELECT 1 FROM crm_groups AS crm_group
			WHERE crm_group.tenant_id = channel.tenant_id AND crm_group.zalo_group_id = CAST(pg.zalo_group_id AS BINARY))`)
	ranked = withPersonalZaloCRMGroupApproval(ranked, clause.Expr{SQL: "CAST(pg.zalo_group_id AS BINARY)"})
	if search != "" {
		pattern := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search) + "%"
		ranked = ranked.Where("pg.name LIKE ? ESCAPE '!' OR pg.zalo_group_id = ?", pattern, search)
	}
	groups := make([]personalZaloCRMRosterGroup, 0)
	if err := database.Table("(?) AS roster_groups", ranked).Select("zalo_group_id, name, channel_id, channel_name").
		Where("group_rank = 1").Order("name, zalo_group_id").Limit(limit).Find(&groups).Error; err != nil {
		return nil, err
	}
	return groups, nil
}

func linkPersonalZaloCRMGroup(c *gin.Context, tenantID, conversationID, channelID, zaloGroupID, name, description string, codes []string, botInternal bool) {
	group, err := createPersonalZaloCRMGroup(c, tenantID, conversationID, channelID, zaloGroupID, name, description, codes, botInternal)
	if err != nil {
		var linkErr *personalZaloLinkError
		if errors.As(err, &linkErr) {
			c.JSON(linkErr.status, gin.H{"error": linkErr.code, "details": linkErr.details})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_link_personal_zalo_group"})
		return
	}
	c.JSON(http.StatusCreated, group)
}

// personalZaloLinkError is a refusal to link a personal Zalo group, shown to
// staff as it is.
type personalZaloLinkError struct {
	status  int
	code    string
	details string
}

func (e *personalZaloLinkError) Error() string { return e.code }

// createPersonalZaloCRMGroup links a synced group chat (conversationID) or a
// group of a personal account's fresh roster (channelID + zaloGroupID) to a
// new customer or internal CRM group. The Zalo group itself is not changed.
func createPersonalZaloCRMGroup(c *gin.Context, tenantID, conversationID, channelID, zaloGroupID, name, description string, codes []string, botInternal bool) (models.CRMGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 255 || len(conversationID) > 36 || (botInternal && len(codes) > 0) {
		return models.CRMGroup{}, &personalZaloLinkError{http.StatusBadRequest, "invalid_request", ""}
	}

	var group models.CRMGroup
	var existing models.CRMGroup
	var conversation personalZaloCRMConversation
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// Multiple personal accounts can sync the same Zalo group into
		// different conversations. Serialize creates on the tenant first,
		// so the second request sees the CRM identity made by the first.
		if err := lockCRMGroupIdentity(tx, tenantID); err != nil {
			return err
		}
		if conversationID != "" {
			if err := personalZaloCRMConversations(tx, tenantID).
				Clauses(clause.Locking{Strength: "UPDATE", Table: clause.Table{Name: "channel"}}).
				Where("conversation.id = ?", conversationID).Take(&conversation).Error; err != nil {
				return err
			}
		} else {
			channel, err := lockPersonalZaloRosterChannel(tx, tenantID, channelID)
			if err != nil {
				return err
			}
			if !channel.IsActive || !personalZaloDiscoversCRMGroups(channel.Metadata) {
				return gorm.ErrRecordNotFound
			}
			snapshot, err := loadPersonalZaloInternbotRoster(tx, channel)
			if err != nil {
				return err
			}
			if !snapshot.fresh(time.Now()) || !snapshot.contains(zaloGroupID) {
				return gorm.ErrRecordNotFound
			}
			conversation = personalZaloCRMConversation{ZaloGroupID: zaloGroupID, ChannelID: channel.ID, ChannelName: channel.Name}
		}
		err := tx.Unscoped().Select("id", "name", "archived_at").
			Where("tenant_id = ? AND zalo_group_id = ?", tenantID, conversation.ZaloGroupID).
			Take(&existing).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// Both paths hold the channel lock used by the approval and roster writers.
		// Read current approval status even if a prior query opened a transaction snapshot.
		var eligible models.Channel
		err = withPersonalZaloCRMGroupApproval(tx.Table("channels AS channel"), conversation.ZaloGroupID).
			Select("channel.id").Where("channel.id = ? AND channel.tenant_id = ?", conversation.ChannelID, tenantID).
			Clauses(clause.Locking{Strength: "UPDATE"}).Take(&eligible).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &personalZaloLinkError{http.StatusConflict, "personal_zalo_group_approval_required",
				"Nhóm Zalo cần được duyệt trong Kênh chat trước khi gắn mã khách."}
		}
		if err != nil {
			return err
		}

		group = models.CRMGroup{
			ID: uuid.NewString(), TenantID: tenantID, Name: name, Description: description,
			ZaloGroupID: conversation.ZaloGroupID, ChannelID: conversation.ChannelID, BotInternal: botInternal,
		}
		primary := ""
		if len(codes) > 0 {
			primary = codes[0]
			group.CustomerCode = primary
		}
		if err := tx.Create(&group).Error; err != nil {
			return err
		}
		_, err = db.SetGroupCustomerCodes(tx, tenantID, group.ID, codes, primary)
		return err
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if conversationID == "" {
			return group, &personalZaloLinkError{http.StatusNotFound, "personal_zalo_group_not_found", "Không tìm thấy nhóm trong danh sách hiện tại của tài khoản Zalo cá nhân."}
		}
		return group, &personalZaloLinkError{http.StatusNotFound, "personal_zalo_group_conversation_not_found", "Không tìm thấy hội thoại nhóm Zalo cá nhân đã đồng bộ."}
	}
	if err != nil {
		return group, err
	}
	if existing.ID != "" {
		details := fmt.Sprintf("Nhóm Zalo này đã thuộc nhóm CRM %q.", existing.Name)
		if existing.ArchivedAt.Valid {
			details += " Hãy khôi phục nhóm CRM đã lưu trữ để tiếp tục sử dụng."
		}
		return group, &personalZaloLinkError{http.StatusConflict, "crm_group_already_linked", details}
	}

	group.CustomerCodes = codes
	group.Channel = &models.Channel{ID: conversation.ChannelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: conversation.ChannelName, IsActive: true}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "crm_group.create", "crm_group", group.ID,
		fmt.Sprintf("Liên kết nhóm Zalo cá nhân %q (zalo_group_id=%s, nội bộ=%t, khách=%s)", group.Name, group.ZaloGroupID, group.BotInternal, group.CustomerCode), "", c.ClientIP())
	realtime.Publish(context.WithoutCancel(c.Request.Context()), tenantID, realtime.EventCRMPersonalZaloGroupsUpdated)
	return group, nil
}
