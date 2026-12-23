package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/artifactview"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const (
	messageFilesBase = "/var/lib/cqa/files"
	// messageFileBytes is the archive's own cap on one attachment.
	messageFileBytes = 100 << 20
)

// GetMessageFile serves a stored message attachment, or with ?view=1 its
// preview for the artifact panel (package artifactview). The path is the
// attachment's local_path without the tenant: {conversation}/[personal-zalo/]{file}.
// Only a file that a message of that conversation refers to is served, under
// the name the message gave it (archived files are stored without it).
func GetMessageFile(c *gin.Context) {
	serveMessageFile(c, messageFilesBase)
}

func serveMessageFile(c *gin.Context, base string) {
	tenantID := middleware.GetTenantID(c)
	rel := strings.TrimPrefix(c.Param("filepath"), "/")
	conversationID, subdirectory, ok := messageFilePath(rel)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "file_not_found"})
		return
	}
	localPath := tenantID + "/" + rel
	var message models.Message
	err := db.DB.WithContext(c.Request.Context()).Select("id", "attachments").
		Where("tenant_id = ? AND conversation_id = ?", tenantID, conversationID).
		Where("JSON_CONTAINS(attachments, JSON_OBJECT('local_path', ?)) = 1", localPath).
		Take(&message).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "file_not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "file_unavailable"})
		return
	}
	name := messageFileName(message.Attachments, localPath)

	file, err := channels.OpenConversationAttachment(base, tenantID, conversationID, filepath.FromSlash(localPath), subdirectory, messageFileBytes)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, channels.ErrPersonalZaloAttachmentUnavailable) {
		c.JSON(http.StatusNotFound, gin.H{"error": "file_not_found"})
		return
	}
	if err != nil {
		log.Printf("[messages] open attachment failed: tenant=%s conversation=%s err=%v", tenantID, conversationID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "file_unavailable"})
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "file_unavailable"})
		return
	}

	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	if c.Query("view") == "1" {
		view, err := artifactview.PreviewFile(c.Request.Context(), name, "", info.Size(), file)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "file_unavailable"})
			return
		}
		c.JSON(http.StatusOK, view)
		return
	}
	// What a customer sent is only ever downloaded, never opened as a page.
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c.DataFromReader(http.StatusOK, info.Size(), "application/octet-stream", io.LimitReader(file, info.Size()), nil)
}

// messageFilePath splits {conversation}/[personal-zalo/]{file}.
func messageFilePath(rel string) (conversationID, subdirectory string, ok bool) {
	if rel == "" || strings.Contains(rel, "\\") || path.Clean(rel) != rel || !filepath.IsLocal(rel) {
		return "", "", false
	}
	parts := strings.Split(rel, "/")
	switch {
	case len(parts) == 2:
		return parts[0], "", true
	case len(parts) == 3 && parts[1] == channels.PersonalZaloAttachmentDirectory:
		return parts[0], parts[1], true
	default:
		return "", "", false
	}
}

func messageFileName(attachments, localPath string) string {
	var list []channels.Attachment
	if json.Unmarshal([]byte(attachments), &list) == nil {
		for _, a := range list {
			if a.LocalPath == localPath && strings.TrimSpace(a.Name) != "" {
				return path.Base(strings.ReplaceAll(strings.TrimSpace(a.Name), "\\", "/"))
			}
		}
	}
	return path.Base(localPath)
}
