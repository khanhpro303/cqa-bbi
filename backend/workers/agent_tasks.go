package workers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const agentTaskQueueName = "agent_tasks"
const personalTaskQueueName = "agent_tasks_personal"
const agentTaskType = "agent_task:run"

// Runs at once per queue. Work with personal assistants has its own workers:
// however much of it waits, the company's tasks keep theirs.
const (
	agentTaskConcurrency    = 3
	personalTaskConcurrency = 2
)

// agentTaskPoll is how often the queue looks for ready tasks (new
// sub-tasks, parents whose sub-tasks ended, answered questions, lapsed
// leases) and for questions nobody answered in time.
const agentTaskPoll = 5 * time.Second

type agentTaskKey struct {
	TenantID string `json:"tenant_id"`
	ID       string `json:"id"`
}

// AgentTaskQueue runs agent tasks (agenttask.Runner) on Redis, one run per
// job, so a restart or a second server never runs a task twice at once
// (the runner's claim holds a lease on the row).
type AgentTaskQueue struct {
	runner  agenttask.Runner
	servers []*asynq.Server
	client  *asynq.Client
}

func NewAgentTaskQueue(redisURL string, runner agenttask.Runner) (*AgentTaskQueue, error) {
	opt, err := asynq.ParseRedisURI(redisURL)
	if err != nil {
		return nil, errors.New("agent tasks require a valid Redis URL")
	}
	server := func(queue string, concurrency int) *asynq.Server {
		return asynq.NewServer(opt, asynq.Config{Concurrency: concurrency, Queues: map[string]int{queue: 1}, ShutdownTimeout: 10 * time.Second})
	}
	return &AgentTaskQueue{
		runner: runner, client: asynq.NewClient(opt),
		servers: []*asynq.Server{server(agentTaskQueueName, agentTaskConcurrency), server(personalTaskQueueName, personalTaskConcurrency)},
	}, nil
}

func (q *AgentTaskQueue) Enqueue(ctx context.Context, t models.AgentTask) error {
	body, err := json.Marshal(agentTaskKey{t.TenantID, t.ID})
	if err != nil {
		return err
	}
	queue := agentTaskQueueName
	if t.OwnerUserID != "" {
		queue = personalTaskQueueName
	}
	_, err = q.client.EnqueueContext(ctx, asynq.NewTask(agentTaskType, body), asynq.Queue(queue),
		asynq.Timeout(agenttask.DefaultRunTimeout+time.Minute), asynq.MaxRetry(2), asynq.Unique(20*time.Second))
	if errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	return err
}

// Wake runs the task soon instead of at the next poll.
func (q *AgentTaskQueue) Wake(t models.AgentTask) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := q.Enqueue(ctx, t); err != nil {
		log.Printf("[agent-tasks] wake unavailable: %T", err)
	}
}

func (q *AgentTaskQueue) Start(ctx context.Context) error {
	mux := asynq.NewServeMux()
	mux.HandleFunc(agentTaskType, func(ctx context.Context, t *asynq.Task) error {
		var key agentTaskKey
		if json.Unmarshal(t.Payload(), &key) != nil || key.TenantID == "" || key.ID == "" {
			return asynq.SkipRetry
		}
		return q.runner.Run(ctx, key.TenantID, key.ID)
	})
	for _, server := range q.servers {
		if err := server.Start(mux); err != nil {
			return err
		}
	}
	go q.redrive(ctx)
	return nil
}

func (q *AgentTaskQueue) Close() {
	var stopped sync.WaitGroup
	for _, server := range q.servers {
		stopped.Go(server.Shutdown)
	}
	stopped.Wait()
	_ = q.client.Close()
}

func (q *AgentTaskQueue) redrive(ctx context.Context) {
	ticker := time.NewTicker(agentTaskPoll)
	defer ticker.Stop()
	for {
		if err := q.poll(ctx); err != nil && ctx.Err() == nil {
			log.Printf("[agent-tasks] task redrive unavailable: %T", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (q *AgentTaskQueue) poll(ctx context.Context) error {
	now := time.Now()
	if err := q.runner.Store.ExpireWaits(ctx, now); err != nil {
		return err
	}
	for _, personal := range []bool{false, true} {
		tasks, err := q.runner.Store.Ready(ctx, now, personal, 100)
		if err != nil {
			return err
		}
		for _, t := range tasks {
			if err := q.Enqueue(ctx, t); err != nil {
				return err
			}
		}
	}
	return nil
}
