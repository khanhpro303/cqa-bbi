package customercases

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// ChangeWorkStatusTx changes the status of internal work that has no managed
// row, with the history line of the case editor.
func ChangeWorkStatusTx(tx *gorm.DB, work models.CustomerCase, status, actorName string, at time.Time) error {
	updates := map[string]any{"status": status, "resolved_at": nil, "updated_at": at}
	if !IsOpen(status) {
		updates["resolved_at"] = at
	}
	if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).Updates(updates).Error; err != nil {
		return err
	}
	if err := casework.StatusChangedTx(tx, work.TenantID, work.ID, status, at); err != nil {
		return err
	}
	return AddEventTx(tx, work, "status", actorName, fmt.Sprintf("%s → %s", StatusLabel(work.Status), StatusLabel(status)))
}

// UpdateRecordedWork writes the progress a person reports in a chat on work a
// bot recorded (casework.ManagedWorkView.Recorded). As in the case editor, the
// assignee may set any status. The Version of change is the work's Revision as
// the person saw it: work that changed since is left as it is.
func UpdateRecordedWork(ctx context.Context, change casework.ManagedProgressInput) (casework.ManagedWorkView, error) {
	note := strings.TrimSpace(change.Note)
	if change.ETA != nil || change.Position != nil || change.Version == 0 || utf8.RuneCountInString(note) > 4000 ||
		(change.Status == "" && note == "") || (change.Status != "" && !slices.Contains(Statuses, change.Status)) {
		return casework.ManagedWorkView{}, casework.ErrManagedInvalid
	}
	scope := casework.ManagedWorkScope{TenantID: change.TenantID, UserID: change.UserID}
	var written time.Time
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		work, actor, err := casework.LockRecordedWork(tx, scope, change.CaseID, func(tx *gorm.DB) error {
			if change.Confirm == nil {
				return nil
			}
			return change.Confirm(tx, change.Status, nil)
		})
		if err != nil {
			return err
		}
		if casework.RecordedRevision(work) != change.Version {
			return casework.ErrManagedConflict
		}
		at := change.At
		if at.IsZero() {
			at = time.Now()
		}
		// Every change must move the revision on, also after a message whose
		// clock ran ahead.
		at = at.UTC().Truncate(time.Millisecond)
		if !at.After(work.UpdatedAt) {
			at = work.UpdatedAt.Add(time.Millisecond)
		}
		written = work.UpdatedAt
		if change.Status != "" && change.Status != work.Status {
			if err := ChangeWorkStatusTx(tx, work, change.Status, actor, at); err != nil {
				return err
			}
			written = at
		}
		if note != "" {
			if err := AddEventTx(tx, work, "note", actor, note); err != nil {
				return err
			}
			if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).
				Update("updated_at", at).Error; err != nil {
				return err
			}
			written = at
		}
		if written.Equal(work.UpdatedAt) {
			return nil
		}
		var user models.User
		if err := tx.Select("id", "email").Where("id = ?", change.UserID).Take(&user).Error; err != nil {
			return err
		}
		// The activity log line of the web's case editor, which has an address.
		return tx.Create(&models.ActivityLog{ID: pkg.NewUUID(), TenantID: work.TenantID, UserID: user.ID, UserEmail: user.Email,
			Action: "customer_case.updated", ResourceType: "customer_case", ResourceID: work.ID, Detail: work.Title, CreatedAt: at}).Error
	})
	if err != nil {
		return casework.ManagedWorkView{}, err
	}
	view, err := casework.GetBoardWork(ctx, scope, change.CaseID)
	if err == nil {
		// The Revision this change made, also when someone changed the work since.
		view.UpdatedAt = written
	}
	return view, err
}
