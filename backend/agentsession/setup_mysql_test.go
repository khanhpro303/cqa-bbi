package agentsession

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Runs with the same setup share one stored copy, a run keeps the setup it
// started with, and nothing about a setup can fail or hold up a run.
func TestRecordedRunsNameTheirSetupMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	w := active.Load()
	tenant, agentID, ctx := uuid.NewString(), uuid.NewString(), context.Background()
	body, fail := "bản 1", error(nil)
	var asked []SetupRef
	w.setupSource = func(_ context.Context, ref SetupRef) (string, error) {
		asked = append(asked, ref)
		return body, fail
	}
	keep := func() {
		flush()
		for {
			select {
			case job := <-w.setups:
				w.keepSetup(ctx, job)
			default:
				return
			}
		}
	}
	meta := Meta{AgentID: agentID, TeamID: "team-1", Tier: "public", AgentSavedAt: 1700000000123, Brief: "Hỏi tồn"}
	run := func(key string, meta Meta) (string, time.Time) {
		started := Start(tenant, key, meta)
		started.Finish(Outcome{Answer: "Còn hàng"})
		keep()
		var row models.AgentSession
		if err := db.First(&row, "id = ?", started.ID()).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != StatusSucceeded {
			t.Fatalf("run %s = %s", key, row.Status)
		}
		return row.SetupID, row.UpdatedAt
	}

	first, _ := run("a", meta)
	if first != SetupID(tenant, "bản 1") || len(asked) != 1 || asked[0] != (SetupRef{TenantID: tenant, AgentID: agentID, TeamID: "team-1", Tier: "public", SavedAt: 1700000000123}) {
		t.Fatalf("setup = %q, asked %+v", first, asked)
	}
	if second, _ := run("b", meta); second != first {
		t.Errorf("the same setup has two ids: %q %q", first, second)
	}
	body = "bản 2"
	if third, _ := run("c", meta); third == first || third != SetupID(tenant, "bản 2") {
		t.Errorf("a changed setup = %q", third)
	}
	if again, _ := run("a", meta); again != first {
		t.Errorf("a retried run changed its setup to %q", again)
	}
	var stored int64
	db.Model(&models.AgentSetup{}).Where("tenant_id = ?", tenant).Count(&stored)
	if stored != 2 {
		t.Errorf("%d setups stored", stored)
	}
	if SetupID("other", "bản 1") == first {
		t.Error("two tenants share a setup id")
	}
	if got, err := Setups(ctx, db, tenant, []string{first, "none"}); err != nil || len(got) != 1 || got[first] != "bản 1" {
		t.Errorf("setups = %v %v", got, err)
	}
	if got, err := Setups(ctx, db, uuid.NewString(), []string{first}); err != nil || len(got) != 0 {
		t.Errorf("another tenant read %v %v", got, err)
	}

	// Edited in between, a failing source, an unknown agent, a turn signed
	// without the label: the run is recorded without a setup.
	for name, err := range map[string]error{"changed": ErrSetupChanged, "failed": errors.New("down")} {
		if fail = err; true {
			if id, _ := run(name, meta); id != "" {
				t.Errorf("%s: setup %q", name, id)
			}
		}
	}
	fail, asked = nil, nil
	if id, _ := run("no agent", Meta{AgentSavedAt: 1}); id != "" {
		t.Errorf("no agent: setup %q", id)
	}
	if id, _ := run("no label", Meta{AgentID: agentID}); id != "" || len(asked) != 0 {
		t.Errorf("no label: setup %q, asked %v", id, asked)
	}
	// Described too late: what is read now may not be what the run had.
	late := Start(tenant, "late", meta)
	flush()
	job := <-w.setups
	job.at = time.Now().Add(-2 * setupMaxWait)
	w.keepSetup(ctx, job)
	if len(asked) != 0 {
		t.Errorf("run %s was described late", late.ID())
	}
	// A full queue drops the setup, never the run.
	w.setups = make(chan setupJob)
	full := Start(tenant, "full", meta)
	flush()
	var row models.AgentSession
	if err := db.First(&row, "id = ?", full.ID()).Error; err != nil || row.SetupID != "" {
		t.Errorf("run with a full queue = %+v %v", row, err)
	}
}

// Naming the setup leaves the run's place in the list alone, and a setup goes
// after the last run that can have it.
func TestRecordedSetupRetentionMySQL(t *testing.T) {
	db := mysqlDB(t)
	tenant := uuid.NewString()
	t.Setenv("AGENT_SESSION_RETENTION_DAYS", "1")
	t.Setenv("AGENT_SESSION_RUN_RETENTION_DAYS", "3")
	now := time.Now().UTC().Truncate(time.Millisecond)
	day := 24 * time.Hour
	row := models.AgentSession{ID: sessionID(tenant, "x"), TenantID: tenant, Status: StatusSucceeded, StartedAt: now.Add(-day), UpdatedAt: now.Add(-day)}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	save := func(id, body string, at time.Time) {
		if err := saveSetup(db, setupJob{sessionID: id, at: at, ref: SetupRef{TenantID: tenant}}, body); err != nil {
			t.Fatal(err)
		}
	}
	save(row.ID, "đang dùng", now.Add(-10*day))
	save(row.ID, "đang dùng", now.Add(-day))
	save("gone", "vừa qua hạn", now.Add(-3*day-time.Hour))
	save("gone", "cũ", now.Add(-5*day))
	var after models.AgentSession
	if err := db.First(&after, "id = ?", row.ID).Error; err != nil || after.SetupID != SetupID(tenant, "đang dùng") || !after.UpdatedAt.Equal(row.UpdatedAt) {
		t.Fatalf("run = %+v %v", after, err)
	}
	policies, err := LoadPolicies(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if err := (Recorded{DB: db}).Prune(context.Background(), policies, now); err != nil {
		t.Fatal(err)
	}
	var kept []string
	db.Model(&models.AgentSetup{}).Where("tenant_id = ?", tenant).Order("last_used_at DESC").Pluck("body", &kept)
	if policies.Loosest().RunsDays == 3 && (len(kept) != 2 || kept[0] != "đang dùng" || kept[1] != "vừa qua hạn") {
		t.Errorf("kept %q", kept)
	}
}
