package appchat

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHubReplaysAndEnds(t *testing.T) {
	var hub Hub
	owner := Owner{"tenant", "user"}
	proceed := make(chan struct{})
	if err := hub.Start(owner, func() (string, error) { return "answer", nil }, func(_ context.Context, turn *Turn) {
		turn.Emit("step", 1)
		<-proceed
		turn.Emit("step", 2)
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := hub.Find(Owner{"tenant", "someone else"}, "answer"); ok {
		t.Error("a colleague can follow the turn")
	}
	turn, ok := hub.Find(owner, "answer")
	if !ok {
		t.Fatal("the turn is not found")
	}
	// Two pages, one of them late, read the same events.
	for range 2 {
		if string(first(t, turn, 0)) != "1" {
			t.Error("the first event is missing")
		}
	}
	close(proceed)
	if string(first(t, turn, 1)) != "2" {
		t.Error("the second event is missing")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		events, more, ended := turn.After(0)
		if ended {
			if len(events) != 2 {
				t.Errorf("events after the end = %d", len(events))
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the turn does not end")
		}
		<-more
	}
	turn.Emit("step", 3)
	if events, _, _ := turn.After(0); len(events) != 2 {
		t.Error("an event after the end was kept")
	}
	for range 100 {
		if _, ok := hub.Find(owner, "answer"); !ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("a finished turn stays in the hub")
}

func first(t *testing.T, turn *Turn, from int) []byte {
	t.Helper()
	for {
		events, more, ended := turn.After(from)
		if len(events) > 0 {
			return events[0].Data
		}
		if ended {
			t.Fatal("the turn ended early")
		}
		select {
		case <-more:
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
	}
}

func TestHubStopAndRoom(t *testing.T) {
	var hub Hub
	owner := Owner{"tenant", "user"}
	stopped := make(chan bool, 1)
	id := func(name string) func() (string, error) { return func() (string, error) { return name, nil } }
	if err := hub.Start(owner, id("a"), func(ctx context.Context, turn *Turn) {
		<-ctx.Done()
		stopped <- turn.StoppedByMember()
	}); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("not saved")
	if err := hub.Start(owner, func() (string, error) { return "", refused }, nil); !errors.Is(err, refused) {
		t.Errorf("a question that was not saved: %v", err)
	}
	hold := make(chan struct{})
	for i := range maxTurns - 1 {
		if err := hub.Start(owner, id(string(rune('b'+i))), func(context.Context, *Turn) { <-hold }); err != nil {
			t.Fatal(err)
		}
	}
	saved := false
	if err := hub.Start(owner, func() (string, error) { saved = true; return "z", nil }, nil); !errors.Is(err, ErrFull) || saved {
		t.Errorf("over the limit: %v, saved %t", err, saved)
	}
	close(hold)
	turn, _ := hub.Find(owner, "a")
	turn.Stop()
	select {
	case byMember := <-stopped:
		if !byMember {
			t.Error("the stop is not known as the member's")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn was not stopped")
	}
	// A turn that panics gives its place back.
	done := make(chan struct{})
	for range 100 {
		if err := hub.Start(owner, id("p"), func(context.Context, *Turn) { defer close(done); panic("fixture") }); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	<-done
	for range 100 {
		if _, ok := hub.Find(owner, "p"); !ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("a turn that panicked stays in the hub")
}
