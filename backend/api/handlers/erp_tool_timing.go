package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/engine"
)

type erpToolTimingKey struct{}

type erpToolTiming struct {
	caller  context.Context
	started time.Time
	tool    string
	source  string
	attempt string
	outcome string
	failure string
}

func startERPToolTiming(c *gin.Context, started time.Time, tool, source string, permissions *engine.GroupPermissionContext) *erpToolTiming {
	switch tool {
	case agents.ToolLookupCustomerDebt, agents.ToolLookupDebt, agents.ToolLookupOrder, agents.ToolLookupDelivery:
	default:
		return nil
	}
	timing := &erpToolTiming{caller: c.Request.Context(), started: started, tool: tool, source: source, attempt: "-", outcome: "error"}
	if permissions != nil && permissions.ERPReadAttemptID != "" {
		digest := sha256.Sum256([]byte(permissions.TenantID + "\x00" + permissions.ERPReadAttemptID))
		timing.attempt = hex.EncodeToString(digest[:12])
	}
	c.Request = c.Request.WithContext(context.WithValue(timing.caller, erpToolTimingKey{}, timing))
	return timing
}

func noteERPToolFailure(ctx context.Context, err error) {
	timing, _ := ctx.Value(erpToolTimingKey{}).(*erpToolTiming)
	if timing == nil {
		return
	}
	var timeout net.Error
	switch {
	case timing.caller.Err() != nil:
		timing.failure = erpCallerFailure(timing.caller)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		timing.failure = "tool_timeout"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		timing.failure = "dependency_timeout"
	}
}

func erpCallerFailure(ctx context.Context) string {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return "caller_timeout"
	case context.Canceled:
		return "caller_canceled"
	default:
		return ""
	}
}

func (t *erpToolTiming) log() {
	outcome := t.outcome
	if t.failure != "" {
		outcome = t.failure
	} else if failure := erpCallerFailure(t.caller); outcome != "ok" && failure != "" {
		outcome = failure
	}
	budget := int64(-1)
	if deadline, ok := t.caller.Deadline(); ok {
		budget = max(0, deadline.Sub(t.started).Milliseconds())
	}
	log.Printf("[erp_tool_timing] tool=%s source=%s elapsed_ms=%d caller_budget_ms=%d outcome=%s attempt_ref=%s",
		t.tool, t.source, time.Since(t.started).Milliseconds(), budget, outcome, t.attempt)
}

func erpHTTPOutcome(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "ok"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "forbidden"
	case status == http.StatusTooManyRequests:
		return "rate_limited"
	case status >= 400 && status < 500:
		return "invalid_request"
	default:
		return "error"
	}
}
