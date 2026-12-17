package agentsession

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/realtime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EventSessionsUpdated is the realtime signal the page refreshes on.
const EventSessionsUpdated = "agent_sessions_updated"

const (
	queueSize = 4096
	// A session keeps at most this many events; a runaway loop is cut.
	maxEventsPerSession = 400
	// Signals per tenant: at most one per interval, the last one never lost.
	publishInterval = 1500 * time.Millisecond
	publishTimeout  = 2 * time.Second
	pruneInterval   = time.Hour
	// DefaultRetentionDays applies without AGENT_SESSION_RETENTION_DAYS.
	DefaultRetentionDays = 14
)

type opKind int

const (
	opStart opKind = iota
	opAttach
	opEvent
	opFinish
	opLink
)

type op struct {
	kind      opKind
	tenantID  string
	sessionID string
	meta      Meta
	event     models.AgentSessionEvent
	outcome   Outcome
	link      models.AgentSessionLink
	at        time.Time
}

type writer struct {
	db        *gorm.DB
	queue     chan op
	retention time.Duration
	publish   func(context.Context, string, string)
	// inline publishes on the writer's goroutine (tests).
	inline  bool
	dropped atomic.Int64
	pruning atomic.Bool

	counts      map[string]int
	lastPublish map[string]time.Time
	pending     map[string]bool
}

var (
	active   atomic.Pointer[writer]
	enableMu sync.Mutex
)

func enabled() bool { return active.Load() != nil }

// Enable starts recording to db until ctx ends. While a writer runs,
// calling it again changes nothing.
func Enable(ctx context.Context, db *gorm.DB) {
	if db == nil {
		return
	}
	enableMu.Lock()
	defer enableMu.Unlock()
	if active.Load() != nil {
		return
	}
	w := newWriter(db)
	active.Store(w)
	go w.run(ctx)
}

func newWriter(db *gorm.DB) *writer {
	days := DefaultRetentionDays
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("AGENT_SESSION_RETENTION_DAYS"))); err == nil && v > 0 {
		days = v
	}
	return &writer{
		db: db, queue: make(chan op, queueSize), retention: time.Duration(days) * 24 * time.Hour,
		publish: realtime.Publish, counts: map[string]int{}, lastPublish: map[string]time.Time{}, pending: map[string]bool{},
	}
}

func enqueue(o op) {
	w := active.Load()
	if w == nil {
		return
	}
	select {
	case w.queue <- o:
	default:
		// Never hold up a customer's reply for a log line.
		if n := w.dropped.Add(1); n == 1 || n%500 == 0 {
			log.Printf("[agentsession] queue full: %d records dropped", n)
		}
	}
}

func (w *writer) run(ctx context.Context) {
	tick := time.NewTicker(publishInterval)
	defer tick.Stop()
	prune := time.NewTimer(time.Minute)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			// Stop taking records, then write what is queued.
			active.CompareAndSwap(w, nil)
			w.drain()
			return
		case o := <-w.queue:
			w.apply(o)
		case <-tick.C:
			w.flushSignals(false)
		case <-prune.C:
			// Pruning runs beside the writer so a large delete never stalls
			// the queue; one prune at a time.
			if w.pruning.CompareAndSwap(false, true) {
				go func() {
					defer w.pruning.Store(false)
					w.prune()
				}()
			}
			prune.Reset(pruneInterval)
		}
	}
}

// drain writes what is queued when the process stops, briefly.
func (w *writer) drain() {
	deadline := time.After(3 * time.Second)
	for {
		select {
		case o := <-w.queue:
			w.apply(o)
		case <-deadline:
			return
		default:
			w.flushSignals(true)
			return
		}
	}
}

func (w *writer) apply(o op) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := w.db.WithContext(ctx)
	var err error
	switch o.kind {
	case opStart:
		err = upsertSession(db, o, true)
	case opAttach:
		err = upsertSession(db, o, false)
	case opEvent:
		err = w.addEvent(db, o)
	case opFinish:
		err = finishSession(db, o)
	case opLink:
		o.link.CreatedAt = o.at
		err = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&o.link).Error
	}
	if err != nil {
		log.Printf("[agentsession] write %d for session %s: %v", o.kind, o.sessionID, err)
		return
	}
	w.signal(o.tenantID)
}

// fillEmpty keeps a value already recorded and fills one that was not.
func fillEmpty(column string) clause.Expr {
	return gorm.Expr("CASE WHEN " + column + " = '' THEN VALUES(" + column + ") ELSE " + column + " END")
}

var metaColumns = []string{
	"source", "runtime", "agent_id", "agent_key", "tier", "model", "flow_id", "title", "channel_id", "conversation_key",
	"turn_id", "requester_id", "requester_name", "customer_code", "group_id", "group_name", "zalo_group_id",
}

func upsertSession(db *gorm.DB, o op, start bool) error {
	m := o.meta
	row := models.AgentSession{
		ID: o.sessionID, TenantID: o.tenantID, Source: clipRunes(m.Source, 24), Runtime: clipRunes(m.Runtime, 24),
		AgentID: clipRunes(m.AgentID, 36), AgentKey: clipRunes(m.AgentKey, 64), Tier: clipRunes(m.Tier, 16),
		Model: clipRunes(m.Model, 160), FlowID: clipRunes(m.FlowID, 64), Status: StatusRunning,
		Title: TitleOf(m.Brief), Brief: clipRunes(strings.TrimSpace(m.Brief), maxBrief),
		ChannelID: clipRunes(m.ChannelID, 36), ConversationKey: clipRunes(m.ConversationKey, 191), TurnID: clipRunes(m.TurnID, 64),
		RequesterID: clipRunes(m.RequesterID, 128), RequesterName: clipRunes(m.RequesterName, 255),
		CustomerCode: clipRunes(m.CustomerCode, 64), GroupID: clipRunes(m.GroupID, 64), GroupName: clipRunes(m.GroupName, 255),
		ZaloGroupID: clipRunes(m.ZaloGroupID, 128), StartedAt: o.at, UpdatedAt: o.at,
	}
	if row.AgentID == "" && row.AgentKey != "" {
		// A Langflow run knows its agent by key: keep the agent's id too, so
		// a later agent that reuses the key never inherits these runs.
		var ids []string
		if err := db.Model(&models.AIAgent{}).Where("tenant_id = ? AND `key` = ?", row.TenantID, row.AgentKey).
			Limit(1).Pluck("id", &ids).Error; err == nil && len(ids) == 1 {
			row.AgentID = ids[0]
		}
	}
	if !start {
		// A tool call no runtime started (a lone MCP call) is a finished
		// run; a runtime's Start, before or after, makes it running.
		ended := o.at
		row.Status, row.EndedAt = StatusSucceeded, &ended
	}
	set := clause.Set{{Column: clause.Column{Name: "updated_at"}, Value: gorm.Expr("GREATEST(updated_at, VALUES(updated_at))")}}
	for _, column := range metaColumns {
		set = append(set, clause.Assignment{Column: clause.Column{Name: column}, Value: fillEmpty(column)})
	}
	set = append(set, clause.Assignment{Column: clause.Column{Name: "brief"},
		Value: gorm.Expr("CASE WHEN brief IS NULL OR brief = '' THEN VALUES(brief) ELSE brief END")})
	if start {
		// A retry of the same turn (same token) runs again.
		set = append(set,
			clause.Assignment{Column: clause.Column{Name: "status"}, Value: StatusRunning},
			clause.Assignment{Column: clause.Column{Name: "error"}, Value: ""},
			clause.Assignment{Column: clause.Column{Name: "ended_at"}, Value: gorm.Expr("NULL")},
		)
	}
	return db.Clauses(clause.OnConflict{DoUpdates: set}).Create(&row).Error
}

func (w *writer) addEvent(db *gorm.DB, o op) error {
	if len(w.counts) > 20000 {
		w.counts = map[string]int{}
	}
	w.counts[o.sessionID]++
	if w.counts[o.sessionID] > maxEventsPerSession {
		return nil
	}
	row := o.event
	if err := db.Create(&row).Error; err != nil {
		return err
	}
	updates := map[string]any{"updated_at": gorm.Expr("GREATEST(updated_at, ?)", o.at)}
	if row.Kind == KindTool {
		updates["tool_calls"] = gorm.Expr("tool_calls + 1")
		if row.Status == StatusError || row.Status == StatusBlocked {
			updates["tool_errors"] = gorm.Expr("tool_errors + 1")
		}
	}
	return db.Model(&models.AgentSession{}).Where("id = ?", o.sessionID).Updates(updates).Error
}

func finishSession(db *gorm.DB, o op) error {
	out := o.outcome
	updates := map[string]any{
		"status": StatusSucceeded, "ended_at": o.at, "updated_at": gorm.Expr("GREATEST(updated_at, ?)", o.at),
		"answer": clipRunes(strings.TrimSpace(out.Answer), maxAnswer),
	}
	if out.Err != nil {
		updates["status"], updates["error"] = StatusFailed, clipRunes(errorText(out.Err), 255)
	}
	if out.InputTokens > 0 || out.OutputTokens > 0 {
		updates["input_tokens"], updates["output_tokens"] = out.InputTokens, out.OutputTokens
	}
	if out.CostUSD != nil {
		updates["cost_usd"] = *out.CostUSD
	}
	if model := modelLabel(out.Provider, out.Model); model != "" {
		updates["model"] = clipRunes(model, 160)
	}
	return db.Model(&models.AgentSession{}).Where("id = ?", o.sessionID).Updates(updates).Error
}

// modelLabel names a model as "provider/model".
func modelLabel(provider, model string) string {
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	switch {
	case provider == "" || model == "":
		return provider + model
	case strings.HasPrefix(model, provider+"/"):
		return model
	default:
		return provider + "/" + model
	}
}

// ModelLabel is modelLabel for writers that label a run before it ends.
func ModelLabel(provider, model string) string { return modelLabel(provider, model) }

func (w *writer) signal(tenantID string) {
	if tenantID == "" {
		return
	}
	if time.Since(w.lastPublish[tenantID]) < publishInterval {
		w.pending[tenantID] = true
		return
	}
	w.lastPublish[tenantID] = time.Now()
	delete(w.pending, tenantID)
	w.emit(tenantID)
}

// emit sends the page's refresh signal off the writer's goroutine, with a
// deadline: a slow Redis never holds up the records.
func (w *writer) emit(tenantID string) {
	if w.publish == nil {
		return
	}
	send := func() {
		ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
		defer cancel()
		w.publish(ctx, tenantID, EventSessionsUpdated)
	}
	if w.inline {
		send()
		return
	}
	go send()
}

func (w *writer) flushSignals(all bool) {
	for tenantID := range w.pending {
		if all || time.Since(w.lastPublish[tenantID]) >= publishInterval {
			w.lastPublish[tenantID] = time.Now()
			delete(w.pending, tenantID)
			w.emit(tenantID)
		}
	}
	if len(w.lastPublish) > 5000 {
		w.lastPublish = map[string]time.Time{}
	}
}

// prune drops sessions older than the retention with their events and
// links, a batch at a time so a large backlog never holds the tables, then
// events and links left without a session (written after it was pruned).
func (w *writer) prune() {
	cutoff := time.Now().Add(-w.retention)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db := w.db.WithContext(ctx)
	for range 50 {
		var rows []models.AgentSession
		if err := db.Select("id", "tenant_id").Where("updated_at < ?", cutoff).Limit(500).Find(&rows).Error; err != nil {
			log.Printf("[agentsession] prune: %v", err)
			return
		}
		if len(rows) == 0 {
			break
		}
		byTenant := map[string][]string{}
		for _, row := range rows {
			byTenant[row.TenantID] = append(byTenant[row.TenantID], row.ID)
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			for tenantID, ids := range byTenant {
				// tenant_id first: the delete walks the (tenant, session) index.
				for _, model := range []any{&models.AgentSessionEvent{}, &models.AgentSessionLink{}} {
					if err := tx.Where("tenant_id = ? AND session_id IN ?", tenantID, ids).Delete(model).Error; err != nil {
						return err
					}
				}
				if err := tx.Where("id IN ?", ids).Delete(&models.AgentSession{}).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			log.Printf("[agentsession] prune: %v", err)
			return
		}
		if len(rows) < 500 {
			break
		}
	}
	for _, step := range []struct {
		model  any
		column string
	}{{&models.AgentSessionEvent{}, "at"}, {&models.AgentSessionLink{}, "created_at"}} {
		if err := db.Where(step.column+" < ?", cutoff).Limit(5000).Delete(step.model).Error; err != nil {
			log.Printf("[agentsession] prune: %v", err)
		}
	}
}
