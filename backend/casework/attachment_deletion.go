package casework

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func purgeDeletedWorkAttachments(ctx context.Context, archiveRoot string, now time.Time) error {
	conn := db.DB.WithContext(ctx)
	var pending []models.InternalWorkAttachmentDeletion
	if err := conn.Where("retry_at <= ?", now).Order("retry_at, id").Limit(32).Find(&pending).Error; err != nil || len(pending) == 0 {
		return err
	}
	root, err := os.OpenRoot(archiveRoot)
	if errors.Is(err, os.ErrNotExist) {
		return conn.Delete(&pending).Error
	}
	if err != nil {
		return err
	}
	defer root.Close()
	var result error
	for _, item := range pending {
		if err := removeDeletedWorkAttachment(root, item); err != nil {
			retry := conn.Model(&item).Update("retry_at", now.Add(2*time.Minute))
			result = errors.Join(result, err, retry.Error)
		} else {
			result = errors.Join(result, conn.Delete(&item).Error)
		}
	}
	return result
}

func removeDeletedWorkAttachment(root *os.Root, item models.InternalWorkAttachmentDeletion) error {
	name := item.LocalPath
	parts := strings.Split(name, "/")
	if !fs.ValidPath(name) || parts[0] != item.TenantID ||
		(len(parts) != 3 && !(len(parts) == 4 && parts[2] == channels.PersonalZaloAttachmentDirectory)) {
		return errors.New("invalid work attachment deletion path")
	}
	// Open the tenant as its own root before removing a file. This confines
	// path traversal through symlinks to this tenant's private archive.
	info, err := root.Lstat(item.TenantID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("invalid tenant archive directory")
	}
	tenantRoot, err := root.OpenRoot(item.TenantID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer tenantRoot.Close()
	localName := strings.TrimPrefix(name, item.TenantID+"/")
	if err := tenantRoot.Remove(localName); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// A managed upload can share a directory with other files.
	_ = tenantRoot.Remove(path.Dir(localName))
	return nil
}
