package agentsession

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestEncodeInputMasksSecretsAndBoundsSize(t *testing.T) {
	got := encodeInput(map[string]any{"sku": "AB-1", "api_key": "k", "nested": map[string]any{"Authorization": "Bearer x", "qty": 2}})
	if strings.Contains(got, "Bearer") || strings.Contains(got, `"k"`) || !strings.Contains(got, `"sku":"AB-1"`) || !strings.Contains(got, `"qty":2`) {
		t.Fatalf("input = %s", got)
	}
	if got := encodeInput([]byte(`{"q":"` + strings.Repeat("x", 5000) + `"}`)); len([]rune(got)) != maxInput {
		t.Fatalf("long input kept %d runes", len([]rune(got)))
	}
	if encodeInput(nil) != "" || encodeInput([]byte(`{}`)) != "" || encodeInput([]byte("")) != "" {
		t.Fatal("empty arguments must record nothing")
	}
	// Text that is not JSON cannot be masked key by key, so it is not kept.
	if got := encodeInput(`{"password":"hunter2"`); got != "" {
		t.Fatalf("broken JSON kept: %q", got)
	}
}

func TestTitleOfKeepsFirstLine(t *testing.T) {
	if got := TitleOf("  Tra tồn mẫu A\nchi tiết  "); got != "Tra tồn mẫu A" {
		t.Fatalf("title = %q", got)
	}
	if got := TitleOf(strings.Repeat("á", 400)); len([]rune(got)) != maxTitle || !strings.HasSuffix(got, "…") {
		t.Fatalf("long title = %d runes", len([]rune(got)))
	}
}

func TestTokenKeyAndSessionIDAreStablePerTenant(t *testing.T) {
	if TokenKey("  ") != "" {
		t.Fatal("no token, no key")
	}
	a, b := sessionID("t1", TokenKey("tok")), sessionID("t1", TokenKey("tok"))
	if a != b || len(a) != 32 || a == sessionID("t2", TokenKey("tok")) {
		t.Fatalf("ids %s %s", a, b)
	}
}

func TestRecordingWithoutWriterIsANoOp(t *testing.T) {
	active.Store(nil)
	run := Start("tenant", "key", Meta{Brief: "hi"})
	if run != nil {
		t.Fatal("no writer must start no run")
	}
	run.Event(Event{Kind: KindTool})
	run.Finish(Outcome{Answer: "ok"})
	run.Link(LinkCase, "x")
	if FromContext(WithRun(context.Background(), run)) != nil {
		t.Fatal("nil run stays out of the context")
	}
}

type fakeProvider struct {
	name     string
	sessions []Session
	sources  []SourceInfo
	queries  []Query
}

func (f *fakeProvider) Name() string                                 { return f.name }
func (f *fakeProvider) Sources(context.Context, Viewer) []SourceInfo { return f.sources }
func (f *fakeProvider) List(_ context.Context, _ Viewer, q Query) ([]Session, error) {
	f.queries = append(f.queries, q)
	var out []Session
	for _, s := range f.sessions {
		if at, tie, ties, ok := q.Before.Bound(f.name); ok && !(s.UpdatedAt.Before(at) ||
			(s.UpdatedAt.Equal(at) && (ties == TiesAll || (ties == TiesBelow && s.ID < tie)))) {
			continue
		}
		out = append(out, s)
		if len(out) == q.Limit {
			break
		}
	}
	return out, nil
}
func (f *fakeProvider) Get(_ context.Context, _ Viewer, id string) (*Session, []EventView, error) {
	for _, s := range f.sessions {
		if s.ID == id {
			return &s, nil, nil
		}
	}
	return nil, nil, ErrNotFound
}

func TestHubMergesProvidersNewestFirstAcrossPages(t *testing.T) {
	base := time.Date(2026, 12, 17, 7, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	runs := &fakeProvider{name: "run", sources: []SourceInfo{{Key: SourceChat}}, sessions: []Session{
		{ID: "c5", UpdatedAt: at(5)}, {ID: "c3", UpdatedAt: at(3)}, {ID: "c2", UpdatedAt: at(2)}, {ID: "c1", UpdatedAt: at(1)},
	}}
	browser := &fakeProvider{name: "browser", sources: []SourceInfo{{Key: "browser", CanCreate: true}}, sessions: []Session{
		{ID: "b4", UpdatedAt: at(4)}, {ID: "b3", UpdatedAt: at(3)}, {ID: "b0", UpdatedAt: at(0)},
	}}
	hub := Hub{Providers: []Provider{runs, browser}}
	var seen []string
	var cursor *Cursor
	for range 5 {
		page, err := hub.List(context.Background(), Viewer{TenantID: "t"}, Query{Limit: 3, Before: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Sources) != 2 {
			t.Fatalf("sources = %+v", page.Sources)
		}
		for _, s := range page.Sessions {
			seen = append(seen, s.ID)
		}
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}
	want := "run:c5 browser:b4 run:c3 browser:b3 run:c2 run:c1 browser:b0"
	if got := strings.Join(seen, " "); got != want {
		t.Fatalf("order = %s\nwant    %s", got, want)
	}

	page, err := hub.List(context.Background(), Viewer{TenantID: "t"}, Query{Source: "browser"})
	if err != nil || len(page.Sessions) != 3 || page.Sessions[0].ID != "browser:b4" {
		t.Fatalf("source filter = %+v, %v", page.Sessions, err)
	}
	if s, _, err := hub.Get(context.Background(), Viewer{TenantID: "t"}, "browser:b3"); err != nil || s.ID != "browser:b3" {
		t.Fatalf("get = %+v, %v", s, err)
	}
	for _, id := range []string{"browser", "nope:b3", "run:missing", ""} {
		if _, _, err := hub.Get(context.Background(), Viewer{TenantID: "t"}, id); err != ErrNotFound {
			t.Fatalf("get %q = %v", id, err)
		}
	}
}

type upstreamFailure struct{ status int }

func (e upstreamFailure) Error() string   { return "provider said: {\"trace\":\"secret-ish body\"}" }
func (e upstreamFailure) HTTPStatus() int { return e.status }

// An upstream failure is named by its status; its body never reaches the page.
func TestErrorTextKeepsUpstreamBodiesOut(t *testing.T) {
	err := fmt.Errorf("langflow: %w", upstreamFailure{status: 502})
	if got := errorText(err); got != "upstream HTTP 502" || errorName(err) != "upstream_error" {
		t.Fatalf("upstream error = %q (%s)", got, errorName(err))
	}
	for text, want := range map[string][2]string{
		`openai api error 429: {"error":{"message":"Your account is not active, please check your billing details","code":"billing_not_active"}}`: {"ai_quota", "upstream HTTP 429 billing_not_active"},
		`agent runtime error is permanent: openai api error 401: {"error":{"message":"Incorrect API key sk-123","code":"invalid_api_key"}}`:       {"ai_key", "upstream HTTP 401 invalid_api_key"},
		`openai api error 429: {"error":{"code":"rate_limit_exceeded"}}`:                                                                          {"ai_busy", "upstream HTTP 429 rate_limit_exceeded"},
		"openai request failed: Post \"https://api.openai.com\": context deadline exceeded":                                                       {"timeout", ""},
		"openai retry cancelled: context canceled (last error: openai api error 429: {})":                                                         {"canceled", "upstream HTTP 429"},
		"list agent tools: mcp tools/list: http 403: forbidden":                                                                                   {"runtime_error", "list agent tools: mcp tools/list: http 403: forbidden"},
	} {
		err := errors.New(text)
		if errorName(err) != want[0] || (want[1] != "" && errorText(err) != want[1]) {
			t.Errorf("%s: %q, %q", text, errorName(err), errorText(err))
		}
	}
	if got := errorText(errors.New(strings.Repeat("x", 900))); len([]rune(got)) != maxError {
		t.Fatalf("own error kept %d runes", len([]rune(got)))
	}
}
