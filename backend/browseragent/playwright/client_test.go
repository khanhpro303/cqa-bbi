package playwright

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testToken = "a-test-runner-token-longer-than-32-bytes"

func TestMCPListsToolsAcrossPagesAndCallsAllowedTools(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, &mcp.ServerOptions{PageSize: 1})
	var calls atomic.Int32
	for _, name := range []string{"browser_snapshot", "browser_navigate", "browser_run_code"} {
		server.AddTool(&mcp.Tool{
			Name: name, Description: "fixture",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"url": map[string]any{"type": "string"}}},
		}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "fixture snapshot"}}}, nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	var opens, closes atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sessions", func(w http.ResponseWriter, r *http.Request) {
		var lease Lease
		if err := json.NewDecoder(r.Body).Decode(&lease); err != nil || !slices.Equal(lease.Origins, []string{"https://portal.example.org"}) ||
			lease.TenantID != "tenant" || lease.TaskID != "task" || lease.LeaseID != "1" {
			t.Errorf("unexpected lease: %+v, %v", lease, err)
		}
		opens.Add(1)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"session_id":"session-1"}`))
	})
	mux.HandleFunc("DELETE /sessions/session-1", func(w http.ResponseWriter, _ *http.Request) {
		closes.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/sessions/session-1/mcp", handler)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, testToken)
	if err != nil {
		t.Fatal(err)
	}
	s, err := client.Open(t.Context(), Lease{TenantID: "tenant", TaskID: "task", LeaseID: "1", Origins: []string{"https://portal.example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil || opens.Load() != 1 || closes.Load() != 1 {
			t.Errorf("runner sessions: open=%d close=%d error=%v", opens.Load(), closes.Load(), err)
		}
	}()
	tools, err := s.ListTools(t.Context())
	if err != nil || len(tools) != 2 || tools[0].Parameters["type"] != "object" {
		t.Fatalf("tools=%+v error=%v", tools, err)
	}
	for _, bad := range []struct{ name, args string }{
		{"browser_run_code", "{}"}, {"browser_snapshot", "[]"}, {"browser_snapshot", "{"},
	} {
		if _, err := s.CallTool(t.Context(), bad.name, json.RawMessage(bad.args)); err == nil {
			t.Errorf("accepted %s %s", bad.name, bad.args)
		}
	}
	result, err := s.CallTool(t.Context(), "browser_snapshot", json.RawMessage(`{}`))
	if err != nil || result.IsError || result.Text != "fixture snapshot" || calls.Load() != 1 {
		t.Fatalf("result=%+v error=%v calls=%d", result, err, calls.Load())
	}
}

func TestMCPRejectsRedirect(t *testing.T) {
	var forwarded atomic.Int32
	dst := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		forwarded.Add(1)
	}))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL, http.StatusTemporaryRedirect)
	}))
	defer src.Close()
	client, err := NewClient(src.URL, testToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Open(t.Context(), Lease{TenantID: "tenant", TaskID: "task", LeaseID: "1", Origins: []string{"https://portal.example.org"}}); err == nil || forwarded.Load() != 0 {
		t.Fatalf("redirect should be blocked: error=%v downstream=%d", err, forwarded.Load())
	}
}

func TestPlaywrightRunner(t *testing.T) {
	endpoint, fixtureURL := os.Getenv("BROWSER_MCP_TEST_RUNNER_URL"), os.Getenv("BROWSER_MCP_TEST_FIXTURE_URL")
	if endpoint == "" || fixtureURL == "" {
		t.Skip("requires real runner and fixture URLs")
	}
	client, err := NewClient(endpoint, os.Getenv("BROWSER_MCP_TEST_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	task := "go-mcp-smoke-" + time.Now().Format("20060102150405.000")
	s, err := client.Open(ctx, Lease{TenantID: "fixture", TaskID: strings.ReplaceAll(task, ".", ""), LeaseID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.ListTools(ctx); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]string{"url": fixtureURL})
	result, err := s.CallTool(ctx, "browser_navigate", args)
	if err != nil || result.IsError {
		t.Fatalf("navigate: %+v, %v", result, err)
	}
	result, err = s.CallTool(ctx, "browser_snapshot", json.RawMessage(`{}`))
	if err != nil || result.IsError || !strings.Contains(result.Text, "Browser MCP fixture") {
		t.Fatalf("snapshot: %+v, %v", result, err)
	}
}
