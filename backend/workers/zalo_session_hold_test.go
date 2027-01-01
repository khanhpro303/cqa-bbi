package workers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The members of a Zalo OA group share one session. It closes after the
// channel's own silence, counted from the last answer, and not while the turn
// of one of them is still collected or tried.
func TestZaloOASessionHoldInGroup(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, saved := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = saved; _ = client.Close() })
	const ttl = 3 * time.Minute // a timeout of two minutes
	key, id := engine.BuildSessionKey(pkg.NewUUID(), "", "50005"), pkg.NewUUID()
	collection := func(sender string) string { return key + ":collected:" + sender }
	t.Cleanup(func() {
		_ = engine.ClearSessionState(context.Background(), key)
		_ = client.Del(context.Background(), collection("a"), collection("b")).Err()
	})
	client.Set(t.Context(), key, id, 10*time.Second)
	handle := func(sender string, again bool) {
		t.Helper()
		hold := zaloSessionHold{ttl: ttl, timeout: SessionTimeoutPayload{SessionKey: key, ZaloUserID: sender, ZaloGroupID: "50005"},
			collection: func(string) string { return collection(sender) }}
		if open, err := hold.hold(t.Context(), ""); err != nil || open != id {
			t.Fatalf("held %q, %v", open, err)
		}
		if left := client.PTTL(t.Context(), key).Val(); left < engine.ChatSessionHold-2*time.Second {
			t.Errorf("%s is being answered and the session has %v left", sender, left)
		}
		hold.release(t.Context(), again)
	}
	left := func(when string, want time.Duration) {
		t.Helper()
		if got := client.PTTL(t.Context(), key).Val(); got > want || got < want-2*time.Second {
			t.Errorf("%s: %v left, want %v", when, got, want)
		}
	}
	handle("a", false)
	left("one member answered", ttl)

	client.Set(t.Context(), collection("b"), "{}", time.Minute)
	handle("b", false)
	left("b's turn is collected", engine.ChatSessionHold)
	handle("a", false)
	left("a is answered meanwhile", engine.ChatSessionHold)
	client.Del(t.Context(), collection("b"))
	handle("b", false)
	left("b is answered too", ttl)

	handle("a", true)
	left("a's turn will be tried again", engine.ChatSessionHold)
	handle("a", false)
	left("and is answered", ttl)
}

// A run that asynq repeats keeps the session for the next one; the last run,
// and one that is not repeated, lets go of it.
func TestZaloOASessionHoldUntilTheLastRun(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	opt, name := asynq.RedisClientOpt{Addr: addr, DB: 13}, "session-hold-"+pkg.NewUUID()
	server := asynq.NewServer(opt, asynq.Config{Concurrency: 1, Queues: map[string]int{name: 1}, LogLevel: asynq.FatalLevel,
		TaskCheckInterval: 20 * time.Millisecond, DelayedTaskCheckInterval: 20 * time.Millisecond,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return 0 }})
	again := make(chan bool, 4)
	mux, down := asynq.NewServeMux(), errors.New("the model is down")
	mux.HandleFunc("fails", func(ctx context.Context, _ *asynq.Task) error {
		again <- turnRunsAgain(ctx, down)
		return down
	})
	mux.HandleFunc("gives-up", func(ctx context.Context, _ *asynq.Task) error {
		err := fmt.Errorf("%w: %w", down, asynq.SkipRetry)
		again <- turnRunsAgain(ctx, err)
		return err
	})
	mux.HandleFunc("answers", func(ctx context.Context, _ *asynq.Task) error {
		again <- turnRunsAgain(ctx, nil)
		return nil
	})
	if err := server.Start(mux); err != nil {
		t.Fatal(err)
	}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() {
		server.Shutdown()
		_ = inspector.DeleteQueue(name, true)
		_ = inspector.Close()
		_ = client.Close()
	})
	for _, tc := range []struct {
		task string
		want []bool
	}{{"fails", []bool{true, false}}, {"gives-up", []bool{false}}, {"answers", []bool{false}}} {
		if _, err := client.Enqueue(asynq.NewTask(tc.task, nil), asynq.Queue(name), asynq.MaxRetry(1)); err != nil {
			t.Fatal(err)
		}
		for run, want := range tc.want {
			select {
			case got := <-again:
				if got != want {
					t.Errorf("%s, run %d: runs again = %t, want %t", tc.task, run+1, got, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: run %d never came", tc.task, run+1)
			}
		}
	}
}
