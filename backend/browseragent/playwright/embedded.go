package playwright

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	embeddedHost     = "http://browser-mcp-runner"
	embeddedSessions = 2
	embeddedParked   = 4
	embeddedStart    = 15 * time.Second
	embeddedStop     = 10 * time.Second
)

// embedded runs the browser runner as a child of CQA, for browsers that run
// somewhere else. The child starts with the first browser and stops when none
// has been open for a while, so an unused feature takes no memory.
type embedded struct {
	dir, data, token string
	idleAfter        time.Duration

	mu   sync.Mutex
	addr string
	cmd  *exec.Cmd
	done chan struct{} // closed when the child has exited
	used time.Time
}

// NewEmbedded returns a client that runs the runner in dir by itself. The
// runner keeps its files in data. It stops with ctx.
func NewEmbedded(ctx context.Context, dir, data string) (*Client, error) {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(data) {
		return nil, errors.New("browser runner needs absolute directories")
	}
	if _, err := os.Stat(filepath.Join(dir, "server.mjs")); err != nil {
		return nil, errors.New("browser runner is not installed")
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	child := &embedded{dir: dir, data: data, token: hex.EncodeToString(secret), idleAfter: 10 * time.Minute}
	client, err := NewClient(embeddedHost, child.token)
	if err != nil {
		return nil, err
	}
	// The child gets a new port on each start, so the client asks for it.
	client.http.Transport.(authTransport).next.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		child.mu.Lock()
		addr := child.addr
		child.mu.Unlock()
		if addr == "" {
			return nil, errors.New("browser runner is not running")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	client.embedded = child
	go child.watch(ctx, client)
	return client, nil
}

// RemoteOnly reports that this runner has no Chromium of its own.
func (c *Client) RemoteOnly() bool { return c.embedded != nil }

// Start makes sure that CQA's own runner runs. A separate runner always does.
func (c *Client) Start(ctx context.Context) error {
	if c.embedded == nil {
		return nil
	}
	return c.embedded.start(ctx)
}

// idle reports that CQA's own runner is not running, so it holds no browser.
func (c *Client) idle() bool {
	if c.embedded == nil {
		return false
	}
	c.embedded.mu.Lock()
	defer c.embedded.mu.Unlock()
	return !c.embedded.alive()
}

func (e *embedded) health() Health {
	return Health{Capacity: embeddedSessions, ParkedCapacity: embeddedParked, TaskOrigins: true, RemoteBrowsers: true, RemoteAuth: true, RemoteOnly: true}
}

func (e *embedded) alive() bool {
	if e.cmd == nil {
		return false
	}
	select {
	case <-e.done:
		return false
	default:
		return true
	}
}

func (e *embedded) start(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.used = time.Now()
	if e.alive() {
		return nil
	}
	e.addr = ""
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	addr := probe.Addr().(*net.TCPAddr)
	_ = probe.Close()

	command := []string{"node", filepath.Join(e.dir, "server.mjs")}
	if os.Getuid() == 0 {
		// The app container runs as root. Pages come from other websites, so
		// the process that reads them gets the image's unprivileged user.
		command = append([]string{"setpriv", "--reuid=node", "--regid=node", "--init-groups"}, command...)
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = e.dir
	// Only what the runner reads: none of CQA's own credentials.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"BROWSER_MCP_REMOTE_ONLY=1",
		"BROWSER_MCP_RUNNER_TOKEN=" + e.token,
		"BROWSER_MCP_RUNNER_PORT=" + strconv.Itoa(addr.Port),
		"BROWSER_MCP_DATA_DIR=" + e.data,
		"BROWSER_MCP_MAX_SESSIONS=" + strconv.Itoa(embeddedSessions),
		"BROWSER_MCP_MAX_PARKED_SESSIONS=" + strconv.Itoa(embeddedParked),
		"BROWSER_MCP_RETENTION_HOURS=72",
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start browser runner: %w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	e.cmd, e.done = cmd, done
	if err := e.waitReady(ctx, addr.String()); err != nil {
		e.stop()
		return err
	}
	e.addr = addr.String()
	return nil
}

func (e *embedded) waitReady(ctx context.Context, addr string) error {
	ctx, cancel := context.WithTimeout(ctx, embeddedStart)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/health", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+e.token)
		if res, err := http.DefaultClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 65536))
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-e.done:
			return errors.New("browser runner stopped during startup")
		case <-ctx.Done():
			return errors.New("browser runner did not start in time")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// stop ends the child. The caller holds the lock.
func (e *embedded) stop() {
	if !e.alive() {
		return
	}
	_ = e.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-e.done:
	case <-time.After(embeddedStop):
		_ = e.cmd.Process.Kill()
		<-e.done
	}
	e.addr = ""
}

// watch stops the child after a quiet period without any browser.
func (e *embedded) watch(ctx context.Context, client *Client) {
	clock := time.NewTicker(max(e.idleAfter/10, 10*time.Millisecond))
	defer clock.Stop()
	for {
		select {
		case <-ctx.Done():
			e.mu.Lock()
			e.stop()
			e.mu.Unlock()
			return
		case <-clock.C:
		}
		if client.idle() {
			continue
		}
		status, err := client.Health(ctx)
		e.mu.Lock()
		if err == nil && status.Active+status.Parked > 0 {
			e.used = time.Now()
		} else if time.Since(e.used) >= e.idleAfter {
			e.stop()
		}
		e.mu.Unlock()
	}
}
