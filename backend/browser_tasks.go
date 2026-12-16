package main

import (
	"context"
	"errors"
	"os"

	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/workers"
)

func startBrowserTasks(ctx context.Context, cfg *config.Config) (*handlers.BrowserTaskAPI, *workers.BrowserQueue, error) {
	endpoint := os.Getenv("BROWSER_TASK_RUNNER_URL")
	if endpoint == "" {
		return nil, nil, nil
	}
	client, err := playwright.NewClient(endpoint, os.Getenv("BROWSER_MCP_RUNNER_TOKEN"))
	if err != nil {
		return nil, nil, err
	}
	settings, err := browseragent.ParseSettings(os.Getenv("BROWSER_TASK_SETTINGS_JSON"))
	if err != nil {
		return nil, nil, err
	}
	if db.DB == nil || cfg.RedisURL == "" {
		return nil, nil, errors.New("browser tasks need MySQL and Redis")
	}
	store := browseragent.Store{DB: db.DB}
	policies := &browseragent.Policies{DB: db.DB, Defaults: settings}
	artifacts := os.Getenv("BROWSER_TASK_ARTIFACTS_DIR")
	runner := browseragent.Runner{
		Store: store, Policy: policies.Current, ReleaseParked: client.Release,
		Resolve: func(ctx context.Context, task models.BrowserTask) (browseragent.Model, error) {
			current, err := policies.Current(ctx, task.TenantID)
			if err != nil {
				return nil, err
			}
			return current.ResolveModel(cfg)(ctx, task)
		},
		Open: func(ctx context.Context, l playwright.Lease) (browseragent.Browser, error) {
			return client.Open(ctx, l)
		},
		ArtifactRoot: func(t models.BrowserTask) string { return browseragent.ArtifactDirectory(artifacts, t) },
	}
	queue, err := workers.NewBrowserQueue(cfg.RedisURL, runner)
	if err != nil {
		return nil, nil, err
	}
	if err := queue.Start(ctx); err != nil {
		queue.Close()
		return nil, nil, err
	}
	return &handlers.BrowserTaskAPI{Store: store, Policies: policies, Client: client, Config: cfg, Enqueue: queue.Enqueue, Release: client.Release}, queue, nil
}
