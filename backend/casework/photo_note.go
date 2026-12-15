package casework

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// PhotoNote says that photos attached to internal work belong to something
// else, such as a complaint recorded from a later message.
type PhotoNote struct {
	TenantID, ChannelID, ThreadType, ThreadID string
	// MessageIDs are the Zalo messages that carried the photos.
	MessageIDs []string
	// TurnID is the turn that found where the photos belong. A work gets
	// at most one note per turn, so a retried turn adds nothing.
	TurnID string
	Source string
	Text   string
	At     time.Time
}

// DetachPhotosBelongingElsewhere takes the photos off every open internal
// work of the chat that holds one of them, adds a bot note saying where they
// went, and returns those works. Only media the bot captured from Zalo is
// removed; files staff uploaded to an assignment are never touched. The
// work itself stays open: the request it was named after may still be real.
func DetachPhotosBelongingElsewhere(ctx context.Context, note PhotoNote) ([]models.CustomerCase, error) {
	if db.DB == nil || note.TenantID == "" || note.ChannelID == "" || note.ThreadID == "" ||
		strings.TrimSpace(note.TurnID) == "" || len(note.MessageIDs) == 0 || strings.TrimSpace(note.Text) == "" {
		return nil, nil
	}
	note.TurnID = normalizeTurnID(note.TurnID)
	if note.At.IsZero() {
		note.At = time.Now()
	}
	conn := db.DB.WithContext(ctx)
	var works []models.CustomerCase
	err := conn.Model(&models.CustomerCase{}).
		Where("tenant_id = ? AND case_kind = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND status IN ?",
			note.TenantID, Kind, note.ChannelID, note.ThreadType, note.ThreadID, []string{"open", "in_progress"}).
		Where("id IN (?) OR id IN (?)",
			conn.Model(&models.InternalWorkAttachment{}).Select("case_id").
				Where("tenant_id = ? AND batch_part_id = '' AND message_id IN ?", note.TenantID, note.MessageIDs),
			// A retried turn whose photos are already gone still reports
			// the works it noted.
			conn.Model(&models.CustomerCaseEvent{}).Select("case_id").
				Where("tenant_id = ? AND kind = ? AND turn_id = ?", note.TenantID, "note", note.TurnID)).
		Order("created_at, id").Find(&works).Error
	if err != nil || len(works) == 0 {
		return nil, err
	}
	var moved []models.CustomerCase
	for _, work := range works {
		err := conn.Transaction(func(tx *gorm.DB) error {
			// Lock the work first: two deliveries of the same turn then
			// add one note between them.
			var locked models.CustomerCase
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
				Where("tenant_id = ? AND id = ?", note.TenantID, work.ID).Take(&locked).Error; err != nil {
				return err
			}
			// Lock the rows so an archive worker either sees them deleted or
			// its path is queued for removal here.
			var attachments []models.InternalWorkAttachment
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("tenant_id = ? AND case_id = ? AND batch_part_id = '' AND message_id IN ?", note.TenantID, work.ID, note.MessageIDs).
				Find(&attachments).Error; err != nil {
				return err
			}
			if len(attachments) > 0 {
				ids := make([]string, len(attachments))
				for i, attachment := range attachments {
					ids[i] = attachment.ID
				}
				if err := tx.Where("tenant_id = ? AND id IN ?", note.TenantID, ids).Delete(&models.InternalWorkAttachment{}).Error; err != nil {
					return err
				}
				if err := queueUnreferencedWorkFiles(tx, note.TenantID, attachments); err != nil {
					return err
				}
			}
			var existing int64
			if err := tx.Model(&models.CustomerCaseEvent{}).
				Where("tenant_id = ? AND case_id = ? AND kind = ? AND turn_id = ?", note.TenantID, work.ID, "note", note.TurnID).
				Count(&existing).Error; err != nil || existing > 0 {
				return err
			}
			return tx.Create(&models.CustomerCaseEvent{
				ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID, Kind: "note",
				Actor: "bot", ActorName: note.Source, TurnID: note.TurnID,
				Text: clip(note.Text, 2000), Images: "[]", CreatedAt: note.At,
			}).Error
		})
		if err != nil {
			return moved, err
		}
		moved = append(moved, work)
	}
	return moved, nil
}
