package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	Queued          = "queued"
	Running         = "running"
	WaitingForHuman = "waiting_for_human"
	Succeeded       = "succeeded"
	Failed          = "failed"
	NeedsReview     = "needs_review"
	Reviewed        = "reviewed"
)

// Ended are the statuses a task never leaves: only such a task may be
// deleted or pruned (one waiting for a person or a review never is).
var Ended = []string{Succeeded, Failed, Reviewed}

var ErrLeaseLost = errors.New("browser task lease no longer held")

type Store struct{ DB *gorm.DB }

func (s Store) Create(ctx context.Context, task *models.BrowserTask) error {
	task.Status = Queued
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(task).Error; err != nil {
			return err
		}
		return taskLog(tx, task, "created", "")
	})
}

func (s Store) Get(ctx context.Context, tenant, id string) (models.BrowserTask, error) {
	var task models.BrowserTask
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant, id).Take(&task).Error
	return task, err
}

// Name gives a task its short name, once. The task keeps its place in the list.
func (s Store) Name(ctx context.Context, tenant, id, title string) error {
	task := models.BrowserTask{TenantID: tenant, ID: id}
	return taskQuery(s.DB.WithContext(ctx), &task).Where("title = ''").UpdateColumn("title", title).Error
}

func taskQuery(db *gorm.DB, task *models.BrowserTask) *gorm.DB {
	return db.Model(&models.BrowserTask{}).Where("tenant_id = ? AND id = ?", task.TenantID, task.ID)
}

// Claim takes a queued task, or a running one with a lapsed lease. The tasks
// of a tenant whose AI Agents switch is off wait until it is on again.
func (s Store) Claim(ctx context.Context, tenant, id string, now time.Time, duration time.Duration) (models.BrowserTask, bool, error) {
	task := models.BrowserTask{TenantID: tenant, ID: id}
	var claimed bool
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := taskQuery(tx, &task).Where("status = ? OR (status = ? AND lease_until <= ?)", Queued, Running, now).
			Where("tenant_id IN (?)", agentswitch.Tenants(tx)).
			Updates(map[string]any{"lease": gorm.Expr("CASE WHEN status = ? AND approval_by <> '' THEN lease ELSE lease + 1 END", Queued), "lease_until": now.Add(duration), "status": Running})
		if r.Error != nil || r.RowsAffected == 0 {
			return r.Error
		}
		claimed = true
		return taskQuery(tx, &task).Take(&task).Error
	})
	return task, claimed && err == nil, err
}

func (s Store) Update(ctx context.Context, task *models.BrowserTask, update func(*gorm.DB, *models.BrowserTask) error) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.BrowserTask
		err := taskQuery(tx, task).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current).Error
		if err != nil {
			return err
		}
		if current.Status != Running || current.Lease != task.Lease || current.LeaseUntil == nil || !current.LeaseUntil.After(time.Now()) {
			return ErrLeaseLost
		}
		if err := update(tx, &current); err != nil {
			return err
		}
		return tx.Save(&current).Error
	})
}

func (s Store) Steps(ctx context.Context, tenant, id string) ([]models.BrowserTaskStep, error) {
	steps := []models.BrowserTaskStep{}
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND task_id = ?", tenant, id).Order("revision, position").Find(&steps).Error
	return steps, err
}

func (s Store) Logs(ctx context.Context, tenant, id string, after uint64, limit int) ([]models.BrowserTaskLog, error) {
	rows := []models.BrowserTaskLog{}
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND task_id = ? AND id > ?", tenant, id, after).
		Order("id").Limit(max(1, min(limit, 100))).Find(&rows).Error
	return rows, err
}

func taskLog(tx *gorm.DB, task *models.BrowserTask, kind, detail string) error {
	return tx.Create(&models.BrowserTaskLog{
		TenantID: task.TenantID, TaskID: task.ID, Revision: task.Revision, Position: task.Position,
		Kind: kind, Detail: clip(detail, 200),
	}).Error
}

func currentStep(tx *gorm.DB, task *models.BrowserTask) (models.BrowserTaskStep, error) {
	var step models.BrowserTaskStep
	err := tx.Where("tenant_id = ? AND task_id = ? AND revision = ? AND position = ?",
		task.TenantID, task.ID, task.Revision, task.Position).Take(&step).Error
	return step, err
}

func (s Store) SavePlan(ctx context.Context, task *models.BrowserTask, plan Plan) error {
	if err := ValidatePlan(plan); err != nil {
		return err
	}
	return s.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		if t.Revision != 0 {
			if err := tx.Model(&models.BrowserTaskStep{}).Where(
				"tenant_id = ? AND task_id = ? AND revision = ? AND status = ?", t.TenantID, t.ID, t.Revision, Queued,
			).Update("status", "superseded").Error; err != nil {
				return err
			}
		}
		t.Revision++
		t.Position = 1
		t.PlannedSteps += len(plan.Steps)
		for i, step := range plan.Steps {
			raw, err := json.Marshal(step)
			if err != nil {
				return err
			}
			if err := tx.Create(&models.BrowserTaskStep{
				TenantID: t.TenantID, TaskID: t.ID, Revision: t.Revision, Position: i + 1,
				Definition: raw, Status: Queued,
			}).Error; err != nil {
				return err
			}
		}
		return taskLog(tx, t, "planned", "")
	})
}

func (s Store) Checkpoint(ctx context.Context, task *models.BrowserTask, result StepOutput, verdict Verdict, end bool) error {
	if !verdict.Pass {
		return errors.New("checkpoint requires a verified step")
	}
	return s.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		if t.Revision != task.Revision || t.Position != task.Position {
			return errors.New("browser checkpoint has already moved")
		}
		step, err := currentStep(tx, t)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(struct {
			Source string          `json:"source"`
			Reason string          `json:"reason"`
			Data   json.RawMessage `json:"data,omitempty"`
		}{verdict.Source, clip(verdict.Reason, 500), result.Data})
		if err != nil {
			return err
		}
		step.Status, step.Evidence = Succeeded, raw
		if err := tx.Save(&step).Error; err != nil {
			return err
		}
		t.SnapshotURL = result.Snapshot.URL
		var definition Step
		if err := json.Unmarshal(step.Definition, &definition); err != nil {
			return err
		}
		t.Progress = clip(t.Progress+"\nVerified: "+definition.Goal, 4000)
		if err := taskLog(tx, t, "checkpoint", verdict.Source); err != nil {
			return err
		}
		t.Position++
		t.Approval, t.ApprovalAt, t.ApprovalBy = nil, nil, ""
		if end {
			t.Status, t.LeaseUntil = Succeeded, nil
			return taskLog(tx, t, "succeeded", "")
		}
		return nil
	})
}
