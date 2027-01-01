package casework

import (
	"context"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Recorded reports whether a bot noted this work in a chat, rather than a
// person assigning it. Such work has a status, notes and possibly a due time
// (models.InternalWorkDeadline) whose reminders follow from it. It has no
// assigner, no expected time and no reminder schedule that people set.
func (v ManagedWorkView) Recorded() bool { return v.WorkSource != ManagedWorkSource }

// Revision is what an update of the work names as the version it saw.
// Recorded work keeps no version, so the time of its last change stands for
// one.
func (v ManagedWorkView) Revision() uint64 {
	if v.Recorded() {
		return RecordedRevision(v.CustomerCase)
	}
	return v.Version
}

// RecordedRevision is the Revision of recorded work read without its board row.
func RecordedRevision(work models.CustomerCase) uint64 { return uint64(work.UpdatedAt.UnixMilli()) }

// GetBoardWork reads one card the person sees on the board, assigned or
// recorded.
func GetBoardWork(ctx context.Context, scope ManagedWorkScope, caseID string) (ManagedWorkView, error) {
	return getScopedWork(ctx, scope, caseID, true)
}

// LockRecordedWork locks recorded work for a change by the person and returns
// it with their name. The assignee, the owner and admins may change it, as on
// the web; to anyone else it does not exist. Recorded work belongs to a
// channel, whose row is locked before work rows (see RecordReply): confirm,
// when set, checks the person's chat before the work is locked.
func LockRecordedWork(tx *gorm.DB, scope ManagedWorkScope, caseID string, confirm func(*gorm.DB) error) (models.CustomerCase, string, error) {
	var work models.CustomerCase
	var tenant models.Tenant
	if err := tx.Select("id").Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", scope.TenantID).Take(&tenant).Error; err != nil {
		return work, "", err
	}
	member, err := managedMember(tx, scope.TenantID, scope.UserID, true)
	if err != nil {
		return work, "", err
	}
	if confirm != nil {
		if err := confirm(tx); err != nil {
			return work, "", err
		}
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ? AND case_kind = ? AND work_source <> ?",
		scope.TenantID, caseID, Kind, ManagedWorkSource).Take(&work).Error; err != nil {
		return work, "", err
	}
	if !managedAdmin(member) && work.AssigneeID != scope.UserID {
		return models.CustomerCase{}, "", gorm.ErrRecordNotFound
	}
	name, err := managedActorName(tx, scope.UserID)
	return work, name, err
}
