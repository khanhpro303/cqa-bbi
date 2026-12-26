package agenttask

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// EventGivenFiles: the giver sent more files to a task already given.
const EventGivenFiles = "given_files"

// ErrAtWork: a run reads the files of its task when it starts, so one sent
// meanwhile would be missed.
var ErrAtWork = errors.New("trợ lý đang làm dở một lượt nên chưa nhận thêm file: gửi lại khi lượt này xong")

// AddFiles gives the tree of a personal assistant's task more files, from the
// person it works for (CheckGivenFiles). A file with an ID that the tree
// already holds was sent before and is not added again. Its next run reads them.
func (s Store) AddFiles(ctx context.Context, tenantID, rootID, userID string, files []models.AgentTaskFile) error {
	if len(files) == 0 || userID == "" {
		return ErrInvalid
	}
	added := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var root models.AgentTask
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Omit("result").
			Where("tenant_id = ? AND id = ? AND parent_id = ''", tenantID, rootID).Take(&root).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if root.OwnerUserID != userID {
			return ErrFilesRefused
		}
		held, err := Store{DB: tx}.Files(ctx, tenantID, rootID)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, f := range held {
			have[f.ID] = true
		}
		var fresh []models.AgentTaskFile
		for _, f := range files {
			if f.ID == "" {
				f.ID = uuid.NewString()
			}
			if !have[f.ID] {
				have[f.ID] = true
				fresh = append(fresh, f)
			}
		}
		switch {
		case len(fresh) == 0:
			return nil
		case IsEnded(root.Status):
			return ErrEnded
		case root.Status == Running:
			return ErrAtWork
		case len(held)+len(fresh) > maxFilesPerTree:
			return &GivenFileError{Name: fresh[0].Name, Reason: errTreeFiles}
		}
		// Before the files: whoever sees them sees that they are the giver's.
		if err := (Store{DB: tx}).NoteDataRead(ctx, tenantID, rootID, []string{GivenFiles}); err != nil {
			return err
		}
		now := time.Now()
		names := make([]string, len(fresh))
		for i, f := range fresh {
			f.TenantID, f.TaskID, f.UploadedBy = tenantID, rootID, userID
			f.CreatedAt = now.Add(time.Duration(i) * time.Millisecond) // listed in the order they were sent
			if err := tx.Create(&f).Error; err != nil {
				return err
			}
			names[i] = f.Name
		}
		added = true
		return event(tx, root, EventGivenFiles, UserActor(userID), strings.Join(names, ", "), nil, now)
	})
	if err == nil && added {
		s.changed(tenantID)
	}
	return err
}
