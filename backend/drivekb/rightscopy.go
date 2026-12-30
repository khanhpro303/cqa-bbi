package drivekb

import (
	"bytes"
	"context"
	"errors"
	"log"
	"runtime/debug"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Copying the rights table into MEMORY.md (copyRights). The rights count as
// soon as they are saved in the app, whatever becomes of the copy.

// RequestRightsCopy asks for a copy in tx, the change of the rights that makes
// one necessary. removed are the tags it deletes. Without a connected folder
// there is nothing to copy to.
func (s *Service) RequestRightsCopy(tx *gorm.DB, tenantID string, removed ...string) error {
	var sources []models.DriveKnowledgeSource
	if err := tx.Select("folder_id").Where("tenant_id = ? AND enabled = ?", tenantID, true).Find(&sources).Error; err != nil || len(sources) == 0 {
		return err
	}
	// The column rounds: a time ahead of now would keep CopyRightsNow from it.
	now := s.now().Truncate(time.Millisecond)
	fresh := models.KnowledgeRightsCopy{TenantID: tenantID, FolderID: sources[0].FolderID, Removed: models.KnowledgeTagList{}, UpdatedAt: now}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&fresh).Error; err != nil {
		return err
	}
	var row models.KnowledgeRightsCopy
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row, "tenant_id = ?", tenantID).Error; err != nil {
		return err
	}
	if row.FolderID != fresh.FolderID {
		row.FolderID, row.Removed, row.CopiedAt = fresh.FolderID, nil, nil
	}
	left := models.KnowledgeTagList{}
	for _, tag := range slices.Concat(row.Removed, removed) {
		if !slices.Contains(left, tag) {
			left = append(left, tag)
		}
	}
	row.Removed, row.Asked, row.Attempts, row.NextAt, row.Error, row.UpdatedAt = left, row.Asked+1, 0, &now, "", now
	return tx.Save(&row).Error
}

// RightsCopyOf returns how the copy into the connected folder stands, nil when
// none was asked for.
func RightsCopyOf(ctx context.Context, src *models.DriveKnowledgeSource) (*models.KnowledgeRightsCopy, error) {
	if src == nil || !src.Enabled {
		return nil, nil
	}
	var rows []models.KnowledgeRightsCopy
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND folder_id = ?", src.TenantID, src.FolderID).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// retryRightsCopy tries a copy that failed again: whoever asks may have mended
// what was wrong.
func (s *Service) retryRightsCopy(ctx context.Context, tenantID string) error {
	return db.DB.WithContext(ctx).Model(&models.KnowledgeRightsCopy{}).Where("tenant_id = ? AND error <> ?", tenantID, "").
		Updates(map[string]any{"next_at": s.now(), "attempts": 0, "error": "", "asked": gorm.Expr("asked + 1")}).Error
}

// CopyRightsNow does the copy that waits for a tenant, if any. What it cannot
// do now, copyRightsDue goes on with.
func (s *Service) CopyRightsNow(ctx context.Context, tenantID string) {
	s.copyRightsWhere(ctx, "tenant_id = ?", tenantID)
}

// copyRightsEachMinute goes on with copies that failed or broke off. It is apart
// from settleDrafts: a slow copy must not hold up the notes people save.
func (s *Service) copyRightsEachMinute(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.copyRightsDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) copyRightsDue(ctx context.Context) { s.copyRightsWhere(ctx, "1 = 1") }

func (s *Service) copyRightsWhere(ctx context.Context, where string, args ...any) {
	defer func() {
		// It runs on its own, where nothing else would catch this. The lease
		// brings the copy back.
		if r := recover(); r != nil {
			log.Printf("[drivekb] copy rights: panic: %v\n%s", r, debug.Stack())
		}
	}()
	var due []models.KnowledgeRightsCopy
	err := db.DB.WithContext(ctx).Where("next_at <= ?", s.now()).Where(where, args...).Order("next_at").Limit(20).Find(&due).Error
	if err != nil && ctx.Err() == nil {
		log.Printf("[drivekb] rights to copy: %v", err)
	}
	for _, row := range due {
		// A run that breaks off is taken up again once its lease is over.
		claimed, err := s.updateRightsCopy(ctx, row, map[string]any{"next_at": s.now().Add(saveLease), "attempts": row.Attempts + 1}, "next_at <= ?", s.now())
		if err != nil || !claimed {
			continue
		}
		s.finishRightsCopy(ctx, row, s.copyRightsOf(ctx, row))
	}
}

func (s *Service) finishRightsCopy(ctx context.Context, row models.KnowledgeRightsCopy, err error) {
	now := s.now()
	values := map[string]any{"next_at": nil, "error": "", "copied_at": now, "removed": models.KnowledgeTagList{}}
	if err != nil {
		log.Printf("[drivekb] tenant=%s copy rights: %v", row.TenantID, err)
		values = map[string]any{"next_at": nil, "error": reason(err)}
		if !final(err) {
			values["next_at"] = now.Add(backoff(row.Attempts))
		}
	}
	// Also when the time of the run is over.
	_, _ = s.updateRightsCopy(context.WithoutCancel(ctx), row, values, "1 = 1")
}

// updateRightsCopy changes row unless another copy was asked for since it was
// read: that one starts anew.
func (s *Service) updateRightsCopy(ctx context.Context, row models.KnowledgeRightsCopy, values map[string]any, where string, args ...any) (bool, error) {
	values["updated_at"] = s.now()
	done := db.DB.WithContext(ctx).Model(&models.KnowledgeRightsCopy{}).
		Where("tenant_id = ? AND folder_id = ? AND asked = ?", row.TenantID, row.FolderID, row.Asked).Where(where, args...).Updates(values)
	if done.Error != nil {
		log.Printf("[drivekb] tenant=%s copy rights: %v", row.TenantID, done.Error)
	}
	return done.RowsAffected == 1, done.Error
}

func (s *Service) copyRightsOf(ctx context.Context, row models.KnowledgeRightsCopy) error {
	ctx, cancel := context.WithTimeout(ctx, saveRun)
	defer cancel()
	unlock, err := lockVault(ctx, row.TenantID)
	if err != nil {
		return err
	}
	defer unlock()
	src, err := GetSource(ctx, row.TenantID)
	if err != nil {
		return err
	}
	if src == nil || !src.Enabled || src.FolderID != row.FolderID {
		return refuseNote("drive_off", "Kho Google Drive đã ngắt kết nối hoặc đổi sang thư mục khác.")
	}
	client, err := s.sourceClient(*src)
	if err != nil {
		return err
	}
	writer := client.with(writeScope, nil)
	// An admin can disconnect, move, or rotate the key while Drive is being
	// read. Hold the source row during each write, including imports into the
	// app when the table on Drive already matches.
	withCurrentSource := func(ctx context.Context, write func(*gorm.DB) error) error {
		return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var current models.DriveKnowledgeSource
			err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("credentials_encrypted").
				Take(&current, "tenant_id = ? AND folder_id = ? AND enabled = ?", row.TenantID, row.FolderID, true).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return refuseNote("drive_off", "Kho Google Drive đã ngắt kết nối hoặc đổi cấu hình.")
			}
			if err != nil {
				return err
			}
			if !bytes.Equal(current.CredentialsEncrypted, src.CredentialsEncrypted) {
				return refuseNote("drive_off", "Kho Google Drive đã ngắt kết nối hoặc đổi cấu hình.")
			}
			return write(tx)
		})
	}
	replace := func(ctx context.Context, fileID string, content []byte) (file driveFile, err error) {
		err = withCurrentSource(ctx, func(_ *gorm.DB) error {
			file, err = writer.replace(ctx, fileID, content)
			return err
		})
		return file, err
	}
	today := s.now().In(s.location(row.TenantID)).Format(time.DateOnly)
	var purposes map[string]string
	if err := s.again(ctx, client, func() error {
		return addToFile(ctx, client, writer, src.FolderID, vaultMemory, today, func(text string) (string, error) {
			rights, err := ListRights(ctx, db.DB, row.TenantID)
			if err != nil {
				return "", err
			}
			text, purposes, err = copyRights(text, rights, row.Removed)
			return text, err
		}, replace)
	}); err != nil {
		return err
	}
	// From here on the app has the words too, and they can be changed there.
	if len(purposes) == 0 {
		return nil
	}
	return withCurrentSource(ctx, func(tx *gorm.DB) error {
		for tag, purpose := range purposes {
			if err := tx.Model(&models.KnowledgeAccessTag{}).Where("tenant_id = ? AND tag = ? AND purpose IS NULL", row.TenantID, tag).
				UpdateColumn("purpose", purpose).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
