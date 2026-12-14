package casework

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

// AttachmentDirectory is excluded from the shared conversation files route.
const AttachmentDirectory = ".internal-work"
const workAttachmentRoot = "/var/lib/cqa/files/" + AttachmentDirectory

var workAttachmentArchive = channels.NewPersonalZaloAttachmentArchive(workAttachmentRoot)

// RunAttachmentArchive downloads persisted evidence without delaying handoff.
func RunAttachmentArchive(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := purgeDeletedWorkAttachments(ctx, workAttachmentRoot, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("[internal-work] attachment deletion will retry: %v", err)
		}
		var pending []models.InternalWorkAttachment
		err := db.DB.WithContext(ctx).Where("archive_after <= ?", time.Now()).
			Order("archive_after, id").Limit(8).Find(&pending).Error
		if err == nil {
			var saves errgroup.Group
			saves.SetLimit(4)
			for _, attachment := range pending {
				saves.Go(func() error {
					_, err := archiveWorkAttachment(ctx, attachment)
					if err != nil && !errors.Is(err, channels.ErrPersonalZaloAttachmentUnavailable) && ctx.Err() == nil {
						log.Printf("[internal-work] attachment %s archive will retry", attachment.ID)
					}
					return nil
				})
			}
			_ = saves.Wait()
		} else if ctx.Err() == nil {
			log.Printf("[internal-work] could not load pending attachment archives: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func archiveWorkAttachment(ctx context.Context, attachment models.InternalWorkAttachment) (string, error) {
	if attachment.LocalPath != "" {
		return attachment.LocalPath, nil
	}
	if attachment.ArchiveAfter == nil {
		return "", channels.ErrPersonalZaloAttachmentUnavailable
	}
	file, err := workAttachmentArchive.Store(ctx, attachment.TenantID, attachment.CaseID, attachment.ID, 0, channels.Attachment{
		Type: attachment.Type, URL: attachment.SourceURL, Name: attachment.Name,
	})
	updates := map[string]any{"archive_after": nil}
	switch {
	case err == nil:
		updates["local_path"] = file
		updates["source_url"] = ""
	case ctx.Err() != nil:
		return "", ctx.Err()
	case !errors.Is(err, channels.ErrPersonalZaloAttachmentUnavailable):
		updates["archive_after"] = time.Now().Add(2 * time.Minute)
	}
	save := db.DB.WithContext(ctx).Model(&models.InternalWorkAttachment{}).
		Where("id = ? AND tenant_id = ? AND case_id = ? AND local_path = ''", attachment.ID, attachment.TenantID, attachment.CaseID)
	result := save.Updates(updates)
	if err == nil && result.Error != nil {
		return "", result.Error
	}
	if err == nil && result.RowsAffected == 0 {
		// A concurrent archive can publish the same path. Remove the copy
		// only when the attachment row was deleted while we downloaded it.
		var existing models.InternalWorkAttachment
		check := db.DB.WithContext(ctx).Select("id").Where("id = ? AND tenant_id = ? AND case_id = ?",
			attachment.ID, attachment.TenantID, attachment.CaseID).Take(&existing)
		if errors.Is(check.Error, gorm.ErrRecordNotFound) {
			if root, openErr := os.OpenRoot(workAttachmentRoot); openErr == nil {
				_ = root.Remove(file)
				_ = root.Close()
			}
			return "", channels.ErrPersonalZaloAttachmentUnavailable
		}
		if check.Error != nil {
			return "", check.Error
		}
	}
	return file, err
}

// OpenWorkAttachment opens an authorized record from private storage. On the
// first click it can fetch the original if the archive worker is still pending.
func OpenWorkAttachment(ctx context.Context, attachment models.InternalWorkAttachment) (*os.File, error) {
	file, err := archiveWorkAttachment(ctx, attachment)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(workAttachmentRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(file)
}

// RemoveTenantAttachmentArchive removes archived bytes after the tenant rows
// have been deleted.
func RemoveTenantAttachmentArchive(tenantID string) error {
	if tenantID == "" || tenantID == "." || tenantID == ".." || filepath.Base(tenantID) != tenantID {
		return errors.New("invalid tenant attachment archive directory")
	}
	root, err := os.OpenRoot(workAttachmentRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(tenantID)
}
