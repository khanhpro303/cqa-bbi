package drivekb

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// ErrNotConnected is returned for an action that needs a connected folder.
var ErrNotConnected = errors.New("drive is not connected")

// Settings are the limits an admin can change.
type Settings struct {
	MaxFileKB    int
	LoadFromHour int
	LoadToHour   int
}

// DefaultSettings loads notes of up to 1 MB between 22:00 and 06:00.
var DefaultSettings = Settings{MaxFileKB: 1024, LoadFromHour: 22, LoadToHour: 6}

// Valid reports whether the limits are usable.
func (s Settings) Valid() bool {
	return s.MaxFileKB >= 1 && s.MaxFileKB <= maxNoteBytes>>10 &&
		s.LoadFromHour >= 0 && s.LoadFromHour <= 23 && s.LoadToHour >= 0 && s.LoadToHour <= 23
}

// GetSource returns the tenant's source, or nil when none was ever set.
func GetSource(ctx context.Context, tenantID string) (*models.DriveKnowledgeSource, error) {
	var found []models.DriveKnowledgeSource
	if err := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Limit(1).Find(&found).Error; err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// Connect checks the folder with Google and saves it. Empty credentials keep
// the stored key file. The next run lists the folder; content is loaded at
// night or on request, so an admin can review the files first.
func (s *Service) Connect(ctx context.Context, tenantID string, credentials []byte, folderID string, settings Settings) error {
	current, err := GetSource(ctx, tenantID)
	if err != nil {
		return err
	}
	var encrypted []byte
	if len(credentials) == 0 {
		if current == nil || len(current.CredentialsEncrypted) == 0 {
			return coded(ErrCredentials, errors.New("a key file is required"))
		}
		encrypted = current.CredentialsEncrypted
		if credentials, err = pkg.Decrypt(encrypted, s.encryptionKey); err != nil {
			return coded(ErrCredentials, errors.New("stored key file cannot be decrypted"))
		}
	} else if encrypted, err = pkg.Encrypt(credentials, s.encryptionKey); err != nil {
		return err
	}
	client, err := s.newClient(credentials)
	if err != nil {
		return err
	}
	folder, err := client.folder(ctx, folderID)
	if err != nil {
		return err
	}
	row := models.DriveKnowledgeSource{
		TenantID: tenantID, CredentialsEncrypted: encrypted, ClientEmail: client.email,
		FolderID: folder.ID, FolderName: truncateRunes(folder.Name, 255), SharedDriveID: folder.DriveID, Enabled: true,
		MaxFileKB: settings.MaxFileKB, LoadFromHour: settings.LoadFromHour, LoadToHour: settings.LoadToHour,
	}
	author, err := GetAuthor(ctx, tenantID)
	if err != nil {
		return err
	}
	moved := false
	// Dropping the bookmark lists the folder again, and dropping the lease
	// stops a worker that still syncs the previous folder.
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Read under the lock: the guard may have been switched on, or another
		// folder connected, meanwhile.
		var held []models.DriveKnowledgeSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ?", tenantID).Find(&held).Error; err != nil {
			return err
		}
		guarded := len(held) > 0 && held[0].GoogleGuard
		if guarded {
			if err := sharingVisible(folder, s.now()); err != nil {
				return err
			}
		}
		// The guard is not this row's to change: only SetGoogleGuard is.
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Omit("GoogleGuard").Create(&row).Error; err != nil {
			return err
		}
		if guarded {
			if err := forgetReaders(tx, tenantID); err != nil {
				return err
			}
		}
		if len(held) == 0 || held[0].FolderID == folder.ID {
			return nil
		}
		// The account for new notes was let into the previous folder only.
		moved = true
		if err := tx.Delete(&models.DriveNoteAuthor{}, "tenant_id = ? AND folder_id <> ?", tenantID, folder.ID).Error; err != nil {
			return err
		}
		// Notes of the previous folder close now, not when the new one has
		// been listed. Those found in both come back with that listing.
		return markRemoved(tx, tenantID, s.now(), "removed_at IS NULL")
	})
	if err == nil && moved && author != nil && author.FolderID != folder.ID {
		s.forget(ctx, *author)
	}
	return err
}

// SaveSettings changes the limits only.
func (s *Service) SaveSettings(ctx context.Context, tenantID string, settings Settings) error {
	return updateConnected(ctx, tenantID, map[string]any{
		"max_file_kb": settings.MaxFileKB, "load_from_hour": settings.LoadFromHour, "load_to_hour": settings.LoadToHour,
	})
}

// RequestSync asks for a check and a load as soon as possible, and for another
// try at a copy of the rights that failed.
func (s *Service) RequestSync(ctx context.Context, tenantID string) error {
	if err := updateConnected(ctx, tenantID, map[string]any{"sync_requested_at": s.now(), "next_check_at": nil}); err != nil {
		return err
	}
	return s.retryRightsCopy(ctx, tenantID)
}

func updateConnected(ctx context.Context, tenantID string, values map[string]any) error {
	src, err := GetSource(ctx, tenantID)
	if err != nil {
		return err
	}
	if src == nil || !src.Enabled {
		return ErrNotConnected
	}
	return db.DB.WithContext(ctx).Model(&models.DriveKnowledgeSource{}).
		Where("tenant_id = ? AND enabled = ?", tenantID, true).Updates(values).Error
}

// Disconnect forgets the key file and the account for new notes, and hides
// every note at once. The copies are purged after the same grace period as a
// deleted note.
func (s *Service) Disconnect(ctx context.Context, tenantID string) error {
	var author *models.DriveNoteAuthor
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) (err error) {
		author, err = s.disconnect(tx, tenantID)
		return err
	})
	if err == nil && author != nil {
		s.forget(ctx, *author)
	}
	return err
}

// disconnect returns the account that was removed, if any: its access ends
// (forget) once tx is committed.
func (s *Service) disconnect(tx *gorm.DB, tenantID string) (*models.DriveNoteAuthor, error) {
	// The source first: ConnectAuthor holds it while it keeps an account.
	if err := updateSource(tx, tenantID, map[string]any{
		"credentials_encrypted": nil, "client_email": "", "enabled": false, "page_token": "", "lease_token": "", "lease_until": nil,
		"sync_requested_at": nil, "next_check_at": nil, "error": "", "error_count": 0,
	}); err != nil {
		return nil, err
	}
	// As it is now, whatever tx has read before.
	author, err := authorOf(tx.Clauses(clause.Locking{Strength: "UPDATE"}), tenantID)
	if err != nil {
		return nil, err
	}
	if err := tx.Delete(&models.DriveNoteAuthor{}, "tenant_id = ?", tenantID).Error; err != nil {
		return nil, err
	}
	if err := tx.Delete(&models.KnowledgeRightsCopy{}, "tenant_id = ?", tenantID).Error; err != nil {
		return nil, err
	}
	return author, markRemoved(tx, tenantID, s.now(), "removed_at IS NULL")
}

// DeleteTenant forgets the folder of a company that is deleted in tx, with the
// drafts. The caller runs endAccess once tx is committed: Google cannot be told
// that an access did not end after all.
func (s *Service) DeleteTenant(tx *gorm.DB, tenantID string) (endAccess func(context.Context), err error) {
	author, err := s.disconnect(tx, tenantID)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) {
		if author != nil {
			s.forget(ctx, *author)
		}
	}, tx.Delete(&models.DriveNoteDraft{}, "tenant_id = ?", tenantID).Error
}

func markRemoved(tx *gorm.DB, tenantID string, at time.Time, where string, args ...any) error {
	return tx.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ?", tenantID).Where(where, args...).
		Update("removed_at", at).Error
}
