package pkg

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func textResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCloudifyEndpointName(t *testing.T) {
	cases := map[string]string{
		"/rest_api/private/danhmucvattuhanghoa/search":               "danhmucvattuhanghoa/search",
		"/rest_api/private/saorders/25458/update":                    "saorders/:id/update",
		"/web/dataset/call_kw/account.ex.don.dat.hang/search_read":   "call_kw/account.ex.don.dat.hang/search_read",
		"/web/session/authenticate":                                  "web/session/authenticate",
		"/rest_api/private/danhmucvattuhanghoa/lay_ton_kho_san_pham": "danhmucvattuhanghoa/lay_ton_kho_san_pham",
	}
	for path, want := range cases {
		if got := cloudifyEndpointName(path); got != want {
			t.Errorf("cloudifyEndpointName(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestCloudifyThrottle_CapsConcurrency(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 2, 2)
	var inFlight, peak int32
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		n := atomic.AddInt32(&inFlight, 1)
		for {
			p := atomic.LoadInt32(&peak)
			if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		atomic.AddInt32(&inFlight, -1)
		return textResponse(200, `{"data":[]}`), nil
	})}
	client := &http.Client{Transport: rt}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := client.Post("https://erp.example/rest_api/private/danhmucvattuhanghoa/lay_ton_kho_san_pham", "application/json", strings.NewReader(`{}`))
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}()
	}
	wg.Wait()
	if peak > 2 {
		t.Fatalf("expected at most 2 requests in flight, saw %d", peak)
	}
}

func TestCloudifyThrottle_RateLimits(t *testing.T) {
	gate := newCloudifyThrottle(20, 1, 10, 2)
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return textResponse(200, `{}`), nil
	})}
	client := &http.Client{Transport: rt}
	start := time.Now()
	for i := 0; i < 5; i++ {
		resp, err := client.Get("https://erp.example/rest_api/private/x/search")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	// 1 burst token + 4 more at 20/s ≈ 200ms.
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("5 requests at 20 rps with burst 1 took only %s", elapsed)
	}
}

func TestCloudifyThrottle_QueuedRequestsStillRateLimited(t *testing.T) {
	gate := newCloudifyThrottle(10, 1, 1, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := gate.acquire(ctx, "erp.example", false); err != nil {
		t.Fatal(err)
	}

	const queued = 4
	ready := make(chan struct{}, queued)
	dispatched := make(chan time.Time, queued)
	failures := make(chan error, queued)
	for range queued {
		go func() {
			ready <- struct{}{}
			if err := gate.acquire(ctx, "erp.example", false); err != nil {
				failures <- err
				return
			}
			dispatched <- time.Now()
			gate.release(false)
		}()
	}
	for range queued {
		<-ready
	}
	// Long enough for all waiters to receive a token if they take one
	// before they wait for the occupied slot.
	time.Sleep(550 * time.Millisecond)
	gate.release(false)

	var first, last time.Time
	for i := range queued {
		select {
		case at := <-dispatched:
			if i == 0 {
				first = at
			}
			last = at
		case err := <-failures:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if elapsed := last.Sub(first); elapsed < 240*time.Millisecond {
		t.Fatalf("%d queued requests were dispatched in %s at 10 requests/second", queued, elapsed)
	}
}

func TestCloudifyThrottle_RetriesBusyReadWithSameBody(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 4, 2)
	var calls int32
	var bodies []string
	var mu sync.Mutex
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		if atomic.AddInt32(&calls, 1) == 1 {
			resp := textResponse(http.StatusTooManyRequests, "busy")
			resp.Header.Set("Retry-After", "0")
			return resp, nil
		}
		return textResponse(200, `{"data":[]}`), nil
	})}
	client := &http.Client{Transport: rt}
	req, _ := http.NewRequest(http.MethodPost, "https://erp.example/rest_api/private/danhmucvattuhanghoa/lay_ton_kho_san_pham", bytes.NewReader([]byte(`{"MA_HANG":"A"}`)))
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || calls != 2 {
		t.Fatalf("expected one retry ending in 200, got status %d after %d calls", resp.StatusCode, calls)
	}
	if bodies[0] != bodies[1] || bodies[1] != `{"MA_HANG":"A"}` {
		t.Fatalf("retry must resend the same body, got %q", bodies)
	}
}

func TestCloudifyThrottle_DoesNotRetryOverloadedRead(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 4, 2)
	var calls int32
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		return textResponse(http.StatusServiceUnavailable, "down"), nil
	})}
	resp, err := (&http.Client{Transport: rt}).Get("https://erp.example/rest_api/private/saorders/search")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if calls != 1 {
		t.Fatalf("an overloaded ERP must not be asked again at once, got %d calls", calls)
	}
}

func TestCloudifyThrottle_NeverRetriesWrites(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 4, 2)
	var calls int32
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		atomic.AddInt32(&calls, 1)
		resp := textResponse(http.StatusTooManyRequests, "busy")
		resp.Header.Set("Retry-After", "0")
		return resp, nil
	})}
	client := &http.Client{Transport: rt}
	resp, err := client.Post("https://erp.example/rest_api/private/saorders/create", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if calls != 1 || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("a write must be sent once, got %d calls (status %d)", calls, resp.StatusCode)
	}
}

func TestCloudifyThrottle_BusyAnswerPausesEveryone(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 4, 2)
	now := time.Now()
	gate.busy("erp.example", 150*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := gate.acquire(ctx, "other.example", false); err != nil {
		t.Fatal(err)
	}
	gate.release(false)
	if waited := time.Since(now); waited > 100*time.Millisecond {
		t.Fatalf("a pause for one host must not hold another host, waited %s", waited)
	}
	if err := gate.acquire(ctx, "erp.example", false); err != nil {
		t.Fatal(err)
	}
	gate.release(false)
	if waited := time.Since(now); waited < 120*time.Millisecond {
		t.Fatalf("expected callers to wait out the pause, waited %s", waited)
	}
	short, cancelShort := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancelShort()
	gate.busy("erp.example", time.Second)
	if err := gate.acquire(short, "erp.example", false); err == nil {
		gate.release(false)
		t.Fatal("a caller whose deadline ends inside the pause must give up")
	}
}

func TestCloudifyThrottle_HourlyCountLog(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 4, 2)
	var logged []string
	gate.logf = func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	clock := time.Date(2026, 12, 14, 9, 10, 0, 0, time.UTC)
	gate.now = func() time.Time { return clock }
	gate.count("danhmucvattuhanghoa/lay_ton_kho_san_pham")
	gate.count("danhmucvattuhanghoa/lay_ton_kho_san_pham")
	gate.count("danhmucvattuhanghoa/search")
	if len(logged) != 0 {
		t.Fatalf("nothing should be logged within the hour, got %q", logged)
	}
	clock = clock.Add(time.Hour)
	gate.count("saorders/search")
	want := "[cloudify] calls 2026-12-14 09:00: total=3 danhmucvattuhanghoa/lay_ton_kho_san_pham=2 danhmucvattuhanghoa/search=1"
	if len(logged) != 1 || logged[0] != want {
		t.Fatalf("unexpected hourly log %q", logged)
	}
}

func TestCloudifyTransport_SkipsOnlyTestHosts(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost", "::1", "erp.example.test", "erp.example"} {
		if !isTestHost(host) {
			t.Errorf("%s should count as a test host", host)
		}
	}
	for _, host := range []string{"bbiapi.cloudify.vn", "bbi.cloudify.vn", "10.0.0.5", "example.com"} {
		if isTestHost(host) {
			t.Errorf("%s must be throttled", host)
		}
	}
}

func TestCloudifyThrottle_HeavyPullsDoNotBlockLookups(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 2, 1)
	pullStarted := make(chan struct{})
	finishPull := make(chan struct{})
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "danhmucvattuhanghoa/search") {
			close(pullStarted)
			<-finishPull
		}
		return textResponse(200, `{"data":[]}`), nil
	})}
	client := &http.Client{Transport: rt}
	pullDone := make(chan struct{})
	go func() {
		defer close(pullDone)
		resp, err := client.Post("https://erp.example/rest_api/private/danhmucvattuhanghoa/search", "application/json", nil)
		if err == nil {
			resp.Body.Close()
		}
	}()
	<-pullStarted
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://erp.example/rest_api/private/danhmucvattuhanghoa/lay_ton_kho_san_pham", strings.NewReader(`{}`))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("a stock lookup must not wait for a catalogue pull: %v", err)
		}
		resp.Body.Close()
	}
	// A second heavy pull waits for the first.
	if err := gate.acquire(ctx, "erp.example", true); err == nil {
		t.Fatal("the heavy lane is full while the first pull runs")
	}
	close(finishPull)
	<-pullDone
}

func TestCloudifyThrottle_SlowGatewayDoesNotPause(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 2, 1)
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return textResponse(http.StatusGatewayTimeout, "slow"), nil
	})}
	resp, err := (&http.Client{Transport: rt}).Get("https://erp.example/rest_api/private/xuatkho/search")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := gate.acquire(ctx, "erp.example", false); err != nil {
		t.Fatal(err)
	}
	gate.release(false)
	if waited := time.Since(start); waited > 100*time.Millisecond {
		t.Fatalf("one slow request must not pause other calls, waited %s", waited)
	}
}

// Background work never holds every heavy slot: a report a chat waits for
// goes out while a task's reports are queued, and the slots come back.
func TestCloudifyThrottle_BackgroundLeavesAHeavySlot(t *testing.T) {
	gate := newCloudifyThrottle(1000, 1000, 2, 2)
	var background, peak atomic.Int32
	entered, finish := make(chan struct{}, 8), make(chan struct{})
	rt := &cloudifyRoundTripper{gate: gate, base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-Background") != "" {
			if n := background.Add(1); n > peak.Load() {
				peak.Store(n)
			}
			entered <- struct{}{}
			<-finish
			background.Add(-1)
		}
		return textResponse(200, `{"data":[]}`), nil
	})}
	client := &http.Client{Transport: rt}
	report := func(ctx context.Context, header string) error {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://erp.example/rest_api/private/th_cong_no_phai_thu/search", strings.NewReader(`{}`))
		if header != "" {
			req.Header.Set(header, "1")
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}
	task := WithCloudifyBackground(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := report(task, "X-Background"); err != nil {
				t.Error(err)
			}
		}()
	}
	<-entered
	chat, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for i := 0; i < 3; i++ {
		if err := report(chat, ""); err != nil {
			t.Fatalf("a chat's report waited for the tasks' reports: %v", err)
		}
	}
	// One that gives up while queued takes no slot with it.
	short, cancelShort := context.WithTimeout(task, 20*time.Millisecond)
	defer cancelShort()
	if err := report(short, "X-Background"); err == nil {
		t.Fatal("a second background report must wait for the first")
	}
	close(finish)
	wg.Wait()
	if peak.Load() != 1 || len(gate.background) != 0 || len(gate.heavy) != 0 {
		t.Fatalf("peak = %d, slots still held: background %d, heavy %d", peak.Load(), len(gate.background), len(gate.heavy))
	}
}
