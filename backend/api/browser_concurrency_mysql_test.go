package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type concurrentBrowserFixture struct {
	clicks atomic.Int32
	closed atomic.Bool
}

func (b *concurrentBrowserFixture) Close() error {
	b.closed.Store(true)
	return nil
}

func (*concurrentBrowserFixture) ListTools(context.Context) ([]ai.ToolSpec, error) {
	return []ai.ToolSpec{
		{Name: "browser_snapshot", Parameters: map[string]any{"type": "object", "properties": map[string]any{}}},
		{Name: "browser_click", Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"target":  map[string]any{"type": "string"},
				"element": map[string]any{"type": "string"},
			},
			"required": []any{"target"},
		}},
	}, nil
}

func (b *concurrentBrowserFixture) CallTool(_ context.Context, name string, _ json.RawMessage) (playwright.Result, error) {
	if name == "browser_click" {
		b.clicks.Add(1)
	}
	text := "- button \"Submit\" [ref=e1]"
	if b.clicks.Load() > 0 {
		text = "- heading: Submitted"
	}
	return playwright.Result{Text: "### Page\n- Page URL: " + browserFixtureURL + "\n### Snapshot\n" + text}, nil
}

func concurrentBrowserDecision(system string, browser *concurrentBrowserFixture) string {
	if bytes.Contains([]byte(system), []byte("Plan a browser task")) {
		step := browseragent.Step{
			Goal: "submit report", Checklist: []string{"click submit"},
			Postcondition: browseragent.Postcondition{Kind: browseragent.PostconditionElementText, Value: "Submitted"},
		}
		plan, _ := json.Marshal(browseragent.Plan{Steps: []browseragent.Step{step, step, step}})
		return string(plan)
	}
	if browser.clicks.Load() > 0 {
		return `{"done":true}`
	}
	return `{"tool":"browser_click","arguments":{"target":"e1","element":"Submit"}}`
}

type concurrentNativeProvider struct{ browser *concurrentBrowserFixture }

func (p concurrentNativeProvider) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	reply := concurrentBrowserDecision(req.System, p.browser)
	var action struct {
		Tool      string
		Arguments json.RawMessage
	}
	_ = json.Unmarshal([]byte(reply), &action)
	if action.Tool != "" {
		return ai.ToolChatResponse{ToolCalls: []ai.ToolCall{{Name: action.Tool, Arguments: action.Arguments}}}, nil
	}
	return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: reply, InputTokens: 20, OutputTokens: 10}}, nil
}

func TestBrowserTasksConcurrentMixedRuntimesExactlyOnce(t *testing.T) {
	dsn, redisURL := os.Getenv("CQA_TEST_MYSQL_DSN"), os.Getenv("CQA_BROWSER_TEST_REDIS_URL")
	if dsn == "" || redisURL == "" {
		t.Skip("requires MySQL and isolated Redis fixtures")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previous
		sql, _ := database.DB()
		_ = sql.Close()
	})
	if err := database.AutoMigrate(&models.AIAgent{}, &models.BrowserTask{}, &models.BrowserTaskStep{}, &models.BrowserTaskLog{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}

	const taskCount = 8
	tenant := uuid.NewString()
	if err := agentswitch.Set(database, tenant, true); err != nil {
		t.Fatal(err)
	}
	agentIDs := make([]string, taskCount)
	grants := make(map[string]browseragent.Grant, taskCount)
	for i := range taskCount {
		runtime := "native"
		if i%2 == 1 {
			runtime = "langflow"
		}
		agentIDs[i] = uuid.NewString()
		agent := models.AIAgent{
			ID: agentIDs[i], TenantID: tenant, Key: runtime + "-" + uuid.NewString()[:8],
			Name: runtime, Runtime: runtime, Tools: "[]", KnowledgeTags: "[]", Options: "{}", IsActive: true,
		}
		if err := database.Create(&agent).Error; err != nil {
			t.Fatal(err)
		}
		grant := browseragent.Grant{
			Enabled: true, Runtime: runtime, Entries: []string{browserFixtureURL}, Tools: []string{"browser_click"},
		}
		if runtime == "langflow" {
			grant.FlowID = "browser-flow"
		}
		grants[agent.ID] = grant
	}
	settings := browseragent.Settings{
		Sites: map[string][]browseragent.Site{tenant: {{
			EntryURL: browserFixtureURL,
			Actions:  map[string][]string{browserFixtureURL: {"browser_click"}},
		}}},
		Grants: map[string]map[string]browseragent.Grant{tenant: grants},
	}

	type taskState struct {
		browser      *concurrentBrowserFixture
		capacityOnce atomic.Bool
	}
	states := sync.Map{}
	stateFor := func(taskID string) *taskState {
		state := &taskState{browser: &concurrentBrowserFixture{}}
		actual, _ := states.LoadOrStore(taskID, state)
		return actual.(*taskState)
	}
	var capacityResponses atomic.Int32
	store := browseragent.Store{DB: database}
	runner := browseragent.Runner{
		Store: store,
		Open: func(_ context.Context, lease playwright.Lease) (browseragent.Browser, error) {
			state := stateFor(lease.TaskID)
			if lease.TenantID == tenant && state.capacityOnce.CompareAndSwap(false, true) {
				capacityResponses.Add(1)
				return nil, playwright.ErrCapacity
			}
			state.browser.closed.Store(false)
			return state.browser, nil
		},
		Resolve: func(_ context.Context, task models.BrowserTask) (browseragent.Model, error) {
			state := stateFor(task.ID)
			if task.Runtime == "native" {
				return browseragent.NativeModel{Caller: concurrentNativeProvider{state.browser}}, nil
			}
			return browseragent.LangflowModel{Call: func(_ context.Context, input string) (engine.LangflowResult, error) {
				var envelope struct {
					System string `json:"system"`
				}
				if json.Unmarshal([]byte(input), &envelope) != nil || envelope.System == "" {
					return engine.LangflowResult{}, errors.New("invalid fixture envelope")
				}
				return engine.LangflowResult{
					Text:        concurrentBrowserDecision(envelope.System, state.browser),
					InputTokens: 20, OutputTokens: 10, HasUsage: true,
				}, nil
			}}, nil
		},
		ActionPolicy: settings.AllowsAction,
	}
	queue, err := workers.NewBrowserQueue(redisURL, runner)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()

	api := gin.New()
	group := api.Group("/tenants/:tenantId", func(c *gin.Context) {
		c.Set("tenant_id", c.Param("tenantId"))
		c.Set("tenant_role", "owner")
		c.Set("user_id", "fixture-operator")
	})
	handlers.BrowserTaskAPI{Store: store, Settings: settings, Enqueue: queue.Enqueue}.Register(group)
	request := func(method, path string, body []byte) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		api.ServeHTTP(res, req)
		return res
	}

	root := "/tenants/" + tenant + "/browser-tasks"
	taskIDs := make([]string, taskCount)
	for i, agentID := range agentIDs {
		body, _ := json.Marshal(map[string]string{
			"goal": "submit concurrent fixture", "entry_url": browserFixtureURL, "agent_id": agentID,
		})
		created := request(http.MethodPost, root, body)
		var ref struct{ ID string }
		if created.Code != http.StatusAccepted || json.Unmarshal(created.Body.Bytes(), &ref) != nil || ref.ID == "" {
			t.Fatalf("create %d = %d %s", i, created.Code, created.Body)
		}
		taskIDs[i] = ref.ID
		for range 3 {
			if err := queue.Enqueue(t.Context(), tenant, ref.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := queue.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	waitAll := func(want string, timeout time.Duration) []models.BrowserTask {
		t.Helper()
		until := time.Now().Add(timeout)
		for time.Now().Before(until) {
			all := true
			tasks := make([]models.BrowserTask, taskCount)
			for i, id := range taskIDs {
				task, err := store.Get(t.Context(), tenant, id)
				if err != nil {
					t.Fatal(err)
				}
				tasks[i] = task
				if task.Status == browseragent.Failed || task.Status == browseragent.NeedsReview {
					t.Fatalf("task %s stopped as %s (%s), want %s", id, task.Status, task.ErrorCode, want)
				}
				all = all && task.Status == want
			}
			if all {
				return tasks
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("tasks did not all reach %s", want)
		return nil
	}

	waiting := waitAll(browseragent.WaitingForHuman, 45*time.Second)
	if capacityResponses.Load() != taskCount {
		t.Fatalf("capacity responses = %d, want %d", capacityResponses.Load(), taskCount)
	}

	var approvals sync.WaitGroup
	errorsByTask := make(chan string, taskCount)
	for _, task := range waiting {
		approvals.Add(1)
		go func(task models.BrowserTask) {
			defer approvals.Done()
			action, err := browseragent.PendingApproval(task)
			if err != nil || action.ID == "" {
				errorsByTask <- task.ID + ": approval missing"
				return
			}
			body, _ := json.Marshal(map[string]string{"approval_id": action.ID, "decision": "approve"})
			res := request(http.MethodPost, root+"/"+task.ID+"/approval", body)
			if res.Code != http.StatusAccepted {
				errorsByTask <- task.ID + ": approval status " + strconv.Itoa(res.Code)
				return
			}
			for range 3 {
				if err := queue.Enqueue(t.Context(), tenant, task.ID); err != nil {
					errorsByTask <- task.ID + ": duplicate enqueue failed"
					return
				}
			}
		}(task)
	}
	approvals.Wait()
	close(errorsByTask)
	for message := range errorsByTask {
		t.Error(message)
	}
	if t.Failed() {
		return
	}

	waitAll(browseragent.Succeeded, 30*time.Second)
	for _, id := range taskIDs {
		state := stateFor(id)
		if got := state.browser.clicks.Load(); got != 1 {
			t.Errorf("task %s clicks = %d, want exactly 1", id, got)
		}
		var completed int64
		if err := database.Model(&models.BrowserTaskLog{}).
			Where("tenant_id = ? AND task_id = ? AND kind = ?", tenant, id, "approved_action_completed").
			Count(&completed).Error; err != nil {
			t.Fatal(err)
		}
		if completed != 1 {
			t.Errorf("task %s completion logs = %d, want exactly 1", id, completed)
		}
	}
}
