package casework

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/tenantpath"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const maxWorkAttachmentsPerTurn = 12

// ManagedMaxAttachments is how many files one assignment can carry.
const ManagedMaxAttachments = maxWorkAttachmentsPerTurn

// The name of a file that Zalo gave none.
var (
	customerFileNames = map[string]string{"image": "Ảnh khách gửi", "video": "Video khách gửi", "file": "Tệp khách gửi"}
	staffFileNames    = map[string]string{"image": "Ảnh nhân viên gửi", "video": "Video nhân viên gửi", "file": "Tệp nhân viên gửi"}
)

// StaffAttachments is NormalizeAttachments for what staff sent: a file without a
// name of its own is not called a customer's, also when it was normalized before
// its sender was known.
func StaffAttachments(sources []models.WorkAttachmentSource) []models.WorkAttachmentSource {
	files := NormalizeAttachments(sources)
	for i, file := range files {
		if file.Name == customerFileNames[file.Type] {
			files[i].Name = staffFileNames[file.Type]
		}
	}
	return files
}

// NormalizeAttachments accepts only original Zalo photo, video and file references.
func NormalizeAttachments(sources []models.WorkAttachmentSource) []models.WorkAttachmentSource {
	var valid []models.WorkAttachmentSource
	seen := make(map[models.WorkAttachmentSource]struct{})
	for _, source := range sources {
		source.MessageID = strings.TrimSpace(source.MessageID)
		source.URL = strings.TrimSpace(source.URL)
		allowedURL := channels.AllowedPersonalZaloAttachmentURL(source.URL)
		if source.Type == "video" {
			allowedURL = channels.AllowedZaloVideoURL(source.URL)
		}
		if source.MessageID == "" || len(source.MessageID) > 255 || strings.ContainsFunc(source.MessageID, unicode.IsControl) ||
			(source.Type != "image" && source.Type != "video" && source.Type != "file") || len(source.URL) > 4096 || !allowedURL {
			continue
		}
		name := strings.TrimSpace(path.Base(strings.ReplaceAll(source.Name, "\\", "/")))
		name = strings.Map(func(ch rune) rune {
			if unicode.IsControl(ch) || unicode.Is(unicode.Cf, ch) {
				return -1
			}
			return ch
		}, name)
		if name == "" || name == "." || name == ".." || name == "/" {
			name = customerFileNames[source.Type]
		}
		source.Name = ""
		if _, exists := seen[source]; exists {
			continue
		}
		seen[source] = struct{}{}
		source.Name = clip(name, 255)
		valid = append(valid, source)
		if len(valid) == maxWorkAttachmentsPerTurn {
			break
		}
	}
	return valid
}

func attachmentID(caseID string, source models.WorkAttachmentSource) string {
	digest := sha256.Sum256([]byte(caseID + "\x00" + source.MessageID + "\x00" + source.Type + "\x00" + source.URL))
	return hex.EncodeToString(digest[:16])
}

func saveWorkAttachments(tx *gorm.DB, work models.CustomerCase, sources []models.WorkAttachmentSource, at time.Time) error {
	return persistWorkAttachmentRows(tx, workAttachmentRows(work, sources, at))
}

// SaveReplyAttachments keeps on an assigned work the files that someone sent
// with a message about it, and returns how many. It keeps none from a person
// who may not update the work now, or in a group that no longer takes updates.
func SaveReplyAttachments(ctx context.Context, scope ManagedWorkScope, caseID string, sources []models.WorkAttachmentSource, at time.Time) (int, error) {
	files := StaffAttachments(sources)
	if len(files) == 0 {
		return 0, nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		work, _, _, canManage, err := managedWriteTarget(tx, scope.TenantID, scope.UserID, caseID)
		if err != nil {
			return err
		}
		if err := scope.Group.confirm(tx, scope.TenantID); err != nil {
			return err
		}
		if !canManage && (work.Status == "resolved" || work.Status == "cancelled") {
			return ErrManagedForbidden
		}
		return saveWorkAttachments(tx, work, files, at.UTC())
	})
	if errors.Is(err, ErrManagedForbidden) || errors.Is(err, ErrWorkGroupClosed) || errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("keep the files sent about work %s: %w", caseID, err)
	}
	return len(files), nil
}

func workAttachmentRows(work models.CustomerCase, sources []models.WorkAttachmentSource, at time.Time) []models.InternalWorkAttachment {
	var rows []models.InternalWorkAttachment
	for _, source := range NormalizeAttachments(sources) {
		rows = append(rows, models.InternalWorkAttachment{
			ID: attachmentID(work.ID, source), TenantID: work.TenantID, CaseID: work.ID, MessageID: source.MessageID,
			Type: source.Type, Name: source.Name, SourceURL: source.URL, ArchiveAfter: &at, CreatedAt: at,
		})
	}
	return rows
}

func persistWorkAttachmentRows(tx *gorm.DB, rows []models.InternalWorkAttachment) error {
	if len(rows) == 0 {
		return nil
	}
	// Signed source URLs must stay out of SQL error and slow-query logs.
	return tx.Session(&gorm.Session{Logger: tx.Logger.LogMode(logger.Silent)}).
		Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// AttachmentNotice is sent to the normal staff destination after the work is saved.
func AttachmentNotice(work models.CustomerCase, sources []models.WorkAttachmentSource) string {
	if work.ID == "" || work.TenantID == "" || work.Status == "resolved" || work.Status == "cancelled" {
		return ""
	}
	attachments := NormalizeAttachments(sources)
	if len(attachments) == 0 {
		return ""
	}
	origin := strings.TrimSpace(os.Getenv("CQA_PUBLIC_URL"))
	if origin == "" {
		origin = "https://crm.bbi.vn"
	}
	link, err := url.Parse(origin)
	if err != nil || link.Scheme != "https" || link.Hostname() == "" || link.User != nil || link.RawQuery != "" || link.Fragment != "" || strings.TrimRight(link.Path, "/") != "" {
		return ""
	}
	link.Path = "/" + tenantpath.For(work.TenantID) + "/chat-memory"
	link.RawQuery = url.Values{
		"tab": {"internal-work"}, "case": {work.ID}, "attachment": {attachmentID(work.ID, attachments[0])},
	}.Encode()
	return "Xem ảnh/video/tệp gốc: " + link.String()
}
