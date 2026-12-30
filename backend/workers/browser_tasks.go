package workers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const browserQueueName = "browser_tasks"
const browserTaskType = "browser_task:run"

type browserTaskKey struct {
	TenantID string `json:"tenant_id"`
	ID       string `json:"id"`
}

type BrowserQueue struct {
	runner browseragent.Runner
	server *asynq.Server
	client *asynq.Client
}

func NewBrowserQueue(redisURL string, runner browseragent.Runner) (*BrowserQueue, error) {
	opt, err := asynq.ParseRedisURI(redisURL)
	if err != nil {
		return nil, errors.New("Browser Tasks require a valid Redis URL")
	}
	return &BrowserQueue{
		runner: runner, client: asynq.NewClient(opt),
		server: asynq.NewServer(opt, asynq.Config{Concurrency: 2, Queues: map[string]int{browserQueueName: 1}, ShutdownTimeout: 10 * time.Second}),
	}, nil
}

func (q *BrowserQueue) Enqueue(ctx context.Context, tenant, id string) error {
	body, err := json.Marshal(browserTaskKey{tenant, id})
	if err != nil {
		return err
	}
	_, err = q.client.EnqueueContext(ctx, asynq.NewTask(browserTaskType, body), asynq.Queue(browserQueueName),
		asynq.Timeout(11*time.Minute), asynq.MaxRetry(2), asynq.Unique(25*time.Second))
	if errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	return err
}

func (q *BrowserQueue) Start(ctx context.Context) error {
	mux := asynq.NewServeMux()
	mux.HandleFunc(browserTaskType, func(ctx context.Context, t *asynq.Task) error {
		var key browserTaskKey
		if json.Unmarshal(t.Payload(), &key) != nil || key.TenantID == "" || key.ID == "" {
			return asynq.SkipRetry
		}
		return q.runner.Run(ctx, key.TenantID, key.ID)
	})
	if err := q.server.Start(mux); err != nil {
		return err
	}
	go q.redrive(ctx)
	return nil
}

func (q *BrowserQueue) Close() {
	q.server.Shutdown()
	_ = q.client.Close()
}

func (q *BrowserQueue) redrive(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		if err := q.poll(ctx); err != nil && ctx.Err() == nil {
			log.Printf("[browser-tasks] task redrive unavailable: %T", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (q *BrowserQueue) poll(ctx context.Context) error {
	now := time.Now()
	if err := q.runner.Store.ExpireApprovals(ctx, now); err != nil {
		return err
	}
	if q.runner.Sweep != nil {
		if err := q.runner.Sweep(ctx); err != nil && ctx.Err() == nil {
			log.Printf("[browser-tasks] closing leftover browsers: %v", err)
		}
	}
	var tasks []models.BrowserTask
	err := q.runner.Store.DB.WithContext(ctx).Select("tenant_id", "id").
		Where("status = ? OR (status = ? AND lease_until <= ?)", browseragent.Queued, browseragent.Running, now).
		Where("tenant_id IN (?)", agentswitch.Tenants(q.runner.Store.DB)).
		Order("updated_at, id").Limit(100).Find(&tasks).Error
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if err := q.Enqueue(ctx, t.TenantID, t.ID); err != nil {
			return err
		}
	}
	return nil
}
