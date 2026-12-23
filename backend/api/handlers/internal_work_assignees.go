package handlers

import (
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func internalWorkAssigneeChannel(c *gin.Context, tx *gorm.DB) (models.Channel, error) {
	var channel models.Channel
	err := tx.Where("tenant_id = ? AND id = ? AND channel_type IN ?",
		middleware.GetTenantID(c), c.Param("channelId"), []string{"personal_zalo_import", "zalo_oa"}).
		Take(&channel).Error
	return channel, err
}

func GetInternalWorkAssignees(c *gin.Context) {
	channel, err := internalWorkAssigneeChannel(c, db.DB.WithContext(c.Request.Context()))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_channel_failed"})
		return
	}

	var metadata struct {
		Assignees []engine.InternalWorkAssignee `json:"internal_work_assignees"`
	}
	if strings.TrimSpace(channel.Metadata) != "" {
		if err := json.Unmarshal([]byte(channel.Metadata), &metadata); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "invalid_channel_metadata"})
			return
		}
	}
	if metadata.Assignees == nil {
		metadata.Assignees = []engine.InternalWorkAssignee{}
	}
	usersByID, err := loadTenantUsersByID(channel.TenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}
	type assigneeUser struct {
		UserID string `json:"user_id"`
		Name   string `json:"name"`
		Email  string `json:"email"`
		Avatar string `json:"avatar,omitempty"`
	}
	avatars, err := db.UserAvatars(db.DB.WithContext(c.Request.Context()), channel.TenantID, slices.Collect(maps.Keys(usersByID))...)
	if err != nil {
		log.Printf("internal work assignees: tenant=%s: load avatars: %v", channel.TenantID, err)
	}
	users := make([]assigneeUser, 0, len(usersByID))
	for _, user := range usersByID {
		users = append(users, assigneeUser{UserID: user.UserID, Name: user.Name, Email: user.Email, Avatar: avatars[user.UserID]})
	}
	slices.SortFunc(users, func(a, b assigneeUser) int {
		if order := strings.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return strings.Compare(a.Email, b.Email)
	})
	c.JSON(http.StatusOK, gin.H{"assignees": metadata.Assignees, "users": users})
}

func PutInternalWorkAssignees(c *gin.Context) {
	var body struct {
		Assignees []engine.InternalWorkAssignee `json:"assignees" binding:"required,max=200"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	users, err := loadTenantUsersByID(middleware.GetTenantID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_users_failed"})
		return
	}
	seen := make(map[string]bool, len(body.Assignees))
	for i := range body.Assignees {
		assignee := &body.Assignees[i]
		assignee.ZaloUserID = strings.TrimSpace(assignee.ZaloUserID)
		assignee.UserID = strings.TrimSpace(assignee.UserID)
		if !engine.ValidInternalWorkZaloID(assignee.ZaloUserID) || seen[assignee.ZaloUserID] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_zalo_user_id"})
			return
		}
		if _, exists := users[assignee.UserID]; !exists {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_assignee"})
			return
		}
		seen[assignee.ZaloUserID] = true
	}

	err = db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		channel, err := internalWorkAssigneeChannel(c, tx.Clauses(clause.Locking{Strength: "UPDATE"}))
		if err != nil {
			return err
		}
		metadata, err := decodeMetadataObject(channel.Metadata)
		if err != nil {
			return err
		}
		if len(body.Assignees) == 0 {
			delete(metadata, engine.InternalWorkAssigneesKey)
		} else {
			metadata[engine.InternalWorkAssigneesKey] = body.Assignees
		}
		encoded, err := json.Marshal(metadata)
		if err != nil {
			return err
		}
		if err := tx.Model(&channel).Update("metadata", string(encoded)).Error; err != nil {
			return err
		}
		return linkPendingInternalWork(tx, channel, body.Assignees, users, staffName(c))
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "channel_not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update_channel_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"assignees": body.Assignees})
}

func linkPendingInternalWork(tx *gorm.DB, channel models.Channel, links []engine.InternalWorkAssignee, users map[string]TenantUserResponse, actor string) error {
	if len(links) == 0 {
		return nil
	}
	mappings := make(map[string]string, len(links))
	ids := make([]string, 0, len(links))
	for _, link := range links {
		mappings[link.ZaloUserID] = link.UserID
		ids = append(ids, link.ZaloUserID)
	}
	var cases []models.CustomerCase
	if err := tx.Select("id", "tenant_id", "assignee_zalo_id").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND channel_id = ? AND case_kind = ? AND assignee_id = '' AND assignee_zalo_id IN ?",
			channel.TenantID, channel.ID, casework.Kind, ids).Find(&cases).Error; err != nil {
		return err
	}
	for _, item := range cases {
		user := users[mappings[item.AssigneeZaloID]]
		name := strings.TrimSpace(user.Name)
		if name == "" {
			name = user.Email
		}
		if err := tx.Model(&item).UpdateColumns(map[string]any{"assignee_id": user.UserID, "assignee_name": name}).Error; err != nil {
			return err
		}
		if err := customercases.AddEventTx(tx, item, "assign", actor, "Liên kết người phụ trách: "+name); err != nil {
			return err
		}
	}
	return nil
}
