package playwright

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const fakeRunner = `
import { createServer } from 'node:http'
const env = process.env
if (env.CQA_SECRET || env.BROWSER_MCP_REMOTE_ONLY !== '1') process.exit(3)
let parked = 0
createServer((request, response) => {
  if (request.headers.authorization !== 'Bearer ' + env.BROWSER_MCP_RUNNER_TOKEN) return response.writeHead(401).end()
  if (request.method === 'DELETE') { parked = 0; return response.writeHead(204).end() }
  if (request.url === '/park') parked = 1
  response.end(JSON.stringify({ active: 0, parked, capacity: 7 }))
}).listen(Number(env.BROWSER_MCP_RUNNER_PORT), '127.0.0.1')
`

func TestEmbeddedRunnerStartsOnDemandAndStopsWhenQuiet(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil || os.Getuid() == 0 {
		t.Skip("requires Node.js and an unprivileged user")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.mjs"), []byte(fakeRunner), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CQA_SECRET", "must-not-reach-the-runner")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client, err := NewEmbedded(ctx, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if status, err := client.Health(ctx); err != nil || !status.RemoteOnly || !client.idle() {
		t.Fatalf("health must not start the runner: %+v %v", status, err)
	}
	if err := client.Release(ctx, "tenant", "task", 1); err != nil || !client.idle() {
		t.Fatal("release must not start the runner", err)
	}
	for range 2 {
		if err := client.embedded.start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	first := client.embedded.cmd.Process.Pid
	if status, err := client.Health(ctx); err != nil || status.Capacity != 7 {
		t.Fatalf("%+v %v", status, err)
	}

	// The next start replaces a runner that died, on another port.
	if err := client.embedded.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-client.embedded.done
	if err := client.embedded.start(ctx); err != nil || client.embedded.cmd.Process.Pid == first {
		t.Fatal("runner was not restarted", err)
	}
	if _, err := client.Health(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	waitIdle(t, client)

	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	client.embedded.idleAfter = 300 * time.Millisecond
	if err := client.embedded.start(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := client.request(ctx, "GET", "/park", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	go client.embedded.watch(ctx, client)
	time.Sleep(600 * time.Millisecond)
	if client.idle() {
		t.Fatal("a waiting browser must keep the runner")
	}
	if err := client.Release(ctx, "tenant", "task", 1); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, client)
}

func waitIdle(t *testing.T, client *Client) {
	t.Helper()
	for range 100 {
		if client.idle() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("runner is still running")
}
