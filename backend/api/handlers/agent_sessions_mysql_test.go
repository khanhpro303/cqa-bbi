package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func agentSessionsMySQL(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN is required")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.Tenant{}, &models.User{}, &models.AppSetting{}, &models.AIAgent{}, &models.Channel{},
		&models.CRMGroup{}, &models.ZaloCustomer{}, &models.ZaloWhitelist{}, &models.CustomerCase{}, &models.CustomerCaseEvent{},
		&models.AgentSession{}, &models.AgentSessionEvent{}, &models.AgentSessionLink{}, &models.AgentSetup{},
		&models.BrowserTask{}, &models.BrowserTaskStep{}, &models.BrowserTaskLog{}); err != nil {
		t.Fatal(err)
	}
	saved := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = saved
		pool, _ := database.DB()
		_ = pool.Close()
	})
	return database
}

func allowAll(tenant string, grants ...string) agentsession.Viewer {
	return agentsession.Viewer{TenantID: tenant, Can: func(permission, action string) bool {
		for _, grant := range grants {
			if grant == permission+":"+action {
				return true
			}
		}
		return false
	}}
}

// Every MCP tool call of a signed turn lands in that turn's session, with
// the labels the token carries, whichever runtime made it.
func TestERPMCPRecordsToolCallsInTheTurnSessionMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	t.Setenv("JWT_SECRET", stockFixtureSigningKey)
	t.Setenv("ENCRYPTION_KEY", stockFixtureSigningKey)
	t.Setenv("DB_PASSWORD", "fixture")
	tenant := uuid.NewString()
	agentToken := "agent-" + uuid.NewString()
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"},
		&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: "ai_agent_erp_token_private", ValuePlain: agentToken},
		&models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "kho", Name: "Trợ lý kho", Runtime: "langflow", Tools: "[]", KnowledgeTags: "[]", Options: "{}"},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	agentsession.Enable(ctx, database)

	toolContext, _ := gin.CreateTestContext(httptest.NewRecorder())
	request := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, nil)
	grant := &engine.GroupPermissionContext{TenantID: tenant, SePayLangflowTurnID: "fixture"}
	toolContext.Request = request
	if got := startMCPSessionCall(toolContext, tenant, "private", "langflow", grant, "lookup_order", nil, time.Now()); got != nil {
		t.Fatal("MCP recorded a tool call in a SePay Langflow turn")
	}
	grant.SePayLangflowTurnID = ""
	toolContext.Request = request.WithContext(agentsession.WithoutRecording(request.Context()))
	if got := startMCPSessionCall(toolContext, tenant, "private", "native", grant, "lookup_order", nil, time.Now()); got != nil {
		t.Fatal("MCP recorded a tool call in a suppressed Native turn")
	}

	permission, err := engine.SignPermissionToken(engine.GroupPermissionContext{
		TenantID: tenant, AgentType: "private", ZaloUserID: "staff-9", TurnID: "turn-1", CustomerCode: "KH9",
		AgentKey: "kho", AgentTools: []string{"inventory_by_sku"},
	}, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_order","arguments":{"order_code":"DH-1","api_key":"leak"}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, strings.NewReader(call))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Token", agentToken)
	req.Header.Set("X-Permission-Token", permission)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "tool_not_allowed") {
		t.Fatalf("mcp = %d %s", res.Code, res.Body.String())
	}

	hub := NewAgentSessionsAPI().Hub
	viewer := allowAll(tenant, models.PermAIAgentManagement+":r")
	var page agentsession.Page
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if page, err = hub.List(context.Background(), viewer, agentsession.Query{}); err == nil && len(page.Sessions) == 1 && page.Sessions[0].ToolCalls == 1 {
			break
		}
	}
	if len(page.Sessions) != 1 {
		t.Fatalf("sessions = %+v, %v", page.Sessions, err)
	}
	s := page.Sessions[0]
	if s.Source != agentsession.SourceChat || s.Agent.Key != "kho" || s.Agent.Name != "Trợ lý kho" || s.Requester == nil || s.Requester.ID != "staff-9" ||
		s.Requester.Kind != "staff" || s.CustomerCode != "KH9" || s.ToolErrors != 1 {
		t.Fatalf("session = %+v requester %+v", s, s.Requester)
	}
	_, events, err := hub.Get(context.Background(), viewer, s.ID)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %+v, %v", events, err)
	}
	e := events[0]
	raw, _ := json.Marshal(e.Input)
	if e.Kind != agentsession.KindTool || e.Tool != "lookup_order" || e.Status != agentsession.StatusBlocked || e.Name != "tool_not_allowed" ||
		!strings.Contains(string(raw), "DH-1") || strings.Contains(string(raw), "leak") {
		t.Fatalf("event = %+v input %s", e, raw)
	}
	if page, _ := hub.List(context.Background(), allowAll(tenant), agentsession.Query{}); len(page.Sessions) != 0 {
		t.Fatal("sessions shown without the agent management grant")
	}
}

// A browser task reads as a session: its plan as the checklist, its log as
// steps under each item, its approval as the viewer's actions.
func TestBrowserTasksReadAsAgentSessionsMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	tenant := uuid.NewString()
	user := models.User{ID: uuid.NewString(), Email: uuid.NewString() + "@example.org", PasswordHash: "x", Name: "Quản lý A", CreatedAt: time.Now()}
	helper := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "noi-bo", Name: "Trợ lý nội bộ", Runtime: "langflow", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	seller := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "ban-hang", Name: "Bán hàng", Kind: "sales", Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"}, &user, &helper, &seller} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := agentswitch.Set(database, tenant, true); err != nil {
		t.Fatal(err)
	}
	store := browseragent.Store{DB: database}
	ctx := context.Background()
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: helper.ID, CreatedBy: user.ID, Runtime: "langflow",
		Goal: "Duyệt phiếu trên CRM\nchi tiết", EntryURL: "https://crm.example.org/approvals"}
	if err := store.Create(ctx, &task); err != nil {
		t.Fatal(err)
	}
	claimed, ok, err := store.Claim(ctx, tenant, task.ID, time.Now(), time.Minute)
	if err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	step := browseragent.Step{Goal: "Mở danh sách phiếu", Checklist: []string{"mở trang"}, Postcondition: browseragent.Postcondition{Kind: "url_contains", Value: "/approvals"}}
	if err := store.SavePlan(ctx, &claimed, browseragent.Plan{Steps: []browseragent.Step{step,
		{Goal: "Bấm duyệt", Checklist: []string{"bấm"}, Postcondition: step.Postcondition},
		{Goal: "Kiểm tra trạng thái", Checklist: []string{"đọc"}, Postcondition: step.Postcondition}}}); err != nil {
		t.Fatal(err)
	}
	approval, _ := json.Marshal(browseragent.Approval{ID: uuid.NewString(), State: "pending", Tool: "browser_click", URL: task.EntryURL,
		Arguments: json.RawMessage(`{"target":"e1"}`), TargetLabels: []string{"button Duyệt"}})
	now := time.Now()
	if err := database.Model(&models.BrowserTask{}).Where("id = ?", task.ID).Updates(map[string]any{
		"status": browseragent.WaitingForHuman, "approval": approval, "approval_at": now, "lease_until": nil}).Error; err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"tool", "approval_requested"} {
		detail := "browser_snapshot"
		if kind == "approval_requested" {
			detail = "browser_click"
		}
		if err := database.Create(&models.BrowserTaskLog{TenantID: tenant, TaskID: task.ID, Revision: 1, Position: 1, Kind: kind, Detail: detail, CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	sales := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: seller.ID, CreatedBy: user.ID, Runtime: "native", Goal: "Bán", EntryURL: task.EntryURL}
	if err := store.Create(ctx, &sales); err != nil {
		t.Fatal(err)
	}

	hub := NewAgentSessionsAPI(BrowserTaskAPI{Store: store}.SessionProvider()).Hub
	manager := allowAll(tenant, models.PermAIAgentManagement+":r", models.PermAIAgentManagement+":w")
	page, err := hub.List(ctx, manager, agentsession.Query{Source: SourceBrowser})
	if err != nil || len(page.Sessions) != 1 {
		t.Fatalf("non-sales manager sees %+v, %v", page.Sessions, err)
	}
	s := page.Sessions[0]
	if s.ID != "browser:"+task.ID || s.Status != "waiting" || s.Title != "Duyệt phiếu trên CRM" || s.Agent.Name != "Trợ lý nội bộ" ||
		s.Requester == nil || s.Requester.Name != "Quản lý A" || s.ToolCalls != 0 || s.Target == nil || s.Target.URL != task.EntryURL {
		t.Fatalf("session = %+v", s)
	}
	// The AI's name stands in the list; words of the goal still find the task.
	for range 2 { // a task is named once
		if err := store.Name(ctx, tenant, task.ID, "Duyệt phiếu CRM"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Name(ctx, tenant, task.ID, "Tên khác"); err != nil {
		t.Fatal(err)
	}
	if page, err := hub.List(ctx, manager, agentsession.Query{Source: SourceBrowser, Text: "chi tiết"}); err != nil || len(page.Sessions) != 1 ||
		page.Sessions[0].Title != "Duyệt phiếu CRM" || !page.Sessions[0].UpdatedAt.Equal(s.UpdatedAt) {
		t.Fatalf("named task = %+v, %v", page.Sessions, err)
	}
	if !hasSource(page.Sources, SourceBrowser, true) {
		t.Fatalf("sources = %+v", page.Sources)
	}
	if _, _, err := hub.Get(ctx, manager, "browser:"+sales.ID); err != agentsession.ErrNotFound {
		t.Fatalf("sales task read without the sales grant: %v", err)
	}
	if page, _ := hub.List(ctx, manager, agentsession.Query{State: agentsession.StateAttention}); len(page.Sessions) != 1 {
		t.Fatalf("attention = %+v", page.Sessions)
	}

	detail, events, err := hub.Get(ctx, manager, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Plan) != 3 || !detail.Plan[0].Current || detail.Plan[0].Status != "in_progress" || detail.Plan[1].Title != "Bấm duyệt" {
		t.Fatalf("plan = %+v", detail.Plan)
	}
	if len(detail.Actions) != 2 || detail.Actions[0].Key != "approve" || detail.Actions[0].Path != "/browser-tasks/"+task.ID+"/approval" {
		t.Fatalf("actions = %+v", detail.Actions)
	}
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind+"/"+e.Step)
		if e.Kind == agentsession.KindApproval && (e.Output != "button Duyệt" || e.Text != task.EntryURL || e.Tool != "browser_click") {
			t.Fatalf("approval event = %+v", e)
		}
	}
	if got := strings.Join(kinds, " "); got != "request/ plan/ tool/r1p1 approval/r1p1" {
		t.Fatalf("events = %s", got)
	}

	reader := allowAll(tenant, models.PermAIAgentManagement+":r")
	detail, events, err = hub.Get(ctx, reader, s.ID)
	if err != nil || len(detail.Actions) != 0 {
		t.Fatalf("read-only viewer actions = %+v, %v", detail.Actions, err)
	}
	for _, e := range events {
		if e.Kind == agentsession.KindApproval && (e.Input != nil || e.Text != "") {
			t.Fatalf("read-only viewer sees approval arguments: %+v", e)
		}
	}
	all := allowAll(tenant, models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r")
	if page, _ := hub.List(ctx, all, agentsession.Query{Source: SourceBrowser}); len(page.Sessions) != 2 {
		t.Fatalf("sales grant sees %+v", page.Sessions)
	}
}

func hasSource(sources []agentsession.SourceInfo, key string, canCreate bool) bool {
	for _, s := range sources {
		if s.Key == key && s.CanCreate == canCreate {
			return true
		}
	}
	return false
}

// Runs of two providers updated in the same millisecond page without gaps.
// "All ties" is updated_at <= at, never an id sentinel: utf8mb4_unicode_ci
// (docker-compose) sorts "~" before digits and letters.
func TestAgentSessionsPageAcrossProvidersOnTiesMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	tenant := uuid.NewString()
	agent := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "kho", Name: "Kho", Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"}, &agent} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	want := map[string]bool{}
	for i := range 3 {
		task := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: agent.ID, CreatedBy: "u", Runtime: "native",
			Goal: "Việc " + strconv.Itoa(i), EntryURL: "https://crm.example.org", Status: "succeeded", CreatedAt: at, UpdatedAt: at}
		run := models.AgentSession{ID: strings.ReplaceAll(uuid.NewString(), "-", ""), TenantID: tenant, Source: "chat", AgentID: agent.ID,
			Status: "succeeded", Title: "Lượt " + strconv.Itoa(i), StartedAt: at, UpdatedAt: at}
		for _, row := range []any{&task, &run} {
			if err := database.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		want["browser:"+task.ID], want["run:"+run.ID] = true, true
	}
	hub := NewAgentSessionsAPI(BrowserTaskAPI{Store: browseragent.Store{DB: database}}.SessionProvider()).Hub
	viewer := allowAll(tenant, models.PermAIAgentManagement+":r")
	seen := map[string]bool{}
	q := agentsession.Query{Limit: 2}
	for range 10 {
		page, err := hub.List(context.Background(), viewer, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range page.Sessions {
			if seen[s.ID] {
				t.Fatalf("%s listed twice", s.ID)
			}
			seen[s.ID] = true
		}
		if page.Next == nil {
			break
		}
		q.Before = page.Next
	}
	if len(seen) != len(want) {
		t.Fatalf("paged %d of %d runs: %v", len(seen), len(want), seen)
	}
}

// A tool whose result names an artifact adds it to the turn's session,
// after the call that made it, so the page can open it.
func TestERPMCPRecordsArtifactsMySQL(t *testing.T) {
	database := agentSessionsMySQL(t)
	tenant := uuid.NewString()
	for _, row := range []any{
		&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"},
		&models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "ke-toan", Name: "Kế toán", Runtime: "native", Tools: "[]", KnowledgeTags: "[]", Options: "{}"},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	agentsession.Enable(ctx, database)

	grant := &engine.GroupPermissionContext{TenantID: tenant, AgentType: "private", TurnID: "turn-art", AgentKey: "ke-toan"}
	result := func(text string) gin.H { return gin.H{"content": []gin.H{{"type": "text", "text": text}}} }
	call := func(token, tool string, status string, res gin.H) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, nil)
		startMCPSessionCall(c, tenant, "private", token, grant, tool, nil, time.Now()).done(status, res)
	}
	artifact := `{"file_id":"f1","artifact":{"id":"f1","name":"Doi-soat.xlsx","content_type":"application/x","size":9,"href":"/agent-tasks/t1/files/f1"}}`
	// A guide the server adds after the tool's answer does not hide the artifact.
	withGuide := result(artifact)
	withGuide["content"] = append(withGuide["content"].([]gin.H), gin.H{"type": "text", "text": `<huong_dan_nghiep_vu topic="x">Đọc kỹ.</huong_dan_nghiep_vu>`})
	call("tok-art", agents.ToolCreateFile, "ok", withGuide)
	// A refused call, or one whose artifact points off the API, adds none.
	refused := result(`{"error":"file_refused","artifact":{"id":"f2","name":"x","href":"/a"}}`)
	refused["isError"] = true
	call("tok-art", agents.ToolCreateFile, "ok", refused)
	call("tok-art", agents.ToolCreateFile, "blocked", result(artifact))
	call("tok-art", "lookup_order", "ok", result(`{"artifact":{"id":"f3","name":"x","href":"https://evil.example/x"}}`))
	call("tok-art", "lookup_order", "ok", result(`{"artifact":{"id":"f4","name":"x","href":"/users"}}`))

	hub := NewAgentSessionsAPI().Hub
	viewer := allowAll(tenant, models.PermAIAgentManagement+":r")
	var events []agentsession.EventView
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		page, err := hub.List(context.Background(), viewer, agentsession.Query{})
		if err == nil && len(page.Sessions) == 1 && page.Sessions[0].ToolCalls == 5 {
			if _, events, err = hub.Get(context.Background(), viewer, page.Sessions[0].ID); err == nil && len(events) == 6 {
				break
			}
		}
	}
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, ",") != "tool,artifact,tool,tool,tool,tool" {
		t.Fatalf("kinds = %v", kinds)
	}
	a := events[1]
	raw, _ := json.Marshal(a.Input)
	if a.Tool != agents.ToolCreateFile || a.Name != "Doi-soat.xlsx" || !strings.Contains(string(raw), `"href":"/agent-tasks/t1/files/f1"`) {
		t.Fatalf("artifact = %+v input %s", a, raw)
	}
}

// What a personal assistant did is on the sessions page for its owner and the
// workspace owner only: other admins do not list, open or delete it. They keep
// the runs of the company's agents, on tasks too, but for work that read what
// they may not, as on the tasks' page.
func TestPersonalAssistantRunsOnSessionsPageMySQL(t *testing.T) {
	f := personalFixture(t)
	mine := f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Trợ lý", nil), http.StatusOK)["id"].(string)
	companyTask := func(root, read string) string {
		task := models.AgentTask{ID: uuid.NewString(), TenantID: f.tenant, ParentID: root, RootID: root, Title: "Việc công ty", Goal: "Việc công ty",
			Status: "succeeded", DataPermissions: read, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		if root == "" {
			task.RootID = task.ID
		}
		if err := db.DB.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	gone, plain, note, engines := uuid.NewString(), companyTask("", ""), companyTask("", agenttask.GivenFiles), companyTask("", models.PermAIEngines)
	start := time.Now().Add(-time.Hour)
	var rows []models.AgentSession
	save := func(source, agent, task, requester string) string {
		run := models.AgentSession{ID: strings.ReplaceAll(uuid.NewString(), "-", ""), TenantID: f.tenant, Source: source, AgentID: agent, Status: "succeeded",
			Title: "Phiên", TurnID: "agent-task:" + task + ":1", RequesterID: requester, StartedAt: start, UpdatedAt: start.Add(time.Duration(len(rows)) * time.Second)}
		rows = append(rows, run)
		return "run:" + run.ID
	}
	chat := save(agentsession.SourceChat, gone, "", "staff-9")
	company := save(agentsession.SourceTask, f.agentID, plain, "user-1")
	agentGone := save(agentsession.SourceTask, gone, plain, "user-1")
	readEngines := save(agentsession.SourceTask, f.agentID, engines, "user-1")
	closed := []string{
		save(agentsession.SourceTask, f.agentID, note, "user-1"),                  // a note not everyone may read
		save(agentsession.SourceTask, f.agentID, companyTask(note, ""), "user-1"), // a part of that work
		save(agentsession.SourceTask, f.agentID, gone, "user-1"),                  // nothing tells what it read
		save(agentsession.SourceTask, gone, gone, "user-1"),
	}
	var personal []string
	for range 40 { // more than a page of them, newest
		personal = append(personal, save(agentsession.SourceTask, mine, uuid.NewString(), "user-1"))
	}
	if err := db.DB.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.AgentSession{}) })

	hub := NewAgentSessionsAPI().Hub
	viewer := func(user, role string) agentsession.Viewer {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("tenant_id", f.tenant)
		c.Set("user_id", user)
		c.Set("tenant_role", role)
		c.Set("tenant_permissions", `{"ai_agent_management":"rw","sales_agent_management":"rw","personal_assistants":"rw"}`)
		return agentSessionViewer(c)
	}
	listed := func(v agentsession.Viewer, q agentsession.Query) (ids []string) {
		for {
			page, err := hub.List(t.Context(), v, q)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range page.Sessions {
				ids = append(ids, s.ID)
			}
			if page.Next == nil {
				return ids
			}
			q.Before = page.Next
		}
	}
	admin, owner, self := viewer("user-2", "admin"), viewer("user-9", "owner"), viewer("user-1", "admin")
	for _, limit := range []int{1, 2, 30} {
		if got := listed(admin, agentsession.Query{Limit: limit}); !slices.Equal(got, []string{agentGone, company, chat}) {
			t.Errorf("an admin lists %d at a time: %v", limit, got)
		}
	}
	granted := admin
	granted.Can = func(permission, action string) bool {
		return permission == models.PermAIEngines || admin.Can(permission, action)
	}
	if got := listed(granted, agentsession.Query{Limit: 30}); !slices.Equal(got, []string{readEngines, agentGone, company, chat}) {
		t.Errorf("an admin the owner let into AI Engines lists %v", got)
	}
	if got := listed(admin, agentsession.Query{Source: agentsession.SourceTask, AgentID: mine}); len(got) != 0 {
		t.Errorf("an admin lists the assistant's runs: %v", got)
	}
	for name, v := range map[string]agentsession.Viewer{"the workspace owner": owner, "the assistant's owner": self} {
		if got := listed(v, agentsession.Query{}); len(got) != len(rows) {
			t.Errorf("%s lists %d of %d", name, len(got), len(rows))
		}
		if _, _, err := hub.Get(t.Context(), v, personal[0]); err != nil {
			t.Errorf("%s opens it: %v", name, err)
		}
	}
	upper := "run:" + strings.ToUpper(strings.TrimPrefix(personal[0], "run:"))
	for _, id := range slices.Concat(closed, []string{readEngines, personal[0], upper, personal[0] + " "}) {
		if _, _, err := hub.Get(t.Context(), admin, id); !errors.Is(err, agentsession.ErrNotFound) {
			t.Errorf("an admin opens %s: %v", id, err)
		}
	}
	if _, _, err := hub.Get(t.Context(), admin, agentGone); err != nil {
		t.Errorf("an admin opens a run of the company's: %v", err)
	}

	// The chat that gave an assistant work stays, without the words it used.
	steps := []models.AgentSessionEvent{}
	for _, tool := range []string{agents.ToolMyAssistantWork, "lookup_order"} {
		steps = append(steps, models.AgentSessionEvent{TenantID: f.tenant, SessionID: strings.TrimPrefix(chat, "run:"), At: start, Kind: agentsession.KindTool, Tool: tool, Input: `{"goal":"Lương của Lan"}`})
	}
	if err := db.DB.Create(&steps).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.AgentSessionEvent{}) })
	for role, v := range map[string]agentsession.Viewer{"admin": admin, "owner": owner} {
		if _, events, err := hub.Get(t.Context(), v, chat); err != nil || len(events) != 2 || (events[0].Input == nil) != (role == "admin") || events[1].Input == nil {
			t.Errorf("the %s reads the chat's steps: %+v, %v", role, events, err)
		}
	}

	now := agentsession.Cursor{At: time.Now()}
	if bulk, err := hub.DeleteMatching(t.Context(), admin, agentsession.Query{Before: &now}, 100, true); err != nil || bulk.Count != 3 {
		t.Errorf("an admin would delete %+v, %v", bulk, err)
	}
	if deleted, err := hub.Delete(t.Context(), admin, slices.Concat(closed, []string{personal[0], upper, chat})); err != nil || !slices.Equal(deleted, []string{chat}) {
		t.Errorf("an admin deletes %v, %v", deleted, err)
	}
	if deleted, err := hub.Delete(t.Context(), owner, []string{personal[0]}); err != nil || len(deleted) != 1 {
		t.Errorf("the workspace owner deletes %v, %v", deleted, err)
	}
}
