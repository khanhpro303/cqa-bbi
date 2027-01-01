package casework

import (
	"context"
	"errors"
	"time"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workdeadline"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ScheduleDeadline is the reminder schedule of recorded work: its times follow
// from the due time (workdeadline.ReminderTimes).
const ScheduleDeadline = "deadline"

// RecordedDeadline is a due time for work a bot records.
type RecordedDeadline struct {
	workdeadline.Deadline
	Calendar workdeadline.Calendar
	// Remind plans the messages to staff; off when the channel does not tell
	// staff about such work.
	Remind bool
	// Handover marks work from a handover, which a channel announces only with
	// its second switch on.
	Handover bool
}

// openingDeadline stores the due time of new recorded work.
func openingDeadline(tx *gorm.DB, work models.CustomerCase, deadline *RecordedDeadline, at time.Time) error {
	if deadline == nil {
		return nil
	}
	return saveRecordedDeadline(tx, work, *deadline, at)
}

// followupDeadline moves the due time of recorded work when a later message
// states another one. It never replaces a time set by staff in the app, and a
// customer's message never replaces a time that staff stated. The caller holds
// the work's row; the deadline is read with a lock because the transaction's
// snapshot can be older than an edit it waited for.
func followupDeadline(tx *gorm.DB, work models.CustomerCase, deadline *RecordedDeadline, source string, at time.Time) error {
	if deadline == nil || deadline.Source != workdeadline.SourceStated || deadline.DueAt == nil || work.WorkSource == ManagedWorkSource {
		return nil
	}
	current, found, err := lockRecordedDeadline(tx, work)
	if err != nil {
		return err
	}
	if found && (current.Source == workdeadline.SourceStaff || current.ByStaff && !deadline.ByStaff ||
		current.DueAt != nil && current.DueAt.Equal(*deadline.DueAt)) {
		return nil
	}
	if found {
		// Whether staff hear about this work was settled when it was opened.
		deadline.Remind, deadline.Handover = deadline.Remind && current.Remind, current.Handover
	}
	if err := saveRecordedDeadline(tx, work, *deadline, at); err != nil {
		return err
	}
	// Without a turn ID: that names the event a repeated turn resumes from.
	return tx.Create(&models.CustomerCaseEvent{ID: pkg.NewUUID(), TenantID: work.TenantID, CaseID: work.ID, Kind: "deadline",
		Actor: "bot", ActorName: source, Text: deadlineEventText(deadline.DueAt), Images: "[]", CreatedAt: at}).Error
}

// sameDue compares to the second: a browser keeps no more than milliseconds.
func sameDue(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Truncate(time.Second).Equal(b.Truncate(time.Second))
}

func lockRecordedDeadline(tx *gorm.DB, work models.CustomerCase) (models.InternalWorkDeadline, bool, error) {
	var row models.InternalWorkDeadline
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND case_id = ?", work.TenantID, work.ID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, false, nil
	}
	return row, err == nil, err
}

func saveRecordedDeadline(tx *gorm.DB, work models.CustomerCase, deadline RecordedDeadline, at time.Time) error {
	at = at.UTC()
	row := models.InternalWorkDeadline{CaseID: work.ID, TenantID: work.TenantID, DueAt: managedUTC(deadline.DueAt), Source: deadline.Source,
		Level: deadline.Level, Reason: workdeadline.ClipReason(deadline.Reason), ByStaff: deadline.ByStaff, Remind: deadline.Remind, Handover: deadline.Handover,
		CreatedAt: at, UpdatedAt: at}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "case_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"due_at", "source", "level", "reason", "by_staff", "remind", "handover", "updated_at"}),
	}).Create(&row).Error; err != nil {
		return err
	}
	return PlanDeadlineReminder(tx, work, row, deadline.Calendar, at)
}

// PlanDeadlineReminder sets the next reminder of recorded work from its due
// time, or stops its reminders when none is left. A message being sent for the
// earlier due time loses its claim and plans nothing after this.
func PlanDeadlineReminder(tx *gorm.DB, work models.CustomerCase, deadline models.InternalWorkDeadline, cal workdeadline.Calendar, at time.Time) error {
	var next *time.Time
	if deadline.Remind && deadline.DueAt != nil && validManagedOpen(work.Status) {
		next = workdeadline.NextReminder(*deadline.DueAt, cal, at)
	}
	if next == nil {
		return stopSchedule(tx, work.TenantID, work.ID, ScheduleDeadline)
	}
	return upsertManagedSchedule(tx, work, ScheduleDeadline, *next, 0)
}

// StopDeadlineReminder ends the reminders of closed recorded work.
func StopDeadlineReminder(tx *gorm.DB, tenantID, caseID string) error {
	return stopSchedule(tx, tenantID, caseID, ScheduleDeadline)
}

// StatusChangedTx follows a status change of recorded work: closed work is not
// reminded of any more, reopened work is for what is left of its due time.
func StatusChangedTx(tx *gorm.DB, tenantID, caseID, status string, at time.Time) error {
	if !validManagedOpen(status) {
		return StopDeadlineReminder(tx, tenantID, caseID)
	}
	var row models.InternalWorkDeadline
	err := tx.Where("tenant_id = ? AND case_id = ?", tenantID, caseID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (row.DueAt == nil || !row.Remind) {
		return nil
	}
	if err != nil {
		return err
	}
	var schedule models.InternalWorkReminderSchedule
	err = tx.Where("tenant_id = ? AND case_id = ? AND kind = ?", tenantID, caseID, ScheduleDeadline).Take(&schedule).Error
	if err == nil && schedule.IsActive {
		return nil // Only moved between open and in progress.
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return PlanDeadlineReminder(tx, models.CustomerCase{ID: caseID, TenantID: tenantID, Status: status}, row,
		workdeadline.LoadLocalCalendar(tx.Statement.Context, tx, tenantID), at)
}

func stopSchedule(tx *gorm.DB, tenantID, caseID, kind string) error {
	return tx.Model(&models.InternalWorkReminderSchedule{}).
		Where("tenant_id = ? AND case_id = ? AND kind = ? AND is_active = ?", tenantID, caseID, kind, true).
		Updates(map[string]any{"is_active": false, "next_run_at": nil, "version": gorm.Expr("version + 1"),
			"claim_token": "", "claimed_until": nil}).Error
}

func deadlineEventText(due *time.Time) string {
	if due == nil {
		return "Bỏ hạn"
	}
	return "Hạn mới: " + due.In(workdeadline.Location).Format("15:04 02/01/2006")
}

// DeadlineChange is a person setting (DueAt) or removing (nil) the due time.
type DeadlineChange struct {
	TenantID, UserID, CaseID string
	// Version is the Revision of the work as the person saw it. Only the web
	// editor of recorded work, which keeps none, leaves it out and sends Seen.
	Version  uint64
	DueAt    *time.Time
	At       time.Time
	Calendar workdeadline.Calendar
	// Seen is the due time the person was looking at, for the web editor of
	// recorded work; set CheckSeen with it.
	CheckSeen bool
	Seen      *time.Time
	// Remind plans the messages of recorded work; Handover is kept with it.
	Remind, Handover bool
	// Confirm consumes the chat turn that allows the change, before the work
	// is locked (see LockRecordedWork).
	Confirm func(tx *gorm.DB) error
	// Audit, when set, records the change while the work is still locked.
	Audit func(tx *gorm.DB, work models.CustomerCase) error
}

// ChangeDeadline sets the due time of a card, assigned or recorded, and moves
// its reminders and the assigner's report with it. Assigned work: the
// assigner, the assignee's direct manager, the owner and admins. Recorded
// work: the person in charge, the owner and admins.
func ChangeDeadline(ctx context.Context, change DeadlineChange) (ManagedWorkView, error) {
	at := change.At
	if at.IsZero() {
		at = time.Now()
	}
	change.At = at.UTC()
	change.DueAt = managedUTC(change.DueAt)
	if change.Calendar == nil || change.DueAt != nil && (!change.DueAt.After(change.At) || change.DueAt.After(change.At.AddDate(5, 0, 0))) {
		return ManagedWorkView{}, ErrManagedInvalid
	}
	scope := ManagedWorkScope{TenantID: change.TenantID, UserID: change.UserID}
	seen, err := GetBoardWork(ctx, scope, change.CaseID)
	if err != nil {
		return ManagedWorkView{}, err
	}
	write := changeRecordedDeadline
	if !seen.Recorded() {
		write = changeManagedDeadline
	}
	var written time.Time
	// READ COMMITTED: two people can move sibling cards of one batch at once,
	// and the later one must see the other's due time for the report.
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		written, err = write(tx, change)
		return err
	}, boardTxOptions)
	if err != nil {
		return ManagedWorkView{}, err
	}
	view, err := GetBoardWork(ctx, scope, change.CaseID)
	if err == nil && view.Recorded() {
		// The Revision this change made, also when someone changed the work since.
		view.UpdatedAt = written
	}
	return view, err
}

func changeRecordedDeadline(tx *gorm.DB, change DeadlineChange) (time.Time, error) {
	work, actor, err := LockRecordedWork(tx, ManagedWorkScope{TenantID: change.TenantID, UserID: change.UserID}, change.CaseID, change.Confirm)
	if err != nil {
		return time.Time{}, err
	}
	if !validManagedOpen(work.Status) {
		return time.Time{}, ErrManagedForbidden
	}
	if change.Version != 0 && RecordedRevision(work) != change.Version {
		return time.Time{}, ErrManagedConflict
	}
	if change.CheckSeen {
		current, _, err := lockRecordedDeadline(tx, work)
		if err != nil {
			return time.Time{}, err
		}
		if !sameDue(current.DueAt, change.Seen) {
			return time.Time{}, ErrManagedConflict
		}
	}
	at := change.At.Truncate(time.Millisecond)
	if !at.After(work.UpdatedAt) {
		at = work.UpdatedAt.Add(time.Millisecond)
	}
	if err := saveRecordedDeadline(tx, work, RecordedDeadline{
		Deadline: workdeadline.Deadline{DueAt: change.DueAt, Source: workdeadline.SourceStaff, ByStaff: true},
		Calendar: change.Calendar, Remind: change.Remind, Handover: change.Handover,
	}, change.At); err != nil {
		return time.Time{}, err
	}
	if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", work.TenantID, work.ID).
		Update("updated_at", at).Error; err != nil {
		return time.Time{}, err
	}
	if change.Audit != nil {
		if err := change.Audit(tx, work); err != nil {
			return time.Time{}, err
		}
	}
	return at, addManagedEvent(tx, work, actor, "deadline", deadlineEventText(change.DueAt), change.At)
}

func changeManagedDeadline(tx *gorm.DB, change DeadlineChange) (time.Time, error) {
	work, managed, actor, canManage, err := managedWriteTarget(tx, change.TenantID, change.UserID, change.CaseID)
	if err != nil {
		return time.Time{}, err
	}
	if !canManage || !validManagedOpen(work.Status) {
		return time.Time{}, ErrManagedForbidden
	}
	if managed.Version != change.Version {
		return time.Time{}, ErrManagedConflict
	}
	if change.Confirm != nil {
		if err := change.Confirm(tx); err != nil {
			return time.Time{}, err
		}
	}
	at := change.At
	before := managed.DueAt
	if err := tx.Model(&managed).Updates(map[string]any{"due_at": change.DueAt, "due_source": workdeadline.SourceStaff, "due_level": "", "due_reason": "",
		"version": gorm.Expr("version + 1"), "updated_at": at}).Error; err != nil {
		return at, err
	}
	if err := tx.Model(&work).Update("updated_at", at).Error; err != nil {
		return at, err
	}
	if err := moveManagedReminder(tx, work, before, change.DueAt, change.Calendar, at); err != nil {
		return at, err
	}
	if err := moveManagedDueReport(tx, managed, at); err != nil {
		return at, err
	}
	if change.Audit != nil {
		if err := change.Audit(tx, work); err != nil {
			return at, err
		}
	}
	text := deadlineEventText(change.DueAt)
	if err := addManagedEvent(tx, work, actor, "deadline", text, at); err != nil {
		return at, err
	}
	// The assigner hears of a due time that someone else moved.
	return at, queueManagedProgressReport(tx, managed, change.UserID, actor, text, at)
}

// moveManagedReminder keeps the one-off reminder as long before the due time
// as it was, unless that leaves working hours it was in. A recurring one goes
// on until the work is done, whatever the due time, and one that was stopped
// by a person stays stopped.
func moveManagedReminder(tx *gorm.DB, work models.CustomerCase, before, due *time.Time, cal workdeadline.Calendar, at time.Time) error {
	if due == nil {
		return nil
	}
	var schedule models.InternalWorkReminderSchedule
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND case_id = ? AND kind = ?", work.TenantID, work.ID, "reminder").Take(&schedule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && schedule.IntervalMinutes > 0 {
		return nil
	}
	if err != nil {
		return err
	}
	usual := workdeadline.ReminderBefore(*due, cal)
	next := usual
	switch {
	case schedule.IsActive && schedule.NextRunAt != nil:
		if before == nil && !schedule.NextRunAt.After(*due) {
			return nil
		}
		if before != nil && !schedule.NextRunAt.After(*before) {
			next = due.Add(-before.Sub(*schedule.NextRunAt))
			if workdeadline.InWorkHours(*schedule.NextRunAt, cal) && !workdeadline.InWorkHours(next, cal) {
				next = usual
			}
		}
	case schedule.RunCount > 0 && before != nil && due.After(*before):
		// Already reminded of the earlier due time.
	case schedule.RunCount == 0:
		// Stopped before it was sent: by a person, or because the work was closed
		// and then reopened.
		var last models.CustomerCaseEvent
		err := tx.Where("tenant_id = ? AND case_id = ? AND kind = ?", work.TenantID, work.ID, "reminder").
			Order("created_at DESC").Take(&last).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if last.Text == managedReminderStopped {
			return nil
		}
	default:
		return nil
	}
	if !next.After(at) {
		next = usual
	}
	if !next.After(at) {
		next = *due
	}
	return upsertManagedSchedule(tx, work, "reminder", next, 0)
}
