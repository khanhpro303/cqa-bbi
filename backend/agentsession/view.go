package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Session is an agent run as the page shows it, whichever provider holds it.
type Session struct {
	// ID is "<provider>:<id>".
	ID        string   `json:"id"`
	Source    string   `json:"source"`
	Runtime   string   `json:"runtime,omitempty"`
	Status    string   `json:"status"`
	Title     string   `json:"title"`
	Brief     string   `json:"brief,omitempty"`
	Answer    string   `json:"answer,omitempty"`
	Error     string   `json:"error,omitempty"`
	Agent     AgentRef `json:"agent"`
	Requester *Person  `json:"requester,omitempty"`
	Group     *Ref     `json:"group,omitempty"`
	// InGroup: it was asked in a group chat. A person who writes alone may still
	// have a Group, the one they buy for.
	InGroup      bool       `json:"in_group,omitempty"`
	Channel      *Ref       `json:"channel,omitempty"`
	CustomerCode string     `json:"customer_code,omitempty"`
	Works        []Work     `json:"works"`
	ToolCalls    int        `json:"tool_calls"`
	ToolErrors   int        `json:"tool_errors"`
	Usage        *Usage     `json:"usage,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	// Target is what the run works on (a browser task's entry page).
	Target *Target `json:"target,omitempty"`
	// Plan is the run's checklist, when it plans (browser tasks).
	Plan []PlanItem `json:"plan,omitempty"`
	// Actions are what the viewer may do now (approve, acknowledge...).
	Actions []Action `json:"actions,omitempty"`
	// Deletable: the viewer may delete this run now (it has ended and the
	// viewer may manage its agent). See Deleter.
	Deletable bool `json:"deletable,omitempty"`
	// StepsPruned: retention dropped the run's steps; the run is kept.
	StepsPruned bool `json:"steps_pruned,omitempty"`

	// For enrichment: filled by providers, resolved by the hub.
	ZaloGroupID string   `json:"-"`
	CaseIDs     []string `json:"-"`
}

// AgentRef names the agent of a run.
type AgentRef struct {
	ID    string `json:"id,omitempty"`
	Key   string `json:"key,omitempty"`
	Name  string `json:"name,omitempty"`
	Model string `json:"model,omitempty"`
	Tier  string `json:"tier,omitempty"`
	// Setup is the id of what the agent was given for this run (Setups);
	// empty when it was not kept.
	Setup string `json:"setup,omitempty"`
}

// Person is who asked. Kind: customer | staff | user (a web user).
type Person struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Avatar string `json:"avatar,omitempty"` // web users only (db.UserAvatars); the API reads others' from their channel
}

// Ref names a channel or a group.
type Ref struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	Type string `json:"type,omitempty"`
}

// Work is a complaint or an internal work item the run touched.
type Work struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Status string `json:"status,omitempty"`
	Code   string `json:"code,omitempty"`
}

// Usage is what a run cost.
type Usage struct {
	InputTokens  int      `json:"input_tokens,omitempty"`
	OutputTokens int      `json:"output_tokens,omitempty"`
	TotalTokens  int      `json:"total_tokens,omitempty"`
	CostUSD      *float64 `json:"cost_usd,omitempty"`
}

// Target is the page or object a run works on.
type Target struct {
	URL string `json:"url,omitempty"`
}

// PlanItem is one item of a run's checklist.
type PlanItem struct {
	Key       string          `json:"key"`
	Title     string          `json:"title"`
	Status    string          `json:"status"`
	Detail    string          `json:"detail,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	Attempts  int             `json:"attempts,omitempty"`
	ToolCalls int             `json:"tool_calls,omitempty"`
	Current   bool            `json:"current,omitempty"`
}

// Action is something the viewer may do on a run now: the page sends Body
// (with the Input field filled in) to Path under the tenant's API.
type Action struct {
	Key    string         `json:"key"`
	Style  string         `json:"style,omitempty"`
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   map[string]any `json:"body,omitempty"`
	Input  *ActionInput   `json:"input,omitempty"`
}

// ActionInput is a text the viewer types for an action.
type ActionInput struct {
	Field    string `json:"field"`
	Max      int    `json:"max"`
	Required bool   `json:"required"`
}

// EventView is one step of a run as the page shows it.
type EventView struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	Kind       string    `json:"kind"`
	Name       string    `json:"name,omitempty"`
	Tool       string    `json:"tool,omitempty"`
	Status     string    `json:"status,omitempty"`
	DurationMS int       `json:"duration_ms,omitempty"`
	Text       string    `json:"text,omitempty"`
	Input      any       `json:"input,omitempty"`
	Output     string    `json:"output,omitempty"`
	// Step groups the events of one plan item (PlanItem.Key).
	Step string `json:"step,omitempty"`
}

// Viewer is who reads: providers show only what Can allows.
type Viewer struct {
	TenantID string
	UserID   string
	// Can reports a tenant permission ("ai_agent_management", "w").
	Can func(permission, action string) bool
}

// Allowed reports a permission, false without a checker.
func (v Viewer) Allowed(permission, action string) bool {
	return v.Can != nil && v.Can(permission, action)
}

// States filter runs.
const (
	StateActive    = "active"    // queued, running, waiting
	StateAttention = "attention" // waiting for a person, needs review
	StateDone      = "done"
	StateFailed    = "failed"
)

// Query selects runs, newest first.
type Query struct {
	Source  string
	State   string
	AgentID string
	Text    string
	Before  *Cursor
	Limit   int
}

// Cursor is where a page of runs ends.
type Cursor struct {
	At time.Time `json:"at"`
	ID string    `json:"id"`
}

// Ties says which of a provider's rows at the cursor's own time come next.
type Ties int

const (
	// TiesNone: none (this provider sorts after the cursor's).
	TiesNone Ties = iota
	// TiesBelow: those with a local id below the cursor's (same provider).
	TiesBelow
	// TiesAll: all of them (this provider sorts before the cursor's).
	TiesAll
)

// Bound is the cursor as provider sees it: the next page holds its rows
// with updated_at < at, and those at = at that ties allows. Pages are
// ordered by updated_at, then by "<provider>:<id>", both descending.
func (c *Cursor) Bound(provider string) (at time.Time, tieID string, ties Ties, ok bool) {
	if c == nil {
		return time.Time{}, "", TiesNone, false
	}
	name, local, _ := strings.Cut(c.ID, ":")
	switch {
	case name == provider:
		return c.At, local, TiesBelow, true
	case provider+":" < name+":":
		return c.At, "", TiesAll, true
	default:
		return c.At, "", TiesNone, true
	}
}

// After keeps provider's rows that come after the cursor, for a table with
// updated_at and id columns. "All ties" is updated_at <= at: no sentinel id,
// whose order would depend on the column's collation.
func (c *Cursor) After(db *gorm.DB, provider string) *gorm.DB {
	at, tie, ties, ok := c.Bound(provider)
	switch {
	case !ok:
		return db
	case ties == TiesAll:
		return db.Where("updated_at <= ?", at)
	case ties == TiesBelow:
		return db.Where("updated_at < ? OR (updated_at = ? AND id < ?)", at, at, tie)
	default:
		return db.Where("updated_at < ?", at)
	}
}

// SourceInfo describes a kind of run a provider serves to a viewer.
type SourceInfo struct {
	Key       string `json:"key"`
	CanCreate bool   `json:"can_create,omitempty"`
}

// Provider serves the runs of one store.
type Provider interface {
	Name() string
	Sources(ctx context.Context, v Viewer) []SourceInfo
	// List returns at most q.Limit runs before q.Before, newest first
	// (updated_at, then local id, descending), with local ids.
	List(ctx context.Context, v Viewer, q Query) ([]Session, error)
	// Get returns one run (by local id) and its steps in order.
	Get(ctx context.Context, v Viewer, id string) (*Session, []EventView, error)
}

// Deleter is a Provider whose runs a viewer may delete. Providers mark
// such runs Deletable when they list them; Delete checks again, in the
// same statement that deletes, so a run that started again is kept.
type Deleter interface {
	// Delete removes the runs among ids (local ids) that the viewer may
	// delete and that have ended, and returns the ids it removed.
	Delete(ctx context.Context, v Viewer, ids []string) ([]string, error)
}

// ErrNotFound means no run with that id is visible to the viewer.
var ErrNotFound = errors.New("agent session not found")

// Hub reads runs from every provider.
type Hub struct {
	Providers []Provider
	// Enrich names agents, chats, groups, people and work (Enricher).
	Enrich func(ctx context.Context, tenantID string, sessions []*Session)
}

// Page is a page of runs.
type Page struct {
	Sessions []Session    `json:"sessions"`
	Next     *Cursor      `json:"next"`
	Sources  []SourceInfo `json:"sources"`
}

const (
	defaultLimit = 30
	maxLimit     = 100
	// MaxDeleteIDs bounds one delete by ids; MaxDeleteMatching one delete
	// by filter (a larger set is deleted over several requests).
	MaxDeleteIDs      = 200
	MaxDeleteMatching = 5000
)

// List merges the providers' runs, newest first.
func (h Hub) List(ctx context.Context, v Viewer, q Query) (Page, error) {
	return h.page(ctx, v, q, true)
}

func (h Hub) page(ctx context.Context, v Viewer, q Query, enrich bool) (Page, error) {
	if q.Limit <= 0 {
		q.Limit = defaultLimit
	}
	q.Limit = min(q.Limit, maxLimit)
	page := Page{Sessions: []Session{}, Sources: []SourceInfo{}}
	var all []Session
	for _, p := range h.Providers {
		sources := p.Sources(ctx, v)
		page.Sources = append(page.Sources, sources...)
		if q.Source != "" && !servesSource(sources, q.Source) {
			continue
		}
		fetch := q
		fetch.Limit = q.Limit + 1
		rows, err := p.List(ctx, v, fetch)
		if err != nil {
			return Page{}, err
		}
		for _, s := range rows {
			s.ID = p.Name() + ":" + s.ID
			all = append(all, s)
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].UpdatedAt.Equal(all[j].UpdatedAt) {
			return all[i].UpdatedAt.After(all[j].UpdatedAt)
		}
		return all[i].ID > all[j].ID
	})
	if len(all) > q.Limit {
		last := all[q.Limit-1]
		page.Next = &Cursor{At: last.UpdatedAt, ID: last.ID}
		all = all[:q.Limit]
	}
	ptrs := make([]*Session, len(all))
	for i := range all {
		ptrs[i] = &all[i]
	}
	if h.Enrich != nil && enrich {
		h.Enrich(ctx, v.TenantID, ptrs)
	}
	page.Sessions = all
	return page, nil
}

// Delete removes runs by "<provider>:<id>" from the providers that can
// delete them, and returns the ids it removed. Runs still at work and runs
// the viewer may not manage are kept.
func (h Hub) Delete(ctx context.Context, v Viewer, ids []string) ([]string, error) {
	byProvider := map[string][]string{}
	for _, id := range ids {
		if name, local, ok := strings.Cut(id, ":"); ok && local != "" {
			byProvider[name] = append(byProvider[name], local)
		}
	}
	deleted := []string{}
	for _, p := range h.Providers {
		d, ok := p.(Deleter)
		local := byProvider[p.Name()]
		if !ok || len(local) == 0 {
			continue
		}
		for start := 0; start < len(local); start += MaxDeleteIDs {
			gone, err := d.Delete(ctx, v, local[start:min(start+MaxDeleteIDs, len(local))])
			for _, id := range gone {
				deleted = append(deleted, p.Name()+":"+id)
			}
			if err != nil {
				return deleted, err
			}
		}
	}
	return deleted, nil
}

// Bulk is what a delete by filter found or removed.
type Bulk struct {
	// Count is how many runs were (or, on a dry run, would be) deleted.
	Count int `json:"count"`
	// More: more runs match than one request deletes.
	More bool `json:"more"`
	// Deleted are the removed runs' ids (not on a dry run).
	Deleted []string `json:"-"`
}

// DeleteMatching deletes the runs q selects, as List shows them, that the
// viewer may delete: at most limit, the newest first. q.Before bounds the
// set (the time the viewer looked), so runs that arrive meanwhile stay.
// A dry run only counts them.
func (h Hub) DeleteMatching(ctx context.Context, v Viewer, q Query, limit int, dryRun bool) (Bulk, error) {
	limit = min(max(limit, 1), MaxDeleteMatching)
	q.Limit = maxLimit
	var ids []string
	more := false
collect:
	for {
		page, err := h.page(ctx, v, q, false)
		if err != nil {
			return Bulk{}, err
		}
		for _, s := range page.Sessions {
			if !s.Deletable {
				continue
			}
			if len(ids) == limit {
				more = true
				break collect
			}
			ids = append(ids, s.ID)
		}
		if page.Next == nil {
			break
		}
		q.Before = page.Next
	}
	if dryRun {
		return Bulk{Count: len(ids), More: more}, nil
	}
	deleted, err := h.Delete(ctx, v, ids)
	return Bulk{Count: len(deleted), More: more, Deleted: deleted}, err
}

// Get reads one run by its "<provider>:<id>".
func (h Hub) Get(ctx context.Context, v Viewer, id string) (*Session, []EventView, error) {
	name, local, ok := strings.Cut(id, ":")
	if !ok || local == "" {
		return nil, nil, ErrNotFound
	}
	for _, p := range h.Providers {
		if p.Name() != name {
			continue
		}
		s, events, err := p.Get(ctx, v, local)
		if err != nil || s == nil {
			if err == nil {
				err = ErrNotFound
			}
			return nil, nil, err
		}
		s.ID = name + ":" + s.ID
		if h.Enrich != nil {
			h.Enrich(ctx, v.TenantID, []*Session{s})
		}
		if events == nil {
			events = []EventView{}
		}
		return s, events, nil
	}
	return nil, nil, ErrNotFound
}

func servesSource(sources []SourceInfo, key string) bool {
	for _, s := range sources {
		if s.Key == key {
			return true
		}
	}
	return false
}

// DecodeInput returns stored arguments as JSON when they are JSON.
func DecodeInput(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if json.Valid([]byte(raw)) {
		return json.RawMessage(raw)
	}
	return raw
}
