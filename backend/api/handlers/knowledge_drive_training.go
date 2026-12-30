package handlers

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
)

// What the Drive tab says about training the vault by chat: who may, whether
// the app can write there, and the Google account that new notes belong to.

// Training answers for the Drive tab. It asks Google, so the tab loads it on
// its own.
func (h *DriveKnowledge) Training(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	src, err := drivekb.GetSource(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	if src == nil || !src.Enabled {
		c.JSON(http.StatusConflict, gin.H{"error": "not_connected"})
		return
	}
	author, err := drivekb.GetAuthor(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	if author != nil && author.FolderID != src.FolderID {
		author = nil // it was for the folder before
	}
	trainers, err := noteTrainers(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	problem := ""
	canEdit, err := h.service.CanEdit(ctx, tenantID)
	if err != nil {
		log.Printf("[drivekb] tenant=%s can edit: %v", tenantID, err)
		problem = drivekb.CodeOf(err)
	}
	c.JSON(http.StatusOK, gin.H{
		"can_edit": canEdit, "edit_error": problem, "needs_author": drivekb.NeedsAuthor(*src), "author": author, "author_works": h.googleReady && drivekb.AuthorWorks(*src, author),
		"google_ready": h.googleReady, "trainers": trainers,
	})
}

type noteTrainer struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
}

// noteTrainers are the members who may train the vault.
func noteTrainers(ctx context.Context, tenantID string) ([]noteTrainer, error) {
	var members []struct{ UserID, Name, Role, Permissions string }
	err := db.DB.WithContext(ctx).Table("user_tenants AS m").Select("u.id AS user_id, u.name, m.role, m.permissions").
		Joins("JOIN users AS u ON u.id = m.user_id").Where("m.tenant_id = ?", tenantID).Order("u.name").Scan(&members).Error
	out, ids := []noteTrainer{}, []string{}
	for _, m := range members {
		if models.HasMemberPermission(m.Role, m.Permissions, models.PermSecondBrain, "w") {
			out = append(out, noteTrainer{UserID: m.UserID, Name: m.Name})
			ids = append(ids, m.UserID)
		}
	}
	// Best effort: the list is still useful with initials.
	avatars, avatarErr := db.UserAvatars(db.DB.WithContext(ctx), tenantID, ids...)
	if avatarErr != nil {
		log.Printf("[drivekb] tenant=%s trainer avatars: %v", tenantID, avatarErr)
	}
	for i := range out {
		out[i].Avatar = avatars[out[i].UserID]
	}
	return out, err
}

func (h *DriveKnowledge) RemoveAuthor(c *gin.Context) {
	if err := h.service.RemoveAuthor(c.Request.Context(), middleware.GetTenantID(c)); err != nil {
		writeDriveError(c, err)
		return
	}
	logDrive(c, "knowledge.drive.author_removed", "")
	h.Training(c)
}

// StartDriveAuthor sends an admin to Google, to let the app make notes in the
// connected folder with an account of theirs.
func (h *GoogleAuthHandler) StartDriveAuthor(c *gin.Context) {
	var req struct {
		// Wide asks for the whole Drive, for a folder where Google does not
		// accept less.
		Wide bool `json:"wide"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	src, err := drivekb.GetSource(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	if src == nil || !src.Enabled || !drivekb.NeedsAuthor(*src) {
		c.JSON(http.StatusConflict, gin.H{"error": "not_connected"})
		return
	}
	var user models.User
	if err := db.DB.WithContext(ctx).Take(&user, "id = ?", middleware.GetUserID(c)).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	scope := drivekb.AuthorScope
	if req.Wide {
		scope = drivekb.AuthorWideScope
	}
	h.start(c, googleFlow{UserID: user.ID, CredentialHash: hashFacebookOAuthSecret(user.PasswordHash), TenantID: tenantID, FolderID: src.FolderID, Scope: scope})
}

// driveAuthorReturn is the Drive tab the flow began on; the app's first page
// when the browser no longer knows which company that was.
func driveAuthorReturn(flow googleFlow, result string) string {
	path := "/"
	if id, err := uuid.Parse(flow.TenantID); err == nil {
		path += id.String() + "/knowledge"
	}
	return path + "?" + url.Values{"drive_author": {result}}.Encode()
}

// keepDriveAuthor tries the account in the folder and keeps it, if whoever
// started the flow may still manage the folder.
func (h *GoogleAuthHandler) keepDriveAuthor(c *gin.Context, flow googleFlow, grant googleGrant, email string) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), time.Minute)
	defer cancel()
	var admin struct{ Name, Email, PasswordHash, Role, Permissions string }
	err := db.DB.WithContext(ctx).Table("users AS u").Select("u.name, u.email, u.password_hash, m.role, m.permissions").
		Joins("JOIN user_tenants AS m ON m.user_id = u.id AND m.tenant_id = ?", flow.TenantID).Where("u.id = ?", flow.UserID).Take(&admin).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[drivekb] tenant=%s note author: %v", flow.TenantID, err)
		return "database_error"
	}
	if err != nil || subtle.ConstantTimeCompare([]byte(hashFacebookOAuthSecret(admin.PasswordHash)), []byte(flow.CredentialHash)) != 1 ||
		!slices.Contains([]string{"owner", "admin"}, admin.Role) || !models.HasMemberPermission(admin.Role, admin.Permissions, "knowledge", "w") {
		log.Printf("[security] Google Drive author rejected: ip=%s user=%s", c.ClientIP(), flow.UserID)
		return "permission_denied"
	}
	// Google lets people untick what they are asked for.
	if grant.RefreshToken == "" || !slices.Contains(grant.Scopes, flow.Scope) {
		return "drive_not_allowed"
	}
	err = h.connectAuthor(ctx, flow.TenantID, drivekb.NewAuthor{FolderID: flow.FolderID, Subject: grant.Subject, Email: email, RefreshToken: grant.RefreshToken,
		By: strings.TrimSpace(admin.Name)})
	switch {
	case errors.Is(err, drivekb.ErrNotConnected):
		return "not_connected"
	case err != nil:
		log.Printf("[drivekb] tenant=%s note author: %v", flow.TenantID, err)
		return drivekb.CodeOf(err)
	}
	db.LogActivity(flow.TenantID, flow.UserID, admin.Email, "knowledge.drive.author_connected", "knowledge_drive", "", "", "", c.ClientIP())
	return "success"
}
