package agentsession

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Runs with the same setup share one stored copy, a run keeps the one it
// started with, and a setup that cannot be stored never costs the run.
func TestRecordedRunsNameTheirSetupMySQL(t *testing.T) {
	db := mysqlDB(t)
	flush, _ := testWriter(t, db)
	tenant, ctx := uuid.NewString(), context.Background()
	run := func(key, setup string) string {
		t.Helper()
		started := Start(tenant, key, Meta{AgentID: uuid.NewString(), Setup: setup, Brief: "Hỏi tồn"})
		started.Finish(Outcome{Answer: "Còn hàng"})
		flush()
		var row models.AgentSession
		if err := db.First(&row, "id = ?", started.ID()).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != StatusSucceeded {
			t.Fatalf("run %s = %s", key, row.Status)
		}
		return row.SetupID
	}

	first := run("a", "bản 1")
	if first != SetupID(tenant, "bản 1") || run("b", "bản 1") != first {
		t.Errorf("the same setup has two ids, first %q", first)
	}
	if got := run("c", "bản 2"); got != SetupID(tenant, "bản 2") || got == first {
		t.Errorf("a changed setup = %q", got)
	}
	if got := run("a", "bản 2"); got != first {
		t.Errorf("a retried run changed its setup to %q", got)
	}
	if got := run("none", ""); got != "" {
		t.Errorf("a run without a setup names %q", got)
	}
	if got := run("none", "bản 2"); got != "" {
		t.Errorf("the retry of a run without a setup claimed %q", got)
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

	if err := db.Callback().Create().Before("gorm:create").Register("test:no-setup", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*models.AgentSetup); ok {
			_ = tx.AddError(errors.New("down"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got := run("not stored", "bản 3"); got != "" {
		t.Errorf("a setup that was not stored is named %q", got)
	}
}

// A setup stays as long as a kept run names it, however old it is.
func TestRecordedSetupRetentionMySQL(t *testing.T) {
	db := mysqlDB(t)
	tenant, now := uuid.NewString(), time.Now().UTC().Truncate(time.Millisecond)
	for _, body := range []string{"đang dùng", "không còn phiên"} {
		if err := db.Create(&models.AgentSetup{ID: SetupID(tenant, body), TenantID: tenant, Body: body, CreatedAt: now.AddDate(-1, 0, 0)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&models.AgentSession{ID: sessionID(tenant, "x"), TenantID: tenant, SetupID: SetupID(tenant, "đang dùng"),
		Status: StatusSucceeded, StartedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	policies, err := LoadPolicies(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if err := (Recorded{DB: db}).Prune(context.Background(), policies, now); err != nil {
		t.Fatal(err)
	}
	var kept []string
	db.Model(&models.AgentSetup{}).Where("tenant_id = ?", tenant).Pluck("body", &kept)
	if len(kept) != 1 || kept[0] != "đang dùng" {
		t.Errorf("kept %q", kept)
	}
}

// A run of a deleted agent does not take the name of a new agent that reuses
// its key.
func TestRecordedRunKeepsItsDeletedAgentMySQL(t *testing.T) {
	db := mysqlDB(t)
	tenant, gone := uuid.NewString(), uuid.NewString()
	reused := models.AIAgent{ID: uuid.NewString(), TenantID: tenant, Key: "kho", Name: "Kho mới", Tools: "[]", KnowledgeTags: "[]", Options: "{}"}
	if err := db.Create(&reused).Error; err != nil {
		t.Fatal(err)
	}
	old := &Session{Agent: AgentRef{ID: gone, Key: "kho"}}
	unnamed := &Session{Agent: AgentRef{Key: "kho"}}
	nameAgents(db, tenant, []*Session{old, unnamed})
	if old.Agent.ID != gone || old.Agent.Name != "" {
		t.Errorf("run of the deleted agent = %+v", old.Agent)
	}
	if unnamed.Agent.ID != reused.ID {
		t.Errorf("run with a key only = %+v", unnamed.Agent)
	}
}
