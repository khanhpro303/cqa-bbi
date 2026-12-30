package workers

import (
	"context"
	"log"

	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
)

type WorkerPool struct {
	server *asynq.Server
	mux    *asynq.ServeMux
	cfg    *config.Config
}

// personalZaloSessionTimeout handles TypePersonalZaloSessionTimeout; nil
// leaves those tasks unhandled.
func NewWorkerPool(cfg *config.Config, personalZaloSessionTimeout asynq.HandlerFunc, promotionLookup ...PromotionPromptLookup) *WorkerPool {
	return newWorkerPool(cfg, nil, nil, nil, personalZaloSessionTimeout, nil, promotionLookup...)
}

func NewWorkerPoolWithHandoverOrder(cfg *config.Config, handleHandoverOrder HandoverOrderAction,
	handleDongNghiep ZaloOAInboxAction, handleGroupWork ZaloOAGroupWorkAction, personalZaloSessionTimeout, personalZaloScopeWait asynq.HandlerFunc,
	promotionLookup ...PromotionPromptLookup) *WorkerPool {
	return newWorkerPool(cfg, handleHandoverOrder, handleDongNghiep, handleGroupWork, personalZaloSessionTimeout, personalZaloScopeWait, promotionLookup...)
}

func newWorkerPool(cfg *config.Config, handleHandoverOrder HandoverOrderAction,
	handleDongNghiep ZaloOAInboxAction, handleGroupWork ZaloOAGroupWorkAction, personalZaloSessionTimeout, personalZaloScopeWait asynq.HandlerFunc,
	promotionLookup ...PromotionPromptLookup) *WorkerPool {
	if cfg.RedisURL == "" {
		log.Println("[worker] REDIS_URL is not set, task processing will be disabled")
		return nil
	}

	opt, err := asynq.ParseRedisURI(cfg.RedisURL)
	if err != nil {
		log.Printf("[worker] failed to parse Redis URL: %v", err)
		return nil
	}

	srv := asynq.NewServer(
		opt,
		asynq.Config{
			// Tối đa 10 luồng xử lý đồng thời để bảo vệ Langflow API
			Concurrency: 10,
			Queues: map[string]int{
				"critical": 6,
				"default":  3,
				"low":      1,
			},
			ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
				log.Printf("[worker] task %q failed: %v", task.Type(), err)
			}),
		},
	)

	mux := asynq.NewServeMux()

	langflowClient := engine.NewLangflowClient(cfg)

	// Register handlers
	mux.HandleFunc(TypeZaloWebhook, handleZaloWebhookTask(
		cfg, langflowClient, handleHandoverOrder, handleDongNghiep, handleGroupWork, promotionLookup...))
	mux.HandleFunc(typeZaloTurnFlush, HandleZaloTurnFlushTask(cfg))
	mux.HandleFunc(typeZaloScopeWait, handleZaloScopeWait(cfg))
	mux.HandleFunc(TypeSessionTimeout, HandleSessionTimeoutTask(cfg))
	if personalZaloSessionTimeout != nil {
		mux.HandleFunc(TypePersonalZaloSessionTimeout, personalZaloSessionTimeout)
	}
	if personalZaloScopeWait != nil {
		mux.HandleFunc(TypePersonalZaloScopeWait, personalZaloScopeWait)
	}
	mux.HandleFunc(typeZaloOrderScreenshot, func(ctx context.Context, task *asynq.Task) error {
		return handleZaloOrderScreenshot(ctx, task, cfg.EncryptionKey)
	})

	return &WorkerPool{
		server: srv,
		mux:    mux,
		cfg:    cfg,
	}
}

func (wp *WorkerPool) Start() error {
	if wp == nil || wp.server == nil {
		return nil
	}
	log.Println("[worker] starting asynq server...")
	return wp.server.Start(wp.mux)
}

func (wp *WorkerPool) Stop() {
	if wp == nil || wp.server == nil {
		return
	}
	log.Println("[worker] stopping asynq server...")
	wp.server.Stop()
}
