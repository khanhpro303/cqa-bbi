package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// Reminders of work the bot recorded from a chat. Nobody assigned it, so it
// has no managed_internal_works row: the due time is in internal_work_deadlines
// and the occurrences follow from it (workdeadline.ReminderTimes). Claims and
// receipts are those of assigned work.
const (
	internalWorkDeadlineBatch = 20
	// Below the claim's lifetime, so a slow send never overlaps a second owner.
	internalWorkDeadlineItemTimeout = 60 * time.Second
	internalWorkDeadlineRunTimeout  = 10 * time.Minute
)

var errInternalWorkReminderOutdated = errors.New("work, due time or assignee changed before the reminder was sent")

func (s *Scheduler) dispatchInternalWorkDeadlines() {
	if db.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), internalWorkDeadlineRunTimeout)
	defer cancel()
	dispatchInternalWorkDeadlines(ctx, time.Now)
}

func dispatchInternalWorkDeadlines(ctx context.Context, clockNow func() time.Time) {
	var due []string
	now := clockNow()
	if err := db.DB.WithContext(ctx).Model(&models.InternalWorkReminderSchedule{}).
		Where("kind = ? AND is_active = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", casework.ScheduleDeadline, true, now).
		Where("claimed_until IS NULL OR claimed_until < ?", now).
		Order("next_run_at ASC, id ASC").Limit(internalWorkDeadlineBatch).Pluck("id", &due).Error; err != nil {
		log.Printf("[work-deadline] query due reminders: %v", err)
		return
	}
	for _, id := range due {
		if ctx.Err() != nil {
			return
		}
		itemCtx, cancel := context.WithTimeout(ctx, internalWorkDeadlineItemTimeout)
		at := clockNow()
		if schedule, ok := claimDongNghiepReminder(itemCtx, id, at); ok {
			if err := deliverInternalWorkDeadline(itemCtx, schedule, at); err != nil {
				log.Printf("[work-deadline] reminder of work %s: %v", schedule.CaseID, err)
			}
		}
		cancel()
	}
}

func deliverInternalWorkDeadline(ctx context.Context, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	conn := db.DB.WithContext(ctx)
	var work models.CustomerCase
	var deadline models.InternalWorkDeadline
	err := conn.Where("id = ? AND tenant_id = ? AND case_kind = ?", schedule.CaseID, schedule.TenantID, casework.Kind).Take(&work).Error
	if err == nil {
		err = conn.Where("case_id = ? AND tenant_id = ?", schedule.CaseID, schedule.TenantID).Take(&deadline).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil &&
		(work.Status != "open" && work.Status != "in_progress" || deadline.DueAt == nil || !deadline.Remind) {
		return deactivateDongNghiepSchedule(conn, schedule, now)
	}
	if err != nil {
		return err
	}
	cal := workdeadline.LoadCalendar(ctx, db.DB, schedule.TenantID)
	// A reminder the server could not send in time waits for the next morning.
	if at := workdeadline.SendTime(now, cal); at.After(now) {
		return claimedInternalWorkSchedule(conn, schedule).
			Updates(map[string]any{"next_run_at": at.UTC(), "claim_token": "", "claimed_until": nil, "updated_at": now}).Error
	}
	next := workdeadline.NextReminder(*deadline.DueAt, cal, now)
	channel, settings, ok := internalWorkAlertsFor(ctx, work.TenantID, work.ChannelID, deadline.Handover)
	if !ok || !casework.ManagedWorkDeliveryChannelEligible(channel) ||
		!settings.AutoDeadline && deadline.Source != workdeadline.SourceStaff {
		// Turned off for now: this occurrence passes in silence.
		return finishInternalWorkReminder(ctx, schedule, models.InternalWorkReminderDelivery{}, next, now, "", nil)
	}
	delivery, send, err := openInternalWorkDelivery(ctx, schedule, now)
	if err != nil {
		return err
	}
	if !send {
		if delivery.Status == "sending" {
			return releaseDongNghiepClaim(ctx, schedule, now)
		}
		return finishInternalWorkReminder(ctx, schedule, delivery, next, now, delivery.Status, nil)
	}
	people, group := internalWorkReminderRecipients(ctx, settings, work, deadline)
	outdated := false
	delivered, unconfirmed := sendInternalWorkToStaff(ctx, channel, work, internalWorkMessage{people: people, group: group,
		key: "internal_work_deadline:" + delivery.ID,
		body: func(target models.Channel, dest internalWorkAlertTarget) string {
			return internalWorkDueReminderBody(ctx, work, deadline, target, dest, now)
		},
		allowed: func(ctx context.Context) error {
			if currentInternalWorkReminder(ctx, schedule, work) {
				return nil
			}
			outdated = true
			return errInternalWorkReminderOutdated
		}})
	switch {
	case delivered:
		return finishInternalWorkReminder(ctx, schedule, delivery, next, now, "sent", nil)
	case unconfirmed:
		// It may have arrived: never send the same one twice.
		return finishInternalWorkReminder(ctx, schedule, delivery, next, now, "unconfirmed", errors.New("Zalo did not confirm the message"))
	case outdated:
		// Whoever changed the work planned its next reminder.
		return finishInternalWorkReminder(ctx, schedule, delivery, next, now, "skipped", errInternalWorkReminderOutdated)
	case len(people) == 0 && group.GroupID == "" && group.PersonalZaloGroupID == "":
		return finishInternalWorkReminder(ctx, schedule, delivery, next, now, "skipped", errors.New("no one is set to receive it"))
	}
	return failInternalWorkReminder(ctx, schedule, delivery, next, now)
}

// claimedInternalWorkSchedule is the schedule while this worker owns it and
// nobody moved the due time.
func claimedInternalWorkSchedule(tx *gorm.DB, schedule models.InternalWorkReminderSchedule) *gorm.DB {
	return tx.Model(&models.InternalWorkReminderSchedule{}).
		Where("id = ? AND claim_token = ? AND version = ?", schedule.ID, schedule.ClaimToken, schedule.Version)
}

// openInternalWorkDelivery takes the receipt of this occurrence. send is false
// when it was settled, or may have been sent, before.
func openInternalWorkDelivery(ctx context.Context, schedule models.InternalWorkReminderSchedule, now time.Time) (delivery models.InternalWorkReminderDelivery, send bool, err error) {
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if exists, err := lockDongNghiepDeliveryCase(tx, schedule.TenantID, schedule.CaseID); err != nil || !exists {
			return firstError(err, errInternalWorkReminderOutdated)
		}
		occurrence := dongNghiepOccurrenceKey(schedule)
		candidate := models.InternalWorkReminderDelivery{
			ID: uuid.NewString(), TenantID: schedule.TenantID, ScheduleID: schedule.ID, CaseID: schedule.CaseID,
			OccurrenceKey: occurrence, Status: "pending", CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND occurrence_key = ?", schedule.TenantID, occurrence).Take(&delivery).Error; err != nil {
			return err
		}
		switch delivery.Status {
		case "pending", "failed":
			send = true
			return tx.Model(&delivery).Updates(map[string]any{"status": "sending", "attempted_at": now, "error": "", "updated_at": now}).Error
		case "sending":
			// Its owner stopped before an answer came back.
			if delivery.AttemptedAt == nil || delivery.AttemptedAt.Before(now.Add(-dongNghiepReminderClaimTTL)) {
				return tx.Model(&delivery).Updates(map[string]any{"status": "unconfirmed",
					"error": "delivery owner stopped before confirmation", "updated_at": now}).Error
			}
		}
		return nil
	})
	return delivery, send, err
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// finishInternalWorkReminder settles one occurrence with status ("" for one
// without a receipt) and plans the next.
func finishInternalWorkReminder(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	delivery models.InternalWorkReminderDelivery, next *time.Time, now time.Time, status string, reason error,
) error {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return db.DB.WithContext(saveCtx).Transaction(func(tx *gorm.DB) error {
		exists, err := lockDongNghiepDeliveryCase(tx, schedule.TenantID, schedule.CaseID)
		if err != nil || !exists {
			return err
		}
		if delivery.ID != "" && status != "" {
			values := map[string]any{"status": status, "error": clipDongNghiepError(reason), "updated_at": now}
			if status == "sent" {
				values["sent_at"] = now
			}
			if err := tx.Model(&models.InternalWorkReminderDelivery{}).Where("id = ? AND status = ?", delivery.ID, "sending").
				Updates(values).Error; err != nil {
				return err
			}
		}
		if status == "failed" {
			if err := tx.Create(&models.CustomerCaseEvent{ID: uuid.NewString(), TenantID: schedule.TenantID, CaseID: schedule.CaseID,
				Kind: "note", Actor: "bot", ActorName: "CQA", Images: "[]", CreatedAt: now,
				Text: fmt.Sprintf("Không gửi được tin nhắc hạn sau %d lần thử", dongNghiepReminderMaxAttempts)}).Error; err != nil {
				return err
			}
		}
		return claimedInternalWorkSchedule(tx, schedule).Updates(map[string]any{"run_count": schedule.RunCount + 1,
			"next_run_at": next, "is_active": next != nil, "claim_token": "", "claimed_until": nil, "updated_at": now}).Error
	})
}

// failInternalWorkReminder retries a message that surely did not arrive, then
// moves on to the next occurrence.
func failInternalWorkReminder(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	delivery models.InternalWorkReminderDelivery, next *time.Time, now time.Time,
) error {
	attempts := delivery.AttemptCount + 1
	conn := db.DB.WithContext(context.WithoutCancel(ctx))
	if err := conn.Model(&models.InternalWorkReminderDelivery{}).Where("id = ?", delivery.ID).
		Update("attempt_count", attempts).Error; err != nil {
		return err
	}
	reason := errors.New("no recipient could be reached")
	if attempts >= dongNghiepReminderMaxAttempts {
		return finishInternalWorkReminder(ctx, schedule, delivery, next, now, "failed", reason)
	}
	if err := conn.Model(&models.InternalWorkReminderDelivery{}).Where("id = ?", delivery.ID).
		Updates(map[string]any{"status": "failed", "error": reason.Error(), "updated_at": now}).Error; err != nil {
		return err
	}
	return claimedInternalWorkSchedule(conn, schedule).Updates(map[string]any{"next_run_at": now.Add(dongNghiepReminderRetry),
		"claim_token": "", "claimed_until": nil, "updated_at": now}).Error
}

// currentInternalWorkReminder rechecks, right before a send, that the work is
// open, still that person's, and still due at that time.
func currentInternalWorkReminder(ctx context.Context, schedule models.InternalWorkReminderSchedule, work models.CustomerCase) bool {
	if !currentDongNghiepBoundSchedule(ctx, schedule, work) {
		return false
	}
	var count int64
	err := db.DB.WithContext(ctx).Model(&models.CustomerCase{}).
		Where("id = ? AND tenant_id = ? AND assignee_whitelist_id = ?", work.ID, work.TenantID, work.AssigneeWhitelistID).Count(&count).Error
	return err == nil && count == 1
}

// internalWorkReminderRecipients is the person in charge alone, or for work
// without one whoever its new-work alert goes to.
func internalWorkReminderRecipients(ctx context.Context, settings InternalWorkAlertSettings, work models.CustomerCase, deadline models.InternalWorkDeadline) ([]internalWorkAlertTarget, internalWorkAlertTarget) {
	if work.AssigneeWhitelistID != "" || work.AssigneeID != "" {
		return []internalWorkAlertTarget{{Kind: "assignee", StaffID: work.AssigneeWhitelistID, UserID: work.AssigneeID, AssigneeZaloID: work.AssigneeZaloID}},
			internalWorkAlertTarget{}
	}
	key := deadline.AlertStream
	if deadline.AlertChannelID != work.ChannelID {
		// Asked once, whatever the answer: later reminders reuse it.
		key = pickInternalWorkStream(ctx, work, settings.Streams)
		saveInternalWorkStream(ctx, work, key)
	}
	var stream *InternalWorkStream
	if st, ok := settings.Stream(key); ok {
		stream = &st
	}
	return planInternalWorkAlert(settings, stream, work)
}

// saveInternalWorkStream keeps the stream picked for a work with its due time.
// Work without one is left alone.
func saveInternalWorkStream(ctx context.Context, work models.CustomerCase, key string) {
	if err := db.DB.WithContext(ctx).Model(&models.InternalWorkDeadline{}).
		Where("case_id = ? AND tenant_id = ?", work.ID, work.TenantID).
		UpdateColumns(map[string]any{"alert_stream": key, "alert_channel_id": work.ChannelID}).Error; err != nil {
		log.Printf("[work-deadline] save the stream of work %s: %v", work.ID, err)
	}
}

func internalWorkDueReminderBody(ctx context.Context, work models.CustomerCase, deadline models.InternalWorkDeadline,
	target models.Channel, dest internalWorkAlertTarget, now time.Time,
) string {
	location, _ := dongNghiepLocation(work.TenantID)
	due, local := deadline.DueAt.In(location), now.In(location)
	title, detail := strings.TrimSpace(work.Title), strings.TrimSpace(work.Detail)
	if detail == title {
		detail = ""
	}
	vars := map[string]string{"ma_viec": work.DisplayRef(), "tieu_de": clipRunes(title, 250), "chi_tiet": clipRunes(detail, 600),
		"han": due.Format("15:04 02/01/2006"), "nguoi_phu_trach": strings.TrimSpace(work.AssigneeName)}
	hasAssignee := work.AssigneeName != "" || work.AssigneeID != "" || work.AssigneeWhitelistID != ""
	late := !now.Before(*deadline.DueAt)
	sameDay := due.Format(time.DateOnly) == local.Format(time.DateOnly)
	byChat := dest.Kind == "assignee" && dest.UserID != "" && dongNghiepDestination{channel: target}.takesReplies(ctx)
	return strings.TrimSpace(FillMessageTemplate(TaskPromptText(work.TenantID, PromptInternalWorkDueReminder), vars, map[string]bool{
		"neu_sap_toi_han": !late, "neu_toi_han": late && sameDay, "neu_qua_han": late && !sameDay,
		"neu_chi_tiet": detail != "", "neu_phu_trach": vars["nguoi_phu_trach"] != "", "neu_chua_phu_trach": !hasAssignee,
		"neu_ai_de_xuat": deadline.Source == workdeadline.SourceAI, "neu_doi_qua_chat": byChat, "neu_doi_tren_app": !byChat,
	}))
}
