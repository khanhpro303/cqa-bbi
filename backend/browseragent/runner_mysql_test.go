package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type fixtureBrowser struct {
	invoke func(string, json.RawMessage) (playwright.Result, error)
	tools  []ai.ToolSpec
}

func (b fixtureBrowser) ListTools(context.Context) ([]ai.ToolSpec, error) { return b.tools, nil }
func (b fixtureBrowser) Close() error                                     { return nil }
func (b fixtureBrowser) CallTool(_ context.Context, name string, args json.RawMessage) (playwright.Result, error) {
	return b.invoke(name, args)
}

func TestRetryReplanMySQL(t *testing.T) {
	s := mysqlFixture(t)
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), Goal: "inspect"}
	switchAgents(t, s, task.TenantID, true)
	if err := s.Create(t.Context(), &task); err != nil {
		t.Fatal(err)
	}
	var plans, attempts int
	r := Runner{Store: s, Resolve: func(context.Context, models.BrowserTask) (Model, error) {
		return modelFunc(func(_ context.Context, req ModelRequest) (ModelResult, error) {
			if req.Phase == "planner" {
				plans++
				step := Step{Goal: "inspect report", Checklist: []string{"read report"}, Postcondition: Postcondition{Kind: "element_text", Value: "Missing"}}
				if plans > 1 {
					step.Postcondition.Value = "Report"
				}
				plan, _ := json.Marshal(Plan{[]Step{step, step, step}})
				return ModelResult{Text: string(plan)}, nil
			}
			attempts++
			return ModelResult{Text: `{"done":true}`}, nil
		}), nil
	}, Open: func(context.Context, playwright.Lease) (Browser, error) {
		return fixtureBrowser{invoke: func(string, json.RawMessage) (playwright.Result, error) {
			return playwright.Result{Text: "### Page\n- Page URL: https://example.org/report\n### Snapshot\n- heading: Report"}, nil
		}}, nil
	}}
	if err := r.Run(t.Context(), task.TenantID, task.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(t.Context(), task.TenantID, task.ID)
	if err != nil || got.Status != Succeeded || got.Revision != 2 || plans != 2 || attempts != 6 || got.Tokens == 0 {
		t.Fatalf("task=%+v plans=%d attempts=%d err=%v", got, plans, attempts, err)
	}
	rows, err := s.Steps(t.Context(), task.TenantID, task.ID)
	if err != nil || rows[0].Attempts != 3 || rows[0].Calls != 3 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestBudgetSurvivesRestartMySQL(t *testing.T) {
	s := mysqlFixture(t)
	deadline := time.Now().Add(time.Minute)
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), Goal: "inspect", Tokens: maxTokens - 100, DeadlineAt: &deadline}
	switchAgents(t, s, task.TenantID, true)
	if err := s.Create(t.Context(), &task); err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := s.Claim(t.Context(), task.TenantID, task.ID, time.Now(), leasePeriod)
	if err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	model := budgetModel{modelFunc(func(context.Context, ModelRequest) (ModelResult, error) {
		t.Fatal("model called after token budget exhausted")
		return ModelResult{}, nil
	}), s, &claimed}
	_, err = model.Complete(t.Context(), ModelRequest{Input: strings.Repeat("x", 100), MaxOutputTokens: 200})
	if !errors.Is(err, ErrTaskBudget) {
		t.Fatalf("err=%v", err)
	}
}
