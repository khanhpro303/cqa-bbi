package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The person who assigned work hears back without asking: a coalesced
// progress message after assignees update their cards, and a summary of who
// is not done when the deadline comes (casework queues both). Messages go privately
// to the assigner on the channel chosen when the batch was created.

var errDongNghiepNoManagerOA = errors.New("người giao chưa có liên kết nhân viên trên kênh Zalo đang bật")

type dongNghiepManagerCard struct {
	work    models.CustomerCase
	managed models.ManagedInternalWork
}

func (s *Scheduler) dispatchDongNghiepManagerReports(ctx context.Context, now time.Time) {
	var reports []models.InternalWorkManagerReport
	if err := db.DB.WithContext(ctx).
		Where("next_run_at IS NOT NULL AND next_run_at <= ?", now).
		Where("claimed_until IS NULL OR claimed_until < ?", now).
		Order("next_run_at ASC, id ASC").Limit(dongNghiepReminderBatch).
		Find(&reports).Error; err != nil {
		log.Printf("[dong-nghiep-report] query due reports: %v", err)
		return
	}
	for _, candidate := range reports {
		if ctx.Err() != nil {
			return
		}
		report, ok := claimDongNghiepManagerReport(ctx, candidate.ID, now)
		if !ok {
			continue
		}
		if err := s.deliverDongNghiepManagerReport(ctx, report, now); err != nil {
			log.Printf("[dong-nghiep-report] report %s (%s): %v", report.ID, report.Kind, err)
		}
	}
}

func claimDongNghiepManagerReport(ctx context.Context, id string, now time.Time) (models.InternalWorkManagerReport, bool) {
	token := uuid.NewString()
	claimed := db.DB.WithContext(ctx).Model(&models.InternalWorkManagerReport{}).
		Where("id = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", id, now).
		Where("claimed_until IS NULL OR claimed_until < ?", now).
		Updates(map[string]any{"claim_token": token, "claimed_until": now.Add(dongNghiepReminderClaimTTL), "updated_at": now})
	if claimed.Error != nil || claimed.RowsAffected != 1 {
		return models.InternalWorkManagerReport{}, false
	}
	var report models.InternalWorkManagerReport
	if err := db.DB.WithContext(ctx).Where("id = ? AND claim_token = ?", id, token).Take(&report).Error; err != nil {
		return models.InternalWorkManagerReport{}, false
	}
	return report, true
}

func (s *Scheduler) deliverDongNghiepManagerReport(ctx context.Context, report models.InternalWorkManagerReport, now time.Time) error {
	var batch models.InternalWorkBatch
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", report.BatchID, report.TenantID).Take(&batch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return finishDongNghiepManagerReport(ctx, report, now, "skipped", "batch deleted")
	}
	if err != nil {
		return releaseDongNghiepManagerReport(ctx, report, now)
	}
	cards, err := loadDongNghiepManagerCards(ctx, report.TenantID, report.BatchID)
	if err != nil {
		return releaseDongNghiepManagerReport(ctx, report, now)
	}
	if len(cards) == 0 {
		return finishDongNghiepManagerReport(ctx, report, now, "skipped", "no work left in the batch")
	}
	body, skip := dongNghiepManagerReportBody(ctx, report, batch, cards, now)
	if skip != "" {
		return finishDongNghiepManagerReport(ctx, report, now, "skipped", skip)
	}
	var member models.UserTenant
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND user_id = ?", report.TenantID, report.CreatorUserID).
		Take(&member).Error; err != nil {
		return finishDongNghiepManagerReport(ctx, report, now, "skipped", "the assigner left the tenant")
	}
	channel, recipient, err := dongNghiepReportRecipient(ctx, batch, cards[0].work.ChannelID, report.CreatorUserID)
	if err != nil {
		return finishDongNghiepManagerReport(ctx, report, now, "skipped", err.Error())
	}
	sender, err := s.dongNghiepSender(channel, fmt.Sprintf("%s-%d", report.ID, report.Version))
	if err != nil {
		return retryDongNghiepManagerReport(ctx, report, now, err)
	}
	if channel.ChannelType == "personal_zalo_import" {
		body = boundedDongNghiepPersonalText(body, batch.TenantID, cards[0].work.ID)
	}
	if err := sender.SendTextMessage(ctx, recipient, body); err != nil {
		if dongNghiepDeliveryUnconfirmed(err) {
			// Zalo may have received it: never send the same report twice.
			return errors.Join(err, finishDongNghiepManagerReport(ctx, report, now, "unconfirmed", clipDongNghiepError(err)))
		}
		return retryDongNghiepManagerReport(ctx, report, now, err)
	}
	return finishDongNghiepManagerReport(ctx, report, now, "sent", "")
}

func dongNghiepReportRecipient(ctx context.Context, batch models.InternalWorkBatch, preferredOA, creatorUserID string) (models.Channel, string, error) {
	if target := batch.ReportTarget; target != nil {
		channel, err := casework.CurrentManagedWorkDeliveryTarget(ctx, batch.TenantID, creatorUserID, *target)
		if err != nil {
			return models.Channel{}, "", errDongNghiepDestinationChanged
		}
		return channel, target.RecipientID, nil
	}
	preferOA := preferredOA
	var source models.Channel
	if batch.SourceChannelID != "" && db.DB.WithContext(ctx).Select("id", "channel_type").
		Where("id = ? AND tenant_id = ?", batch.SourceChannelID, batch.TenantID).Take(&source).Error == nil &&
		source.ChannelType == "zalo_oa" {
		preferOA = source.ID
	}
	oa, recipient, err := resolveInternalWorkStaff(ctx, batch.TenantID, preferOA,
		internalWorkAlertTarget{Kind: "assignee", UserID: creatorUserID})
	if err != nil || !currentDongNghiepRecipient(ctx, batch.TenantID, creatorUserID, oa.ID, recipient) {
		return models.Channel{}, "", errDongNghiepNoManagerOA
	}
	return oa, recipient, nil
}

func loadDongNghiepManagerCards(ctx context.Context, tenantID, batchID string) ([]dongNghiepManagerCard, error) {
	var managed []models.ManagedInternalWork
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND batch_id = ?", tenantID, batchID).Find(&managed).Error; err != nil {
		return nil, err
	}
	if len(managed) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(managed))
	for _, item := range managed {
		ids = append(ids, item.CaseID)
	}
	var works []models.CustomerCase
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id IN ? AND case_kind = ?", tenantID, ids, "internal_work").
		Find(&works).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]models.CustomerCase, len(works))
	for _, work := range works {
		byID[work.ID] = work
	}
	cards := make([]dongNghiepManagerCard, 0, len(managed))
	for _, item := range managed {
		if work, ok := byID[item.CaseID]; ok {
			cards = append(cards, dongNghiepManagerCard{work: work, managed: item})
		}
	}
	sort.Slice(cards, func(i, j int) bool {
		if cards[i].work.AssigneeName != cards[j].work.AssigneeName {
			return cards[i].work.AssigneeName < cards[j].work.AssigneeName
		}
		return cards[i].work.ID < cards[j].work.ID
	})
	return cards, nil
}

var dongNghiepStatusLabels = map[string]string{"open": "Cần làm", "in_progress": "Đang làm", "resolved": "Đã xong", "cancelled": "Đã hủy"}

// dongNghiepManagerReportBody fills the editable message for the report, or
// says why there is nothing to send.
func dongNghiepManagerReportBody(ctx context.Context, report models.InternalWorkManagerReport, batch models.InternalWorkBatch,
	cards []dongNghiepManagerCard, now time.Time,
) (string, string) {
	location, _ := dongNghiepLocation(report.TenantID)
	stamp := func(at time.Time) string { return at.In(location).Format("15:04 02/01") }
	problems, _ := casework.LatestManagedDeliveryProblems(ctx, report.TenantID, dongNghiepCardIDs(cards))
	// The cards share the batch's due time until someone moves one of them.
	var due *time.Time
	mixed := false
	for i, card := range cards {
		if i > 0 && !sameTime(cards[0].managed.DueAt, card.managed.DueAt) {
			mixed = true
		}
	}
	if !mixed {
		due = cards[0].managed.DueAt
	}
	line := func(card dongNghiepManagerCard, ref bool) string {
		parts := []string{}
		if ref {
			parts = append(parts, card.work.DisplayRef())
		}
		parts = append(parts, firstNonEmpty(card.work.AssigneeName, "Người phụ trách"), dongNghiepStatusLabels[card.work.Status])
		open := card.work.Status == "open" || card.work.Status == "in_progress"
		if open && card.managed.ETA != nil {
			parts = append(parts, "dự kiến "+stamp(*card.managed.ETA))
		}
		if open && card.managed.DueAt != nil && card.managed.DueAt.Before(now) {
			parts = append(parts, "quá hạn")
		} else if open && mixed && card.managed.DueAt != nil {
			parts = append(parts, "hạn "+stamp(*card.managed.DueAt))
		}
		if problem := problems[card.work.ID]; open && problem != "" {
			parts = append(parts, problem)
		}
		return "• " + strings.Join(parts, " · ")
	}
	done, active := 0, 0
	var all, pending []string
	for _, card := range cards {
		switch card.work.Status {
		case "resolved":
			done++
		case "open", "in_progress":
			active++
			if report.Kind != casework.ManagedReportDue || card.managed.DueAt == nil || card.managed.DueAt.After(now) {
				break
			}
			pending = append(pending, line(card, true))
			if mixed && (due == nil || card.managed.DueAt.After(*due)) {
				due = card.managed.DueAt
			}
		}
		all = append(all, line(card, true))
	}
	vars := map[string]string{
		"tieu_de": strings.TrimSpace(firstNonEmpty(batch.Title, cards[0].work.Title)),
		"da_xong": fmt.Sprintf("%d/%d", done, len(cards)),
		"han":     "",
	}
	show := map[string]bool{"neu_han": false, "neu_xong_het": active == 0}
	if due != nil {
		vars["han"], show["neu_han"] = due.In(location).Format("15:04 02/01/2006"), true
	}
	if report.Kind == casework.ManagedReportDue {
		if active == 0 {
			return "", "all work done before the deadline"
		}
		if len(pending) == 0 {
			return "", "no open work is due yet"
		}
		vars["chua_xong"] = strings.Join(pending, "\n")
		return strings.TrimSpace(FillMessageTemplate(TaskPromptText(report.TenantID, PromptInternalWorkManagerDue), vars, show)), ""
	}
	changes := casework.DecodeManagedReportChanges(report.Changes)
	byID := make(map[string]dongNghiepManagerCard, len(cards))
	for _, card := range cards {
		byID[card.work.ID] = card
	}
	var updated []string
	for _, change := range changes {
		card, ok := byID[change.CaseID]
		if !ok {
			continue
		}
		text := line(card, false)
		if change.Actor != "" && change.Actor != card.work.AssigneeName {
			text += " (cập nhật bởi " + change.Actor + ")"
		}
		if change.Note != "" {
			text += " · “" + change.Note + "”"
		}
		updated = append(updated, text)
	}
	if len(updated) == 0 {
		return "", "no update to report"
	}
	vars["vua_cap_nhat"] = strings.Join(updated, "\n")
	vars["tien_do"] = strings.Join(all, "\n")
	return strings.TrimSpace(FillMessageTemplate(TaskPromptText(report.TenantID, PromptInternalWorkManagerProgress), vars, show)), ""
}

func dongNghiepCardIDs(cards []dongNghiepManagerCard) []string {
	ids := make([]string, 0, len(cards))
	for _, card := range cards {
		ids = append(ids, card.work.ID)
	}
	return ids
}

// finishDongNghiepManagerReport closes what this claim covered. Progress
// updates that arrived while it was being sent stay owed.
func finishDongNghiepManagerReport(ctx context.Context, report models.InternalWorkManagerReport, now time.Time, status, reason string) error {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	sent := map[string]time.Time{}
	for _, change := range casework.DecodeManagedReportChanges(report.Changes) {
		sent[change.CaseID] = change.At
	}
	return db.DB.WithContext(saveCtx).Transaction(func(tx *gorm.DB) error {
		var current models.InternalWorkManagerReport
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND claim_token = ?", report.ID, report.ClaimToken).Take(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		remaining := []casework.ManagedReportChange{}
		for _, change := range casework.DecodeManagedReportChanges(current.Changes) {
			if at, ok := sent[change.CaseID]; !ok || !at.Equal(change.At) {
				remaining = append(remaining, change)
			}
		}
		updates := map[string]any{
			"next_run_at": nil, "changes": "[]", "attempt_count": 0, "last_status": status,
			"last_error": reason, "claim_token": "", "claimed_until": nil, "updated_at": now,
		}
		if status == "sent" {
			updates["last_sent_at"] = now
		}
		if current.Kind == casework.ManagedReportDue {
			// Another card of the batch may be due later.
			next, err := casework.NextManagedDue(tx, current.TenantID, current.BatchID, now)
			if err != nil {
				return err
			}
			updates["next_run_at"] = next
		}
		if current.Kind == casework.ManagedReportProgress && len(remaining) > 0 {
			encoded, err := json.Marshal(remaining)
			if err != nil {
				return err
			}
			updates["changes"] = string(encoded)
			next := now.Add(time.Minute)
			if current.NextRunAt != nil && current.NextRunAt.After(next) {
				next = *current.NextRunAt
			}
			updates["next_run_at"] = next
		}
		return tx.Model(&models.InternalWorkManagerReport{}).Where("id = ?", current.ID).Updates(updates).Error
	})
}

// retryDongNghiepManagerReport tries a refused send again in five minutes,
// three times in all, like the reminders.
func retryDongNghiepManagerReport(ctx context.Context, report models.InternalWorkManagerReport, now time.Time, sendErr error) error {
	attempts := report.AttemptCount + 1
	if attempts >= dongNghiepReminderMaxAttempts {
		return errors.Join(sendErr, finishDongNghiepManagerReport(ctx, report, now, "failed",
			fmt.Sprintf("không gửi được sau %d lần thử: %s", attempts, clipDongNghiepError(sendErr))))
	}
	err := db.DB.WithContext(ctx).Model(&models.InternalWorkManagerReport{}).
		Where("id = ? AND claim_token = ?", report.ID, report.ClaimToken).
		Updates(map[string]any{
			"next_run_at": now.Add(dongNghiepReminderRetry), "attempt_count": attempts, "last_status": "failed",
			"last_error": clipDongNghiepError(sendErr), "claim_token": "", "claimed_until": nil, "updated_at": now,
		}).Error
	return errors.Join(sendErr, err)
}

func releaseDongNghiepManagerReport(ctx context.Context, report models.InternalWorkManagerReport, now time.Time) error {
	return db.DB.WithContext(ctx).Model(&models.InternalWorkManagerReport{}).
		Where("id = ? AND claim_token = ?", report.ID, report.ClaimToken).
		Updates(map[string]any{"claim_token": "", "claimed_until": nil, "updated_at": now}).Error
}
