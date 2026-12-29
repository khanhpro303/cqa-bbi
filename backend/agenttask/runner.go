package agenttask

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Run timing: a run must end inside its permission token's life (5 min).
const (
	DefaultRunTimeout = 4 * time.Minute
	defaultLease      = 6 * time.Minute
	historyEvents     = 40
)

// Turn is one run of an agent on a task.
type Turn struct {
	Task models.AgentTask
	// Agent carries the run's tools (Agent.TaskTools) and tool budget.
	Agent        agents.Agent
	SystemPrompt string
	Input        string
	Deadline     time.Time
}

// Outcome is what a run said and cost.
type Outcome struct {
	Text      string
	CostUSD   float64
	SessionID string
}

// Exec runs a turn on the agent's runtime (signed tokens, MCP tools).
type Exec func(ctx context.Context, turn Turn) (Outcome, error)

// Runner runs one claimed task at a time.
type Runner struct {
	Store      Store
	Exec       Exec
	Lease      time.Duration
	RunTimeout time.Duration
}

// Run gives the task one run of its agent, if it is ready.
func (r Runner) Run(ctx context.Context, tenantID, id string) error {
	lease, timeout := r.Lease, r.RunTimeout
	if lease <= 0 {
		lease = defaultLease
	}
	if timeout <= 0 {
		timeout = DefaultRunTimeout
	}
	now := time.Now()
	t, claimed, err := r.Store.Claim(ctx, tenantID, id, now, lease)
	if err != nil || !claimed {
		return err
	}
	fail := func(reason string) error {
		_, err := r.Store.Finish(context.WithoutCancel(ctx), tenantID, id, Failed, reason, systemActor)
		return err
	}
	limits, _, err := LoadLimits(ctx, r.Store.DB, tenantID)
	if err != nil {
		return r.Store.Release(context.WithoutCancel(ctx), tenantID, id)
	}
	if t.Runs > limits.MaxRuns {
		return fail(fmt.Sprintf("Đã chạy %d lượt, quá giới hạn %d lượt của một việc.", t.Runs-1, limits.MaxRuns))
	}
	root := t
	if t.RootID != t.ID {
		if root, err = r.Store.Get(ctx, tenantID, t.RootID); err != nil {
			return fail("Không đọc được việc gốc.")
		}
	}
	if root.BudgetUSD > 0 && root.SpentUSD >= root.BudgetUSD {
		q := Question{Kind: AskBudget, Text: fmt.Sprintf("Cây việc \"%s\" đã dùng %.2f/%.2f USD. Nâng ngân sách để chạy tiếp?", root.Title, root.SpentUSD, root.BudgetUSD),
			BudgetUSD: root.BudgetUSD, SpentUSD: root.SpentUSD}
		_, err := r.Store.Ask(ctx, tenantID, id, systemActor, q, limits.HumanWait())
		return err
	}
	agent, err := agents.GetAnyAgent(ctx, tenantID, t.AgentID)
	if err != nil || !agent.CanRunTasks() || !agent.WorksFor(t.CreatedBy) {
		return fail("Agent đã bị xóa, tắt, hoặc không chạy được việc giao (cần agent nội bộ chạy native).")
	}
	events, err := r.Store.Events(ctx, tenantID, []string{id}, historyEvents)
	if err != nil {
		return r.Store.Release(context.WithoutCancel(ctx), tenantID, id)
	}
	children, err := r.Store.Children(ctx, tenantID, id)
	if err != nil {
		return r.Store.Release(context.WithoutCancel(ctx), tenantID, id)
	}
	var files []models.AgentTaskFile
	if t.OwnerUserID != "" { // read_file is a personal assistant's
		if files, err = r.Store.Files(ctx, tenantID, t.RootID); err != nil {
			return r.Store.Release(context.WithoutCancel(ctx), tenantID, id)
		}
	}
	run := agent
	run.Tools = agent.TaskTools()
	withConversation(t, &run)
	run.Options.MaxToolCalls = limits.RunToolCalls
	prompt := strings.TrimSpace(agents.Selection{Agent: agent}.SystemPrompt() + "\n\n" + Guide(ctx, tenantID))
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, runErr := r.Exec(runCtx, Turn{
		Task: t, Agent: run, SystemPrompt: prompt, Input: Brief(t, root, events, children, files, limits, now) + conversationBrief(t, agent), Deadline: now.Add(timeout),
	})
	after := context.WithoutCancel(ctx)
	if err := r.Store.AddSpend(after, t, out.CostUSD); err != nil {
		log.Printf("[agent-tasks] task %s spend: %v", id, err)
	}
	note := map[string]any{"cost_usd": out.CostUSD}
	if out.SessionID != "" {
		note["session_id"] = out.SessionID
	}
	text := out.Text
	if runErr != nil {
		text = "Lỗi: " + runErr.Error()
	}
	if err := r.Store.Note(after, t, EventRun, AgentActor(agent.ID), text, note); err != nil {
		log.Printf("[agent-tasks] task %s note: %v", id, err)
	}
	current, err := r.Store.Get(after, tenantID, id)
	if err != nil {
		return err
	}
	switch current.Status {
	case WaitingChildren:
		// Its sub-tasks may have ended during the run.
		return r.Store.Settle(after, tenantID, id)
	case Running:
	default:
		return nil
	}
	switch {
	case runErr != nil && ctx.Err() != nil:
		// The server is stopping: run again later.
		return r.Store.Release(after, tenantID, id)
	case errors.Is(runErr, agents.ErrPermanent):
		return fail("Agent không chạy được: " + clip(runErr.Error(), 300))
	case runErr != nil && current.Runs < limits.MaxRuns:
		return r.Store.Release(after, tenantID, id)
	case runErr != nil:
		return fail("Lượt chạy cuối lỗi: " + clip(runErr.Error(), 300))
	case strings.TrimSpace(out.Text) == "":
		return fail("Agent dừng mà không trả kết quả.")
	}
	// The agent answered without finish_task: the answer is the result,
	// unless sub-tasks are still open (it forgot to wait).
	children, err = r.Store.Children(after, tenantID, id)
	if err == nil {
		for _, c := range children {
			if !IsEnded(c.Status) {
				_, err := r.Store.WaitChildren(after, tenantID, id, AgentActor(agent.ID))
				return err
			}
		}
	}
	_, err = r.Store.Finish(after, tenantID, id, Succeeded, out.Text, AgentActor(agent.ID))
	return err
}
