// Package agentsession records what AI agents do, in one shape for every
// runtime and every tool server, so the AI Agent page can show all agent
// work in one place: who asked, from which chat or group, what the agent
// read and called, what it answered and which complaint or internal work it
// touched.
//
// Writers report through a *Run:
//
//   - a runtime starts a run when it answers a turn (Start) and finishes it
//     with the answer or the error (Run.Finish); the native runtime adds its
//     reasoning notes and the tools it runs in-process (Run.Event);
//   - the ERP MCP server attaches every tool call to the run of the turn
//     that made it (Attach), for Langflow and native alike: both present the
//     turn's signed permission token, which is the run's correlation key;
//   - rows written under a run's context that belong to linkable work (a
//     complaint or internal work event) link the run to that work
//     (InstallLinks).
//
// Reading goes through providers (see Hub): this package's own store is one,
// and other kinds of agent work that keep their own tables (browser tasks)
// register theirs, so the page renders every source the same way.
//
// Recording never blocks or fails the caller: rows go to a bounded queue
// written by one goroutine (Enable). Without Enable nothing is recorded.
package agentsession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/plainerr"
)

// Sources of recorded runs.
const (
	SourceChat    = "chat"
	SourceConsole = "console"
	// SourceTask: runs of agents on tasks given on the app (agenttask).
	SourceTask = "task"
)

// Runtimes.
const (
	RuntimeNative   = "native"
	RuntimeLangflow = "langflow"
)

// Event kinds. A provider may add its own; the page shows unknown kinds as
// notes.
const (
	KindRequest  = "request"
	KindThinking = "thinking"
	KindTool     = "tool"
	KindAnswer   = "answer"
	KindError    = "error"
	KindNote     = "note"
	KindPlan     = "plan"
	KindCheck    = "check"
	KindApproval = "approval"
	KindStatus   = "status"
)

// Statuses of a run and of a tool call.
const (
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusOK        = "ok"
	StatusError     = "error"
	StatusBlocked   = "blocked"
)

// Bounds of what one event keeps. The page shows previews, not payloads.
const (
	maxBrief  = 4000
	maxTitle  = 160
	maxText   = 2000
	maxInput  = 2000
	maxOutput = 1500
	maxAnswer = 4000
	// maxError bounds an error's text (upstream bodies never reach it: errorText).
	maxError = 600
)

// Meta labels a run: who asked, from where, which agent answered. Empty
// fields are filled by whoever knows them later (the MCP server knows the
// chat of a Langflow turn the runtime only saw as a session id).
type Meta struct {
	Source          string
	Runtime         string
	AgentID         string
	AgentKey        string
	Tier            string
	Model           string
	FlowID          string
	ChannelID       string
	ConversationKey string
	TurnID          string
	RequesterID     string
	RequesterName   string
	CustomerCode    string
	GroupID         string
	GroupName       string
	ZaloGroupID     string
	// Setup is the text of what the agent was given (WithSetup).
	Setup string
	// Brief is the request the run serves, as the agent reads it (the user's
	// message, a given task).
	Brief string
	// Ask is what the person wrote, where Brief is a text composed around it,
	// and Title the name the work already has (WithAsk).
	Ask, Title string
}

// Event is one step a writer reports.
type Event struct {
	Kind     string
	Name     string
	Tool     string
	Status   string
	Duration time.Duration
	Text     string
	// Input is the tool's arguments: JSON bytes, or any value to encode.
	Input any
	// Output is a preview of the result.
	Output string
	At     time.Time
}

// Outcome is how a run ended.
type Outcome struct {
	Answer       string
	Err          error
	Provider     string
	Model        string
	InputTokens  int
	OutputTokens int
	CostUSD      *float64
}

// Run is a recorded agent run. A nil *Run records nothing, so callers never
// check for it.
type Run struct {
	tenantID string
	id       string
}

// ID is the session id the page shows (without the provider prefix).
func (r *Run) ID() string {
	if r == nil {
		return ""
	}
	return r.id
}

// TokenKey is the correlation key of a turn that presents permissionToken:
// the runtime and the MCP server see the same token string for every call
// of one turn. Empty for no token.
func TokenKey(permissionToken string) string {
	if strings.TrimSpace(permissionToken) == "" {
		return ""
	}
	return "pt:" + permissionToken
}

// RunID is the id of the recorded run of the turn that presents
// permissionToken (the page shows it as "run:<id>").
func RunID(tenantID, permissionToken string) string {
	return sessionID(tenantID, TokenKey(permissionToken))
}

func sessionID(tenantID, key string) string {
	sum := sha256.Sum256([]byte(tenantID + "\x00" + key))
	return hex.EncodeToString(sum[:16])
}

// Start opens (or reopens, on a retry with the same key) the run of key and
// records its request. An empty key starts a run nothing else can join.
func Start(tenantID, key string, meta Meta) *Run {
	if tenantID == "" || !enabled() {
		return nil
	}
	if key == "" {
		key = "run:" + uuid.NewString()
	}
	if meta.Source == "" {
		meta.Source = SourceChat
	}
	r := &Run{tenantID: tenantID, id: sessionID(tenantID, key)}
	now := time.Now()
	enqueue(op{kind: opStart, tenantID: tenantID, sessionID: r.id, meta: meta, at: now})
	if brief := strings.TrimSpace(meta.Brief); brief != "" {
		r.Event(Event{Kind: KindRequest, Text: brief, At: now})
	}
	return r
}

// Attach returns the run of key without changing its status, creating it
// with meta when its runtime did not (an MCP call from a runtime this
// package does not hook). An empty key attaches nothing.
func Attach(tenantID, key string, meta Meta) *Run {
	if tenantID == "" || key == "" || !enabled() {
		return nil
	}
	// No source here: the runtime's Start names it (a lone call reads as chat).
	r := &Run{tenantID: tenantID, id: sessionID(tenantID, key)}
	enqueue(op{kind: opAttach, tenantID: tenantID, sessionID: r.id, meta: meta, at: time.Now()})
	return r
}

// Event records one step of the run.
func (r *Run) Event(e Event) {
	if r == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	row := models.AgentSessionEvent{
		TenantID: r.tenantID, SessionID: r.id, At: e.At,
		Kind: clipRunes(e.Kind, 16), Name: clipRunes(e.Name, 64), Tool: clipRunes(e.Tool, 96), Status: clipRunes(e.Status, 16),
		DurationMS: int(max(0, e.Duration.Milliseconds())),
		Text:       clipRunes(strings.TrimSpace(e.Text), textLimit(e.Kind)),
		Input:      encodeInput(e.Input),
		Output:     clipRunes(strings.TrimSpace(e.Output), maxOutput),
	}
	enqueue(op{kind: opEvent, tenantID: r.tenantID, sessionID: r.id, event: row, at: e.At})
}

// textLimit: the request and the answer show whole, as the run keeps them.
func textLimit(kind string) int {
	switch kind {
	case KindRequest:
		return maxBrief
	case KindAnswer:
		return maxAnswer
	case KindError:
		return maxError
	default:
		return maxText
	}
}

// Finish records the run's end: its answer, or the error that ended it.
func (r *Run) Finish(out Outcome) {
	if r == nil {
		return
	}
	now := time.Now()
	if out.Err != nil {
		r.Event(Event{Kind: KindError, Name: errorName(out.Err), Text: errorText(out.Err), At: now})
	} else if answer := strings.TrimSpace(out.Answer); answer != "" {
		r.Event(Event{Kind: KindAnswer, Text: clipRunes(answer, maxAnswer), At: now})
	}
	enqueue(op{kind: opFinish, tenantID: r.tenantID, sessionID: r.id, outcome: out, at: now})
}

// Link ties the run to work it touched (kind "case": a customer_cases row,
// complaint or internal work).
func (r *Run) Link(kind, refID string) {
	if r == nil || kind == "" || refID == "" {
		return
	}
	enqueue(op{kind: opLink, tenantID: r.tenantID, sessionID: r.id,
		link: models.AgentSessionLink{TenantID: r.tenantID, SessionID: r.id, Kind: clipRunes(kind, 24), RefID: clipRunes(refID, 64)}, at: time.Now()})
}

type runKey struct{}

type suppressRecordingKey struct{}

// WithoutRecording keeps in-process tools from creating their own record
// for a turn that must remain in the requesting conversation.
func WithoutRecording(ctx context.Context) context.Context {
	return context.WithValue(ctx, suppressRecordingKey{}, true)
}

// RecordingSuppressed reports whether the runtime excluded this turn.
func RecordingSuppressed(ctx context.Context) bool {
	suppressed, _ := ctx.Value(suppressRecordingKey{}).(bool)
	return suppressed
}

type sourceKey struct{}

// WithSource names where the runs started under ctx come from: the test
// consoles mark their turns SourceConsole. Unmarked runs are chat turns.
func WithSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, sourceKey{}, source)
}

// SourceFrom returns the source set with WithSource, or "".
func SourceFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	source, _ := ctx.Value(sourceKey{}).(string)
	return source
}

// WithRun makes r the run of the work done under ctx.
func WithRun(ctx context.Context, r *Run) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, runKey{}, r)
}

// FromContext returns the run set with WithRun, or nil.
func FromContext(ctx context.Context) *Run {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(runKey{}).(*Run)
	return r
}

// TitleOf is the first line of a request, short enough for a list.
func TitleOf(brief string) string {
	brief = strings.TrimSpace(brief)
	if i := strings.IndexAny(brief, "\r\n"); i >= 0 {
		brief = brief[:i]
	}
	return clipRunes(strings.TrimSpace(brief), maxTitle)
}

// aiErrors names the failures of an AI service that tell staff what to do.
var aiErrors = map[plainerr.Kind]string{
	plainerr.Quota: "ai_quota", plainerr.Refused: "ai_key", plainerr.NoKey: "ai_no_key",
	plainerr.Model: "ai_model", plainerr.Busy: "ai_busy",
}

// upstreamStatus is the HTTP status of the AI service that failed the run, or
// 0. The app's own tool server is not one.
func upstreamStatus(err error) int {
	if status := ai.HTTPStatus(err); status > 0 {
		return status
	}
	if text := err.Error(); !strings.Contains(text, "mcp tools/") {
		return plainerr.Status(text)
	}
	return 0
}

func errorName(err error) string {
	if err == nil {
		return ""
	}
	text, status := err.Error(), upstreamStatus(err)
	kind := plainerr.Classify(text, status)
	name := aiErrors[kind]
	if kind != plainerr.Busy && !plainerr.Lasting(text, status) {
		name = "" // a tool's own refusal, or a backup model failed for another reason
	}
	switch {
	case strings.Contains(text, context.Canceled.Error()):
		return "canceled"
	case name != "":
		return name
	case strings.Contains(text, context.DeadlineExceeded.Error()):
		return "timeout"
	case status > 0:
		return "upstream_error"
	default:
		return "runtime_error"
	}
}

// errorText is what the page may show of an error. An upstream failure (a
// model provider or Langflow answering with an HTTP error) carries the
// service's response body in its message: only its status and the service's
// own short code are kept.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	if status := upstreamStatus(err); status > 0 {
		return "upstream " + plainerr.Code(err.Error(), status)
	}
	return clipRunes(strings.TrimSpace(err.Error()), maxError)
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

// secretKey matches argument names whose values never reach the page.
var secretKey = regexp.MustCompile(`(?i)(token|password|passwd|secret|api[_-]?key|authorization|otp|cookie)`)

// encodeInput keeps a tool's arguments readable: compact JSON with secrets
// masked, cut to maxInput.
func encodeInput(v any) string {
	if v == nil {
		return ""
	}
	var raw []byte
	switch value := v.(type) {
	case json.RawMessage:
		raw = value
	case []byte:
		raw = value
	case string:
		raw = []byte(value)
	default:
		var err error
		if raw, err = json.Marshal(value); err != nil {
			return ""
		}
	}
	var decoded any
	if len(strings.TrimSpace(string(raw))) == 0 {
		return ""
	}
	if json.Unmarshal(raw, &decoded) != nil {
		// Not JSON: its secrets cannot be told apart, so it is not kept.
		return ""
	}
	out, err := json.Marshal(redact(decoded))
	if err != nil || string(out) == "null" || string(out) == "{}" {
		return ""
	}
	return clipRunes(string(out), maxInput)
}

func redact(v any) any {
	switch value := v.(type) {
	case map[string]any:
		for k, item := range value {
			if secretKey.MatchString(k) {
				value[k] = "***"
				continue
			}
			value[k] = redact(item)
		}
		return value
	case []any:
		for i, item := range value {
			value[i] = redact(item)
		}
		return value
	default:
		return value
	}
}
