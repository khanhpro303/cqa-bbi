package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

type Browser interface {
	ListTools(context.Context) ([]ai.ToolSpec, error)
	CallTool(context.Context, string, json.RawMessage) (playwright.Result, error)
	Close() error
}

type Runner struct {
	Store        Store
	Open         func(context.Context, playwright.Lease) (Browser, error)
	Resolve      func(context.Context, models.BrowserTask) (Model, error)
	ArtifactRoot func(models.BrowserTask) string
	ActionPolicy ActionPolicy
	// AskOrigins pauses for a person when the agent opens a website the task
	// has not approved. Without it, such navigation fails.
	AskOrigins    bool
	Policy        func(context.Context, string) (Settings, error)
	ReleaseParked func(context.Context, string, string, uint64) error
	// Sweep ends browsers that finished tasks left open.
	Sweep func(context.Context) error
}

func (r Runner) Run(ctx context.Context, tenant, id string) error {
	task, claimed, err := r.Store.Claim(ctx, tenant, id, time.Now(), leasePeriod)
	if err != nil || !claimed {
		return err
	}
	if task.CapacityAt != nil && task.DeadlineAt != nil {
		deadline := task.DeadlineAt.Add(max(0, time.Since(*task.CapacityAt)))
		if err := r.Store.Update(ctx, &task, func(_ *gorm.DB, t *models.BrowserTask) error {
			t.CapacityAt, t.DeadlineAt = nil, &deadline
			return nil
		}); err != nil {
			return err
		}
		task.DeadlineAt = &deadline
	}
	if task.DeadlineAt == nil {
		duration := taskDuration
		if task.TimeLimit > 0 {
			duration = min(duration, time.Duration(task.TimeLimit)*time.Second)
		}
		deadline := time.Now().Add(duration)
		if err := r.Store.Update(ctx, &task, func(_ *gorm.DB, t *models.BrowserTask) error {
			t.DeadlineAt = &deadline
			return nil
		}); err != nil {
			return err
		}
		task.DeadlineAt = &deadline
	}
	run, cancel := context.WithDeadline(ctx, *task.DeadlineAt)
	defer cancel()
	go r.keepLease(run, cancel, &task)
	if run.Err() != nil {
		return r.finish(ctx, &task, "time_limit")
	}
	action, err := PendingApproval(task)
	if err != nil {
		return r.finish(ctx, &task, "invalid_approval")
	}
	if action.State == "executing" {
		err := r.review(ctx, &task, "approved_action_uncertain")
		if errors.Is(err, ErrLeaseLost) {
			return nil
		}
		return err
	}
	if r.Policy != nil {
		settings, loadErr := r.Policy(run, tenant)
		if loadErr != nil {
			return r.release(ctx, &task, loadErr)
		}
		if !settings.AllowsTask(task) {
			return r.finish(ctx, &task, "browser_access_revoked")
		}
	}
	model, err := r.Resolve(run, task)
	if err != nil {
		return r.finish(ctx, &task, "model_unavailable")
	}
	browser, err := r.Open(run, playwright.Lease{TenantID: tenant, TaskID: id, LeaseID: strconv.FormatUint(task.Lease, 10), Origins: TaskOrigins(task)})
	if err != nil {
		if errors.Is(err, playwright.ErrCapacity) {
			return r.Store.Update(ctx, &task, func(tx *gorm.DB, t *models.BrowserTask) error {
				if time.Since(t.CreatedAt) > 48*time.Hour {
					return endTask(tx, t, "runner_capacity_timeout")
				}
				if t.ErrorCode != "runner_busy" {
					if err := taskLog(tx, t, "waiting_capacity", ""); err != nil {
						return err
					}
				}
				now := time.Now()
				t.CapacityAt = &now
				t.ErrorCode = "runner_busy"
				t.Status, t.LeaseUntil = Queued, nil
				return nil
			})
		}
		var setup SetupError
		if errors.As(err, &setup) {
			return r.finish(ctx, &task, string(setup))
		}
		return r.release(ctx, &task, err)
	}
	keepBrowser := false
	defer func() {
		if keepBrowser {
			if parked, ok := browser.(interface{ Detach() }); ok {
				parked.Detach()
				return
			}
		}
		_ = browser.Close()
	}()
	if task.ErrorCode == "runner_busy" {
		if err := r.Store.Update(ctx, &task, func(_ *gorm.DB, t *models.BrowserTask) error { t.ErrorCode = ""; return nil }); err != nil {
			return err
		}
	}
	available, err := browser.ListTools(run)
	if err != nil {
		return r.release(ctx, &task, err)
	}
	for {
		tools := available
		current, err := r.Store.Get(run, tenant, id)
		if err == nil && (current.Status != Running || current.Lease != task.Lease) {
			return nil
		}
		if err == nil {
			on, switchErr := agentswitch.Enabled(r.Store.DB.WithContext(run), tenant)
			if switchErr != nil {
				return r.release(ctx, &task, switchErr)
			}
			if !on {
				return r.hold(ctx, &task)
			}
		}
		if err == nil && r.Policy != nil {
			settings, loadErr := r.Policy(run, tenant)
			if loadErr != nil {
				return r.release(ctx, &task, loadErr)
			}
			if !settings.AllowsTask(current) {
				return r.finish(ctx, &task, "browser_access_revoked")
			}
			r.ActionPolicy = settings.AllowsAction
			r.AskOrigins = settings.OpenSites[tenant]
			tools = settings.FilterTools(current, tools)
		}
		if err == nil {
			err = r.advance(run, &current, budgetModel{model, r.Store, &current}, browser, tools)
		}
		switch {
		case err == nil:
			continue
		case errors.Is(err, errWaiting):
			keepBrowser = true
			return nil
		case errors.Is(err, ErrLeaseLost):
			return nil
		case errors.Is(err, agentswitch.ErrOff):
			return r.hold(ctx, &task)
		case errors.Is(err, ErrTaskBudget) || errors.Is(err, context.DeadlineExceeded):
			return r.finish(ctx, &task, "budget_exhausted")
		default:
			return r.release(ctx, &task, err)
		}
	}
}

func (r Runner) keepLease(ctx context.Context, cancel context.CancelFunc, task *models.BrowserTask) {
	clock := time.NewTicker(leasePeriod / 4)
	defer clock.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-clock.C:
			if err := r.Store.Update(ctx, task, func(_ *gorm.DB, t *models.BrowserTask) error {
				until := time.Now().Add(leasePeriod)
				t.LeaseUntil = &until
				return nil
			}); err != nil {
				cancel()
				return
			}
		}
	}
}

func (r Runner) advance(ctx context.Context, task *models.BrowserTask, model Model, browser Browser, tools []ai.ToolSpec) error {
	approval, err := PendingApproval(*task)
	if err != nil {
		return err
	}
	if approval.State == "executing" {
		return r.review(ctx, task, "approved_action_uncertain")
	}
	if approval.State == "approved" {
		if ValidateToolArguments(tools, approval.Tool, approval.Arguments) != nil {
			return r.review(ctx, task, "approval_schema_changed")
		}
		if _, err := r.resumeApproval(ctx, task, browser, approval); err != nil {
			if errors.Is(err, ErrLeaseLost) || errors.Is(err, agentswitch.ErrOff) || ctx.Err() != nil {
				return err
			}
			return r.review(ctx, task, "approval_resume_unavailable")
		}
		return nil
	}
	steps, err := r.Store.Steps(ctx, task.TenantID, task.ID)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(steps, func(step models.BrowserTaskStep) bool {
		return step.Revision == task.Revision && step.Position == task.Position
	})
	if index == -1 || steps[index].Attempts >= 3 || steps[index].Calls >= ToolCallsPerStep {
		if index >= 0 && steps[index].Effects > 0 {
			return r.review(ctx, task, "approved_action_unverified")
		}
		progress := task.Progress
		if index >= 0 {
			var failed Step
			if json.Unmarshal(steps[index].Definition, &failed) == nil {
				progress += "\nCould not verify: " + failed.Goal
			}
		}
		return r.replan(ctx, task, model, progress)
	}
	row := steps[index]
	var step Step
	if err := json.Unmarshal(row.Definition, &step); err != nil {
		return err
	}
	call := func(ctx context.Context, page Snapshot, name string, args json.RawMessage) (playwright.Result, error) {
		return r.dispatch(ctx, task, browser, page, name, args)
	}
	result, err := (Executor{model}).Run(ctx, StepInput{
		Goal: task.Goal, Step: step, Progress: "Entry URL: " + task.EntryURL + "\n" + task.Progress, Tools: tools, Call: call,
		MaxCalls: ToolCallsPerStep - row.Calls,
	})
	if err != nil {
		return r.attemptFailed(ctx, task, err)
	}
	root := ""
	if r.ArtifactRoot != nil {
		root = r.ArtifactRoot(*task)
	}
	verdict, err := (Verifier{Model: model, ArtifactRoot: root}).Verify(ctx, step.Postcondition, result.Snapshot, result.Data)
	if err != nil {
		return r.attemptFailed(ctx, task, err)
	}
	if !verdict.Pass || (row.Effects > 0 && verdict.Source != "code") {
		return r.attemptFailed(ctx, task, verificationError{verdict})
	}
	return r.Store.Checkpoint(ctx, task, result, verdict, index+1 == len(steps))
}

func (r Runner) replan(ctx context.Context, task *models.BrowserTask, model Model, progress string) error {
	if task.Revision > maxReplans || task.PlannedSteps+3 > maxTaskSteps {
		return ErrTaskBudget
	}
	plan, err := (Planner{model}).Plan(ctx, task.Goal, "Entry URL: "+task.EntryURL+"\n"+progress)
	if err != nil {
		if errors.Is(err, ErrTaskBudget) || ctx.Err() != nil {
			return err
		}
		return r.finish(ctx, task, "planning_failed")
	}
	if task.PlannedSteps+len(plan.Steps) > maxTaskSteps {
		return ErrTaskBudget
	}
	return r.Store.SavePlan(ctx, task, plan)
}

func (r Runner) attemptFailed(ctx context.Context, task *models.BrowserTask, cause error) error {
	if errors.Is(cause, errWaiting) || errors.Is(cause, ErrTaskBudget) || errors.Is(cause, ErrLeaseLost) || ctx.Err() != nil {
		return cause
	}
	disconnected := errors.Is(cause, playwright.ErrDisconnected)
	return r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		step, err := currentStep(tx, t)
		if err != nil {
			return err
		}
		var failed verificationError
		if errors.As(cause, &failed) {
			raw, err := json.Marshal(failed.Verdict)
			if err != nil {
				return err
			}
			step.Evidence = raw
		}
		if step.Effects > 0 {
			step.Status = NeedsReview
			if err := tx.Save(&step).Error; err != nil {
				return err
			}
			t.Status, t.ErrorCode, t.LeaseUntil = NeedsReview, "approved_action_unverified", nil
			return taskLog(tx, t, "needs_review", t.ErrorCode)
		}
		step.Attempts++
		if step.Attempts >= 3 || step.Calls >= ToolCallsPerStep {
			step.Status = Failed
		}
		if err := tx.Save(&step).Error; err != nil {
			return err
		}
		if disconnected {
			t.Status, t.LeaseUntil = Queued, nil
			return taskLog(tx, t, "reconnecting", "browser disconnected")
		}
		return taskLog(tx, t, "attempt_failed", "step not verified")
	})
}

func (r Runner) dispatch(ctx context.Context, task *models.BrowserTask, browser Browser, page Snapshot, name string, args json.RawMessage) (playwright.Result, error) {
	switch name {
	case "browser_snapshot":
	case "browser_navigate":
		// Any page of an approved website opens without asking. Another
		// website waits for a person, who then approves the whole website.
		target, err := navigationTarget(args)
		if err != nil {
			return playwright.Result{}, err
		}
		if !taskAllowsPage(*task, target) {
			origin, ok := PageOrigin(target)
			if !ok || !r.AskOrigins || len(TaskOrigins(*task)) >= MaxTaskOrigins {
				return playwright.Result{}, errors.New("browser navigation is outside the approved websites")
			}
			return playwright.Result{}, r.pause(ctx, task, browser, page, name, args, origin)
		}
	default:
		if !r.actionAllowed(*task, page, name) {
			return playwright.Result{}, errors.New("browser action outside configured policy")
		}
		prior, err := PendingApproval(*task)
		if err != nil {
			return playwright.Result{}, err
		}
		if prior.State == "completed" && prior.Tool == name && prior.Fingerprint == fingerprint(page) && string(prior.Arguments) == string(args) {
			return playwright.Result{}, r.review(ctx, task, "duplicate_approved_action")
		}
		return playwright.Result{}, r.pause(ctx, task, browser, page, name, args, "")
	}
	if err := r.reserveCall(ctx, task, name); err != nil {
		return playwright.Result{}, err
	}
	return browser.CallTool(ctx, name, args)
}

// pause keeps the browser for the person who decides on the call.
func (r Runner) pause(ctx context.Context, task *models.BrowserTask, browser Browser, page Snapshot, name string, args json.RawMessage, origin string) error {
	if session, ok := browser.(interface{ Park(context.Context) error }); ok {
		if err := session.Park(ctx); err != nil {
			if errors.Is(err, playwright.ErrCapacity) {
				return r.review(ctx, task, "parked_capacity")
			}
			return playwright.ErrDisconnected
		}
	}
	return r.requestApproval(ctx, task, page, name, args, origin)
}

func (r Runner) reserveCall(ctx context.Context, task *models.BrowserTask, name string) error {
	return r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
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
		return taskLog(tx, t, "tool", name)
	})
}

func (r Runner) finish(ctx context.Context, task *models.BrowserTask, reason string) error {
	err := r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		return endTask(tx, t, reason)
	})
	// Credentials or agent access may have been revoked while awaiting approval.
	if err == nil && task.ApprovalBy != "" && r.ReleaseParked != nil {
		_ = r.ReleaseParked(ctx, task.TenantID, task.ID, task.Lease)
	}
	return err
}

func endTask(tx *gorm.DB, t *models.BrowserTask, reason string) error {
	t.Status, t.ErrorCode, t.LeaseUntil = Failed, reason, nil
	if t.Revision > 0 {
		step, err := currentStep(tx, t)
		if err != nil {
			return err
		}
		if step.Effects > 0 {
			t.Status, t.ErrorCode = NeedsReview, "approved_action_unverified"
			step.Status = NeedsReview
			if err := tx.Save(&step).Error; err != nil {
				return err
			}
		}
	}
	return taskLog(tx, t, t.Status, reason)
}

func (r Runner) release(ctx context.Context, task *models.BrowserTask, cause error) error {
	err := r.Store.Update(ctx, task, func(_ *gorm.DB, t *models.BrowserTask) error {
		t.Status, t.LeaseUntil = Queued, nil
		return nil
	})
	return errors.Join(cause, err)
}

// hold queues the task again when AI Agents is turned off during its run.
// Its time limit stands still until it runs again.
func (r Runner) hold(ctx context.Context, task *models.BrowserTask) error {
	return r.Store.Update(ctx, task, func(tx *gorm.DB, t *models.BrowserTask) error {
		now := time.Now()
		t.Status, t.LeaseUntil, t.CapacityAt = Queued, nil, &now
		return taskLog(tx, t, "agents_off", "")
	})
}

type verificationError struct{ Verdict }

func (verificationError) Error() string { return "browser step postcondition failed" }
