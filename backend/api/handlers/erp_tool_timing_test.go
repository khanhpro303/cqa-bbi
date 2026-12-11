package handlers

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/engine"
)

func TestERPToolTimingDeadlineScopes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		caller     func() (context.Context, context.CancelFunc)
		expireTool bool
		err        error
		want       string
	}{
		{name: "caller deadline", caller: func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}, expireTool: true, err: context.DeadlineExceeded, want: "caller_timeout"},
		{name: "caller cancellation", caller: func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, err: context.Canceled, want: "caller_canceled"},
		{name: "tool deadline", expireTool: true, err: context.DeadlineExceeded, want: "tool_timeout"},
		{name: "dependency deadline", err: fmt.Errorf("ledger: %w", context.DeadlineExceeded), want: "dependency_timeout"},
		{name: "transport timeout", err: &net.DNSError{IsTimeout: true}, want: "dependency_timeout"},
		{name: "generic failure", err: fmt.Errorf("upstream failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := context.Background()
			if tc.caller != nil {
				ctx, cancel := tc.caller()
				defer cancel()
				caller = ctx
			}
			timing := &erpToolTiming{caller: caller}
			work := context.WithValue(caller, erpToolTimingKey{}, timing)
			if tc.expireTool {
				ctx, cancel := context.WithDeadline(work, time.Now().Add(-time.Second))
				defer cancel()
				work = ctx
			}
			noteERPToolFailure(work, tc.err)
			if timing.failure != tc.want {
				t.Fatalf("failure = %q, want %q", timing.failure, tc.want)
			}
		})
	}
}

func TestERPToolTimingAcrossMCPAndLegacyHTTP(t *testing.T) {
	setupWarehouseFixture(t)
	const fixtureRef = "internal-attempt-id-not-for-logs"
	permissions := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: "private", CustomerCode: "private-customer-code", ERPReadAttemptID: fixtureRef,
	}
	token, err := engine.SignPermissionToken(permissions, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}

	var logs bytes.Buffer
	savedOutput := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(savedOutput) })
	savedFetch := deliveryFetch
	deliveryFetch = func(context.Context, string, time.Time, time.Time) ([]map[string]any, error) {
		return nil, fmt.Errorf("private-upstream-text: %w", context.DeadlineExceeded)
	}
	t.Cleanup(func() { deliveryFetch = savedFetch })
	httpERP := gin.New()
	httpERP.POST("/erp/:tenantId", ERPQuery)

	for _, tc := range []struct {
		name, path, body, tool, source, outcome, response string
		handler                                           http.Handler
		status                                            int
	}{
		{"order MCP", "mcp/erp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_order","arguments":{"from_date":"invalid","search":"private-order-code"}}}`,
			"lookup_order", "mcp", "error", "invalid_order_date_range", ERPMCPHandler(), http.StatusOK},
		{"order HTTP", "erp", `{"resource":"orders","from_date":"invalid","search":"private-order-code"}`,
			"lookup_order", "erp_http", "invalid_request", "invalid_order_date_range", httpERP, http.StatusBadRequest},
		{"delivery MCP", "mcp/erp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_delivery","arguments":{"search":"private-order-code"}}}`,
			"lookup_delivery", "mcp", "dependency_timeout", "erp_data_unavailable", ERPMCPHandler(), http.StatusOK},
		{"untracked MCP", "mcp/erp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"unrecognized-tool","arguments":{}}}`,
			"", "", "", "Unknown ERP tool", ERPMCPHandler(), http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			req := httptest.NewRequest(http.MethodPost, "/"+tc.path+"/"+stockFixtureTenant, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Agent-Token", "fixture-agent-token")
			req.Header.Set("X-Permission-Token", token)
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, req)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.response) {
				t.Fatalf("status %d, response %s", rec.Code, rec.Body.String())
			}
			var events []string
			for line := range strings.SplitSeq(logs.String(), "\n") {
				if strings.Contains(line, "[erp_tool_timing]") {
					events = append(events, line)
				}
			}
			if tc.tool == "" {
				if len(events) != 0 {
					t.Fatalf("untracked tool emitted %v", events)
				}
				return
			}
			if len(events) != 1 {
				t.Fatalf("timing events = %v, want exactly one", events)
			}
			event := events[0]
			for _, want := range []string{"tool=" + tc.tool, "source=" + tc.source, "outcome=" + tc.outcome, "elapsed_ms=", "attempt_ref="} {
				if !strings.Contains(event, want) {
					t.Errorf("timing event %q missing %q", event, want)
				}
			}
			for _, private := range []string{fixtureRef, "private-customer-code", "private-order-code", "private-upstream-text", token} {
				if strings.Contains(event, private) {
					t.Error("timing event exposed fixture data")
				}
			}
		})
	}
}
