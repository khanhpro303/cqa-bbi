package playwright

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vietbui/chat-quality-agent/ai"
)

const (
	maxArguments = 16 << 10
	maxResult    = 240 << 10
)

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

// Client opens one MCP session against the private Playwright runner.
type Client struct {
	endpoint string
	http     *http.Client
	embedded *embedded // set when CQA runs the runner itself
}

// NewClient only accepts an operator-configured runner endpoint.
func NewClient(endpoint, token string) (*Client, error) {
	base, err := url.Parse(endpoint)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("invalid browser runner URL")
	}
	if len(token) < 32 || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("invalid browser runner token")
	}
	tr := &http.Transport{
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 25 * time.Second,
	}
	return &Client{
		endpoint: strings.TrimRight(endpoint, "/"),
		http: &http.Client{
			Transport: authTransport{next: tr, token: token},
			Timeout:   45 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

type authTransport struct {
	next  http.RoundTripper
	token string
}

func (t authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.Header.Set("Authorization", "Bearer "+t.token)
	return t.next.RoundTrip(cloned)
}

type Lease struct {
	TenantID string `json:"tenant_id"`
	TaskID   string `json:"task_id"`
	LeaseID  string `json:"lease_id"`
	// Origins are the task's approved websites, added to the runner's own list.
	Origins []string `json:"origins,omitempty"`
	// Remote is a browser that already runs somewhere else. Without it the
	// runner starts its own Chromium.
	Remote *Remote `json:"remote,omitempty"`
}

type Remote struct {
	ID        string `json:"id"`
	Endpoint  string `json:"endpoint"`
	ExpiresAt int64  `json:"expires_at"` // Unix milliseconds
	// Authorization is the header a vendor wants instead of a key in Endpoint.
	Authorization string `json:"authorization,omitempty"`
	// KeepAlive sends the browser a command now and then, for a vendor that
	// ends a quiet one.
	KeepAlive bool `json:"keep_alive,omitempty"`
}

type Result struct {
	Text    string
	IsError bool
}

type Session struct {
	client    *Client
	runnerID  string
	session   *mcp.ClientSession
	available map[string]struct{}
	transport *sessionTransport
}

func (c *Client) Open(ctx context.Context, lease Lease) (*Session, error) {
	body, err := json.Marshal(lease)
	if err != nil {
		return nil, err
	}
	if c.embedded != nil {
		if err := c.embedded.start(ctx); err != nil {
			return nil, err
		}
	}
	res, err := c.request(ctx, http.MethodPost, "/sessions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, ErrCapacity
	}
	if res.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("browser runner could not open session (HTTP %d)", res.StatusCode)
	}
	var opened struct {
		ID     string `json:"session_id"`
		Remote bool   `json:"remote"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2048)).Decode(&opened); err != nil || !idPattern.MatchString(opened.ID) {
		return nil, errors.New("invalid browser runner session")
	}
	if lease.Remote != nil && !opened.Remote {
		// An older runner ignores the field and starts its own Chromium.
		c.discard(ctx, opened.ID)
		return nil, errors.New("browser runner does not support remote browsers")
	}
	transport := &sessionTransport{base: c.http.Transport}
	httpClient := *c.http
	httpClient.Transport = transport
	client := mcp.NewClient(&mcp.Implementation{Name: "cqa-browser-tasks", Version: "1.0.0"}, nil)
	s, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             c.endpoint + "/sessions/" + opened.ID + "/mcp",
		HTTPClient:           &httpClient,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         256 << 10,
	}, nil)
	if err != nil {
		c.discard(ctx, opened.ID)
		return nil, fmt.Errorf("connect browser MCP: %w", err)
	}
	return &Session{client: c, runnerID: opened.ID, session: s, transport: transport}, nil
}

func (c *Client) discard(ctx context.Context, id string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = c.closeRunner(cleanup, id)
}

func (c *Client) request(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

func (c *Client) closeRunner(ctx context.Context, id string) error {
	if c.idle() {
		return nil
	}
	res, err := c.request(ctx, http.MethodDelete, "/sessions/"+id, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusNotFound {
		return fmt.Errorf("browser runner could not close session (HTTP %d)", res.StatusCode)
	}
	return nil
}

// Detach releases the client session while the runner retains the browser for approval.
func (s *Session) Detach() {
	s.transport.park.Store(true)
	_ = s.session.Close()
}

type sessionTransport struct {
	base http.RoundTripper
	park atomic.Bool
}

func (t *sessionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodDelete && t.park.Load() {
		return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
	}
	return t.base.RoundTrip(req)
}

func (s *Session) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	err := s.client.closeRunner(ctx, s.runnerID)
	// The runner owns process lifecycle. Its DELETE invalidates the session.
	_ = s.session.Close()
	return err
}

func allowedTool(name string) bool {
	switch name {
	case "browser_navigate", "browser_snapshot", "browser_click", "browser_type",
		"browser_fill_form", "browser_select_option", "browser_press_key":
		return true
	default:
		return false
	}
}

func (s *Session) ListTools(ctx context.Context) ([]ai.ToolSpec, error) {
	var specs []ai.ToolSpec
	available := make(map[string]struct{})
	for tool, err := range s.session.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("list browser tools: %w", err)
		}
		if !allowedTool(tool.Name) {
			continue
		}
		if _, duplicate := available[tool.Name]; duplicate {
			return nil, errors.New("duplicate browser tool")
		}
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok || schema["type"] != "object" {
			return nil, fmt.Errorf("invalid schema for browser tool %s", tool.Name)
		}
		available[tool.Name] = struct{}{}
		specs = append(specs, ai.ToolSpec{Name: tool.Name, Description: tool.Description, Parameters: schema})
	}
	if _, ok := available["browser_snapshot"]; !ok {
		return nil, errors.New("browser snapshot tool unavailable")
	}
	s.available = available
	return specs, nil
}

func (s *Session) CallTool(ctx context.Context, name string, args json.RawMessage) (Result, error) {
	if _, ok := s.available[name]; !ok {
		return Result{}, errors.New("browser tool is unavailable")
	}
	args = bytes.TrimSpace(args)
	if len(args) == 0 || len(args) > maxArguments || args[0] != '{' || !json.Valid(args) {
		return Result{}, errors.New("invalid browser tool arguments")
	}
	res, err := s.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return Result{}, fmt.Errorf("%w: %s: %w", ErrDisconnected, name, err)
	}
	var text strings.Builder
	truncated := false
	for _, item := range res.Content {
		if v, ok := item.(*mcp.TextContent); ok {
			if text.Len() >= maxResult-1 {
				truncated = true
				break
			}
			if text.Len() != 0 {
				text.WriteByte('\n')
			}
			left := maxResult - text.Len()
			if len(v.Text) > left {
				truncated = true
			}
			text.WriteString(v.Text[:min(left, len(v.Text))])
		}
	}
	if truncated && name == "browser_snapshot" {
		return Result{}, errors.New("browser snapshot exceeds evidence limit")
	}
	return Result{Text: strings.ToValidUTF8(text.String(), ""), IsError: res.IsError}, nil
}
