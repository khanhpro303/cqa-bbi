package browseragent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestPageOriginRefusesPrivateAndSecretPages(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Portal.Example.org/a?b=1#c": "https://portal.example.org",
		"https://portal.example.org:443/":    "https://portal.example.org",
		"https://portal.example.org:8443/x":  "https://portal.example.org:8443",
	} {
		if got, ok := PageOrigin(raw); !ok || got != want {
			t.Fatalf("%s: %q %v", raw, got, ok)
		}
	}
	for _, raw := range []string{
		"http://portal.example.org/", "https://10.0.0.1/", "https://[::1]/", "https://localhost/",
		"https://printer.local/", "https://db.internal/", "https://user:pwd@portal.example.org/",
		"https://portal.example.org/?token=x", "javascript:alert(1)", "file:///etc/passwd",
	} {
		if _, ok := PageOrigin(raw); ok {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestTaskOriginsGrowOnlyWithApprovals(t *testing.T) {
	task := models.BrowserTask{EntryURL: "https://portal.example.org/start"}
	if got := TaskOrigins(task); !slices.Equal(got, []string{"https://portal.example.org"}) {
		t.Fatal(got)
	}
	if !taskAllowsPage(task, "https://portal.example.org/other?tab=2") || taskAllowsPage(task, "https://vendor.example.com/") {
		t.Fatal("pages of the entry website only")
	}
	if err := addTaskOrigin(&task, "https://vendor.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := addTaskOrigin(&task, "https://vendor.example.com"); err != nil || len(TaskOrigins(task)) != 2 {
		t.Fatal(TaskOrigins(task), err)
	}
	for i := 0; len(TaskOrigins(task)) < MaxTaskOrigins; i++ {
		if err := addTaskOrigin(&task, "https://site"+string(rune('a'+i))+".example.com"); err != nil {
			t.Fatal(err)
		}
	}
	if err := addTaskOrigin(&task, "https://one-more.example.com"); err == nil {
		t.Fatal("website limit")
	}
}

func TestOpenSitesPolicy(t *testing.T) {
	entry := "https://portal.example.org/start"
	agent := agents.Agent{ID: "a", Runtime: "native"}
	policy := Policy{Enabled: true, MaxTokens: 2000, MaxSeconds: 60, Grants: map[string]Grant{}}
	if err := policy.Validate(nil, true); err == nil {
		t.Fatal("a closed policy needs a configured site")
	}
	policy.OpenSites = true
	if err := policy.Validate(nil, false); err == nil || !strings.Contains(err.Error(), "runner") {
		t.Fatalf("an older runner can't open task websites: %v", err)
	}
	if err := policy.Validate(nil, true); err != nil {
		t.Fatal(err)
	}
	grant := Grant{Enabled: true, Runtime: "native", Tools: []string{"browser_click"}}
	if err := policy.ValidateGrant(agent, grant); err != nil {
		t.Fatal(err)
	}
	policy.Grants["a"] = grant
	s := policy.Settings("t")
	task := models.BrowserTask{TenantID: "t", AgentID: "a", Runtime: "native", EntryURL: entry}
	if !s.AllowsTask(task) || s.AllowsTask(models.BrowserTask{TenantID: "t", AgentID: "a", Runtime: "native", EntryURL: "https://10.0.0.1/"}) {
		t.Fatal("open entry")
	}
	if !s.AllowsAction(task, entry, "browser_click") || s.AllowsAction(task, entry, "browser_type") ||
		s.AllowsAction(task, "https://vendor.example.com/", "browser_click") {
		t.Fatal("open actions follow the agent's tools on approved websites")
	}
	tools := s.FilterTools(task, []ai.ToolSpec{{Name: "browser_snapshot"}, {Name: "browser_navigate"}, {Name: "browser_click"}, {Name: "browser_type"}})
	if len(tools) != 3 || tools[2].Name != "browser_click" {
		t.Fatal(tools)
	}
	policy.OpenSites = false
	if err := policy.ValidateGrant(agent, Grant{Enabled: true, Runtime: "native"}); err == nil {
		t.Fatal("a closed policy needs entries")
	}
	if s := policy.Settings("t"); s.AllowsTask(task) || s.AllowsAction(task, entry, "browser_click") {
		t.Fatal("closing the policy revokes open tasks")
	}
	grant.Entries = []string{entry}
	policy.Grants["a"] = grant
	policy.Sites = []Site{{EntryURL: entry}}
	closed := policy.Settings("t")
	if !closed.AllowsTask(task) {
		t.Fatal("the configured entry remains available")
	}
	task.Origins = []byte(`["https://vendor.example.com"]`)
	if closed.AllowsTask(task) {
		t.Fatal("closing the policy must revoke additional websites even for a configured entry")
	}
}

func TestNavigationStaysOnApprovedWebsites(t *testing.T) {
	task := models.BrowserTask{EntryURL: "https://portal.example.org/start"}
	var opened []string
	browser := fixtureBrowser{invoke: func(name string, args json.RawMessage) (playwright.Result, error) {
		opened = append(opened, string(args))
		return playwright.Result{}, nil
	}}
	r := Runner{}
	nav := func(u string) error {
		_, err := r.dispatch(t.Context(), &task, browser, Snapshot{}, "browser_navigate", json.RawMessage(`{"url":"`+u+`"}`))
		return err
	}
	if err := nav("https://vendor.example.com/"); err == nil || len(opened) != 0 {
		t.Fatal("a closed policy refuses other websites")
	}
	if err := nav("https://portal.example.org/?token=secret"); err == nil {
		t.Fatal("token in address")
	}
	r.AskOrigins = true
	if err := nav("https://10.0.0.1/"); err == nil || len(opened) != 0 {
		t.Fatal("private address")
	}
}

func TestNewWebsiteWaitsForApprovalMySQL(t *testing.T) {
	s := mysqlFixture(t)
	ctx := t.Context()
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), Goal: "read vendor orders", EntryURL: "https://portal.example.org/start"}
	switchAgents(t, s, task.TenantID, true)
	if err := s.Create(ctx, &task); err != nil {
		t.Fatal(err)
	}
	vendor := "https://vendor.example.com/orders"
	page := "about:blank"
	var opened []string
	browser := fixtureBrowser{tools: []ai.ToolSpec{{Name: "browser_snapshot"}, {Name: "browser_navigate"}}, invoke: func(name string, args json.RawMessage) (playwright.Result, error) {
		if name == "browser_navigate" {
			var in struct{ URL string }
			_ = json.Unmarshal(args, &in)
			page = in.URL
			opened = append(opened, in.URL)
		}
		return playwright.Result{Text: "### Page\n- Page URL: " + page + "\n### Snapshot\n- heading: Orders"}, nil
	}}
	var leases [][]string
	r := Runner{Store: s, AskOrigins: true,
		Open: func(_ context.Context, l playwright.Lease) (Browser, error) {
			leases = append(leases, l.Origins)
			return browser, nil
		},
		Resolve: func(context.Context, models.BrowserTask) (Model, error) {
			return modelFunc(func(_ context.Context, m ModelRequest) (ModelResult, error) {
				if m.Phase == "planner" {
					step := Step{"open vendor orders", []string{"open orders"}, Postcondition{Kind: PostconditionURLContains, Value: "vendor.example.com"}}
					b, _ := json.Marshal(Plan{[]Step{step, step, step}})
					return ModelResult{Text: string(b)}, nil
				}
				switch page {
				case "about:blank":
					return ModelResult{Text: `{"tool":"browser_navigate","arguments":{"url":"https://portal.example.org/other"}}`}, nil
				case "https://portal.example.org/other":
					return ModelResult{Text: `{"tool":"browser_navigate","arguments":{"url":"` + vendor + `"}}`}, nil
				}
				return ModelResult{Text: `{"done":true}`}, nil
			}), nil
		},
	}
	if err := r.Run(ctx, task.TenantID, task.ID); err != nil {
		t.Fatal(err)
	}
	wait, err := s.Get(ctx, task.TenantID, task.ID)
	if err != nil || wait.Status != WaitingForHuman || !slices.Equal(opened, []string{"https://portal.example.org/other"}) {
		t.Fatalf("wait=%+v opened=%v err=%v", wait, opened, err)
	}
	action, err := PendingApproval(wait)
	if err != nil || action.Origin != "https://vendor.example.com" || action.URL != vendor || action.Tool != "browser_navigate" {
		t.Fatalf("approval=%+v err=%v", action, err)
	}
	if err := s.Decide(ctx, task.TenantID, task.ID, action.ID, "approver", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := r.Run(ctx, task.TenantID, task.ID); err != nil {
		t.Fatal(err)
	}
	done, err := s.Get(ctx, task.TenantID, task.ID)
	if err != nil || done.Status != Succeeded || page != vendor {
		t.Fatalf("done=%+v page=%s err=%v", done, page, err)
	}
	if len(leases) != 2 || !slices.Equal(leases[1], []string{"https://portal.example.org", "https://vendor.example.com"}) {
		t.Fatalf("the browser must restart with the approved website: %v", leases)
	}
}
