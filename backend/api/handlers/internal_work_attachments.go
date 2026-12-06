package handlers

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func workAttachmentAccess(c *gin.Context) (*gorm.DB, bool) {
	c.Header("Cache-Control", "private, no-store")
	tenantID, caseID := middleware.GetTenantID(c), c.Param("caseId")
	conn := db.DB.WithContext(c.Request.Context())
	var work models.CustomerCase
	err := caseAccessQuery(c, conn.Model(&work).Select("id").Where("tenant_id = ? AND id = ?", tenantID, caseID)).Take(&work).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return nil, false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "work_attachment_unavailable"})
		return nil, false
	}
	return conn.Where("tenant_id = ? AND case_id = ?", tenantID, caseID), true
}

func ListInternalWorkAttachments(c *gin.Context) {
	query, ok := workAttachmentAccess(c)
	if !ok {
		return
	}
	items := []models.InternalWorkAttachment{}
	if err := query.Select("id, type, name").Order("created_at, id").Find(&items).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "work_attachment_unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

func workAttachmentDownloadName(item models.InternalWorkAttachment, archivedPath string) string {
	name := item.Name
	if item.Type == "video" {
		if extension := filepath.Ext(archivedPath); extension != "" {
			name = strings.TrimSuffix(name, filepath.Ext(name)) + extension
		}
	}
	return name
}

func GetInternalWorkAttachment(c *gin.Context) {
	query, ok := workAttachmentAccess(c)
	if !ok {
		return
	}
	var item models.InternalWorkAttachment
	if err := query.Where("id = ?", c.Param("attachmentId")).Take(&item).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "work_attachment_unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	file, err := casework.OpenWorkAttachment(ctx, item)
	if errors.Is(err, channels.ErrPersonalZaloAttachmentUnavailable) || errors.Is(err, os.ErrNotExist) {
		c.JSON(http.StatusNotFound, gin.H{"error": "work_attachment_unavailable"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "work_attachment_unavailable"})
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		c.JSON(http.StatusNotFound, gin.H{"error": "work_attachment_unavailable"})
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	downloadName := workAttachmentDownloadName(item, file.Name())
	if item.Type == "image" {
		c.Header("Content-Type", mime.TypeByExtension(filepath.Ext(file.Name())))
	} else {
		c.Header("Content-Type", "application/octet-stream")
		c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": downloadName}))
	}
	http.ServeContent(c.Writer, c.Request, downloadName, info.ModTime(), file)
}
