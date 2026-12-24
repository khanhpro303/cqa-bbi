package drivekb

import (
	"context"
	"database/sql"
	"errors"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// ErrNoNote: there is no such note for whom asks. It does not tell a note they
// may not read from one that is not there.
var ErrNoNote = errors.New("drivekb: no such note")

// FileURL opens a note on Google Drive, for whom Google lets in.
func FileURL(fileID string) string { return "https://drive.google.com/file/d/" + fileID + "/view" }

// Outdated reports whether f was changed on Google Drive after what is loaded
// of it: that text comes with the next load.
func Outdated(f models.DriveKnowledgeFile) bool { return f.LoadedMD5 != f.MD5 }

// ReadNote returns up to limit passages of a note from position on, in order,
// as asker may read them now. fileID may be the note's link. What a passage
// repeats of the one before it is left out.
func ReadNote(ctx context.Context, tenantID, fileID string, asker Asker, position, limit int) ([]Passage, error) {
	var out []Passage
	fileID = idOf(fileID, "/file/d/")
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		reader, err := asker(tx)
		if err != nil {
			return err
		}
		rules, connected, err := rulesOf(tx, tenantID)
		if err != nil {
			return err
		}
		var files []models.DriveKnowledgeFile
		if err := tx.Where("tenant_id = ? AND file_id = ?", tenantID, fileID).Limit(1).Find(&files).Error; err != nil {
			return err
		}
		if !connected || len(files) == 0 || !rules.CanRead(files[0], reader) {
			return ErrNoNote
		}
		f := files[0]
		var chunks []models.DriveKnowledgeChunk
		if err := tx.Select("position", "heading", "content").Where("tenant_id = ? AND file_id = ? AND version = ? AND position >= ?", tenantID, f.FileID, f.Version, position-1).
			Order("position").Limit(limit + 1).Find(&chunks).Error; err != nil {
			return err
		}
		before := ""
		for _, c := range chunks {
			if c.Position >= position && len(out) < limit {
				out = append(out, Passage{File: f, Position: c.Position, Heading: c.Heading, Content: knowledge.WithoutOverlap(before, c.Content), Open: rules.openToStaff(f)})
			}
			before = c.Content
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	return out, err
}
