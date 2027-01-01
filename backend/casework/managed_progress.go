package casework

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ManagedProgressInput struct {
	TenantID, UserID, CaseID, Status, Note string
	Version                                uint64
	ETA                                    *time.Time
	Position                               *int64
	At                                     time.Time
	// Confirm can consume an authenticated chat turn in the same transaction.
	Confirm func(tx *gorm.DB, status string, eta *time.Time) error
}

func UpdateManagedProgress(ctx context.Context, input ManagedProgressInput) (ManagedWorkView, error) {
	return updateManagedProgress(ctx, input)
}

// updateManagedProgress lets the board run the update at another isolation
// level, so its Confirm step reads what other moves committed.
func updateManagedProgress(ctx context.Context, input ManagedProgressInput, opts ...*sql.TxOptions) (ManagedWorkView, error) {
	note := strings.TrimSpace(input.Note)
	if utf8.RuneCountInString(note) > 4000 || input.Version == 0 || !validManagedStatus(input.Status) ||
		(input.Status == "" && input.ETA == nil && input.Position == nil && note == "") {
		return ManagedWorkView{}, ErrManagedInvalid
	}
	at := input.At
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	if input.ETA != nil && !input.ETA.After(at) {
		return ManagedWorkView{}, ErrManagedInvalid
	}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		work, managed, actor, canManage, err := managedWriteTarget(tx, input.TenantID, input.UserID, input.CaseID)
		if err != nil {
			return err
		}
		if managed.Version != input.Version {
			return ErrManagedConflict
		}
		statusChanged := input.Status != "" && input.Status != work.Status
		if !canManage && (input.Status == "cancelled" || work.Status == "resolved" || work.Status == "cancelled") {
			return ErrManagedForbidden
		}
		workUpdates := map[string]any{"updated_at": at}
		managedUpdates := map[string]any{"version": gorm.Expr("version + 1"), "updated_at": at}
		if input.Position != nil {
			managedUpdates["position"] = *input.Position
		}
		if input.ETA != nil {
			managedUpdates["eta"] = managedUTC(input.ETA)
			if err := addManagedEvent(tx, work, actor, "update", "Dự kiến xong "+input.ETA.Format(time.RFC3339), at); err != nil {
				return err
			}
		}
		if input.Status != "" && input.Status != work.Status {
			workUpdates["status"] = input.Status
			workUpdates["resolved_at"] = nil
			if input.Status == "resolved" || input.Status == "cancelled" {
				workUpdates["resolved_at"] = at
				if err := stopManagedSchedules(tx, input.TenantID, work.ID, false); err != nil {
					return err
				}
			}
			if err := addManagedEvent(tx, work, actor, "status", managedStatusLabel(work.Status)+" → "+managedStatusLabel(input.Status), at); err != nil {
				return err
			}
		}
		if note != "" {
			if err := addManagedEvent(tx, work, actor, "note", note, at); err != nil {
				return err
			}
		}
		if err := tx.Model(&work).Updates(workUpdates).Error; err != nil {
			return err
		}
		if err := tx.Model(&managed).Updates(managedUpdates).Error; err != nil {
			return err
		}
		if statusChanged || input.ETA != nil || note != "" {
			if err := queueManagedProgressReport(tx, managed, input.UserID, actor, note, at); err != nil {
				return err
			}
		}
		if input.Confirm == nil {
			return nil
		}
		if input.Status != "" {
			work.Status = input.Status
		}
		if input.ETA != nil {
			managed.ETA = managedUTC(input.ETA)
		}
		return input.Confirm(tx, work.Status, managed.ETA)
	}, opts...)
	if err != nil {
		return ManagedWorkView{}, err
	}
	return GetManagedWork(ctx, ManagedWorkScope{TenantID: input.TenantID, UserID: input.UserID}, input.CaseID)
}

func validManagedStatus(status string) bool {
	switch status {
	case "", "open", "in_progress", "resolved", "cancelled":
		return true
	default:
		return false
	}
}

func managedStatusLabel(status string) string {
	switch status {
	case "open":
		return "Cần làm"
	case "in_progress":
		return "Đang làm"
	case "resolved":
		return "Đã xong"
	case "cancelled":
		return "Đã hủy"
	default:
		return status
	}
}

func managedWriteTarget(tx *gorm.DB, tenantID, userID, caseID string) (models.CustomerCase, models.ManagedInternalWork, string, bool, error) {
	var work models.CustomerCase
	var managed models.ManagedInternalWork
	var tenant models.Tenant
	if err := tx.Select("id").Clauses(clause.Locking{Strength: "SHARE"}).Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
		return work, managed, "", false, err
	}
	member, err := managedMember(tx, tenantID, userID, true)
	if err != nil {
		return work, managed, "", false, err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ? AND case_kind = ? AND work_source = ?",
		tenantID, caseID, Kind, ManagedWorkSource).Take(&work).Error; err != nil {
		return work, managed, "", false, err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND case_id = ?", tenantID, caseID).Take(&managed).Error; err != nil {
		return work, managed, "", false, err
	}
	canManage := managedAdmin(member) || managed.CreatorUserID == userID
	if !canManage && work.AssigneeID != userID {
		var count int64
		if err := tx.Model(&models.InternalWorkStaffProfile{}).
			Where("tenant_id = ? AND user_id = ? AND manager_user_id = ?", tenantID, work.AssigneeID, userID).Count(&count).Error; err != nil {
			return work, managed, "", false, err
		}
		if count == 0 {
			return work, managed, "", false, gorm.ErrRecordNotFound
		}
		canManage = true
	}
	name, err := managedActorName(tx, userID)
	return work, managed, name, canManage, err
}

// managedActorName is how the history of a work names the person changing it.
func managedActorName(tx *gorm.DB, userID string) (string, error) {
	var actor models.User
	err := tx.Select("id", "name", "email").Where("id = ?", userID).Take(&actor).Error
	if actor.Name == "" {
		return actor.Email, err
	}
	return actor.Name, err
}

func stopManagedSchedules(tx *gorm.DB, tenantID, caseID string, remindersOnly bool) error {
	query := tx.Model(&models.InternalWorkReminderSchedule{}).
		Where("tenant_id = ? AND case_id = ? AND is_active = ?", tenantID, caseID, true)
	if remindersOnly {
		query = query.Where("kind = ?", "reminder")
	}
	return query.Updates(map[string]any{"is_active": false, "next_run_at": nil, "version": gorm.Expr("version + 1")}).Error
}

type ManagedReminderInput struct {
	TenantID, UserID, CaseID string
	Version                  uint64
	At                       time.Time
	RemindAt                 *time.Time
	EveryMinutes             int
	Now                      bool
	// Nil keeps the delivery choice. An empty string restores the default.
	ReminderChannelID *string
}

// managedReminderStopped is the history line of a person stopping reminders.
const managedReminderStopped = "Đã dừng lịch nhắc"

func UpdateManagedReminder(ctx context.Context, input ManagedReminderInput) (ManagedWorkView, error) {
	if input.At.IsZero() {
		input.At = time.Now()
	}
	now := input.At.UTC()
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		work, managed, actor, canManage, err := managedWriteTarget(tx, input.TenantID, input.UserID, input.CaseID)
		if err != nil {
			return err
		}
		if !canManage || !validManagedOpen(work.Status) {
			return ErrManagedForbidden
		}
		if err := allowedManagedAssignee(tx, input.TenantID, input.UserID, work.AssigneeID, true); err != nil {
			return err
		}
		if managed.Version != input.Version {
			return ErrManagedConflict
		}
		if err := validateManagedSchedule(now, managed.DueAt, input.RemindAt, input.EveryMinutes); err != nil {
			return err
		}
		note := managedReminderStopped
		if input.ReminderChannelID != nil {
			if err := updateManagedReminderChannel(tx, work, managed, *input.ReminderChannelID, now); err != nil {
				return err
			}
			note = "Đã đổi kênh nhắc việc"
		}
		if input.Now {
			if err := upsertManagedSchedule(tx, work, "manual", now, 0); err != nil {
				return err
			}
			note = "Đã yêu cầu nhắc ngay"
		} else if input.RemindAt != nil {
			if err := upsertManagedSchedule(tx, work, "reminder", *managedUTC(input.RemindAt), input.EveryMinutes); err != nil {
				return err
			}
			note = "Đã đổi lịch nhắc"
		} else if input.ReminderChannelID == nil {
			if err := stopManagedSchedules(tx, input.TenantID, input.CaseID, true); err != nil {
				return err
			}
		}
		if err := tx.Model(&managed).Update("version", gorm.Expr("version + 1")).Error; err != nil {
			return err
		}
		return addManagedEvent(tx, work, actor, "reminder", note, now)
	})
	if err != nil {
		return ManagedWorkView{}, err
	}
	return GetManagedWork(ctx, ManagedWorkScope{TenantID: input.TenantID, UserID: input.UserID}, input.CaseID)
}

func updateManagedReminderChannel(tx *gorm.DB, work models.CustomerCase, managed models.ManagedInternalWork, channelID string, now time.Time) error {
	var target *models.ManagedWorkDeliveryTarget
	if channelID != "" {
		resolved, _, err := resolveManagedWorkDeliveryTarget(tx, work.TenantID, channelID, work.AssigneeID, true)
		if err != nil {
			return err
		}
		target = &resolved
	}
	if (target == nil && managed.ReminderTarget == nil) ||
		(target != nil && managed.ReminderTarget != nil && *target == *managed.ReminderTarget) {
		return nil
	}
	var schedules []models.InternalWorkReminderSchedule
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND case_id = ? AND is_active = ? AND kind IN ?", work.TenantID, work.ID, true, []string{"reminder", "manual"}).
		Find(&schedules).Error; err != nil {
		return err
	}
	for _, schedule := range schedules {
		// A worker with a live lease may already be sending. For an expired
		// lease, an accepted or uncertain receipt still blocks a retarget.
		if schedule.ClaimToken != "" && schedule.ClaimedUntil != nil && schedule.ClaimedUntil.After(now) {
			return ErrManagedConflict
		}
		occurrence := fmt.Sprintf("%s:v%d:r%d", schedule.ID, schedule.Version, schedule.RunCount+1)
		var receipt models.InternalWorkReminderDelivery
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND occurrence_key = ?", work.TenantID, occurrence).Take(&receipt).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil {
			switch receipt.Status {
			case "sending", "sent", "unconfirmed":
				return ErrManagedConflict
			case "pending", "failed":
				if err := tx.Model(&receipt).Updates(map[string]any{
					"status": "skipped", "error": "reminder channel changed", "updated_at": now,
				}).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Model(&schedule).Updates(map[string]any{
			"version": gorm.Expr("version + 1"), "claim_token": "", "claimed_until": nil,
		}).Error; err != nil {
			return err
		}
	}
	return tx.Model(&managed).Select("reminder_target").Updates(models.ManagedInternalWork{ReminderTarget: target}).Error
}

func validManagedOpen(status string) bool {
	return status == "open" || status == "in_progress"
}

func upsertManagedSchedule(tx *gorm.DB, work models.CustomerCase, kind string, at time.Time, interval int) error {
	var schedule models.InternalWorkReminderSchedule
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND case_id = ? AND kind = ?", work.TenantID, work.ID, kind).Take(&schedule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return createManagedSchedule(tx, work, kind, at, interval)
	}
	if err != nil {
		return err
	}
	maxRuns := 1
	if interval != 0 {
		maxRuns = 30
	}
	return tx.Model(&schedule).Updates(map[string]any{"next_run_at": at, "interval_minutes": interval,
		"run_count": 0, "max_runs": maxRuns, "is_active": true, "version": gorm.Expr("version + 1"),
		"claim_token": "", "claimed_until": nil}).Error
}
