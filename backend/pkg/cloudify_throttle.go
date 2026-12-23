package pkg

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Every HTTP request CQA sends to Cloudify goes through cloudifyTransport.
// Cloudify queues requests on its side, so a burst from CQA (a chat turn that
// checks the stock of a whole product line, a job, several chats at once)
// slows the ERP down for everyone. The transport keeps CQA polite:
//
//   - a process-wide token bucket caps the request rate (CLOUDIFY_MAX_RPS,
//     CLOUDIFY_BURST);
//   - at most CLOUDIFY_MAX_CONCURRENT quick requests (lookups, writes) and
//     CLOUDIFY_MAX_HEAVY_CONCURRENT whole-table pulls and reports are in
//     flight at once. The two lanes are separate, so a catalogue pull or a
//     slow report that takes minutes never holds up a chat turn's lookup;
//   - background work (WithCloudifyBackground) leaves one heavy slot free, so
//     its reports never hold up the ones a chat waits for;
//   - when Cloudify explicitly answers busy (429/503), every caller of that
//     host pauses (honouring Retry-After, exponential otherwise) before the
//     next request. A slow or failed single request (502/504, timeouts) does
//     not pause anyone;
//   - only reads (search/read endpoints) are retried, at most twice and only
//     after an explicit "too many requests" (429). Writes are never replayed,
//     and an overloaded or offline ERP (5xx) is not asked again at once.
//
// It also counts requests per endpoint and logs one line per hour, so the
// next question from Cloudify about call volume can be answered from the
// app logs ("[cloudify] calls ...").

const (
	defaultCloudifyMaxRPS             = 8.0
	defaultCloudifyBurst              = 20
	defaultCloudifyMaxConcurrent      = 8
	defaultCloudifyMaxHeavyConcurrent = 2
	cloudifyMaxReadRetries            = 2
	cloudifyMaxPause                  = 30 * time.Second
	cloudifyBaseBackoff               = time.Second
)

type cloudifyThrottle struct {
	limiter *rate.Limiter
	slots   chan struct{} // quick lane
	heavy   chan struct{} // whole-table pulls and reports
	// background bounds the heavy requests of background work, on top of heavy.
	background chan struct{}

	mu          sync.Mutex
	pausedUntil map[string]time.Time // per host
	strikes     map[string]int       // consecutive busy answers per host, drives the backoff

	countMu   sync.Mutex
	countHour time.Time
	counts    map[string]int
	logf      func(format string, args ...any)
	now       func() time.Time
}

func newCloudifyThrottle(rps float64, burst, concurrent, heavyConcurrent int) *cloudifyThrottle {
	if rps <= 0 {
		rps = defaultCloudifyMaxRPS
	}
	if burst <= 0 {
		burst = defaultCloudifyBurst
	}
	if concurrent <= 0 {
		concurrent = defaultCloudifyMaxConcurrent
	}
	if heavyConcurrent <= 0 {
		heavyConcurrent = defaultCloudifyMaxHeavyConcurrent
	}
	return &cloudifyThrottle{
		limiter: rate.NewLimiter(rate.Limit(rps), burst),
		slots:   make(chan struct{}, concurrent),
		heavy:   make(chan struct{}, heavyConcurrent),
		counts:  map[string]int{},

		background: make(chan struct{}, max(1, heavyConcurrent-1)),

		pausedUntil: map[string]time.Time{},
		strikes:     map[string]int{},
		logf:        log.Printf,
		now:         time.Now,
	}
}

func envFloat(key string, fallback float64) float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(key)), 64); err == nil && v > 0 {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil && v > 0 {
		return v
	}
	return fallback
}

type cloudifyBackgroundKey struct{}

// WithCloudifyBackground marks the Cloudify requests under ctx as work nobody
// waits for in a chat (an agent's task run).
func WithCloudifyBackground(ctx context.Context) context.Context {
	return context.WithValue(ctx, cloudifyBackgroundKey{}, true)
}

// CloudifyBackground reports whether ctx carries WithCloudifyBackground.
func CloudifyBackground(ctx context.Context) bool {
	background, _ := ctx.Value(cloudifyBackgroundKey{}).(bool)
	return background
}

// acquireBackground takes the extra slot a heavy background request needs
// and returns its release. Every other request passes.
func (g *cloudifyThrottle) acquireBackground(ctx context.Context, heavy bool) (func(), error) {
	if !heavy || !CloudifyBackground(ctx) {
		return func() {}, nil
	}
	select {
	case g.background <- struct{}{}:
		return func() { <-g.background }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

var cloudifyGate = newCloudifyThrottle(
	envFloat("CLOUDIFY_MAX_RPS", defaultCloudifyMaxRPS),
	envInt("CLOUDIFY_BURST", defaultCloudifyBurst),
	envInt("CLOUDIFY_MAX_CONCURRENT", defaultCloudifyMaxConcurrent),
	envInt("CLOUDIFY_MAX_HEAVY_CONCURRENT", defaultCloudifyMaxHeavyConcurrent),
)

// cloudifyHeavyEndpoints return whole tables or period reports and can take
// minutes on Cloudify. They run in their own lane.
var cloudifyHeavyEndpoints = map[string]bool{
	"danhmucvattuhanghoa/search": true, // product catalogue (daily cache job)
	"khach_hang/search":          true, // customer list (daily cache job)
	"tong_hop_ton_kho/search":    true, // closing stock report, every SKU
	"xuatkho/search":             true, // export slips
	"th_cong_no_phai_thu/search": true, // receivable summary report
	"ct_cong_no_phai_thu/search": true, // receivable detail report
	"thth_don_mua_hang/search":   true, // purchase order progress report
	"chi_tiet_ban_hang/search":   true, // sales detail report
}

func (g *cloudifyThrottle) lane(heavy bool) chan struct{} {
	if heavy {
		return g.heavy
	}
	return g.slots
}

// cloudifyTransport is the RoundTripper every Cloudify http.Client uses.
// Test hosts (loopback, and the reserved .test/.example/.invalid/.localhost
// names that never resolve on the internet) are not throttled: Cloudify never
// runs there, and test fixtures must not share pauses.
var cloudifyTransport http.RoundTripper = &cloudifyRoundTripper{gate: cloudifyGate, skipTestHosts: true}

// cloudifyHTTPClient returns an http.Client that goes through the Cloudify
// throttle. timeout 0 means no client timeout (the caller's context rules).
func cloudifyHTTPClient(timeout time.Duration, noRedirect bool) *http.Client {
	client := &http.Client{Timeout: timeout, Transport: cloudifyTransport}
	if noRedirect {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return client
}

// acquire reserves a lane slot before waiting for the rate token. Queued
// requests must not accumulate tokens and send together when a slot opens.
func (g *cloudifyThrottle) acquire(ctx context.Context, host string, heavy bool) error {
	for {
		g.mu.Lock()
		wait := g.pausedUntil[host].Sub(g.now())
		g.mu.Unlock()
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
				continue
			}
		}
		select {
		case g.lane(heavy) <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		if err := g.limiter.Wait(ctx); err != nil {
			g.release(heavy)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		g.mu.Lock()
		paused := g.pausedUntil[host].After(g.now())
		g.mu.Unlock()
		if !paused && ctx.Err() == nil {
			return nil
		}
		g.release(heavy)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (g *cloudifyThrottle) release(heavy bool) { <-g.lane(heavy) }

// busy records an overload answer and pauses every caller.
func (g *cloudifyThrottle) busy(host string, retryAfter time.Duration) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.strikes[host]++
	pause := retryAfter
	if pause <= 0 {
		pause = cloudifyBaseBackoff << min(g.strikes[host]-1, 5)
	}
	if pause > cloudifyMaxPause {
		pause = cloudifyMaxPause
	}
	if until := g.now().Add(pause); until.After(g.pausedUntil[host]) {
		g.pausedUntil[host] = until
	}
	return pause
}

func (g *cloudifyThrottle) ok(host string) {
	g.mu.Lock()
	delete(g.strikes, host)
	g.mu.Unlock()
}

// count adds one request to the hourly per-endpoint tally and logs the
// previous hour's tally when the hour turns.
func (g *cloudifyThrottle) count(endpoint string) {
	g.countMu.Lock()
	defer g.countMu.Unlock()
	hour := g.now().Truncate(time.Hour)
	if !g.countHour.IsZero() && !hour.Equal(g.countHour) && len(g.counts) > 0 {
		g.logf("[cloudify] calls %s: %s", g.countHour.Format("2006-01-02 15:04"), formatCloudifyCounts(g.counts))
		g.counts = map[string]int{}
	}
	g.countHour = hour
	g.counts[endpoint]++
}

func formatCloudifyCounts(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	total := 0
	for k, n := range counts {
		keys = append(keys, k)
		total += n
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys)+1)
	parts = append(parts, "total="+strconv.Itoa(total))
	for _, k := range keys {
		parts = append(parts, k+"="+strconv.Itoa(counts[k]))
	}
	return strings.Join(parts, " ")
}

// cloudifyEndpointName turns a request path into a stable label:
// "/rest_api/private/saorders/123/update" → "saorders/:id/update".
func cloudifyEndpointName(path string) string {
	path = strings.Trim(path, "/")
	path = strings.TrimPrefix(path, "rest_api/private/")
	path = strings.TrimPrefix(path, "web/dataset/")
	segments := strings.Split(path, "/")
	for i, s := range segments {
		if _, err := strconv.Atoi(s); err == nil && s != "" {
			segments[i] = ":id"
		}
	}
	return strings.Join(segments, "/")
}

// cloudifyReadMethods are endpoint suffixes that only read data, so a
// request refused with "busy" can be sent again safely.
var cloudifyReadMethods = map[string]bool{
	"search": true, "search_read": true, "read": true, "search_count": true,
	"name_search": true, "read_group": true, "lay_ton_kho_san_pham": true,
}

func cloudifyIsRead(req *http.Request) bool {
	if req.Method == http.MethodGet {
		return true
	}
	path := strings.TrimRight(req.URL.Path, "/")
	last := path[strings.LastIndex(path, "/")+1:]
	return cloudifyReadMethods[last]
}

func cloudifyRetryAfter(resp *http.Response) time.Duration {
	v := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(v); err == nil {
		return time.Until(at)
	}
	return 0
}

type cloudifyRoundTripper struct {
	base          http.RoundTripper // nil: http.DefaultTransport, read on each request
	gate          *cloudifyThrottle
	skipTestHosts bool
}

func isTestHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" {
		return true
	}
	for _, tld := range []string{".test", ".example", ".invalid", ".localhost"} {
		if strings.HasSuffix(host, tld) {
			return true
		}
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (t *cloudifyRoundTripper) transport() http.RoundTripper {
	if t.base != nil {
		return t.base
	}
	return http.DefaultTransport
}

func (t *cloudifyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.transport()
	if t.skipTestHosts && isTestHost(req.URL.Hostname()) {
		return base.RoundTrip(req)
	}
	ctx := req.Context()
	host := req.URL.Host
	endpoint := cloudifyEndpointName(req.URL.Path)
	heavy := cloudifyHeavyEndpoints[endpoint]
	releaseBackground, err := t.gate.acquireBackground(ctx, heavy)
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	// Only the response body's close, or the way out below, frees it: a retry
	// keeps the background slot.
	held := false
	defer func() {
		if !held {
			releaseBackground()
		}
	}()
	release := func() { t.gate.release(heavy) }
	canRetry := cloudifyIsRead(req) && (req.Body == nil || req.Body == http.NoBody || req.GetBody != nil)
	current := req
	for attempt := 0; ; attempt++ {
		if err := t.gate.acquire(ctx, host, heavy); err != nil {
			if current.Body != nil {
				current.Body.Close()
			}
			return nil, err
		}
		t.gate.count(endpoint)
		resp, err := base.RoundTrip(current)
		if err != nil {
			release()
			return nil, err
		}
		switch resp.StatusCode {
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			pause := t.gate.busy(host, cloudifyRetryAfter(resp))
			if canRetry && resp.StatusCode == http.StatusTooManyRequests && attempt < cloudifyMaxReadRetries {
				next := req.Clone(ctx)
				if req.GetBody != nil {
					body, bodyErr := req.GetBody()
					if bodyErr != nil {
						break
					}
					next.Body = body
				}
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
				resp.Body.Close()
				release()
				log.Printf("[cloudify] %s answered HTTP %d, pausing %s before retry %d", endpoint, resp.StatusCode, pause.Round(time.Millisecond), attempt+1)
				current = next
				continue
			}
			log.Printf("[cloudify] %s answered HTTP %d, pausing Cloudify calls for %s", endpoint, resp.StatusCode, pause.Round(time.Millisecond))
		default:
			if resp.StatusCode < 500 {
				t.gate.ok(host)
			}
		}
		held = true
		resp.Body = &cloudifyReleaseBody{ReadCloser: resp.Body, release: func() { release(); releaseBackground() }}
		return resp, nil
	}
}

// cloudifyReleaseBody frees the in-flight slot once the caller has finished
// with the response body.
type cloudifyReleaseBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *cloudifyReleaseBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}
