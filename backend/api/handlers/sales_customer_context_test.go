package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A long answer loses whole list items from its longest list, never half a
// value, and says so.
func TestSalesContextAnswerDropsListItems(t *testing.T) {
	var orders []map[string]any
	for i := range 120 {
		orders = append(orders, map[string]any{"date": "2026-11-" + string(rune('0'+i%10)), "sku": "FF800-2205", "quantity": i, "score": 0.9})
	}
	body, _ := json.Marshal(map[string]any{"status": "success", "ai_summary": "- Khách nhập đều.",
		"history": map[string]any{"recent_orders": orders, "top_lines": []any{"FF800"}}})
	text, dropped, ok := salesContextAnswer(native.ToolResult{Text: string(body)})
	if !ok || dropped == 0 || len([]rune(text)) > salesContextMaxChars+200 {
		t.Fatalf("not trimmed: ok=%v dropped=%d len=%d", ok, dropped, len(text))
	}
	var back map[string]any
	if err := json.Unmarshal([]byte(text), &back); err != nil {
		t.Fatalf("trimmed answer is not whole JSON: %v\n%s", err, text)
	}
	if back["ai_summary"] != "- Khách nhập đều." || back["_rut_gon"] == nil || strings.Contains(text, `"score"`) {
		t.Fatalf("trimmed answer: %s", text)
	}

	small, _ := json.Marshal(map[string]any{"status": "success", "history": map[string]any{"orders": 2}})
	if text, dropped, ok := salesContextAnswer(native.ToolResult{Text: string(small)}); !ok || dropped != 0 || strings.Contains(text, "_rut_gon") {
		t.Fatalf("small answer changed: %s", text)
	}
}

// One Cloudify read per tenant at a time; a caller that stops waiting does
// not mark the report failed, and the read still fills the cache. A slow or
// failed read falls back to the last good report for callers that accept it.
func TestCartStockCacheSharedReadAndRecentFallback(t *testing.T) {
	c := newCartStockCache()
	var reads atomic.Int32
	release := make(chan struct{})
	c.read = func(ctx context.Context, _ string, _ *pkg.CloudifyClient) (map[string]float64, error) {
		reads.Add(1)
		select {
		case <-release:
			return map[string]float64{"FF800-2205": 30}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, ok := c.get(short, "t1", nil); ok {
		t.Fatal("got stock before the read finished")
	}
	done := make(chan bool)
	go func() {
		_, ok := c.get(context.Background(), "t1", nil)
		done <- ok
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	if !<-done {
		t.Fatal("waiting caller got no stock")
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d Cloudify reads, want 1 shared", n)
	}
	if totals, ok := c.get(context.Background(), "t1", nil); !ok || totals["FF800-2205"] != 30 || reads.Load() != 1 {
		t.Fatal("fresh report not cached")
	}

	// The fresh report expires; the next read fails: only getRecent falls
	// back to the last good one.
	c.forget("t1")
	c.read = func(context.Context, string, *pkg.CloudifyClient) (map[string]float64, error) {
		return nil, errors.New("cloudify down")
	}
	if _, ok := c.get(context.Background(), "t1", nil); ok {
		t.Fatal("cart got an old report")
	}
	if totals, at, ok := c.getRecent(context.Background(), "t1", nil, time.Minute); !ok || totals["FF800-2205"] != 30 || at.IsZero() {
		t.Fatal("suggestions got no recent report")
	}
	if _, _, ok := c.getRecent(context.Background(), "t1", nil, time.Nanosecond); ok {
		t.Fatal("a report older than maxAge was used")
	}
}
