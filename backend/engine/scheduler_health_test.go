package engine

import (
	"testing"
	"time"

	"github.com/go-co-op/gocron/v2"
)

func TestSchedulerAlive(t *testing.T) {
	inner, err := gocron.NewScheduler()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inner.NewJob(gocron.DurationJob(time.Hour), gocron.NewTask(func() {})); err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{scheduler: inner}

	if s.alive(time.Now()) {
		t.Fatal("a scheduler that was not started counts as alive")
	}
	inner.Start()
	if !s.alive(time.Now()) {
		t.Fatal("a running scheduler counts as stopped")
	}
	if s.alive(time.Now().Add(2 * time.Hour)) {
		t.Fatal("a scheduler long past its next run counts as alive")
	}
	if err := inner.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if s.alive(time.Now()) {
		t.Fatal("a shut down scheduler counts as alive")
	}
}
