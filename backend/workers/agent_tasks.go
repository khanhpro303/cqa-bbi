package workers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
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

// personalRunLock outlasts a run (its job is cancelled a minute after
// DefaultRunTimeout). A server killed in a run leaves the task waiting that
// long, as the lease of a claimed task does.
const personalRunLock = agenttask.DefaultRunTimeout + 2*time.Minute

// AgentTaskQueue runs agent tasks (agenttask.Runner) on Redis, one run per
// job. The runner's claim holds a lease on the row, so a restart or a second
// server does not run a task twice at once; a run that has asked or waits has
// let go of the row though, while it says its last words (see runPersonal).
type AgentTaskQueue struct {
	runner            agenttask.Runner
	company, personal *asynq.Server
	client            *asynq.Client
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
		company: server(agentTaskQueueName, agentTaskConcurrency), personal: server(personalTaskQueueName, personalTaskConcurrency),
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
	for _, queue := range []struct {
		server *asynq.Server
		run    func(ctx context.Context, tenantID, id string) error
	}{{q.company, q.runner.Run}, {q.personal, q.runPersonal}} {
		mux := asynq.NewServeMux()
		mux.HandleFunc(agentTaskType, func(ctx context.Context, t *asynq.Task) error {
			var key agentTaskKey
			if json.Unmarshal(t.Payload(), &key) != nil || key.TenantID == "" || key.ID == "" {
				return asynq.SkipRetry
			}
			return queue.run(ctx, key.TenantID, key.ID)
		})
		if err := queue.server.Start(mux); err != nil {
			return err
		}
	}
	go q.redrive(ctx)
	return nil
}

// runPersonal runs a personal assistant's task once its last run is over. A
// run that asked its owner goes on for one more model call; an answer that
// comes before then would start the next run beside it, and the old one would
// end the task as if it were its own. Until then the task stays queued: the
// next poll offers it again.
func (q *AgentTaskQueue) runPersonal(ctx context.Context, tenantID, id string) error {
	unlock, ok := lockPersonalRun(ctx, id)
	if !ok {
		return nil
	}
	defer unlock()
	return q.runner.Run(ctx, tenantID, id)
}

func lockPersonalRun(ctx context.Context, id string) (unlock func(), ok bool) {
	key, token := "agent-task-run:"+id, uuid.NewString()
	// Also when ctx has ended by then, and when Redis took the lock but its
	// answer was lost.
	unlock = func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		engine.ReleaseSessionLock(ctx, key, token)
	}
	if db.RedisClient == nil {
		log.Printf("[agent-tasks] task %s waits: no Redis", id)
		return nil, false
	}
	ok, err := db.RedisClient.SetNX(ctx, key, token, personalRunLock).Result()
	if err != nil {
		log.Printf("[agent-tasks] task %s waits: %v", id, err)
		unlock()
		return nil, false
	}
	return unlock, ok
}

func (q *AgentTaskQueue) Close() {
	var stopped sync.WaitGroup
	stopped.Go(q.company.Shutdown)
	stopped.Go(q.personal.Shutdown)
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
