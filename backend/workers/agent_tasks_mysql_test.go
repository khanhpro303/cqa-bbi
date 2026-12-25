package workers

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The owner may answer while the run that asked still says its last words. The
// next run waits for it, so that it neither ends the task nor loses the answer.
func TestPersonalRunWaitsForTheLastOneMySQL(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	testDB := chatMemoryScopeTestDB(t)
	if err := testDB.AutoMigrate(&models.AIAgent{}, &models.AIAgentRevision{}, &models.AgentTask{}, &models.AgentTaskEvent{}, &models.AgentTaskFile{}, &models.AgentTaskFileReading{}); err != nil {
		t.Fatal(err)
	}
	tenant, owner := pkg.NewUUID(), pkg.NewUUID()
	if err := testDB.Create(&models.Tenant{ID: tenant, Name: "assistants", Slug: "assistants-" + tenant[:8], Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		testDB.Where("id = ?", tenant).Delete(&models.Tenant{})
		for _, m := range []any{&models.AgentTask{}, &models.AgentTaskEvent{}, &models.AIAgent{}, &models.AppSetting{}} {
			testDB.Where("tenant_id = ?", tenant).Delete(m)
		}
	})
	assistant, err := agents.SavePersonalAgent(t.Context(), tenant, owner, agents.Agent{Name: "Kho", Provider: "openai", Model: "gpt-5-mini", SystemPrompt: "Bạn là Kho", IsActive: true}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := agents.SetEnabled(t.Context(), tenant, owner, true); err != nil {
		t.Fatal(err)
	}
	store := agenttask.Store{DB: testDB}
	task, err := store.CreateRoot(t.Context(), agenttask.NewTask{TenantID: tenant, AgentID: assistant.ID, OwnerUserID: owner, Goal: "Đếm kho"}, owner, agenttask.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}

	asked, closing, runs := make(chan struct{}), make(chan struct{}), 0
	q := &AgentTaskQueue{runner: agenttask.Runner{Store: store, Exec: func(ctx context.Context, turn agenttask.Turn) (agenttask.Outcome, error) {
		if runs++; runs > 1 {
			return agenttask.Outcome{Text: "Kho Quận 7: 40 cái"}, nil
		}
		if _, err := store.Ask(ctx, tenant, turn.Task.ID, "agent:x", agenttask.Question{Kind: agenttask.AskQuestion, Text: "Kho nào?"}, time.Hour); err != nil {
			t.Error(err)
		}
		close(asked)
		<-closing
		return agenttask.Outcome{Text: "Đã gửi câu hỏi."}, nil
	}}}
	run := func(ctx context.Context) {
		t.Helper()
		if err := q.runPersonal(ctx, tenant, task.ID); err != nil {
			t.Error(err)
		}
	}
	is := func(status, result string, runsMade int) {
		t.Helper()
		now, err := store.Get(t.Context(), tenant, task.ID)
		if err != nil || now.Status != status || now.Result != result || runs != runsMade {
			t.Fatalf("after %d runs: %s %q (%v), want %s %q after %d", runs, now.Status, now.Result, err, status, result, runsMade)
		}
	}

	// The server cancels the first run's job as it ends; the next still starts.
	jobCtx, cancelJob := context.WithCancel(t.Context())
	first := make(chan struct{})
	go func() { defer close(first); run(jobCtx) }()
	<-asked
	if _, err := store.Answer(t.Context(), tenant, task.ID, owner, func(agenttask.Store, models.AgentTask, agenttask.Question) (string, any, error) {
		return "Quận 7", nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	run(t.Context())
	is(agenttask.Queued, "", 1)
	cancelJob()
	close(closing)
	<-first
	is(agenttask.Queued, "", 1)
	run(t.Context())
	is(agenttask.Succeeded, "Kho Quận 7: 40 cái", 2)
	if n, err := client.Exists(t.Context(), "agent-task-run:"+task.ID).Result(); err != nil || n != 0 {
		t.Errorf("the run kept its lock: %d, %v", n, err)
	}
}
