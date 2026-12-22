package browseragent

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func mysqlFixture(t *testing.T) Store {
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
	if err := db.AutoMigrate(&models.BrowserTask{}, &models.BrowserTaskStep{}, &models.BrowserTaskLog{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	return Store{db}
}

func switchAgents(t *testing.T, s Store, tenantID string, on bool) {
	t.Helper()
	if err := agentswitch.Set(s.DB, tenantID, on); err != nil {
		t.Fatal(err)
	}
}

// AI Agents off keeps a queued task waiting, and puts one that was running
// back in the queue with its time limit paused.
func TestTaskWaitsWhileAgentsAreOffMySQL(t *testing.T) {
	s := mysqlFixture(t)
	ctx := t.Context()
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), AgentID: "fixture", Goal: "read"}
	if err := s.Create(ctx, &task); err != nil {
		t.Fatal(err)
	}
	claim := func() (models.BrowserTask, bool) {
		t.Helper()
		got, ok, err := s.Claim(ctx, task.TenantID, task.ID, time.Now(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return got, ok
	}
	if _, ok := claim(); ok {
		t.Fatal("claimed while the switch was never set")
	}
	switchAgents(t, s, task.TenantID, true)
	running, ok := claim()
	if !ok {
		t.Fatal("not claimed while on")
	}
	switchAgents(t, s, task.TenantID, false)
	if err := (Runner{Store: s}).hold(ctx, &running); err != nil {
		t.Fatal(err)
	}
	held, err := s.Get(ctx, task.TenantID, task.ID)
	if err != nil || held.Status != Queued || held.LeaseUntil != nil || held.CapacityAt == nil {
		t.Fatalf("held = %+v, %v", held, err)
	}
	logs, err := s.Logs(ctx, task.TenantID, task.ID, 0, 10)
	if err != nil || len(logs) == 0 || logs[len(logs)-1].Kind != "agents_off" {
		t.Fatalf("logs = %+v, %v", logs, err)
	}
	if _, ok := claim(); ok {
		t.Fatal("claimed while off")
	}
	switchAgents(t, s, task.TenantID, true)
	if _, ok := claim(); !ok {
		t.Fatal("not claimed after turning on again")
	}
}

func TestCheckpointResumesAfterLeaseExpiryMySQL(t *testing.T) {
	s := mysqlFixture(t)
	ctx := t.Context()
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), AgentID: "fixture", Goal: "read"}
	switchAgents(t, s, task.TenantID, true)
	if err := s.Create(ctx, &task); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first, claimed, err := s.Claim(ctx, task.TenantID, task.ID, now, time.Minute)
	if err != nil || !claimed {
		t.Fatalf("claim=%v, %v", claimed, err)
	}
	if _, claimed, err := s.Claim(ctx, task.TenantID, task.ID, now, time.Minute); err != nil || claimed {
		t.Fatalf("duplicate claim=%v, %v", claimed, err)
	}
	step := Step{"verify report", []string{"open report"}, Postcondition{Kind: "url_contains", Value: "/report"}}
	if err := s.SavePlan(ctx, &first, Plan{[]Step{step, step, step}}); err != nil {
		t.Fatal(err)
	}
	first, err = s.Get(ctx, task.TenantID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Checkpoint(ctx, &first, StepOutput{Snapshot: Snapshot{URL: "https://example.org/report"}}, Verdict{Pass: true, Source: "code"}, false); err != nil {
		t.Fatal(err)
	}
	second, claimed, err := s.Claim(ctx, task.TenantID, task.ID, now.Add(time.Minute*2), time.Minute)
	if err != nil || !claimed || second.Position != 2 || second.SnapshotURL == "" || second.Lease != first.Lease+1 {
		t.Fatalf("resume=%+v claimed=%v err=%v", second, claimed, err)
	}
	if err := s.Checkpoint(ctx, &first, StepOutput{}, Verdict{Pass: true}, false); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale checkpoint error %v", err)
	}
	rows, err := s.Steps(ctx, task.TenantID, task.ID)
	if err != nil || len(rows) != 3 || rows[0].Status != Succeeded || rows[1].Status != Queued {
		t.Fatalf("steps=%+v err=%v", rows, err)
	}
	logs, err := s.Logs(ctx, task.TenantID, task.ID, 0, 100)
	if err != nil || len(logs) != 3 || logs[2].Kind != "checkpoint" {
		t.Fatalf("logs=%+v err=%v", logs, err)
	}
	if _, err := s.Get(ctx, uuid.NewString(), task.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("cross tenant lookup=%v", err)
	}
}
