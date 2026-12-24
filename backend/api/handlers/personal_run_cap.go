package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// errRunOverBudget stops a run whose tree has used up its budget; the next run
// asks the owner to raise it (agenttask.Runner). It has no digits: the runtime
// looks for HTTP codes in what a model call failed with.
var errRunOverBudget = errors.New("đã chạm chi phí tối đa của việc nên dừng lượt này")

// cappedRuntime is rt for one run of a personal assistant on t, whose model
// calls each check and count toward the budget of t's tree. The loop itself is
// everyone's, and rt is not changed: only this run's model client is wrapped.
// unsaved is what the calls cost that could not be counted, for the runner;
// nil for a runtime without model clients of its own, which runs as it is.
func cappedRuntime(rt agents.Runtime, t models.AgentTask) (capped agents.Runtime, unsaved func() float64) {
	shared, ok := rt.(*native.Runtime)
	if !ok || shared.Models == nil {
		return rt, nil
	}
	run, missed := *shared, 0.0
	run.Models = func(ctx context.Context, tenantID, provider, model string) (native.Model, error) {
		m, err := shared.Models(ctx, tenantID, provider, model)
		if err == nil {
			m.Client = cappedModel{ToolCaller: m.Client, provider: m.Provider, model: m.Model, task: t, unsaved: &missed}
		}
		return m, err
	}
	return &run, func() float64 { return missed }
}

type cappedModel struct {
	ai.ToolCaller
	provider, model string
	task            models.AgentTask
	unsaved         *float64
}

// ChatWithTools asks the model while the tree has budget left, and counts what
// the answer cost at once, so that runs of one tree at the same time see each
// other's. The cost of a call is known after it: each run may pass the budget
// by its last one.
func (m cappedModel) ChatWithTools(ctx context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	store := AgentTaskStore()
	root, err := store.Get(ctx, m.task.TenantID, m.task.RootID)
	if err != nil {
		return ai.ToolChatResponse{}, fmt.Errorf("read the budget of the task: %w", err)
	}
	if root.BudgetUSD > 0 && root.SpentUSD >= root.BudgetUSD {
		if t, err := store.Get(ctx, m.task.TenantID, m.task.ID); err == nil && t.Status != agenttask.Running {
			// The task has ended, asked or waits: the run only lacks its closing
			// words, which nobody needs.
			var free float64
			return ai.ToolChatResponse{AIResponse: ai.AIResponse{ReportedCostUSD: &free}}, nil
		}
		return ai.ToolChatResponse{}, errRunOverBudget
	}
	resp, err := m.ToolCaller.ChatWithTools(ctx, req)
	if err != nil {
		return resp, err
	}
	used := resp.AIResponse
	if used.Provider == "" {
		used.Provider = m.provider
	}
	if used.Model == "" {
		used.Model = m.model
	}
	// Staff pick the model of their own assistants, priced here or not.
	cost := used.BudgetCostUSD()
	if err := store.AddSpend(context.WithoutCancel(ctx), m.task, cost); err != nil {
		log.Printf("[agent-tasks] %s: count what a call cost: %v", m.task.ID, err)
		*m.unsaved += cost
	}
	return resp, nil
}

// resumePersonalWork wakes the tasks of the work of t that stopped at its
// budget, once that is raised: the raise is for the whole work, and runs at the
// same time stop together.
func resumePersonalWork(ctx context.Context, store agenttask.Store, t models.AgentTask, userID string) error {
	root, err := store.Get(ctx, t.TenantID, t.RootID)
	if err != nil || root.SpentUSD >= root.BudgetUSD {
		return err
	}
	tasks, err := store.Tree(ctx, t.TenantID, t.RootID)
	if err != nil {
		return err
	}
	for _, stopped := range tasks {
		if q, ok := agenttask.ReadQuestion(stopped.Question); !ok || q.Kind != agenttask.AskBudget {
			continue
		}
		_, err := store.Answer(ctx, t.TenantID, stopped.ID, userID, func(_ agenttask.Store, _ models.AgentTask, q agenttask.Question) (string, any, error) {
			if q.Kind != agenttask.AskBudget {
				return "", nil, agenttask.ErrNotWaiting
			}
			text, data := budgetRaised(root.BudgetUSD)
			return text, data, nil
		})
		if errors.Is(err, agenttask.ErrNotWaiting) {
			continue // it went on, or ended, meanwhile
		}
		if err != nil {
			return err
		}
		if agentTaskWake != nil {
			agentTaskWake(stopped)
		}
	}
	return nil
}

// budgetRaised is how a task's history tells the raise that let it go on.
func budgetRaised(usd float64) (string, map[string]any) {
	return fmt.Sprintf("Nâng ngân sách lên %.2f USD", usd), map[string]any{"budget_usd": usd}
}
