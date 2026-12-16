package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const (
	maxTaskSteps = 20
	maxReplans   = 2
	maxTokens    = 40000
	taskDuration = 10 * time.Minute
	leasePeriod  = 60 * time.Second
)

var ErrTaskBudget = errors.New("browser task budget exhausted")

type budgetModel struct {
	model Model
	store Store
	task  *models.BrowserTask
}

func (m budgetModel) Complete(ctx context.Context, req ModelRequest) (ModelResult, error) {
	tools, err := json.Marshal(req.Tools)
	if err != nil {
		return ModelResult{}, err
	}
	// Reserve before executing the provider call so crashes and missing usage
	// from gateways cannot reset the budget.
	estimate := estimateTokens(req.System) + estimateTokens(req.Input) + estimateTokens(string(tools)) + 256
	var reserved int
	err = m.store.Update(ctx, m.task, func(_ *gorm.DB, task *models.BrowserTask) error {
		limit := task.TokenLimit
		if limit <= 0 || limit > maxTokens {
			limit = maxTokens
		}
		remaining := limit - task.Tokens - estimate
		if remaining < 64 || task.DeadlineAt == nil || !task.DeadlineAt.After(time.Now()) {
			return ErrTaskBudget
		}
		req.MaxOutputTokens = min(remaining, req.MaxOutputTokens)
		reserved = estimate + req.MaxOutputTokens
		task.Tokens += reserved
		return nil
	})
	if err != nil {
		return ModelResult{}, err
	}
	result, err := m.model.Complete(ctx, req)
	if result.Usage.HasUsage {
		input, output := result.Usage.InputTokens, result.Usage.OutputTokens
		if input <= 0 {
			input = estimate
		}
		if output <= 0 {
			output = req.MaxOutputTokens
		}
		spent := input + output
		if spent > 0 {
			var exceeded bool
			budgetErr := m.store.Update(ctx, m.task, func(_ *gorm.DB, task *models.BrowserTask) error {
				task.Tokens += spent - reserved
				exceeded = task.Tokens > maxTokens || task.TokenLimit > 0 && task.Tokens > task.TokenLimit
				return nil
			})
			if budgetErr != nil {
				return ModelResult{}, budgetErr
			}
			if exceeded {
				return ModelResult{}, ErrTaskBudget
			}
		}
	}
	return result, err
}

// Use a conservative estimate for JSON-heavy prompts when gateways omit usage.
// Non-ASCII bytes are counted separately from typical ASCII tool schemas.
func estimateTokens(text string) int {
	ascii := 0
	for i := 0; i < len(text); i++ {
		if text[i] < 128 {
			ascii++
		}
	}
	return (ascii+1)/2 + len(text) - ascii
}
