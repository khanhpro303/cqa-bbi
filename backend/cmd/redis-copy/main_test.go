package main

import (
	"bytes"
	"context"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// Two databases of one test server stand in for the two Redis servers.
func testRedis(t *testing.T) (source, target *redis.Client) {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	open := func(db int) *redis.Client {
		client := redis.NewClient(&redis.Options{Addr: addr, DB: db})
		if err := client.FlushDB(context.Background()).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			client.FlushDB(context.Background())
			client.Close()
		})
		return client
	}
	return open(13), open(14)
}

func TestCopyKeepsValuesLifetimesAndQueuedTasks(t *testing.T) {
	source, target := testRedis(t)
	ctx := context.Background()
	source.Set(ctx, "zalo_session:channel:user", "session\x00\xff", time.Hour)
	source.Set(ctx, "plain", "stays", 0)
	source.RPush(ctx, "zalo:recent:1", "a", "b")
	source.HSet(ctx, "cqa:hash", "field", "value")
	source.Set(ctx, "rq:job:1", "other project", 0)
	source.Set(ctx, "rq:path/with/slash", "other project", 0)
	queue := asynq.NewClientFromRedisClient(source)
	if _, err := queue.Enqueue(asynq.NewTask("later", []byte("payload")), asynq.ProcessIn(time.Hour), asynq.TaskID("task")); err != nil {
		t.Fatal(err)
	}

	dry, err := copyKeys(ctx, source, target, options{exclude: patterns{"rq:*"}})
	if err != nil {
		t.Fatal(err)
	}
	if n := target.DBSize(ctx).Val(); n != 0 {
		t.Fatalf("dry run wrote %d keys", n)
	}
	got, err := copyKeys(ctx, source, target, options{exclude: patterns{"rq:*"}, apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(dry.copied, got.copied) || got.excluded["rq"] != 2 {
		t.Fatalf("dry run %+v, applied %+v", dry, got)
	}
	if n, want := target.DBSize(ctx).Val(), source.DBSize(ctx).Val()-2; n != want {
		t.Fatalf("target has %d keys, want %d", n, want)
	}
	if v := target.Get(ctx, "zalo_session:channel:user").Val(); v != "session\x00\xff" {
		t.Fatalf("value = %q", v)
	}
	if ttl := target.TTL(ctx, "zalo_session:channel:user").Val(); ttl < 59*time.Minute || ttl > time.Hour {
		t.Fatalf("ttl = %s", ttl)
	}
	if ttl := target.TTL(ctx, "plain").Val(); ttl != -1 {
		t.Fatalf("a key without expiry got ttl %s", ttl)
	}
	info, err := asynq.NewInspectorFromRedisClient(target).GetTaskInfo("default", "task")
	if err != nil || info.State != asynq.TaskStateScheduled || string(info.Payload) != "payload" {
		t.Fatalf("scheduled task = %+v, %v", info, err)
	}

	var out bytes.Buffer
	got.print(&out, true)
	if strings.Contains(out.String(), "user") || !strings.Contains(out.String(), "zalo_session") {
		t.Fatalf("report must name families only:\n%s", out.String())
	}
}

func TestCopyRefusesUsedOrIdenticalTarget(t *testing.T) {
	source, target := testRedis(t)
	ctx := context.Background()
	source.Set(ctx, "a:1", "x", 0)
	if _, err := copyKeys(ctx, source, source, options{}); err == nil {
		t.Fatal("copied a database onto itself")
	}
	target.Set(ctx, "asynq:old", "finished work", 0)
	if _, err := copyKeys(ctx, source, target, options{apply: true}); err == nil {
		t.Fatal("copied into a target that already has keys")
	}
	if n := target.DBSize(ctx).Val(); n != 1 {
		t.Fatalf("refused copy left %d keys", n)
	}
}

func TestConnectErrorHidesThePassword(t *testing.T) {
	t.Setenv("BAD_URL", "http://:hunter2@example.test")
	_, err := connect("BAD_URL")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("err = %v", err)
	}
}
