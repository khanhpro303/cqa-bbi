package browseragent

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The Node smoke fixture serves a local button. Only the model is scripted.
func TestPlaywrightRunnerRealApprovalMySQL(t *testing.T) {
	endpoint := os.Getenv("BROWSER_MCP_TEST_RUNNER_URL")
	target := os.Getenv("BROWSER_MCP_TEST_FIXTURE_URL")
	if endpoint == "" || target == "" {
		t.Skip("requires local smoke fixture")
	}
	store := mysqlFixture(t)
	client, err := playwright.NewClient(endpoint, os.Getenv("BROWSER_MCP_TEST_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	entry := strings.TrimSuffix(target, "/go") + "/click"
	task := models.BrowserTask{TenantID: uuid.NewString(), ID: uuid.NewString(), EntryURL: entry, Goal: "Check fixture button"}
	switchAgents(t, store, task.TenantID, true)
	if err := store.Create(ctx, &task); err != nil {
		t.Fatal(err)
	}
	button := regexp.MustCompile(`button "Run fixture action" \[ref=([^\]]+)\]`)
	model := modelFunc(func(_ context.Context, r ModelRequest) (ModelResult, error) {
		if r.Phase == "planner" {
			step := Step{Goal: "verify click", Checklist: []string{"check heading"}, Postcondition: Postcondition{Kind: "element_text", Value: "Fixture clicked"}}
			plan, _ := json.Marshal(Plan{[]Step{step, step, step}})
			return ModelResult{Text: string(plan)}, nil
		}
		var payload struct{ Snapshot Snapshot }
		if err := json.Unmarshal([]byte(r.Input), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Snapshot.URL != entry {
			return ModelResult{Text: `{"tool":"browser_navigate","arguments":{"url":"` + entry + `"}}`}, nil
		}
		if strings.Contains(payload.Snapshot.Text, "Fixture clicked") {
			return ModelResult{Text: `{"done":true}`}, nil
		}
		match := button.FindStringSubmatch(payload.Snapshot.Text)
		if len(match) != 2 {
			t.Fatal(payload.Snapshot.Text)
		}
		return ModelResult{Text: `{"tool":"browser_click","arguments":{"target":"` + match[1] + `"}}`}, nil
	})
	runner := Runner{Store: store, Resolve: func(context.Context, models.BrowserTask) (Model, error) { return model, nil }, Open: func(ctx context.Context, l playwright.Lease) (Browser, error) { return client.Open(ctx, l) }, ActionPolicy: func(_ models.BrowserTask, page, tool string) bool { return page == entry && tool == "browser_click" }}
	run := func(want string) models.BrowserTask {
		t.Helper()
		if err := runner.Run(ctx, task.TenantID, task.ID); err != nil {
			t.Fatal(err)
		}
		current, err := store.Get(ctx, task.TenantID, task.ID)
		if err != nil || current.Status != want {
			logs, _ := store.Logs(ctx, task.TenantID, task.ID, 0, 100)
			t.Fatalf("got %s (%s), want %s: %v %+v", current.Status, current.ErrorCode, want, err, logs)
		}
		return current
	}
	waiting := run(WaitingForHuman)
	approval, err := PendingApproval(waiting)
	if err != nil || approval.Tool != "browser_click" || len(approval.TargetLabels) != 1 || !strings.Contains(approval.TargetLabels[0], "Run fixture action") {
		t.Fatal(err, approval)
	}
	if err := store.Decide(ctx, task.TenantID, task.ID, approval.ID, "fixture", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	run(Succeeded)
	rows, err := store.Steps(ctx, task.TenantID, task.ID)
	if err != nil || len(rows) != 3 || rows[0].Effects != 1 || rows[1].Effects+rows[2].Effects != 0 {
		t.Fatal(err, rows)
	}
}
