package appchat

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Files lists the files of a chat, oldest first, without what is in them.
func (s Store) Files(ctx context.Context, owner Owner, chatID string) ([]models.AppChatFile, error) {
	var files []models.AppChatFile
	err := owner.scope(s.DB.WithContext(ctx)).Omit("data").Where("chat_id = ?", chatID).Order("created_at, id").Find(&files).Error
	return files, err
}

// File reads one file of the member; chatID, when set, is the chat it must be in.
func (s Store) File(ctx context.Context, owner Owner, chatID, id string) (models.AppChatFile, error) {
	tx := owner.scope(s.DB.WithContext(ctx)).Where("id = ?", id)
	if chatID != "" {
		tx = tx.Where("chat_id = ?", chatID)
	}
	var file models.AppChatFile
	err := found(tx.Take(&file).Error)
	return file, err
}

// keepFiles moves the files of question from to the one that takes its place:
// those keep names, or all of them when it is nil. It returns how many.
func keepFiles(tx *gorm.DB, owner Owner, chatID, from, to string, keep *[]string) (int, error) {
	files := owner.scope(tx.Model(&models.AppChatFile{})).Where("chat_id = ? AND message_id = ?", chatID, from)
	if keep != nil {
		if len(*keep) == 0 {
			return 0, nil
		}
		files = files.Where("id IN ?", *keep)
	}
	files = files.UpdateColumn("message_id", to)
	return int(files.RowsAffected), files.Error
}

// addFiles stores the files sent with a question that keeps kept others.
func addFiles(tx *gorm.DB, owner Owner, chatID, messageID string, files []models.AppChatFile, kept int, now time.Time) error {
	if len(files) == 0 {
		return nil
	}
	if kept+len(files) > MaxFiles {
		return ErrTooManyFiles
	}
	// The membership row, which the caller holds, keeps this sum true.
	var size int64
	if err := owner.scope(tx.Model(&models.AppChatFile{})).Select("COALESCE(SUM(size), 0)").Scan(&size).Error; err != nil {
		return err
	}
	for _, file := range files {
		size += int64(len(file.Data))
	}
	if size > MaxFileBytes {
		return ErrFilesFull
	}
	for i, file := range files {
		file.ID, file.TenantID, file.UserID, file.ChatID, file.MessageID = uuid.NewString(), owner.TenantID, owner.UserID, chatID, messageID
		file.Size, file.CreatedAt = len(file.Data), now.Add(time.Duration(i)*time.Millisecond) // listed as they were sent
		if err := tx.Create(&file).Error; err != nil {
			return err
		}
	}
	return nil
}

// deleteFiles deletes the files of the member a condition names, with what was
// read of them.
func deleteFiles(tx *gorm.DB, owner Owner, where string, args ...any) error {
	var ids []string
	if err := owner.scope(tx.Model(&models.AppChatFile{})).Where(where, args...).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return err
	}
	if err := tx.Where("file_id IN ?", ids).Delete(&models.AppChatFileReading{}).Error; err != nil {
		return err
	}
	return tx.Where("id IN ?", ids).Delete(&models.AppChatFile{}).Error
}

// Readings are the pages of a file that were copied out before.
func (s Store) Readings(ctx context.Context, owner Owner, fileID string) ([]models.AppChatFileReading, error) {
	var rows []models.AppChatFileReading
	err := owner.scope(s.DB.WithContext(ctx)).Where("file_id = ?", fileID).Find(&rows).Error
	return rows, err
}

// KeepReading keeps a page that was paid for, unless the file was deleted
// meanwhile. The database's logger would write the page to the server's log.
func (s Store) KeepReading(ctx context.Context, owner Owner, fileID string, page int, text string, cut bool) {
	quiet := s.DB.Session(&gorm.Session{Context: context.WithoutCancel(ctx), Logger: logger.Discard})
	err := quiet.Exec("INSERT IGNORE INTO app_chat_file_readings (file_id, page, tenant_id, user_id, chat_id, text, cut, created_at) "+
		"SELECT id, ?, tenant_id, user_id, chat_id, ?, ?, ? FROM app_chat_files WHERE tenant_id = ? AND user_id = ? AND id = ?",
		page, text, cut, time.Now().UTC(), owner.TenantID, owner.UserID, fileID).Error
	if err != nil {
		log.Printf("[app-chat] file %s: keep page %d: %v", fileID, page, err)
	}
}
