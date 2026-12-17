package agentsession

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// finishedRun records a run with a tool call, then moves its last update
// back by age.
func finishedRun(t *testing.T, db *gorm.DB, flush func(), tenant string, meta Meta, age time.Duration) string {
	t.Helper()
	run := Start(tenant, "", meta)
	run.Event(Event{Kind: KindTool, Tool: "lookup_order", Status: StatusOK})
	run.Finish(Outcome{Answer: "Đơn đã giao"})
	flush()
	if age > 0 {
		if err := db.Model(&models.AgentSession{}).Where("id = ?", run.ID()).Update("updated_at", time.Now().Add(-age)).Error; err != nil {
			t.Fatal(err)
		}
	}
	return run.ID()
}

func countEvents(db *gorm.DB, id string) int64 {
	var n int64
	db.Model(&models.AgentSessionEvent{}).Where("session_id = ?", id).Count(&n)
	return n
}

// Two tiers per tenant: steps go first, the run stays (and keeps its place
// in the list) until the runs tier; a tenant's own policy wins.
func TestRecordedRetentionTwoTiersPerTenantMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	t.Setenv("AGENT_SESSION_RETENTION_DAYS", "1")
	t.Setenv("AGENT_SESSION_RUN_RETENTION_DAYS", "3")
	ctx := context.Background()
	day := 24 * time.Hour
	plain, own := uuid.NewString(), uuid.NewString()
	if err := SaveTenantPolicy(ctx, db, own, Policy{StepsDays: 5, RunsDays: 10}); err != nil {
		t.Fatal(err)
	}
	if p, custom, err := TenantPolicy(ctx, db, own); err != nil || !custom || p != (Policy{StepsDays: 5, RunsDays: 10}) {
		t.Fatalf("own policy = %+v %v %v", p, custom, err)
	}
	if p, custom, _ := TenantPolicy(ctx, db, plain); custom || p != (Policy{StepsDays: 1, RunsDays: 3}) {
		t.Fatalf("default policy = %+v %v", p, custom)
	}
	runs := map[string]string{
		"plain fresh":  finishedRun(t, db, flush, plain, Meta{Brief: "mới"}, 0),
		"plain 2 days": finishedRun(t, db, flush, plain, Meta{Brief: "2 ngày"}, 2*day),
		"plain 4 days": finishedRun(t, db, flush, plain, Meta{Brief: "4 ngày"}, 4*day),
		"own 2 days":   finishedRun(t, db, flush, own, Meta{Brief: "2 ngày"}, 2*day),
		"own 6 days":   finishedRun(t, db, flush, own, Meta{Brief: "6 ngày"}, 6*day),
		"own 11 days":  finishedRun(t, db, flush, own, Meta{Brief: "11 ngày"}, 11*day),
	}
	var before models.AgentSession
	db.Where("id = ?", runs["plain 2 days"]).Take(&before)
	old := time.Now().Add(-12 * day)
	orphan := uuid.NewString()[:32]
	attached := runs["plain fresh"]
	for _, id := range []string{attached, orphan} {
		if err := db.Create(&models.AgentSessionEvent{TenantID: plain, SessionID: id, Kind: KindTool, At: old}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&models.AgentSessionLink{TenantID: plain, SessionID: id, Kind: LinkCase, RefID: uuid.NewString(), CreatedAt: old}).Error; err != nil {
			t.Fatal(err)
		}
	}

	RegisterPruner(recordedPrunerName, Recorded{DB: db})
	t.Cleanup(func() { RegisterPruner(recordedPrunerName, nil) })
	if err := PruneNow(ctx, db); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]int64{attached: 1, orphan: 0} {
		var oldEvents, links int64
		if err := db.Model(&models.AgentSessionEvent{}).Where("session_id = ? AND at < ?", id, old.Add(time.Hour)).Count(&oldEvents).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&models.AgentSessionLink{}).Where("session_id = ?", id).Count(&links).Error; err != nil {
			t.Fatal(err)
		}
		if oldEvents != want || links != want {
			t.Fatalf("old children for %s: events %d, links %d, want %d", id, oldEvents, links, want)
		}
	}

	read := func(name string) (models.AgentSession, bool) {
		var row models.AgentSession
		err := db.Where("id = ?", runs[name]).Take(&row).Error
		return row, err == nil
	}
	for _, name := range []string{"plain 4 days", "own 11 days"} {
		if _, ok := read(name); ok || countEvents(db, runs[name]) != 0 {
			t.Fatalf("%s kept past its runs tier", name)
		}
	}
	for _, name := range []string{"plain 2 days", "own 6 days"} {
		row, ok := read(name)
		if !ok || row.StepsPrunedAt == nil || countEvents(db, runs[name]) != 0 || row.ToolCalls != 1 || row.Answer == "" {
			t.Fatalf("%s: run %v, steps pruned %v, events %d", name, ok, row.StepsPrunedAt, countEvents(db, runs[name]))
		}
	}
	if row, _ := read("plain 2 days"); !row.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("pruning steps moved the run: %v -> %v", before.UpdatedAt, row.UpdatedAt)
	}
	for _, name := range []string{"plain fresh", "own 2 days"} {
		if row, ok := read(name); !ok || row.StepsPrunedAt != nil || countEvents(db, runs[name]) == 0 {
			t.Fatalf("%s lost its steps", name)
		}
	}
	owner := Viewer{TenantID: plain, Can: func(string, string) bool { return true }}
	s, events, err := (Recorded{DB: db}).Get(ctx, owner, runs["plain 2 days"])
	if err != nil || !s.StepsPruned || len(events) != 0 || s.Answer == "" {
		t.Fatalf("pruned run reads %+v, %d events, %v", s, len(events), err)
	}

	// Back to the default: both tiers 0.
	if err := SaveTenantPolicy(ctx, db, own, Policy{}); err != nil {
		t.Fatal(err)
	}
	if _, custom, _ := TenantPolicy(ctx, db, own); custom {
		t.Fatal("policy kept after reset")
	}
}

// A run at work, or one of an agent the viewer may not manage, is never
// deleted; the rest go with their steps and links.
func TestRecordedDeleteKeepsRunsAtWorkMySQL(t *testing.T) {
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
	done := finishedRun(t, db, flush, tenant, Meta{AgentID: plain.ID, Brief: "xong"}, 0)
	salesDone := finishedRun(t, db, flush, tenant, Meta{AgentID: sales.ID, Brief: "bán"}, 0)
	running := Start(tenant, "", Meta{AgentID: plain.ID, Brief: "đang chạy"})
	stale := Start(tenant, "", Meta{AgentID: plain.ID, Brief: "bị ngắt"})
	flush()
	if err := db.Model(&models.AgentSession{}).Where("id = ?", stale.ID()).Update("updated_at", time.Now().Add(-staleAfter-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.AgentSessionLink{TenantID: tenant, SessionID: done, Kind: LinkCase, RefID: uuid.NewString(), CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}

	provider := Recorded{DB: db, Permission: "ai_agent_management", KindPermissions: map[string]string{"sales": "sales_agent_management"}}
	hub := Hub{Providers: []Provider{provider}}
	// Manages agents, reads sales runs, may not delete them.
	admin := Viewer{TenantID: tenant, Can: func(p, a string) bool { return p == "ai_agent_management" || a == "r" }}
	page, err := hub.List(ctx, admin, Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	deletable := map[string]bool{}
	for _, s := range page.Sessions {
		deletable[s.ID] = s.Deletable
	}
	want := map[string]bool{"run:" + done: true, "run:" + stale.ID(): true, "run:" + running.ID(): false, "run:" + salesDone: false}
	for id, ok := range want {
		if deletable[id] != ok {
			t.Fatalf("%s deletable = %v, want %v (%v)", id, deletable[id], ok, deletable)
		}
	}
	reader := Viewer{TenantID: tenant, Can: func(_, a string) bool { return a == "r" }}
	if gone, _ := hub.Delete(ctx, reader, []string{"run:" + done}); len(gone) != 0 {
		t.Fatalf("read-only viewer deleted %v", gone)
	}

	all := []string{"run:" + done, "run:" + salesDone, "run:" + running.ID(), "run:" + stale.ID()}
	gone, err := hub.Delete(ctx, admin, all)
	slices.Sort(gone)
	expect := []string{"run:" + done, "run:" + stale.ID()}
	slices.Sort(expect)
	if err != nil || !slices.Equal(gone, expect) {
		t.Fatalf("deleted %v, want %v (%v)", gone, expect, err)
	}
	var links int64
	db.Model(&models.AgentSessionLink{}).Where("session_id = ?", done).Count(&links)
	if countEvents(db, done) != 0 || links != 0 {
		t.Fatalf("steps or links left: %d events, %d links", countEvents(db, done), links)
	}

	// By filter, as the owner: the sales run goes, the run at work stays.
	owner := Viewer{TenantID: tenant, Can: func(string, string) bool { return true }}
	bound := &Cursor{At: time.Now().Add(time.Second)}
	if bulk, err := hub.DeleteMatching(ctx, owner, Query{Before: bound}, 100, true); err != nil || bulk.Count != 1 {
		t.Fatalf("dry run = %+v, %v", bulk, err)
	}
	if bulk, err := hub.DeleteMatching(ctx, owner, Query{Before: bound}, 100, false); err != nil || bulk.Count != 1 || bulk.Deleted[0] != "run:"+salesDone {
		t.Fatalf("delete matching = %+v, %v", bulk, err)
	}
	if _, _, err := provider.Get(ctx, owner, running.ID()); err != nil {
		t.Fatalf("run at work deleted: %v", err)
	}
}
