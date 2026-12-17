package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

func browserTaskAt(t *testing.T, database *gorm.DB, tenant, agent, status string, at time.Time, logs int) string {
	t.Helper()
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: agent, CreatedBy: "u", Runtime: "native",
		Goal: "Việc " + status, EntryURL: "https://crm.example.org", Status: status, CreatedAt: at, UpdatedAt: at}
	if err := database.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	for i := range logs {
		if err := database.Create(&models.BrowserTaskLog{TenantID: tenant, TaskID: task.ID, Revision: 1, Position: i + 1, Kind: "tool", Detail: "browser_snapshot", CreatedAt: at}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return task.ID
}

func browserLogs(t *testing.T, database *gorm.DB, task string) int64 {
	t.Helper()
	var n int64
	if err := database.Model(&models.BrowserTaskLog{}).Where("task_id = ?", task).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// Only ended tasks of agents the viewer may manage are deleted; retention
// drops old logs first and old tasks later, each tenant by its own policy.
func TestBrowserTasksDeleteAndPruneMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	tenant, other := uuid.NewString(), uuid.NewString()
	helper := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "noi-bo", Name: "Nội bộ", Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	seller := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "ban-hang", Name: "Bán hàng", Kind: "sales", Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"},
		&models.Tenant{ID: other, Name: "O", Slug: "t-" + other, Settings: "{}"}, &helper, &seller} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	done := browserTaskAt(t, database, tenant, helper.ID, browseragent.Succeeded, now, 2)
	working := browserTaskAt(t, database, tenant, helper.ID, browseragent.Running, now, 1)
	sold := browserTaskAt(t, database, tenant, seller.ID, browseragent.Failed, now, 1)

	store := browseragent.Store{DB: database}
	hub := NewAgentSessionsAPI(BrowserTaskAPI{Store: store}.SessionProvider()).Hub
	ctx := context.Background()
	manager := allowAll(tenant, models.PermAIAgentManagement+":r", models.PermAIAgentManagement+":w")
	page, err := hub.List(ctx, manager, agentsession.Query{Source: SourceBrowser})
	if err != nil {
		t.Fatal(err)
	}
	deletable := map[string]bool{}
	for _, s := range page.Sessions {
		deletable[s.ID] = s.Deletable
	}
	if len(deletable) != 2 || !deletable["browser:"+done] || deletable["browser:"+working] {
		t.Fatalf("deletable = %v", deletable)
	}
	ids := []string{"browser:" + done, "browser:" + working, "browser:" + sold}
	if got, err := hub.Delete(ctx, allowAll(tenant, models.PermAIAgentManagement+":r"), ids); err != nil || len(got) != 0 {
		t.Fatalf("read-only viewer deleted %v, %v", got, err)
	}
	got, err := hub.Delete(ctx, manager, ids)
	if err != nil || len(got) != 1 || got[0] != "browser:"+done {
		t.Fatalf("deleted %v, %v", got, err)
	}
	if browserLogs(t, database, done) != 0 || browserLogs(t, database, working) != 1 {
		t.Fatal("delete left the task's log or took another's")
	}
	if got, _ := hub.Delete(ctx, allowAll(tenant, models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), ids); len(got) != 1 || got[0] != "browser:"+sold {
		t.Fatalf("sales grant deleted %v", got)
	}

	old := now.Add(-100 * 24 * time.Hour)
	stale := browserTaskAt(t, database, tenant, helper.ID, browseragent.Succeeded, old, 1)
	stuck := browserTaskAt(t, database, tenant, helper.ID, browseragent.WaitingForHuman, old, 1)
	recent := browserTaskAt(t, database, tenant, helper.ID, browseragent.Reviewed, now.Add(-20*24*time.Hour), 3)
	kept := browserTaskAt(t, database, other, uuid.NewString(), browseragent.Failed, old, 1)
	if err := agentsession.SaveTenantPolicy(ctx, database, other, agentsession.Policy{StepsDays: 120, RunsDays: 365}); err != nil {
		t.Fatal(err)
	}
	policies, err := agentsession.LoadPolicies(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	policies.Default = agentsession.Policy{StepsDays: 14, RunsDays: 90}
	if err := store.Prune(ctx, policies, now); err != nil {
		t.Fatal(err)
	}
	var left []string
	database.Model(&models.BrowserTask{}).Where("id IN ?", []string{stale, stuck, recent, kept}).Pluck("id", &left)
	if len(left) != 3 || slices.Contains(left, stale) {
		t.Fatalf("tasks left = %v", left)
	}
	if browserLogs(t, database, recent) != 0 || browserLogs(t, database, stuck) != 1 || browserLogs(t, database, kept) != 1 {
		t.Fatal("retention dropped the wrong logs")
	}
	s, _, err := hub.Get(ctx, manager, "browser:"+recent)
	if err != nil || !s.StepsPruned || !s.Deletable {
		t.Fatalf("pruned task = %+v, %v", s, err)
	}
}

func agentSessionsRouter(api AgentSessionsAPI, tenant, permissions string) *gin.Engine {
	router := gin.New()
	group := router.Group("/t", func(c *gin.Context) {
		c.Set("tenant_id", tenant)
		c.Set("user_id", "u-1")
		c.Set("tenant_role", "admin")
		c.Set("tenant_permissions", permissions)
	})
	api.Register(group)
	return router
}

func sessionCall(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	return res
}

// The routes: deleting and setting retention take the edit grant; a run
// at work answers 409; delete-matching counts first and needs a bound.
func TestAgentSessionsDeleteRoutesMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	if err := database.AutoMigrate(&models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	tenant := uuid.NewString()
	agent := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "kho", Name: "Kho", Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"}, &agent} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	var ended []string
	for range 3 {
		ended = append(ended, "browser:"+browserTaskAt(t, database, tenant, agent.ID, browseragent.Succeeded, now.Add(-time.Hour), 1))
	}
	working := "browser:" + browserTaskAt(t, database, tenant, agent.ID, browseragent.Running, now.Add(-time.Hour), 1)
	api := NewAgentSessionsAPI(BrowserTaskAPI{Store: browseragent.Store{DB: database}}.SessionProvider())
	reader := agentSessionsRouter(api, tenant, `{"ai_agent_management":"r"}`)
	writer := agentSessionsRouter(api, tenant, `{"ai_agent_management":"rw"}`)
	retentionWriter := agentSessionsRouter(api, tenant, `{"ai_agent_management":"rw","sales_agent_management":"rw"}`)

	if res := sessionCall(reader, http.MethodDelete, "/t/agent-sessions/"+ended[0], ""); res.Code != http.StatusForbidden {
		t.Fatalf("read-only delete = %d", res.Code)
	}
	if res := sessionCall(writer, http.MethodDelete, "/t/agent-sessions/"+working, ""); res.Code != http.StatusConflict {
		t.Fatalf("delete at work = %d %s", res.Code, res.Body.String())
	}
	if res := sessionCall(writer, http.MethodDelete, "/t/agent-sessions/browser:"+uuid.NewString(), ""); res.Code != http.StatusNotFound {
		t.Fatalf("delete unknown = %d", res.Code)
	}
	if res := sessionCall(writer, http.MethodDelete, "/t/agent-sessions/"+ended[0], ""); res.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", res.Code, res.Body.String())
	}
	res := sessionCall(writer, http.MethodPost, "/t/agent-sessions/delete", `{"ids":["`+ended[1]+`","`+working+`"]}`)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"kept":1`) {
		t.Fatalf("delete ids = %d %s", res.Code, res.Body.String())
	}
	if res := sessionCall(writer, http.MethodPost, "/t/agent-sessions/delete-matching?source=browser", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("unbounded delete-matching = %d", res.Code)
	}
	bound := "/t/agent-sessions/delete-matching?source=browser&before=" + now.Format(time.RFC3339Nano)
	if res := sessionCall(writer, http.MethodPost, bound+"&dry_run=1", ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"count":1`) {
		t.Fatalf("dry run = %d %s", res.Code, res.Body.String())
	}
	if res := sessionCall(writer, http.MethodPost, bound, ""); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"count":1`) {
		t.Fatalf("delete-matching = %d %s", res.Code, res.Body.String())
	}
	var tasks int64
	database.Model(&models.BrowserTask{}).Where("tenant_id = ?", tenant).Count(&tasks)
	var logged int64
	database.Model(&models.ActivityLog{}).Where("tenant_id = ? AND action = ?", tenant, "agent_sessions.delete").Count(&logged)
	if tasks != 1 || logged != 3 {
		t.Fatalf("tasks left %d, delete logs %d", tasks, logged)
	}

	if res := sessionCall(reader, http.MethodPut, "/t/agent-sessions/retention", `{"steps_days":7,"runs_days":30}`); res.Code != http.StatusForbidden {
		t.Fatalf("read-only retention = %d", res.Code)
	}
	if res := sessionCall(writer, http.MethodPut, "/t/agent-sessions/retention", `{"steps_days":1,"runs_days":1}`); res.Code != http.StatusForbidden {
		t.Fatalf("retention without Sales write grant = %d", res.Code)
	}
	if res := sessionCall(retentionWriter, http.MethodPut, "/t/agent-sessions/retention", `{"steps_days":60,"runs_days":30}`); res.Code != http.StatusBadRequest {
		t.Fatalf("steps longer than runs = %d", res.Code)
	}
	if res := sessionCall(retentionWriter, http.MethodPut, "/t/agent-sessions/retention", `{"steps_days":7,"runs_days":30}`); res.Code != http.StatusOK {
		t.Fatalf("save retention = %d %s", res.Code, res.Body.String())
	}
	var view agentSessionRetention
	res = sessionCall(reader, http.MethodGet, "/t/agent-sessions/retention", "")
	if err := json.Unmarshal(res.Body.Bytes(), &view); err != nil || !view.Custom || view.Policy != (agentsession.Policy{StepsDays: 7, RunsDays: 30}) {
		t.Fatalf("retention = %s", res.Body.String())
	}
	sessionCall(retentionWriter, http.MethodPut, "/t/agent-sessions/retention", `{"steps_days":0,"runs_days":0}`)
	res = sessionCall(reader, http.MethodGet, "/t/agent-sessions/retention", "")
	if err := json.Unmarshal(res.Body.Bytes(), &view); err != nil || view.Custom || view.Policy != view.Default {
		t.Fatalf("reset retention = %s", res.Body.String())
	}
}
