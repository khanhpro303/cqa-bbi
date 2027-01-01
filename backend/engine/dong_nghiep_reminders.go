package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/tenantpath"
	"github.com/vietbui/chat-quality-agent/workdeadline"
)

const (
	dongNghiepReminderClaimTTL = 2 * time.Minute
	dongNghiepReminderRetry    = 5 * time.Minute
	dongNghiepReminderTimeout  = 45 * time.Second
	dongNghiepReminderBatch    = 50
	// dongNghiepReminderMaxAttempts bounds retries of one message the
	// provider refused. Recurring schedules move on to their next occurrence.
	dongNghiepReminderMaxAttempts = 3
)

type dongNghiepReminderSender interface {
	SendTextMessage(ctx context.Context, userID, content string) error
}

var dongNghiepReminderSenderFor = func(oa models.Channel) (dongNghiepReminderSender, error) {
	return aiFailureSenderFor(oa)
}

// dispatchDongNghiepReminders claims due schedules in the database. The claim
// makes this safe when more than one CQA process runs the minute dispatcher.
func (s *Scheduler) dispatchDongNghiepReminders() {
	if db.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), dongNghiepReminderTimeout)
	defer cancel()

	now := time.Now()
	markStaleDongNghiepDeliveries(ctx, now)
	var schedules []models.InternalWorkReminderSchedule
	if err := db.DB.WithContext(ctx).
		Where("is_active = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).
		Where("claimed_until IS NULL OR claimed_until < ?", now).
		Where("kind <> ?", casework.ScheduleDeadline). // see dispatchInternalWorkDeadlines
		Order("next_run_at ASC, id ASC").Limit(dongNghiepReminderBatch).
		Find(&schedules).Error; err != nil {
		log.Printf("[dong-nghiep-reminder] query due schedules: %v", err)
		return
	}
	for _, candidate := range schedules {
		if ctx.Err() != nil {
			return
		}
		s.dispatchDongNghiepReminder(ctx, candidate.ID, now)
	}
	s.dispatchDongNghiepManagerReports(ctx, now)
}

func (s *Scheduler) dispatchDongNghiepReminder(ctx context.Context, scheduleID string, now time.Time) {
	schedule, ok := claimDongNghiepReminder(ctx, scheduleID, now)
	if !ok {
		return
	}
	if err := s.deliverDongNghiepReminder(ctx, schedule, now); err != nil {
		log.Printf("[dong-nghiep-reminder] schedule %s: %v", schedule.ID, err)
	}
}

func claimDongNghiepReminder(ctx context.Context, scheduleID string, now time.Time) (models.InternalWorkReminderSchedule, bool) {
	token := uuid.NewString()
	until := now.Add(dongNghiepReminderClaimTTL)
	result := db.DB.WithContext(ctx).Model(&models.InternalWorkReminderSchedule{}).
		Where("id = ? AND is_active = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", scheduleID, true, now).
		Where("claimed_until IS NULL OR claimed_until < ?", now).
		Updates(map[string]any{"claim_token": token, "claimed_until": until, "updated_at": now})
	if result.Error != nil || result.RowsAffected != 1 {
		return models.InternalWorkReminderSchedule{}, false
	}
	var schedule models.InternalWorkReminderSchedule
	if err := db.DB.WithContext(ctx).Where("id = ? AND claim_token = ?", scheduleID, token).Take(&schedule).Error; err != nil {
		return models.InternalWorkReminderSchedule{}, false
	}
	return schedule, true
}

func (s *Scheduler) deliverDongNghiepReminder(ctx context.Context, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	work, managed, delivery, stop, err := prepareDongNghiepDelivery(ctx, schedule, now)
	if err != nil || stop {
		return err
	}
	destination, err := resolveDongNghiepDestination(ctx, work, managed, schedule.Kind)
	if err != nil {
		if delivery.Status == "sent" {
			return finishDongNghiepOccurrence(ctx, schedule, now)
		}
		return skipChangedDongNghiepDelivery(ctx, schedule, delivery, now)
	}
	sender, err := s.dongNghiepSender(destination.channel, delivery.ID)
	if err != nil {
		if delivery.Status == "sent" {
			return releaseDongNghiepClaim(ctx, schedule, now)
		}
		return failDongNghiepDelivery(ctx, schedule, delivery, now, err, false)
	}
	authorize := func(sendCtx context.Context) error {
		return authorizeDongNghiepOutbound(sendCtx, sender, destination, schedule, work, managed)
	}
	if delivery.Status == "sent" {
		return finishDongNghiepMediaDelivery(ctx, sender, destination, schedule, work, managed, authorize, now)
	}
	body := dongNghiepReminderBody(ctx, schedule, work, managed, destination)
	// Reauthorize and verify the exact work/schedule/recipient tuple immediately
	// before changing the durable receipt to sending. This closes the common
	// race where the task is completed or staff access is revoked while the
	// message body is being prepared.
	if err := casework.CanAssignManagedWork(ctx, schedule.TenantID, managed.CreatorUserID, work.AssigneeID); err != nil {
		return skipUnauthorizedDongNghiepDelivery(ctx, schedule, delivery, now)
	}
	if err := authorize(ctx); err != nil {
		if errors.Is(err, errDongNghiepDestinationChanged) {
			return skipChangedDongNghiepDelivery(ctx, schedule, delivery, now)
		}
		return failDongNghiepDelivery(ctx, schedule, delivery, now, err, false)
	}
	sending := db.DB.WithContext(ctx).Model(&models.InternalWorkReminderDelivery{}).
		Where("id = ? AND status IN ?", delivery.ID, []string{"pending", "failed"}).
		Updates(map[string]any{
			"recipient_channel_id": destination.channel.ID,
			"recipient_zalo_id":    destination.id,
			"status":               "sending",
			"attempted_at":         now,
			"error":                "",
			"updated_at":           now,
		})
	if sending.Error != nil {
		return sending.Error
	}
	if sending.RowsAffected != 1 {
		return releaseDongNghiepClaim(ctx, schedule, now)
	}
	var messageID string
	if personal, ok := sender.(dongNghiepPersonalSender); ok {
		if err = authorize(ctx); err == nil {
			messageID, err = personal.send(ctx, channels.PersonalZaloInternalWorkMessage{
				RecipientID: destination.id, MentionID: destination.mentionUID, MemberIDs: destination.groupMembers(), DeliveryID: delivery.ID, Text: boundedDongNghiepPersonalText(body, work.TenantID, work.ID),
			})
		}
	} else if destination.isGroup() {
		messageID, err = sender.(dongNghiepGroupSender).SendInternalWorkMention(ctx, destination.id, destination.mentionUID, body, authorize)
	} else {
		observeWorkAlertMessages(sender, work, destination.channel.ID, destination.id, false)
		err = sender.SendTextMessage(ctx, destination.id, body)
	}
	if errors.Is(err, errDongNghiepDestinationChanged) {
		return skipChangedDongNghiepDelivery(ctx, schedule, delivery, now)
	}
	if err != nil {
		return failDongNghiepDelivery(ctx, schedule, delivery, now, err, dongNghiepDeliveryUnconfirmed(err))
	}
	linkDongNghiepMessage(ctx, work, destination, messageID)
	if err := completeDongNghiepDelivery(ctx, schedule, delivery, work, messageID, now); err != nil {
		return err
	}
	return finishDongNghiepMediaDelivery(ctx, sender, destination, schedule, work, managed, authorize, now)
}

func currentDongNghiepDeliveryTarget(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	work models.CustomerCase, channelID, recipient string,
) bool {
	if schedule.ID == "" || work.ID == "" || channelID == "" || recipient == "" {
		return false
	}
	var count int64
	tx := db.DB.WithContext(ctx)
	peers := db.ZaloStaffPeers(tx, db.ZaloStaffScope{TenantID: schedule.TenantID, ChannelID: channelID})
	err := tx.Table("customer_cases AS c").
		Joins("JOIN internal_work_reminder_schedules AS s ON s.case_id = c.id AND s.tenant_id = c.tenant_id").
		Joins("JOIN (?) AS peer ON peer.whitelist_id = c.assignee_whitelist_id", peers).
		Joins("JOIN channels AS ch ON ch.id = peer.channel_id AND ch.tenant_id = c.tenant_id").
		Where("c.id = ? AND c.tenant_id = ? AND c.case_kind = ?", work.ID, schedule.TenantID, "internal_work").
		Where("c.status IN ? AND c.assignee_id = ? AND c.assignee_whitelist_id = ? AND c.assignee_zalo_id = ?",
			[]string{"open", "in_progress"}, work.AssigneeID, work.AssigneeWhitelistID, recipient).
		Where("s.id = ? AND s.is_active = ? AND s.version = ? AND s.claim_token = ?",
			schedule.ID, true, schedule.Version, schedule.ClaimToken).
		Where("peer.user_id = ? AND peer.peer_id = ?", work.AssigneeID, recipient).
		Where("NOT EXISTS (SELECT 1 FROM (?) AS ambiguous WHERE ambiguous.peer_id = peer.peer_id AND ambiguous.user_id <> peer.user_id)", peers).
		Where("ch.channel_type IN ? AND ch.is_active = ?", []string{"zalo_oa", "personal_zalo_import"}, true).
		Count(&count).Error
	return err == nil && count == 1
}

func currentDongNghiepRecipient(ctx context.Context, tenantID, userID, channelID, recipient string) bool {
	if tenantID == "" || userID == "" || channelID == "" || recipient == "" {
		return false
	}
	var count int64
	err := db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).
		Joins("JOIN channels ON channels.id = zalo_whitelist.channel_id AND channels.tenant_id = zalo_whitelist.tenant_id").
		Where("zalo_whitelist.tenant_id = ? AND zalo_whitelist.user_id = ?", tenantID, userID).
		Where("zalo_whitelist.channel_id = ? AND zalo_whitelist.zalo_user_id = ? AND zalo_whitelist.status = ?", channelID, recipient, "active").
		Where("channels.channel_type = ? AND channels.is_active = ?", "zalo_oa", true).
		Count(&count).Error
	return err == nil && count == 1
}

func prepareDongNghiepDelivery(ctx context.Context, schedule models.InternalWorkReminderSchedule, now time.Time) (
	models.CustomerCase, models.ManagedInternalWork, models.InternalWorkReminderDelivery, bool, error,
) {
	var work models.CustomerCase
	var managed models.ManagedInternalWork
	var delivery models.InternalWorkReminderDelivery
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id = ? AND tenant_id = ? AND case_kind = ?", schedule.CaseID, schedule.TenantID, casework.Kind).
			Take(&work).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return deactivateDongNghiepSchedule(tx, schedule, now)
			}
			return err
		}
		if err := tx.Where("case_id = ? AND tenant_id = ?", work.ID, schedule.TenantID).Take(&managed).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return deactivateDongNghiepSchedule(tx, schedule, now)
			}
			return err
		}
		occurrence := dongNghiepOccurrenceKey(schedule)
		candidate := models.InternalWorkReminderDelivery{
			ID: uuid.NewString(), TenantID: schedule.TenantID, ScheduleID: schedule.ID, CaseID: schedule.CaseID,
			OccurrenceKey: occurrence, Status: "pending", CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
			return err
		}
		if err := tx.Where("tenant_id = ? AND occurrence_key = ?", schedule.TenantID, occurrence).Take(&delivery).Error; err != nil {
			return err
		}
		if work.Status == "resolved" || work.Status == "cancelled" {
			if delivery.Status == "sent" {
				return deactivateDongNghiepSchedule(tx, schedule, now)
			}
			return skipDongNghiepDelivery(tx, schedule, delivery, now, "work is "+work.Status)
		}
		switch delivery.Status {
		case "skipped":
			return advanceDongNghiepSchedule(tx, schedule, now)
		case "unconfirmed":
			return deactivateDongNghiepSchedule(tx, schedule, now)
		case "sending":
			// A previous owner may have reached Zalo before it stopped. Keep the
			// uncertain outcome visible and never retry it blindly.
			if delivery.AttemptedAt == nil || delivery.AttemptedAt.Before(now.Add(-dongNghiepReminderClaimTTL)) {
				if err := tx.Model(&delivery).Updates(map[string]any{
					"status": "unconfirmed", "error": "delivery owner stopped before confirmation", "updated_at": now,
				}).Error; err != nil {
					return err
				}
				return deactivateDongNghiepSchedule(tx, schedule, now)
			}
			return releaseDongNghiepClaimTx(tx, schedule, now)
		}
		return nil
	})
	if err != nil {
		return work, managed, delivery, true, err
	}
	stop := work.ID == "" || managed.CaseID == "" || work.Status == "resolved" || work.Status == "cancelled" ||
		delivery.Status == "skipped" || delivery.Status == "unconfirmed" || delivery.Status == "sending"
	return work, managed, delivery, stop, nil
}

func dongNghiepOccurrenceKey(schedule models.InternalWorkReminderSchedule) string {
	return fmt.Sprintf("%s:v%d:r%d", schedule.ID, schedule.Version, schedule.RunCount+1)
}

// dongNghiepReminderBody fills the editable message the assignee receives
// (AI Engine › Việc nội bộ): the new work, or a reminder.
func dongNghiepReminderBody(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	work models.CustomerCase, managed models.ManagedInternalWork, destination dongNghiepDestination,
) string {
	key := PromptInternalWorkReminderMessage
	if schedule.Kind == "assigned" {
		key = PromptInternalWorkAssignedMessage
	}
	title := strings.TrimSpace(work.Title)
	vars := map[string]string{"ma_viec": work.DisplayRef(), "tieu_de": title}
	show := map[string]bool{}
	detail := strings.TrimSpace(work.Detail)
	if detail == title {
		detail = ""
	}
	if detail != "" && managed.DeliveryGroupID != "" {
		detail = zaloHandoverPhrase(detail, 600)
	}
	vars["chi_tiet"], show["neu_chi_tiet"] = detail, detail != ""
	show["neu_han"] = false
	if managed.DueAt != nil {
		location, _ := dongNghiepLocation(work.TenantID)
		vars["han"], show["neu_han"] = managed.DueAt.In(location).Format("15:04 02/01/2006"), true
		if managed.DueSource == workdeadline.SourceAI {
			vars["han"] += " (AI đề xuất, người giao đổi được)"
		}
	}
	vars["nguoi_giao"] = dongNghiepUserName(ctx, managed.CreatorUserID)
	show["neu_nguoi_giao"] = vars["nguoi_giao"] != ""
	vars["tai_lieu"] = dongNghiepDocumentLinks(ctx, work, managed)
	show["neu_tai_lieu"] = vars["tai_lieu"] != ""
	show["neu_tra_loi"] = destination.takesReplies(ctx)
	show["neu_nhan_rieng"] = !show["neu_tra_loi"]
	return strings.TrimSpace(FillMessageTemplate(TaskPromptText(work.TenantID, key), vars, show))
}

func dongNghiepUserName(ctx context.Context, userID string) string {
	if db.DB == nil || userID == "" {
		return ""
	}
	var user models.User
	if db.DB.WithContext(ctx).Select("name", "email").Where("id = ?", userID).Take(&user).Error != nil {
		return ""
	}
	return strings.TrimSpace(firstNonEmpty(user.Name, user.Email))
}

// dongNghiepDocumentLinks is the link to the work in a group (files are not
// posted there), or the links to each file sent privately.
func dongNghiepDocumentLinks(ctx context.Context, work models.CustomerCase, managed models.ManagedInternalWork) string {
	if db.DB == nil {
		return ""
	}
	base := strings.TrimRight(notifications.AppBaseURL(work.TenantID), "/") + "/" + url.PathEscape(tenantpath.For(work.TenantID))
	if managed.DeliveryGroupID != "" {
		query := url.Values{"tab": {"internal-work"}, "case": {work.ID}}
		return fmt.Sprintf("Xem việc và tài liệu: %s/chat-memory?%s", base, query.Encode())
	}
	var attachments []models.InternalWorkAttachment
	if db.DB.WithContext(ctx).Where("tenant_id = ? AND case_id = ?", work.TenantID, work.ID).
		Order("created_at ASC, id ASC").Limit(8).Find(&attachments).Error != nil || len(attachments) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Tài liệu:")
	for _, attachment := range attachments {
		name := strings.TrimSpace(attachment.Name)
		if name == "" {
			name = "Tệp đính kèm"
		}
		query := url.Values{"tab": {"internal-work"}, "case": {work.ID}, "attachment": {attachment.ID}}
		fmt.Fprintf(&b, "\n• %s: %s/chat-memory?%s", name, base, query.Encode())
	}
	return b.String()
}

func completeDongNghiepDelivery(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	delivery models.InternalWorkReminderDelivery, work models.CustomerCase, messageID string, now time.Time,
) error {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return db.DB.WithContext(saveCtx).Transaction(func(tx *gorm.DB) error {
		saved := tx.Model(&models.InternalWorkReminderDelivery{}).Where("id = ? AND status = ?", delivery.ID, "sending").
			Updates(map[string]any{"status": "sent", "sent_at": now, "updated_at": now, "message_id": messageID})
		if saved.Error != nil || saved.RowsAffected != 1 {
			return saved.Error
		}
		text := "Đồng nghiệp đã gửi nhắc việc cho " + firstNonEmpty(work.AssigneeName, "người phụ trách")
		return tx.Create(&models.CustomerCaseEvent{
			ID: uuid.NewString(), TenantID: work.TenantID, CaseID: work.ID, Kind: "followup", Actor: "bot",
			ActorName: "Đồng nghiệp", StaffNotified: true, Text: text, Images: "[]", CreatedAt: now,
		}).Error
	})
}

func failDongNghiepDelivery(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	delivery models.InternalWorkReminderDelivery, now time.Time, sendErr error, unconfirmed bool,
) error {
	status := "failed"
	if unconfirmed {
		status = "unconfirmed"
	}
	message := clipDongNghiepError(sendErr)
	attempts := delivery.AttemptCount + 1
	// A refusal that keeps coming back (blocked OA, staff never followed the
	// OA, wrong UID) must not call Zalo every 5 minutes forever.
	exhausted := !unconfirmed && attempts >= dongNghiepReminderMaxAttempts
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		exists, err := lockDongNghiepDeliveryCase(tx, schedule.TenantID, schedule.CaseID)
		if err != nil || !exists {
			return err
		}
		if delivery.ID != "" {
			if err := tx.Model(&models.InternalWorkReminderDelivery{}).Where("id = ?", delivery.ID).
				Updates(map[string]any{"status": status, "error": message, "attempt_count": attempts, "updated_at": now}).Error; err != nil {
				return err
			}
		}
		if unconfirmed {
			return deactivateDongNghiepSchedule(tx, schedule, now)
		}
		if exhausted {
			if err := advanceDongNghiepSchedule(tx, schedule, now); err != nil {
				return err
			}
			what := "tin nhắc việc"
			if schedule.Kind == "assigned" {
				what = "tin giao việc"
			}
			return tx.Create(&models.CustomerCaseEvent{
				ID: uuid.NewString(), TenantID: schedule.TenantID, CaseID: schedule.CaseID, Kind: "note", Actor: "bot",
				ActorName: "Đồng nghiệp", Images: "[]", CreatedAt: now,
				Text: fmt.Sprintf("Không gửi được %s sau %d lần thử: %s", what, attempts, message),
			}).Error
		}
		retryAt := now.Add(dongNghiepReminderRetry)
		return tx.Model(&models.InternalWorkReminderSchedule{}).
			Where("id = ? AND claim_token = ?", schedule.ID, schedule.ClaimToken).
			Updates(map[string]any{"next_run_at": retryAt, "claim_token": "", "claimed_until": nil, "updated_at": now}).Error
	})
	if err != nil {
		return err
	}
	return sendErr
}

func skipDongNghiepDelivery(tx *gorm.DB, schedule models.InternalWorkReminderSchedule,
	delivery models.InternalWorkReminderDelivery, now time.Time, reason string,
) error {
	if err := tx.Model(&models.InternalWorkReminderDelivery{}).Where("id = ?", delivery.ID).
		Updates(map[string]any{"status": "skipped", "error": reason, "updated_at": now}).Error; err != nil {
		return err
	}
	return deactivateDongNghiepSchedule(tx, schedule, now)
}

func skipUnauthorizedDongNghiepDelivery(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	delivery models.InternalWorkReminderDelivery, now time.Time,
) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		exists, err := lockDongNghiepDeliveryCase(tx, schedule.TenantID, schedule.CaseID)
		if err != nil || !exists {
			return err
		}
		if err := tx.Model(&models.InternalWorkReminderDelivery{}).Where("id = ?", delivery.ID).
			Updates(map[string]any{
				"status": "skipped", "error": "assignment authorization revoked", "updated_at": now,
			}).Error; err != nil {
			return err
		}
		if err := deactivateDongNghiepSchedule(tx, schedule, now); err != nil {
			return err
		}
		return tx.Create(&models.CustomerCaseEvent{
			ID: uuid.NewString(), TenantID: schedule.TenantID, CaseID: schedule.CaseID,
			Kind: "note", Actor: "bot", ActorName: "Đồng nghiệp",
			Text: "Đã dừng gửi vì quyền giao việc không còn hợp lệ", Images: "[]", CreatedAt: now,
		}).Error
	})
}

// Serialize case-owned background writes with permanent deletion.
func lockDongNghiepDeliveryCase(tx *gorm.DB, tenantID, caseID string) (bool, error) {
	var work models.CustomerCase
	err := tx.Select("id").Clauses(clause.Locking{Strength: "SHARE"}).
		Take(&work, "id = ? AND tenant_id = ? AND case_kind = ?", caseID, tenantID, casework.Kind).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func skipChangedDongNghiepDelivery(ctx context.Context, schedule models.InternalWorkReminderSchedule,
	delivery models.InternalWorkReminderDelivery, now time.Time,
) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return skipDongNghiepDelivery(tx, schedule, delivery, now, "work, schedule, or recipient changed before send")
	})
}

func advanceDongNghiepSchedule(tx *gorm.DB, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	runCount := schedule.RunCount + 1
	active := schedule.Kind == "reminder" && schedule.IntervalMinutes > 0 && runCount < schedule.MaxRuns
	var next *time.Time
	if active {
		anchor := now
		if schedule.NextRunAt != nil {
			anchor = *schedule.NextRunAt
		}
		candidate := anchor.Add(time.Duration(schedule.IntervalMinutes) * time.Minute)
		for !candidate.After(now) {
			candidate = candidate.Add(time.Duration(schedule.IntervalMinutes) * time.Minute)
		}
		next = &candidate
	}
	return tx.Model(&models.InternalWorkReminderSchedule{}).
		Where("id = ? AND claim_token = ?", schedule.ID, schedule.ClaimToken).
		Updates(map[string]any{
			"run_count": runCount, "is_active": active, "next_run_at": next,
			"claim_token": "", "claimed_until": nil, "updated_at": now,
		}).Error
}

func deactivateDongNghiepSchedule(tx *gorm.DB, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	return tx.Model(&models.InternalWorkReminderSchedule{}).
		Where("id = ? AND claim_token = ?", schedule.ID, schedule.ClaimToken).
		Updates(map[string]any{"is_active": false, "next_run_at": nil, "claim_token": "", "claimed_until": nil, "updated_at": now}).Error
}

func releaseDongNghiepClaim(ctx context.Context, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	return releaseDongNghiepClaimTx(db.DB.WithContext(ctx), schedule, now)
}

func releaseDongNghiepClaimTx(tx *gorm.DB, schedule models.InternalWorkReminderSchedule, now time.Time) error {
	return tx.Model(&models.InternalWorkReminderSchedule{}).
		Where("id = ? AND claim_token = ?", schedule.ID, schedule.ClaimToken).
		Updates(map[string]any{"claim_token": "", "claimed_until": nil, "updated_at": now}).Error
}

func markStaleDongNghiepDeliveries(ctx context.Context, now time.Time) {
	cutoff := now.Add(-dongNghiepReminderClaimTTL)
	result := db.DB.WithContext(ctx).Model(&models.InternalWorkReminderDelivery{}).
		Where("status = ? AND attempted_at IS NOT NULL AND attempted_at < ?", "sending", cutoff).
		Updates(map[string]any{"status": "unconfirmed", "error": "delivery owner stopped before confirmation", "updated_at": now})
	if result.Error != nil {
		log.Printf("[dong-nghiep-reminder] recover stale deliveries: %v", result.Error)
	}
}

func dongNghiepDeliveryUnconfirmed(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, channels.ErrInternalWorkUnavailable) || errors.Is(err, errDongNghiepRosterUnavailable) {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, known := range []string{"api error", "permission", "forbidden", "unauthorized", "invalid recipient", "not found"} {
		if strings.Contains(text, known) {
			return false
		}
	}
	return true
}

func clipDongNghiepError(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(RedactPersonalZaloSecrets(err.Error()))
	const limit = 500
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit]) + "…"
}
