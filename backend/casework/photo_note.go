package casework

import (
	"context"
	"strings"
	"time"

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

// NotePhotosBelongElsewhere adds a bot note to every open internal work of
// the chat that holds one of the photos and returns those works. The photos
// stay attached: the note tells staff the work may have been opened or
// named from the wrong evidence, and they decide what to change.
func NotePhotosBelongElsewhere(ctx context.Context, note PhotoNote) ([]models.CustomerCase, error) {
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
		Where("id IN (?)", conn.Model(&models.InternalWorkAttachment{}).Select("case_id").
			Where("tenant_id = ? AND message_id IN ?", note.TenantID, note.MessageIDs)).
		Order("created_at, id").Find(&works).Error
	if err != nil || len(works) == 0 {
		return nil, err
	}
	var noted []models.CustomerCase
	for _, work := range works {
		var existing int64
		if err := conn.Model(&models.CustomerCaseEvent{}).
			Where("tenant_id = ? AND case_id = ? AND kind = ? AND turn_id = ?", note.TenantID, work.ID, "note", note.TurnID).
			Count(&existing).Error; err != nil {
			return noted, err
		}
		if existing == 0 {
			event := models.CustomerCaseEvent{
				ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID, Kind: "note",
				Actor: "bot", ActorName: note.Source, TurnID: note.TurnID,
				Text: clip(note.Text, 2000), Images: "[]", CreatedAt: note.At,
			}
			if err := conn.Create(&event).Error; err != nil {
				return noted, err
			}
		}
		noted = append(noted, work)
	}
	return noted, nil
}
