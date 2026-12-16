package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type Planner struct{ Model Model }

func (p Planner) Plan(ctx context.Context, goal, progress string) (Plan, error) {
	if p.Model == nil || strings.TrimSpace(goal) == "" {
		return Plan{}, errors.New("planner needs a model and task goal")
	}
	input, err := json.Marshal(map[string]string{"goal": clip(goal, 4000), "progress": clip(progress, 4000)})
	if err != nil {
		return Plan{}, err
	}
	reply, err := p.Model.Complete(ctx, ModelRequest{
		Phase: "planner", System: plannerPrompt, Input: string(input), MaxOutputTokens: 2400,
	})
	if err != nil {
		return Plan{}, err
	}
	var plan Plan
	if reply.ToolCall != nil || decodeObject(reply.Text, &plan) != nil {
		return Plan{}, errors.New("planner did not return a valid JSON plan")
	}
	if err := ValidatePlan(plan); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func ValidatePlan(plan Plan) error {
	if len(plan.Steps) < 3 || len(plan.Steps) > 10 {
		return errors.New("plan must contain 3 to 10 steps")
	}
	for i, step := range plan.Steps {
		if blankOrLong(step.Goal, 1000) || len(step.Checklist) == 0 || len(step.Checklist) > 10 {
			return fmt.Errorf("invalid goal or checklist in step %d", i+1)
		}
		for _, item := range step.Checklist {
			if blankOrLong(item, 400) {
				return fmt.Errorf("invalid checklist item in step %d", i+1)
			}
		}
		if err := ValidatePostcondition(step.Postcondition); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}

func blankOrLong(s string, maxLen int) bool {
	return strings.TrimSpace(s) == "" || len(s) > maxLen
}
