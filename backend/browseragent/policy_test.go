package browseragent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestBrowserProbeOnlyReadsAllowedPage(t *testing.T) {
	entry := "https://portal.example.org"
	task := models.BrowserTask{TenantID: "t", AgentID: "a", Runtime: "native", EntryURL: entry}
	settings := Policy{Enabled: true, Sites: []Site{{EntryURL: entry, Actions: map[string][]string{entry: {"browser_click"}}}},
		Grants: map[string]Grant{"a": {Enabled: true, Runtime: "native", Entries: []string{entry}, Tools: []string{"browser_click"}}}}.Settings("t")
	tools := []ai.ToolSpec{{Name: "browser_click"}, {Name: "browser_snapshot"}}
	url := entry + "/"
	calls := 0
	browser := fixtureBrowser{invoke: func(name string, args json.RawMessage) (playwright.Result, error) {
		if name != "browser_snapshot" || string(args) != "{}" {
			t.Fatalf("unexpected probe %s %s", name, args)
		}
		calls++
		return playwright.Result{Text: "### Page\n- Page URL: " + url + "\n### Snapshot\n- heading: Hello"}, nil
	}}
	reply := `{"tool":"browser_click","arguments":{"target":"e1"}}`
	model := modelFunc(func(_ context.Context, r ModelRequest) (ModelResult, error) {
		if len(r.Tools) != 1 || r.Tools[0].Name != "browser_snapshot" {
			t.Fatal(r.Tools)
		}
		return ModelResult{Text: reply}, nil
	})
	if _, _, err := Probe(t.Context(), browser, tools, model, settings, task); err == nil || calls != 0 {
		t.Fatal("unsafe probe")
	}
	reply = `{"tool":"browser_snapshot","arguments":{}}`
	if page, ok, err := Probe(t.Context(), browser, tools, model, settings, task); err != nil || !ok || page != url {
		t.Fatal(page, ok, err)
	}
	url += "?token=private"
	if page, ok, err := Probe(t.Context(), browser, tools, model, settings, task); err != nil || ok || page != entry+"/" {
		t.Fatal(page, ok, err)
	}
}

func TestBrowserApprovalSnapshotBoundaries(t *testing.T) {
	page := "### Page\n- Page URL: https://app.example.org/?tab=1\n### Snapshot\n" + strings.Repeat("a", 7100)
	first, second := ReadSnapshot(page+"X"), ReadSnapshot(page+"Y")
	post := Postcondition{Kind: PostconditionURLContains, Value: "?tab=1"}
	verdict, err := (Verifier{}).Verify(t.Context(), post, first, nil)
	if err != nil || !verdict.Pass || strings.Contains(first.URL, "?") {
		t.Fatal(verdict, err, first.URL)
	}
	secret := ReadSnapshot(strings.Replace(page, "tab=1", "token=abc", 1))
	post.Value = "token=abc"
	verdict, err = (Verifier{}).Verify(t.Context(), post, secret, nil)
	if err != nil || verdict.Pass {
		t.Fatal(verdict, err)
	}
	if first.Text != second.Text || fingerprint(first) == fingerprint(second) {
		t.Fatal("approval must include content past the model's preview")
	}
	labels := targetLabels("- textbox \"Name\" [ref=e2]: private\n- button \"Secret\" [ref=e3]", json.RawMessage(`{"fields":[{"target":"e2"}]}`))
	if len(labels) != 1 || labels[0] != `e2 · textbox "Name"` {
		t.Fatal(labels)
	}
	for _, url := range []string{"https://portal.example.org/?token=x", "https://portal.example.org/#/route?access_token=x", "https://user:pwd@portal.example.org/"} {
		if _, ok := configuredPage(url); ok {
			t.Fatal("accepted sensitive URL")
		}
	}
}

func TestBrowserPartialUsageMySQL(t *testing.T) {
	s := mysqlFixture(t)
	ctx := t.Context()
	deadline := time.Now().Add(time.Minute)
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), DeadlineAt: &deadline, Goal: "fixture"}
	switchAgents(t, s, task.TenantID, true)
	if err := s.Create(ctx, &task); err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := s.Claim(ctx, task.TenantID, task.ID, time.Now(), leasePeriod)
	if err != nil || !ok {
		t.Fatal(err)
	}
	usage := agents.Usage{HasUsage: true, InputTokens: 10}
	m := budgetModel{modelFunc(func(context.Context, ModelRequest) (ModelResult, error) {
		return ModelResult{Usage: usage}, nil
	}), s, &claimed}
	req := ModelRequest{Input: "report", MaxOutputTokens: 100}
	if _, err := m.Complete(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, task.TenantID, task.ID)
	if err != nil || got.Tokens != 110 {
		t.Fatal(got.Tokens, err)
	}
	usage.InputTokens, usage.OutputTokens = 0, 5
	if _, err := m.Complete(ctx, req); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(ctx, task.TenantID, task.ID)
	if err != nil || got.Tokens <= 115 {
		t.Fatal(got.Tokens, err)
	}
}
