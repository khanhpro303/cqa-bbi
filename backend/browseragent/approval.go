package browseragent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrApprovalConflict = errors.New("browser approval changed or expired")
	errWaiting          = errors.New("browser task is waiting for approval")
)

const approvalTTL = 24 * time.Hour

type Approval struct {
	ID           string          `json:"id"`
	State        string          `json:"state"`
	Tool         string          `json:"tool"`
	Arguments    json.RawMessage `json:"arguments"`
	URL          string          `json:"url"`
	Origin       string          `json:"origin,omitempty"` // a website the task asks to open
	TargetLabels []string        `json:"target_labels,omitempty"`
	Fingerprint  string          `json:"fingerprint"`
}

func PendingApproval(task models.BrowserTask) (Approval, error) {
	var action Approval
	if len(task.Approval) == 0 {
		return action, nil
	}
	err := json.Unmarshal(task.Approval, &action)
	return action, err
}

func saveApproval(t *models.BrowserTask, action Approval) error {
	raw, err := json.Marshal(action)
	if err == nil {
		t.Approval = raw
	}
	return err
}

func fingerprint(page Snapshot) string {
	sum := sha256.Sum256([]byte(page.URL + "\x00" + page.location + "\x00" + page.Text + string(page.fullHash[:])))
	return hex.EncodeToString(sum[:])
}

func (s Store) Decide(ctx context.Context, tenant, id, approvalID, userID string, approve bool, now time.Time) error {
	match := models.BrowserTask{TenantID: tenant, ID: id}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task models.BrowserTask
		if err := taskQuery(tx, &match).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&task).Error; err != nil {
			return err
		}
		action, err := PendingApproval(task)
		if err != nil {
			return err
		}
		if task.Status != WaitingForHuman || action.ID != approvalID || action.State != "pending" ||
			task.ApprovalAt == nil || now.After(task.ApprovalAt.Add(approvalTTL)) || userID == "" {
			return ErrApprovalConflict
		}
		task.ApprovalBy = userID
		if approve && action.Origin != "" {
			if err := addTaskOrigin(&task, action.Origin); err != nil {
				return err
			}
		}
		if approve {
			task.Status, action.State = Queued, "approved"
			if task.DeadlineAt != nil {
				deadline := task.DeadlineAt.Add(max(0, now.Sub(*task.ApprovalAt)))
				task.DeadlineAt = &deadline
			}
		} else {
			task.Status, action.State, task.ErrorCode = Failed, "rejected", "approval_rejected"
		}
		if err := saveApproval(&task, action); err != nil {
			return err
		}
		if err := taskLog(tx, &task, "approval_"+action.State, userID); err != nil {
			return err
		}
		return tx.Save(&task).Error
	})
}

// Use the observed role and name instead of a label supplied by the model.
// Ignore text following the reference, which may contain a field's value.
func targetLabels(text string, args json.RawMessage) []string {
	type target struct {
		Target string `json:"target"`
		Ref    string `json:"ref"`
	}
	var input struct {
		target
		Fields []target `json:"fields"`
	}
	if json.Unmarshal(args, &input) != nil {
		return nil
	}
	wanted := map[string]bool{}
	for _, field := range append(input.Fields, input.target) {
		for _, ref := range []string{field.Target, field.Ref} {
			if ref != "" {
				wanted[ref] = true
			}
		}
	}
	var labels []string
	for line := range strings.SplitSeq(text, "\n") {
		label, suffix, ok := strings.Cut(line, "[ref=")
		ref, _, closed := strings.Cut(suffix, "]")
		if ok && closed && wanted[ref] {
			labels = append(labels, ref+" · "+clip(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(label), "-")), 160))
			delete(wanted, ref)
			if len(labels) >= 32 {
				break
			}
		}
	}
	return labels
}

func (r Runner) requestApproval(ctx context.Context, task *models.BrowserTask, page Snapshot, name string, args json.RawMessage, origin string) error {
	err := r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		now := time.Now()
		t.Status, t.ApprovalAt, t.ApprovalBy, t.LeaseUntil = WaitingForHuman, &now, "", nil
		action := Approval{ID: uuid.NewString(), State: "pending", Tool: name, Arguments: args, Fingerprint: fingerprint(page)}
		if origin != "" {
			// Show the page the agent asks to open, already checked by PageOrigin.
			action.URL, _ = navigationTarget(args)
			action.Origin = origin
		} else {
			action.URL = page.location
			if action.URL == "" {
				action.URL = page.URL
			}
			action.TargetLabels = targetLabels(page.Text, args)
		}
		if err := saveApproval(t, action); err != nil {
			return err
		}
		return taskLog(tx, t, "approval_requested", name)
	})
	if err != nil {
		return err
	}
	return errWaiting
}

func (r Runner) resumeApproval(ctx context.Context, task *models.BrowserTask, browser Browser, action Approval) (Snapshot, error) {
	var page Snapshot
	if action.Origin != "" {
		return page, r.resumeNavigation(ctx, task, browser, action)
	}
	raw, err := r.dispatch(ctx, task, browser, page, "browser_snapshot", json.RawMessage(`{}`))
	if err != nil || raw.IsError {
		return page, errors.New("snapshot unavailable during approval")
	}
	page = ReadSnapshot(raw.Text)
	if (page.URL == "" || page.URL == "about:blank") && browserPage(action.URL) == browserPage(task.EntryURL) {
		nav, _ := json.Marshal(map[string]string{"url": task.EntryURL})
		raw, err = r.dispatch(ctx, task, browser, page, "browser_navigate", nav)
		if err != nil || raw.IsError {
			return page, errors.New("entry page unavailable during approval")
		}
		raw, err = r.dispatch(ctx, task, browser, page, "browser_snapshot", json.RawMessage(`{}`))
		if err != nil || raw.IsError {
			return page, errors.New("snapshot unavailable during approval")
		}
		page = ReadSnapshot(raw.Text)
	}
	if fingerprint(page) != action.Fingerprint || !r.actionAllowed(*task, page, action.Tool) {
		err := r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
			t.Approval, t.ApprovalAt, t.ApprovalBy = nil, nil, ""
			return taskLog(tx, t, "approval_stale", action.Tool)
		})
		return page, err
	}
	if err := r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		current, err := PendingApproval(*t)
		if err != nil || current.ID != action.ID || current.State != "approved" {
			return ErrApprovalConflict
		}
		// The page took a while to load: the agents may have been stopped.
		if err := agentswitch.Require(tx, t.TenantID); err != nil {
			return err
		}
		step, err := currentStep(tx, t)
		if err != nil {
			return err
		}
		if step.Calls >= ToolCallsPerStep {
			return ErrToolLimit
		}
		step.Effects++
		step.Calls++
		if err := tx.Save(&step).Error; err != nil {
			return err
		}
		action.State = "executing"
		if err := saveApproval(t, action); err != nil {
			return err
		}
		return taskLog(tx, t, "approved_action_started", action.Tool)
	}); err != nil {
		return page, err
	}
	result, err := browser.CallTool(ctx, action.Tool, action.Arguments)
	if err != nil || result.IsError {
		return page, r.review(ctx, task, "approved_action_uncertain")
	}
	err = r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		action.State = "completed"
		if err := saveApproval(t, action); err != nil {
			return err
		}
		return taskLog(tx, t, "approved_action_completed", action.Tool)
	})
	return Snapshot{}, err
}

// resumeNavigation opens the page whose website a person approved. Opening a
// page changes nothing on it, so the step's own checks follow as usual.
func (r Runner) resumeNavigation(ctx context.Context, task *models.BrowserTask, browser Browser, action Approval) error {
	if !taskAllowsPage(*task, action.URL) {
		return r.review(ctx, task, "approval_resume_unavailable")
	}
	if err := r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		current, err := PendingApproval(*t)
		if err != nil || current.ID != action.ID || current.State != "approved" {
			return ErrApprovalConflict
		}
		step, err := currentStep(tx, t)
		if err != nil {
			return err
		}
		if step.Calls >= ToolCallsPerStep {
			return ErrToolLimit
		}
		step.Calls++
		if err := tx.Save(&step).Error; err != nil {
			return err
		}
		action.State = "completed"
		if err := saveApproval(t, action); err != nil {
			return err
		}
		return taskLog(tx, t, "approved_action_completed", action.Tool)
	}); err != nil {
		return err
	}
	// A page that fails to load, or a lost browser, shows in the next snapshot.
	_, _ = browser.CallTool(ctx, action.Tool, action.Arguments)
	return ctx.Err()
}

func (r Runner) review(ctx context.Context, task *models.BrowserTask, code string) error {
	err := r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		t.Status, t.ErrorCode, t.LeaseUntil = NeedsReview, code, nil
		return taskLog(tx, t, "needs_review", code)
	})
	if err != nil {
		return err
	}
	return ErrLeaseLost
}

func (s Store) ExpireApprovals(ctx context.Context, now time.Time) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tasks []models.BrowserTask
		if err := tx.Where("status = ? AND approval_at < ?", WaitingForHuman, now.Add(-approvalTTL)).
			Order("approval_at").Limit(50).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Find(&tasks).Error; err != nil {
			return err
		}
		for _, task := range tasks {
			task.Status, task.ErrorCode = Failed, "approval_expired"
			task.Approval, task.ApprovalAt, task.ApprovalBy = nil, nil, ""
			if err := tx.Save(&task).Error; err != nil {
				return err
			}
			if err := taskLog(tx, &task, "failed", task.ErrorCode); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s Store) Acknowledge(ctx context.Context, tenant, id, user, note string) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		task := models.BrowserTask{TenantID: tenant, ID: id}
		if err := taskQuery(tx, &task).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&task).Error; err != nil {
			return err
		}
		if task.Status != NeedsReview || user == "" {
			return ErrApprovalConflict
		}
		task.Status = "reviewed"
		task.Approval = nil
		if err := tx.Save(&task).Error; err != nil {
			return err
		}
		return taskLog(tx, &task, "reviewed", user+" "+note)
	})
}
