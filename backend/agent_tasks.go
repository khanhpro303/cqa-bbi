package main

import (
	"context"
	"errors"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/workers"
)

// startAgentTasks wires the "Giao việc" page: the task tools (their mailer
// sends through the tenant's email route) and the queue that runs tasks.
// Without Redis the page still opens and tasks wait in the queue.
func startAgentTasks(ctx context.Context, cfg *config.Config) (*workers.AgentTaskQueue, error) {
	store := handlers.AgentTaskStore()
	box := agenttask.Toolbox{Store: store, Mailer: agenttask.RouteMailer{DB: db.DB}, Look: handlers.LookAtPicture(cfg), Drive: drivekb.New(cfg), Web: handlers.AssistantWeb{}, Proposer: handlers.AssistantProposals(cfg), Conversations: handlers.TaskConversations()}
	handlers.SetAgentTasks(box, nil)
	if db.DB == nil || cfg.RedisURL == "" {
		return nil, errors.New("agent tasks need MySQL and Redis")
	}
	queue, err := workers.NewAgentTaskQueue(cfg.RedisURL, agenttask.Runner{Store: store, Exec: handlers.AgentTaskExec(cfg)})
	if err != nil {
		return nil, err
	}
	if err := queue.Start(ctx); err != nil {
		queue.Close()
		return nil, err
	}
	go workers.RunAgentTaskNotices(ctx, cfg, store)
	handlers.SetAgentTasks(box, queue.Wake)
	go handlers.RunAssistantSchedules(ctx)
	go handlers.RunAppChatReports(ctx)
	return queue, nil
}
