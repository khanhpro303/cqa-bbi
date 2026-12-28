package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

const browserFixtureURL = "https://example.org/report"

type browserFixture struct{ clicks atomic.Int32 }

func (*browserFixture) Close() error { return nil }
func (*browserFixture) ListTools(context.Context) ([]ai.ToolSpec, error) {
	return []ai.ToolSpec{{Name: "browser_snapshot"}, {Name: "browser_click"}}, nil
}
func (b *browserFixture) CallTool(_ context.Context, name string, _ json.RawMessage) (playwright.Result, error) {
	if name == "browser_click" {
		b.clicks.Add(1)
	}
	text := "- button \"Submit\" [ref=e1]"
	if b.clicks.Load() > 0 {
		text = "- heading: Submitted"
	}
	return playwright.Result{Text: "### Page\n- Page URL: " + browserFixtureURL + "\n### Snapshot\n" + text}, nil
}

func browserFixtureDecision(system string, b *browserFixture) string {
	if strings.Contains(system, "Plan a browser task") {
		step := browseragent.Step{Goal: "complete report", Checklist: []string{"check status"}, Postcondition: browseragent.Postcondition{Kind: "element_text", Value: "Submitted"}}
		raw, _ := json.Marshal(browseragent.Plan{Steps: []browseragent.Step{step, step, step}})
		return string(raw)
	}
	if b.clicks.Load() > 0 {
		return `{"done":true}`
	}
	return `{"tool":"browser_click","arguments":{"target":"e1","element":"Submit"}}`
}

type browserProviderFixture struct{ browser *browserFixture }

func (m browserProviderFixture) ChatWithTools(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	raw := browserFixtureDecision(req.System, m.browser)
	var action struct {
		Tool      string
		Arguments json.RawMessage
	}
	_ = json.Unmarshal([]byte(raw), &action)
	if action.Tool != "" {
		return ai.ToolChatResponse{ToolCalls: []ai.ToolCall{{Name: action.Tool, Arguments: action.Arguments}}}, nil
	}
	return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: raw, InputTokens: 50, OutputTokens: 50}}, nil
}

func TestBrowserTaskQueueAndApproval(t *testing.T) {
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
	t.Cleanup(func() { db.DB = previous; sql, _ := database.DB(); _ = sql.Close() })
	if err := database.AutoMigrate(&models.AIAgent{}, &models.BrowserTask{}, &models.BrowserTaskStep{}, &models.BrowserTaskLog{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	for _, runtime := range []string{"native", "langflow"} {
		t.Run(runtime, func(t *testing.T) {
			tenant, agentID := uuid.NewString(), uuid.NewString()
			if err := agentswitch.Set(database, tenant, true); err != nil {
				t.Fatal(err)
			}
			agent := models.AIAgent{ID: agentID, TenantID: tenant, Key: runtime, Name: runtime, Runtime: runtime, Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
			if err := database.Create(&agent).Error; err != nil {
				t.Fatal(err)
			}
			browser := &browserFixture{}
			model := browseragent.Model(browseragent.NativeModel{Caller: browserProviderFixture{browser}})
			if runtime == "langflow" {
				fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var payload struct {
						Input     string `json:"input_value"`
						SessionID string `json:"session_id"`
					}
					var envelope struct {
						System string
						Phase  string
					}
					if r.URL.Path != "/api/v1/run/browser-flow" || r.Header.Get("x-api-key") != "fixture-token" ||
						json.NewDecoder(r.Body).Decode(&payload) != nil || payload.SessionID != "" ||
						json.Unmarshal([]byte(payload.Input), &envelope) != nil || envelope.Phase == "" {
						t.Errorf("unexpected Langflow request")
						w.WriteHeader(400)
						return
					}
					reply := browserFixtureDecision(envelope.System, browser)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"input_tokens": 50, "output_tokens": 50,
						"outputs": []any{map[string]any{"outputs": []any{map[string]any{"text": reply}}}},
					})
				}))
				defer fixture.Close()
				client := engine.NewLangflowClient(&config.Config{})
				model = browseragent.LangflowModel{Call: func(ctx context.Context, in string) (engine.LangflowResult, error) {
					return client.RunBrowserDecision(ctx, fixture.URL, "fixture-token", "browser-flow", in)
				}}
			}
			settings := browseragent.Settings{
				Grants:        map[string]map[string]browseragent.Grant{tenant: {agentID: {Enabled: true, Runtime: runtime, Entries: []string{browserFixtureURL}, Tools: []string{"browser_click"}, FlowID: "browser-flow"}}},
				Sites:         map[string][]browseragent.Site{tenant: {{EntryURL: browserFixtureURL, Actions: map[string][]string{browserFixtureURL: {"browser_click"}}}}},
				LangflowFlows: map[string]map[string]string{tenant: {agentID: "browser-flow"}},
			}
			store := browseragent.Store{DB: database}
			runner := browseragent.Runner{Store: store, ActionPolicy: settings.AllowsAction,
				Open:    func(context.Context, playwright.Lease) (browseragent.Browser, error) { return browser, nil },
				Resolve: func(context.Context, models.BrowserTask) (browseragent.Model, error) { return model, nil },
			}
			newQueue := func() *workers.BrowserQueue {
				queue, err := workers.NewBrowserQueue(redisURL, runner)
				if err != nil {
					t.Fatal(err)
				}
				return queue
			}
			var queue *workers.BrowserQueue
			api := gin.New()
			g := api.Group("/tenants/:tenantId", func(c *gin.Context) {
				c.Set("tenant_id", c.Param("tenantId"))
				c.Set("tenant_role", c.GetHeader("X-Fixture-Role"))
				c.Set("user_id", "fixture-operator")
			})
			handlers.BrowserTaskAPI{Store: store, Settings: settings, Enqueue: func(ctx context.Context, tenant, id string) error {
				if queue == nil {
					return context.Canceled
				}
				return queue.Enqueue(ctx, tenant, id)
			}}.Register(g)
			request := func(method, path, body, role string) *httptest.ResponseRecorder {
				res := httptest.NewRecorder()
				req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Fixture-Role", role)
				api.ServeHTTP(res, req)
				return res
			}
			root := "/tenants/" + tenant + "/browser-tasks"
			input, _ := json.Marshal(map[string]string{"goal": "submit test fixture", "entry_url": browserFixtureURL, "agent_id": agentID})
			if res := request("POST", root, string(input), "member"); res.Code != http.StatusForbidden {
				t.Fatal(res.Code)
			}
			created := request("POST", root, string(input), "owner")
			var ref struct{ ID string }
			if created.Code != http.StatusAccepted || json.Unmarshal(created.Body.Bytes(), &ref) != nil || ref.ID == "" {
				t.Fatal(created.Code, created.Body)
			}
			waitStatus := func(want string) models.BrowserTask {
				t.Helper()
				until := time.Now().Add(20 * time.Second)
				for time.Now().Before(until) {
					task, err := store.Get(t.Context(), tenant, ref.ID)
					if err != nil {
						t.Fatal(err)
					}
					if task.Status == want {
						return task
					}
					if task.Status == browseragent.Failed || task.Status == browseragent.NeedsReview {
						t.Fatalf("task=%+v want %s", task, want)
					}
					time.Sleep(50 * time.Millisecond)
				}
				t.Fatalf("task did not reach %s", want)
				return models.BrowserTask{}
			}
			first := newQueue()
			if err := first.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if first != nil {
					first.Close()
				}
			}()
			wait := waitStatus(browseragent.WaitingForHuman)
			if browser.clicks.Load() != 0 {
				t.Fatal("browser changed before approval")
			}
			first.Close()
			first = nil
			if res := request("GET", "/tenants/"+uuid.NewString()+"/browser-tasks/"+ref.ID, "", "owner"); res.Code != 404 {
				t.Fatal(res.Code)
			}
			action, err := browseragent.PendingApproval(wait)
			if err != nil || action.ID == "" {
				t.Fatalf("missing approval: %v", err)
			}
			approved, _ := json.Marshal(map[string]string{"approval_id": action.ID, "decision": "approve"})
			if res := request("POST", root+"/"+ref.ID+"/approval", string(approved), "owner"); res.Code != 202 {
				t.Fatal(res.Code, res.Body)
			}
			queue = newQueue()
			if err := queue.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer queue.Close()
			waitStatus(browseragent.Succeeded)
			if browser.clicks.Load() != 1 {
				t.Fatalf("clicked %d times", browser.clicks.Load())
			}
			status := request("GET", root+"/"+ref.ID, "", "owner")
			logs := request("GET", root+"/"+ref.ID+"/logs", "", "owner")
			if status.Code != 200 || logs.Code != 200 || !strings.Contains(logs.Body.String(), "approved_action_completed") ||
				!strings.Contains(logs.Body.String(), "checkpoint") || strings.Contains(logs.Body.String(), "ref=e1") {
				t.Fatalf("status=%d logs=%d %s", status.Code, logs.Code, logs.Body)
			}
		})
	}
}
