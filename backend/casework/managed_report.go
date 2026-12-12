package casework

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Kinds of InternalWorkManagerReport.
const (
	ManagedReportProgress = "progress"
	ManagedReportDue      = "due"
)

// managedProgressReportDelay collects updates that arrive together (two
// staff answering the same reminder) into one message to the assigner.
const managedProgressReportDelay = time.Minute

const managedReportMaxChanges = 20

// ManagedReportChange is one card update the next progress report names.
type ManagedReportChange struct {
	CaseID string    `json:"case_id"`
	Actor  string    `json:"actor"`
	Note   string    `json:"note,omitempty"`
	At     time.Time `json:"at"`
}

// DecodeManagedReportChanges reads InternalWorkManagerReport.Changes.
func DecodeManagedReportChanges(raw string) []ManagedReportChange {
	var changes []ManagedReportChange
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &changes)
	}
	return changes
}

// scheduleManagedDueReport owes the assigner a summary at the batch's due
// time: who is not done yet.
func scheduleManagedDueReport(tx *gorm.DB, batch models.InternalWorkBatch, at time.Time) error {
	if batch.DueAt == nil || batch.CreatorUserID == "" {
		return nil
	}
	due := batch.DueAt.UTC()
	row := models.InternalWorkManagerReport{
		ID: pkg.NewUUID(), TenantID: batch.TenantID, BatchID: batch.ID, Kind: ManagedReportDue,
		CreatorUserID: batch.CreatorUserID, NextRunAt: &due, Changes: "[]", Version: 1, CreatedAt: at, UpdatedAt: at,
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

// queueManagedProgressReport records that someone other than the assigner
// changed a card (status, expected time or a note). Updates within a minute
// go out as one message.
func queueManagedProgressReport(tx *gorm.DB, managed models.ManagedInternalWork, actorID, actorName, note string, at time.Time) error {
	if managed.BatchID == "" || managed.CreatorUserID == "" || actorID == managed.CreatorUserID {
		return nil
	}
	find := func(row *models.InternalWorkManagerReport) error {
		return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND batch_id = ? AND kind = ?", managed.TenantID, managed.BatchID, ManagedReportProgress).
			Take(row).Error
	}
	var row models.InternalWorkManagerReport
	err := find(&row)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		candidate := models.InternalWorkManagerReport{
			ID: pkg.NewUUID(), TenantID: managed.TenantID, BatchID: managed.BatchID, Kind: ManagedReportProgress,
			CreatorUserID: managed.CreatorUserID, Changes: "[]", Version: 1, CreatedAt: at, UpdatedAt: at,
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
			return err
		}
		err = find(&row)
	}
	if err != nil {
		return err
	}
	note = strings.Join(strings.Fields(note), " ")
	if utf8.RuneCountInString(note) > 300 {
		note = string([]rune(note)[:299]) + "…"
	}
	changes := DecodeManagedReportChanges(row.Changes)
	kept := changes[:0]
	for _, change := range changes {
		if change.CaseID != managed.CaseID {
			kept = append(kept, change)
		} else if note == "" {
			note = change.Note
		}
	}
	kept = append(kept, ManagedReportChange{CaseID: managed.CaseID, Actor: actorName, Note: note, At: at})
	if len(kept) > managedReportMaxChanges {
		kept = kept[len(kept)-managedReportMaxChanges:]
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	next := row.NextRunAt
	if next == nil {
		due := at.Add(managedProgressReportDelay)
		next = &due
	}
	return tx.Model(&models.InternalWorkManagerReport{}).Where("id = ?", row.ID).Updates(map[string]any{
		"changes": string(encoded), "next_run_at": next, "version": gorm.Expr("version + 1"),
		"attempt_count": 0, "updated_at": at,
	}).Error
}
