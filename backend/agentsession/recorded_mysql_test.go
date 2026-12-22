package agentsession

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func mysqlDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN is required")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sql.Close() })
	if err := db.AutoMigrate(&models.Tenant{}, &models.AgentSession{}, &models.AgentSessionEvent{}, &models.AgentSessionLink{}, &models.AgentSetup{},
		&models.AIAgent{}, &models.Channel{}, &models.CRMGroup{}, &models.ZaloCustomer{}, &models.ZaloWhitelist{},
		&models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

var writerMu sync.Mutex

// testWriter records synchronously: flush applies what is queued.
func testWriter(t *testing.T, db *gorm.DB) (flush func(), signals *[]string) {
	t.Helper()
	writerMu.Lock()
	w := newWriter(db)
	var got []string
	w.publish = func(_ context.Context, tenantID, event string) { got = append(got, tenantID+":"+event) }
	w.inline = true
	active.Store(w)
	t.Cleanup(func() {
		active.Store(nil)
		writerMu.Unlock()
	})
	return func() {
		for {
			select {
			case o := <-w.queue:
				w.apply(o)
			default:
				w.flushSignals(true)
				return
			}
		}
	}, &got
}

func TestRecordedRunJoinsRuntimeAndToolServerMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, signals := testWriter(t, db)
	tenant := uuid.NewString()
	ctx := context.Background()
	agent := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "kho-" + tenant[:8], Name: "Trợ lý kho", Runtime: RuntimeNative, Provider: "anthropic", Model: "claude-sonnet-5-5", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	channel := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA Bán hàng", CredentialsEncrypted: []byte("x"), Metadata: "{}"}
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, Name: "Đại lý Miền Nam", ZaloGroupID: "zg-" + tenant[:8], ChannelID: channel.ID}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"}, &agent, &channel, &group, &models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: channel.ID, ZaloUserID: "staff-1", Name: "Chị Lan"}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	key := TokenKey("signed-token-" + tenant)
	run := Start(tenant, key, Meta{Runtime: RuntimeLangflow, AgentKey: agent.Key, Tier: "private", Brief: "Tồn kho mẫu A?\nchi tiết thêm",
		ChannelID: channel.ID, RequesterID: "staff-1", ZaloGroupID: group.ZaloGroupID})
	// The MCP server, in another request, knows more about the same turn.
	tools := Attach(tenant, key, Meta{CustomerCode: "KH01", Runtime: "ignored"})
	if tools.ID() != run.ID() {
		t.Fatalf("tool server joined %s, runtime %s", tools.ID(), run.ID())
	}
	tools.Event(Event{Kind: KindTool, Tool: "inventory_by_sku", Status: StatusOK, Duration: 120 * time.Millisecond,
		Input: []byte(`{"sku":"A-1","token":"secret"}`), Output: `{"data":[{"sku":"A-1","qty":3}]}`})
	tools.Event(Event{Kind: KindTool, Tool: "lookup_order", Status: StatusBlocked, Name: "forbidden_token"})
	run.Event(Event{Kind: KindThinking, Text: "Cần tra tồn theo SKU"})

	// Work recorded under the run links to it, whichever tool wrote it.
	work := models.CustomerCase{ID: uuid.NewString(), TenantID: tenant, ChannelID: channel.ID, CaseKind: "internal_work", Title: "Kiểm kho mẫu A", Status: "open", WorkRef: "W-1", Images: "[]"}
	if err := db.Create(&work).Error; err != nil {
		t.Fatal(err)
	}
	InstallLinks(db)
	runCtx := WithRun(ctx, tools)
	if err := db.WithContext(runCtx).Create(&models.CustomerCaseEvent{ID: uuid.NewString(), TenantID: tenant, CaseID: work.ID, Kind: "opened", Actor: "bot", Images: "[]"}).Error; err != nil {
		t.Fatal(err)
	}
	// Rows created outside a run link nothing.
	if err := db.WithContext(ctx).Create(&models.CustomerCaseEvent{ID: uuid.NewString(), TenantID: tenant, CaseID: uuid.NewString(), Kind: "note", Actor: "staff", Images: "[]"}).Error; err != nil {
		t.Fatal(err)
	}
	flush()

	provider := Recorded{DB: db}
	hub := Hub{Providers: []Provider{provider}, Enrich: Enricher(db)}
	viewer := Viewer{TenantID: tenant}
	page, err := hub.List(ctx, viewer, Query{State: StateActive})
	if err != nil || len(page.Sessions) != 1 {
		t.Fatalf("active = %+v, %v", page.Sessions, err)
	}
	s := page.Sessions[0]
	if s.ID != "run:"+run.ID() || s.Status != StatusRunning || s.Title != "Tồn kho mẫu A?" || s.Runtime != RuntimeLangflow ||
		s.ToolCalls != 2 || s.ToolErrors != 1 || s.CustomerCode != "KH01" {
		t.Fatalf("session = %+v", s)
	}
	if s.Agent.Name != "Trợ lý kho" || s.Agent.ID != agent.ID || s.Channel == nil || s.Channel.Name != "OA Bán hàng" ||
		s.Group == nil || s.Group.Name != "Đại lý Miền Nam" || s.Requester == nil || s.Requester.Name != "Chị Lan" || s.Requester.Kind != "staff" {
		t.Fatalf("labels = agent %+v channel %+v group %+v requester %+v", s.Agent, s.Channel, s.Group, s.Requester)
	}
	if len(s.Works) != 1 || s.Works[0].ID != work.ID || s.Works[0].Kind != "internal_work" || s.Works[0].Code != "W-1" {
		t.Fatalf("works = %+v", s.Works)
	}

	run.Finish(Outcome{Answer: "Còn 3 cái", Provider: "anthropic", Model: "claude-sonnet-5-5", InputTokens: 100, OutputTokens: 20})
	flush()
	detail, events, err := hub.Get(ctx, viewer, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != StatusSucceeded || detail.Answer != "Còn 3 cái" || detail.Brief != "Tồn kho mẫu A?\nchi tiết thêm" ||
		detail.Usage == nil || detail.Usage.InputTokens != 100 || detail.Agent.Model != "anthropic/claude-sonnet-5-5" || detail.EndedAt == nil {
		t.Fatalf("finished = %+v", detail)
	}
	var kinds []string
	for _, e := range events {
		kinds = append(kinds, e.Kind)
		if e.Tool == "inventory_by_sku" {
			raw, _ := e.Input.(interface{ MarshalJSON() ([]byte, error) })
			body, _ := raw.MarshalJSON()
			if strings.Contains(string(body), "secret") || e.DurationMS != 120 || !strings.Contains(e.Output, "qty") {
				t.Fatalf("tool event = %+v (%s)", e, body)
			}
		}
	}
	if got := strings.Join(kinds, ","); got != "request,tool,tool,thinking,answer" {
		t.Fatalf("events = %s", got)
	}
	if page, _ := hub.List(ctx, viewer, Query{State: StateDone, Text: "mẫu A"}); len(page.Sessions) != 1 {
		t.Fatalf("done search = %+v", page.Sessions)
	}
	if page, _ := hub.List(ctx, viewer, Query{State: StateActive}); len(page.Sessions) != 0 {
		t.Fatalf("finished run still active: %+v", page.Sessions)
	}
	if page, _ := hub.List(ctx, viewer, Query{AgentID: agent.ID}); len(page.Sessions) != 1 {
		t.Fatalf("agent filter = %+v", page.Sessions)
	}
	if page, _ := hub.List(ctx, Viewer{TenantID: uuid.NewString()}, Query{}); len(page.Sessions) != 0 {
		t.Fatal("another tenant sees the run")
	}
	if _, _, err := hub.Get(ctx, Viewer{TenantID: uuid.NewString()}, s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another tenant reads the run: %v", err)
	}
	if len(*signals) == 0 || (*signals)[0] != tenant+":"+EventSessionsUpdated {
		t.Fatalf("signals = %v", *signals)
	}

	// A retry of the same turn runs again; a failure ends it.
	Start(tenant, key, Meta{Brief: "retry"}).Finish(Outcome{Err: context.DeadlineExceeded})
	flush()
	detail, events, err = hub.Get(ctx, viewer, s.ID)
	if err != nil || detail.Status != StatusFailed || detail.Brief != "Tồn kho mẫu A?\nchi tiết thêm" || events[len(events)-1].Name != "timeout" {
		t.Fatalf("retry = %+v %v", detail, err)
	}
}

func TestStaleRunReadsInterruptedAndPrunesMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	tenant := uuid.NewString()
	ctx := context.Background()
	run := Start(tenant, "", Meta{Brief: "lost"})
	flush()
	old := time.Now().Add(-staleAfter - time.Minute)
	if err := db.Model(&models.AgentSession{}).Where("id = ?", run.ID()).Update("updated_at", old).Error; err != nil {
		t.Fatal(err)
	}
	provider := Recorded{DB: db}
	if rows, _ := provider.List(ctx, Viewer{TenantID: tenant}, Query{State: StateFailed, Limit: 5}); len(rows) != 1 || rows[0].Status != StatusInterrupted {
		t.Fatalf("stale = %+v", rows)
	}
	if rows, _ := provider.List(ctx, Viewer{TenantID: tenant}, Query{State: StateActive, Limit: 5}); len(rows) != 0 {
		t.Fatalf("stale run active: %+v", rows)
	}
	if err := (Recorded{DB: db}).Prune(ctx, Policies{Default: Policy{StepsDays: 1, RunsDays: 1}}, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rows, _ := provider.List(ctx, Viewer{TenantID: tenant}, Query{Limit: 5}); len(rows) != 0 {
		t.Fatalf("pruned = %+v", rows)
	}
	var events int64
	db.Model(&models.AgentSessionEvent{}).Where("session_id = ?", run.ID()).Count(&events)
	if events != 0 {
		t.Fatalf("events kept: %d", events)
	}
}

func TestRecordedNeedsItsPermissionMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	tenant := uuid.NewString()
	Start(tenant, "", Meta{Brief: "x"})
	flush()
	provider := Recorded{DB: db, Permission: "ai_agent_management"}
	deny := Viewer{TenantID: tenant, Can: func(string, string) bool { return false }}
	if rows, _ := provider.List(context.Background(), deny, Query{Limit: 5}); len(rows) != 0 || len(provider.Sources(context.Background(), deny)) != 0 {
		t.Fatal("recorded runs shown without the permission")
	}
	allow := Viewer{TenantID: tenant, Can: func(p, a string) bool { return p == "ai_agent_management" && a == "r" }}
	if rows, _ := provider.List(context.Background(), allow, Query{Limit: 5}); len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
}

// Runs of a sales agent need the sales grant too, as the agent pages do.
func TestRecordedHidesAgentKindsWithoutTheirGrantMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	tenant := uuid.NewString()
	ctx := context.Background()
	agent := func(key, kind string) models.AIAgent {
		return models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: key + "-" + tenant[:8], Kind: kind, Name: key, Runtime: RuntimeNative, Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	}
	plain, sales := agent("cskh", ""), agent("ban-hang", "sales")
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"}, &plain, &sales} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	runs := map[string]*Run{
		"plain":        Start(tenant, "", Meta{AgentID: plain.ID, Brief: "a"}),
		"sales":        Start(tenant, "", Meta{AgentID: sales.ID, Brief: "b"}),
		"sales by key": Start(tenant, "", Meta{AgentKey: sales.Key, Brief: "c"}),
		"no agent":     Start(tenant, "", Meta{Brief: "d"}),
		"deleted":      Start(tenant, "", Meta{AgentID: uuid.NewString(), Brief: "e"}),
	}
	flush()
	provider := Recorded{DB: db, Permission: "ai_agent_management", KindPermissions: map[string]string{"sales": "sales_agent_management"}}
	admin := Viewer{TenantID: tenant, Can: func(p, a string) bool { return p == "ai_agent_management" && a == "r" }}
	rows, err := provider.List(ctx, admin, Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.ID] = true
	}
	if len(rows) != 2 || !seen[runs["plain"].ID()] || !seen[runs["no agent"].ID()] {
		t.Fatalf("admin without the sales grant sees %+v", rows)
	}
	if _, _, err := provider.Get(ctx, admin, runs["sales"].ID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sales run read without the grant: %v", err)
	}
	owner := Viewer{TenantID: tenant, Can: func(string, string) bool { return true }}
	if rows, _ := provider.List(ctx, owner, Query{Limit: 10}); len(rows) != len(runs) {
		t.Fatalf("owner sees %d of %d runs", len(rows), len(runs))
	}
}

// Edges Codex found: a lone MCP call, a Langflow run known by key, a long
// answer, a run with no source.
func TestRecordedRunEdgesMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	tenant := uuid.NewString()
	ctx := context.Background()
	sales := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "ban-hang-" + tenant[:8], Kind: "sales", Name: "Bán hàng", Runtime: RuntimeLangflow, Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "T", Slug: "t-" + tenant, Settings: "{}"}, &sales} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	lone := Attach(tenant, "pt:lone", Meta{})
	lone.Event(Event{Kind: KindTool, Tool: "lookup_order", Status: StatusOK})
	long := strings.Repeat("đ", 3500)
	byKey := Start(tenant, "pt:flow", Meta{Runtime: RuntimeLangflow, AgentKey: sales.Key, Brief: "Báo giá lô hàng"})
	byKey.Finish(Outcome{Answer: long})
	flush()

	owner := Viewer{TenantID: tenant, Can: func(string, string) bool { return true }}
	provider := Recorded{DB: db, KindPermissions: map[string]string{"sales": "sales_agent_management"}}
	s, _, err := provider.Get(ctx, owner, lone.ID())
	if err != nil || s.Status != StatusSucceeded || s.Source != SourceChat || s.EndedAt == nil {
		t.Fatalf("lone call = %+v, %v", s, err)
	}
	if rows, _ := provider.List(ctx, owner, Query{Source: SourceChat, Limit: 10}); len(rows) != 2 {
		t.Fatalf("chat filter = %d rows", len(rows))
	}
	// A runtime that starts after its first tool call still runs.
	Start(tenant, "pt:lone", Meta{Brief: "Đơn DH1?"})
	flush()
	if s, _, _ := provider.Get(ctx, owner, lone.ID()); s.Status != StatusRunning || s.EndedAt != nil {
		t.Fatalf("started run = %+v", s)
	}

	s, events, err := provider.Get(ctx, owner, byKey.ID())
	if err != nil || s.Agent.ID != sales.ID {
		t.Fatalf("langflow run = %+v, %v", s, err)
	}
	if last := events[len(events)-1]; last.Kind != KindAnswer || len([]rune(last.Text)) != 3500 {
		t.Fatalf("answer event kept %d runes", len([]rune(last.Text)))
	}
	// The sales agent is deleted and its key reused by an ordinary agent:
	// its runs stay closed to a viewer without the sales grant.
	db.Delete(&sales)
	reuse := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: sales.Key, Name: "Thường", Runtime: RuntimeLangflow, Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	if err := db.Create(&reuse).Error; err != nil {
		t.Fatal(err)
	}
	admin := Viewer{TenantID: tenant, Can: func(p, _ string) bool { return p != "sales_agent_management" }}
	if _, _, err := provider.Get(ctx, admin, byKey.ID()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old sales run opened by a reused key: %v", err)
	}
}
