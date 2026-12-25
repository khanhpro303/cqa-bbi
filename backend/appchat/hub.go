package appchat

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

// Event is one thing that happened in a turn, sent to the member's page.
type Event struct {
	Name string          // step | action | answer
	Data json.RawMessage // what the page needs to show it
}

// maxTurns bounds the answers worked on at once by this server: each holds a
// model call and reads the database the bots answer from.
const maxTurns = 8

// ErrFull: maxTurns answers are being worked on.
var ErrFull = errors.New("app chat: too many turns are running")

// Hub runs turns and lets pages follow them. The zero value is ready.
type Hub struct {
	mu    sync.Mutex
	turns map[string]*Turn
	// starting counts turns whose question is being saved.
	starting int
}

// Turn is a running answer. Its events are kept until it ends, so a page
// that opens the stream late, or again, misses nothing.
type Turn struct {
	owner  Owner
	cancel context.CancelFunc

	mu      sync.Mutex
	events  []Event
	changed chan struct{} // closed and replaced on every event
	ended   bool
	stopped bool
}

// Start runs work in the background for the answer save returns; save runs
// first, and only when there is room. work's context ends with the deadline
// or when the member stops the turn.
func (h *Hub) Start(owner Owner, save func() (messageID string, err error), work func(ctx context.Context, turn *Turn)) error {
	h.mu.Lock()
	if len(h.turns)+h.starting >= maxTurns {
		h.mu.Unlock()
		return ErrFull
	}
	h.starting++
	h.mu.Unlock()
	id, err := save()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starting--
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), TurnTimeout)
	turn := &Turn{owner: owner, cancel: cancel, changed: make(chan struct{})}
	if h.turns == nil {
		h.turns = map[string]*Turn{}
	}
	h.turns[id] = turn
	go func() {
		defer func() {
			if fault := recover(); fault != nil {
				log.Printf("[app-chat] turn %s panicked: %v\n%s", id, fault, debug.Stack())
			}
			cancel()
			turn.end()
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(h.turns, id)
		}()
		work(ctx, turn)
	}()
	return nil
}

// Find returns the member's running turn.
func (h *Hub) Find(owner Owner, messageID string) (*Turn, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	turn, ok := h.turns[messageID]
	if !ok || turn.owner != owner {
		return nil, false
	}
	return turn, true
}

// Emit adds an event; one that does not encode is dropped.
func (t *Turn) Emit(name string, data any) {
	encoded, err := json.Marshal(data)
	if err != nil {
		log.Printf("[app-chat] event %s: %v", name, err)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.events = append(t.events, Event{Name: name, Data: encoded})
	close(t.changed)
	t.changed = make(chan struct{})
}

// Stop ends the turn for the member.
func (t *Turn) Stop() {
	t.mu.Lock()
	t.stopped = true
	t.mu.Unlock()
	t.cancel()
}

// StoppedByMember reports whether Stop ended the turn.
func (t *Turn) StoppedByMember() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopped
}

func (t *Turn) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ended {
		t.ended = true
		close(t.changed)
	}
}

// After returns the events from position n on. With none yet it returns a
// channel that closes on the next one; ended says that no more will come.
func (t *Turn) After(n int) (events []Event, more <-chan struct{}, ended bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n < len(t.events) {
		events = append(events, t.events[n:]...)
	}
	return events, t.changed, t.ended
}

// Wait is how long a page asks the database for an answer another server is
// working on.
const Wait = time.Second
