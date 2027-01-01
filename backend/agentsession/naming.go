package agentsession

import (
	"cmp"
	"context"
	"log"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// A run stands on the page under a short name of its topic. Work that has a
// name of its own keeps it; any other run starts under the first line of what
// was asked, and the app's naming model (EnableNaming) replaces that line
// beside the run: the run never waits for its name, and without one it keeps
// the line. Runs recorded before this keep theirs.

// NameRequest is what a run is named after.
type NameRequest struct {
	TenantID string
	// Ask is what the person wrote, Before the name of their run just before it
	// in the same chat: what a short follow-up is about.
	Ask, Before string
	// Meta says whose run it is, for the cost logs.
	Meta Meta
}

// Namer answers a short name, or "" when it has none.
type Namer func(ctx context.Context, r NameRequest) string

const (
	// maxNamings bounds the runs named at once; the others wait their turn.
	maxNamings = 8
	// namingTimeout bounds one naming with its wait.
	namingTimeout = 30 * time.Second
	// followUpWithin: a message this long after the one before it is taken as
	// a subject of its own.
	followUpWithin = 30 * time.Minute
	// sameTaskWithin: a run on a task reads the name its earlier runs got.
	sameTaskWithin = 7 * 24 * time.Hour
)

type naming struct {
	name  Namer
	slots chan struct{}
	// inline names on the caller's goroutine (tests).
	inline bool
}

var namer atomic.Pointer[naming]

// EnableNaming has the runs recorded from now on named by name. nil stops it.
func EnableNaming(name Namer) {
	if name == nil {
		namer.Store(nil)
		return
	}
	namer.Store(&naming{name: name, slots: make(chan struct{}, maxNamings)})
}

// NameLater runs work with the app's namer, beside the caller. Stores of their
// own runs (browser tasks) name them with it. Without a namer nothing runs.
func NameLater(work func(ctx context.Context, name Namer)) {
	n := namer.Load()
	if n == nil {
		return
	}
	run := func() {
		defer func() {
			if fault := recover(); fault != nil {
				log.Printf("[agentsession] naming panicked: %v\n%s", fault, debug.Stack())
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), namingTimeout)
		defer cancel()
		select {
		case n.slots <- struct{}{}:
			defer func() { <-n.slots }()
		case <-ctx.Done():
			return
		}
		work(ctx, n.name)
	}
	if n.inline {
		run()
		return
	}
	go run()
}

type askKey struct{}

type asked struct{ ask, title string }

// WithAsk says what the person wrote, for a caller that hands the agent a text
// composed around it, and the name the work already has ("" for none). The
// runs started under ctx are listed by them.
func WithAsk(ctx context.Context, ask, title string) context.Context {
	return context.WithValue(ctx, askKey{}, asked{ask, title})
}

// AskFrom returns what WithAsk set, or "".
func AskFrom(ctx context.Context) (ask, title string) {
	if ctx == nil {
		return "", ""
	}
	a, _ := ctx.Value(askKey{}).(asked)
	return a.ask, a.title
}

// asked is what the person wrote: the whole request where nobody said.
func (m Meta) asked() string {
	return cmp.Or(strings.TrimSpace(m.Ask), strings.TrimSpace(m.Brief))
}

// firstTitle is what a run is listed under when it starts.
func (m Meta) firstTitle() string {
	return cmp.Or(TitleOf(m.Title), TitleOf(m.asked()))
}

// nameRun has the run o started named, unless its work has a name or nothing
// was asked.
func (w *writer) nameRun(o op) {
	first := o.meta.firstTitle()
	if first == "" || TitleOf(o.meta.Title) != "" {
		return
	}
	NameLater(func(ctx context.Context, name Namer) {
		before, known, err := earlierName(w.db.WithContext(ctx), o, first)
		if err != nil {
			log.Printf("[agentsession] read what session %s follows: %v", o.sessionID, err)
			return
		}
		title := known
		if title == "" {
			title = TitleOf(name(ctx, NameRequest{TenantID: o.tenantID, Ask: o.meta.asked(), Before: before, Meta: o.meta}))
		}
		if title != "" && title != first {
			enqueue(op{kind: opName, tenantID: o.tenantID, sessionID: o.sessionID, title: title, first: first})
		}
	})
}

// earlierName reads the same person's run before o's in its chat: before is its
// name, for the namer, and known the name to take as it is, for another run on the same
// task or a run that was named already (a retry). A viewer may be kept from the
// runs of one kind of agent (Recorded.KindPermissions), so only a run of this
// one's kind is read: what it was about must not come out in this name.
func earlierName(db *gorm.DB, o op, first string) (before, known string, err error) {
	var run models.AgentSession
	if err := db.Select("id", "source", "title", "agent_id", "agent_key", "conversation_key", "requester_id", "started_at").
		Where("tenant_id = ? AND id = ?", o.tenantID, o.sessionID).Take(&run).Error; err != nil {
		return "", "", err
	}
	if run.Title != first {
		return "", run.Title, nil
	}
	if run.ConversationKey == "" {
		return "", "", nil
	}
	within := followUpWithin
	if run.Source == SourceTask {
		within = sameTaskWithin
	}
	kind := db.Model(&models.AIAgent{}).Select("kind").Where("tenant_id = ? AND id = ?", o.tenantID, run.AgentID)
	kin := db.Model(&models.AIAgent{}).Select("id").Where("tenant_id = ? AND kind = (?)", o.tenantID, kind)
	var earlier []models.AgentSession
	if err := db.Select("title", "brief").
		Where("tenant_id = ? AND updated_at >= ? AND id <> ? AND started_at <= ?", o.tenantID, run.StartedAt.Add(-within), run.ID, run.StartedAt).
		Where("conversation_key = ? AND source = ? AND requester_id = ?", run.ConversationKey, run.Source, run.RequesterID).
		Where("(agent_id = ? AND agent_key = ?) OR agent_id IN (?)", run.AgentID, run.AgentKey, kin).
		Order("updated_at DESC").Limit(1).Find(&earlier).Error; err != nil || len(earlier) == 0 {
		return "", "", err
	}
	last := earlier[0]
	if run.Source != SourceTask {
		return last.Title, "", nil
	}
	// Not the heading of the task's own text, under which runs were listed
	// before they had names.
	if last.Title != first && last.Title != TitleOf(last.Brief) {
		known = last.Title
	}
	return "", known, nil
}

// nameSession puts the name in place of the first line, which is still there
// unless something else named the run. The run keeps its place in the list.
func nameSession(db *gorm.DB, o op) error {
	return db.Model(&models.AgentSession{}).Where("tenant_id = ? AND id = ? AND title = ?", o.tenantID, o.sessionID, o.first).
		UpdateColumn("title", o.title).Error
}
