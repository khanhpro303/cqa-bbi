package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/workers"
)

// The app image creates this directory for the runner's unprivileged user.
const embeddedRunnerData = "/var/lib/cqa-browser-mcp"

func startBrowserTasks(ctx context.Context, cfg *config.Config) (*handlers.BrowserTaskAPI, *workers.BrowserQueue, error) {
	// A separate runner service has its own Chromium. Without one, the app
	// image runs the runner itself and every browser opens at a vendor.
	endpoint, embedded := os.Getenv("BROWSER_TASK_RUNNER_URL"), os.Getenv("BROWSER_MCP_EMBEDDED_DIR")
	if endpoint == "" && embedded == "" {
		return nil, nil, nil
	}
	settings, err := browseragent.ParseSettings(os.Getenv("BROWSER_TASK_SETTINGS_JSON"))
	if err != nil {
		return nil, nil, err
	}
	if db.DB == nil || cfg.RedisURL == "" {
		return nil, nil, errors.New("browser tasks need MySQL and Redis")
	}
	artifacts := os.Getenv("BROWSER_TASK_ARTIFACTS_DIR")
	var client *playwright.Client
	if endpoint != "" {
		client, err = playwright.NewClient(endpoint, os.Getenv("BROWSER_MCP_RUNNER_TOKEN"))
	} else {
		client, err = playwright.NewEmbedded(ctx, embedded, embeddedRunnerData)
		artifacts = filepath.Join(embeddedRunnerData, "artifacts")
	}
	if err != nil {
		return nil, nil, err
	}
	store := browseragent.Store{DB: db.DB}
	policies := &browseragent.Policies{DB: db.DB, Defaults: settings}
	browsers := &browseragent.Browsers{
		Runner: client, Policies: policies,
		Logins: browseragent.Logins{DB: db.DB, EncryptionKey: cfg.EncryptionKey},
	}
	runner := browseragent.Runner{
		Store: store, Policy: policies.Current, ReleaseParked: browsers.Release, Sweep: browsers.Sweep,
		Resolve: func(ctx context.Context, task models.BrowserTask) (browseragent.Model, error) {
			current, err := policies.Current(ctx, task.TenantID)
			if err != nil {
				return nil, err
			}
			return current.ResolveModel(cfg)(ctx, task)
		},
		Open: func(ctx context.Context, l playwright.Lease) (browseragent.Browser, error) {
			task, err := store.Get(ctx, l.TenantID, l.TaskID)
			if err != nil {
				return nil, err
			}
			return browsers.Open(ctx, task, l)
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
	return &handlers.BrowserTaskAPI{Store: store, Policies: policies, Client: client, Browsers: browsers, Config: cfg, Enqueue: queue.Enqueue, Release: browsers.Release}, queue, nil
}
