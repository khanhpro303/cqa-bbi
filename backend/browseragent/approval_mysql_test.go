package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestApprovalBeforeBrowserDispatchMySQL(t *testing.T) {
	for _, scenario := range []string{"approve", "reject", "uncertain", "budget", "agents off"} {
		t.Run(scenario, func(t *testing.T) {
			s := mysqlFixture(t)
			ctx := t.Context()
			task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), Goal: "send fixture", EntryURL: "https://example.org/fixture?tab=report#/today"}
			switchAgents(t, s, task.TenantID, true)
			if err := s.Create(ctx, &task); err != nil {
				t.Fatal(err)
			}
			var clicks int
			var turnOff bool
			var browserLease string
			browser := fixtureBrowser{tools: []ai.ToolSpec{{Name: "browser_snapshot"}, {Name: "browser_click"}}, invoke: func(name string, _ json.RawMessage) (playwright.Result, error) {
				if name == "browser_click" {
					clicks++
					if scenario == "uncertain" {
						return playwright.Result{}, errors.New("connection dropped")
					}
				}
				if turnOff {
					// While the approved page loads.
					switchAgents(t, s, task.TenantID, false)
				}
				page := "- button \"Submit\" [ref=e1]"
				if clicks > 0 {
					page = "- heading: Submitted"
				}
				return playwright.Result{Text: "### Page\n- Page URL: " + task.EntryURL + "\n### Snapshot\n" + page}, nil
			}}
			r := Runner{Store: s, ActionPolicy: func(_ models.BrowserTask, u, n string) bool { return u == task.EntryURL && n == "browser_click" },
				Open: func(_ context.Context, l playwright.Lease) (Browser, error) {
					if browserLease != "" && browserLease != l.LeaseID {
						t.Fatalf("approval should resume its parked lease: %s != %s", browserLease, l.LeaseID)
					}
					browserLease = l.LeaseID
					return browser, nil
				},
				Resolve: func(context.Context, models.BrowserTask) (Model, error) {
					return modelFunc(func(_ context.Context, m ModelRequest) (ModelResult, error) {
						if m.Phase == "planner" {
							step := Step{"submit fixture", []string{"click submit"}, Postcondition{Kind: "element_text", Value: "Submitted"}}
							b, _ := json.Marshal(Plan{[]Step{step, step, step}})
							return ModelResult{Text: string(b)}, nil
						}
						if clicks == 0 {
							return ModelResult{Text: `{"tool":"browser_click","arguments":{"target":"e1","element":"Submit"}}`}, nil
						}
						if scenario == "budget" {
							return ModelResult{}, ErrTaskBudget
						}
						return ModelResult{Text: `{"done":true}`}, nil
					}), nil
				},
			}
			if err := r.Run(ctx, task.TenantID, task.ID); err != nil {
				t.Fatal(err)
			}
			wait, err := s.Get(ctx, task.TenantID, task.ID)
			if err != nil || wait.Status != WaitingForHuman || clicks != 0 {
				t.Fatalf("wait=%+v clicks=%d err=%v", wait, clicks, err)
			}
			action, err := PendingApproval(wait)
			if err != nil || action.ID == "" || action.URL != task.EntryURL || len(action.TargetLabels) != 1 || action.TargetLabels[0] != `e1 · button "Submit"` {
				t.Fatalf("approval=%+v err=%v", action, err)
			}
			if err := s.Decide(ctx, task.TenantID, task.ID, action.ID, "approver", scenario != "reject", time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := s.Decide(ctx, task.TenantID, task.ID, action.ID, "second", true, time.Now()); !errors.Is(err, ErrApprovalConflict) {
				t.Fatalf("duplicate approval: %v", err)
			}
			if scenario == "agents off" {
				turnOff = true
				if err := r.Run(ctx, task.TenantID, task.ID); err != nil {
					t.Fatal(err)
				}
				held, err := s.Get(ctx, task.TenantID, task.ID)
				if err != nil || held.Status != Queued || clicks != 0 {
					t.Fatalf("held=%+v clicks=%d err=%v", held, clicks, err)
				}
				if kept, err := PendingApproval(held); err != nil || kept.State != "approved" {
					t.Fatalf("approval while off = %+v, %v", kept, err)
				}
				turnOff, browserLease = false, ""
				switchAgents(t, s, task.TenantID, true)
			}
			if err := r.Run(ctx, task.TenantID, task.ID); err != nil {
				t.Fatal(err)
			}
			status, count := Succeeded, 1
			if scenario == "reject" {
				status, count = Failed, 0
			}
			if scenario == "uncertain" || scenario == "budget" {
				status = NeedsReview
			}
			done, err := s.Get(ctx, task.TenantID, task.ID)
			if err != nil || done.Status != status || clicks != count {
				t.Fatalf("done=%+v clicks=%d err=%v", done, clicks, err)
			}
		})
	}
}
