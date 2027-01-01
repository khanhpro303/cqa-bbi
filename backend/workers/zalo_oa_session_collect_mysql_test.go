package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Whoever writes to the OA just before their session times out is answered in
// that session, however long the turn is collected and the answer takes; the
// goodbye comes after the silence that follows the answer.
func TestZaloOASessionOutlivesCollectionMySQL(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	const timeout = 5 * time.Minute
	f := newAssistantChat(t, models.Channel{ChannelType: "zalo_oa", AutoReplyEnabled: true})
	client, saved := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = saved; _ = client.Close() })
	tables := []any{&models.AITeamMember{}, &models.AITeam{}, &models.AIAgent{}, &models.Message{}, &models.Conversation{}}
	if err := f.db.AutoMigrate(append(tables, &models.CustomerCase{}, &models.CustomerCaseEvent{}, &models.CRMGroup{}, &models.ZaloCustomer{}, &models.ERPEndpoint{})...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, m := range tables {
			f.db.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	const key = "12345678901234567890123456789012"
	oa := strconv.FormatInt(time.Now().UnixNano(), 10)
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"`+oa+`","access_token":"x"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&f.channel).Updates(models.Channel{ExternalID: oa, CredentialsEncrypted: credentials,
		Metadata: `{"session_timeout_minutes":5,"session_timeout_message":"Hẹn gặp lại"}`}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.AIAgent{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"runtime": agents.RuntimeNative, "provider": "openai",
		"model": "fixture", "system_prompt": "Bạn là trợ lý nội bộ."}).Error; err != nil {
		t.Fatal(err)
	}
	var said []string
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "openapi.zalo.me" {
			return nil, fmt.Errorf("no network in this test: %s", r.URL)
		}
		if strings.Contains(r.URL.Path, "/message") {
			var sent struct {
				Message struct{ Text string }
			}
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				return nil, err
			}
			said = append(said, sent.Message.Text)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"sent"}}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })

	// The queue is this test's own.
	cfg := &config.Config{EncryptionKey: key, RedisURL: "redis://" + addr + "/13"}
	queue := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr, DB: 13})
	t.Cleanup(func() {
		_, _ = queue.DeleteAllScheduledTasks("default")
		_, _ = queue.DeleteAllPendingTasks("default")
		_ = queue.Close()
	})
	webhook, timesOut, flush := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil), HandleSessionTimeoutTask(cfg), HandleZaloTurnFlushTask(cfg)
	runtime := &recordingRuntime{text: "Dạ."}
	agents.RegisterRuntime(agents.RuntimeNative, runtime)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, nil) })

	for _, kind := range []string{"text", "image", "file"} {
		t.Run(kind, func(t *testing.T) {
			session, sessionID := engine.BuildSessionKey(f.channel.ID, "10002", ""), pkg.NewUUID()
			t.Cleanup(func() { _ = engine.ClearSessionState(context.Background(), session) })
			said, runtime.inputs = nil, nil
			// passes lets d go by and then has every idle check of the session run.
			passes := func(d time.Duration) {
				t.Helper()
				left := client.PTTL(context.Background(), session).Val()
				if err := client.PExpire(context.Background(), session, left-d).Err(); err != nil {
					t.Fatal(err)
				}
				check, err := NewSessionTimeoutTask(SessionTimeoutPayload{SessionKey: session, SessionID: sessionID, TenantID: f.tenant,
					ChannelID: f.channel.ID, ZaloUserID: "10002", TimeoutMessage: "Hẹn gặp lại"})
				if err != nil {
					t.Fatal(err)
				}
				if err := timesOut(context.Background(), check); err != nil {
					t.Fatal(err)
				}
			}
			open := func() bool { return client.Get(context.Background(), session).Val() == sessionID }
			if err := client.Set(t.Context(), session, sessionID, timeout+time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
			passes(timeout - 10*time.Second)

			p := ZaloWebhookPayload{AppID: "app", OAID: oa, EventName: "user_send_" + kind, Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
			p.Sender.ID, p.Recipient.ID, p.Message.MsgID = "10002", oa, pkg.NewUUID()
			if kind == "text" {
				p.Message.Text = "còn mã FF901 không"
			} else {
				p.Message.Attachments = []ZaloWebhookAttachment{{Type: kind}}
				p.Message.Attachments[0].Payload.URL, p.Message.Attachments[0].Payload.Name = "https://f4-zpc.zdn.vn/"+p.Message.MsgID, "don hang.pdf"
			}
			task, err := NewZaloWebhookTask(p)
			if err != nil {
				t.Fatal(err)
			}
			// The sender's turn before is still at work, and the idle check comes
			// while this message waits for it.
			lock, _ := engine.AcquireSessionLock(t.Context(), session+":lock")
			done := make(chan error, 1)
			go func() { done <- webhook(t.Context(), task) }()
			for until := time.Now().Add(3 * time.Second); client.PTTL(t.Context(), session).Val() < timeout && time.Now().Before(until); {
				time.Sleep(20 * time.Millisecond)
			}
			passes(20 * time.Second)
			if !open() {
				t.Error("closed while the message waited for the turn before")
			}
			engine.ReleaseSessionLock(t.Context(), session+":lock", lock)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			collection := zaloTurnCollectionKey(f.tenant, f.channel.ID, "", "10002", sessionID)
			var state zaloTurnState
			if raw, err := client.Get(t.Context(), collection).Bytes(); err != nil || json.Unmarshal(raw, &state) != nil {
				t.Fatalf("the message is not being collected: %v", err)
			}
			passes(conversationturn.MaxWait)
			if !open() || len(said) != 0 {
				t.Fatalf("closed while the turn was collected: said %q", said)
			}

			state.DueAtMS = time.Now().UnixMilli() - 1
			raw, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			client.Set(t.Context(), collection, raw, time.Minute)
			due, err := newZaloTurnFlushTask(zaloTurnFlushPayload{Key: collection, Generation: state.Generation, Version: state.Version})
			if err != nil {
				t.Fatal(err)
			}
			if err := flush(t.Context(), due); err != nil {
				t.Fatal(err)
			}
			queued, err := queue.ListPendingTasks("default")
			if err != nil || len(queued) != 1 {
				t.Fatalf("%d collected turns queued, %v", len(queued), err)
			}
			_, _ = queue.DeleteAllPendingTasks("default")
			runtime.onRun = func(context.Context) {
				passes(timeout + time.Minute)
				if !open() || len(said) != 0 {
					t.Errorf("closed while the bot was answering: said %q", said)
				}
			}
			if err := webhook(t.Context(), asynq.NewTask(queued[0].Type, queued[0].Payload)); err != nil {
				t.Fatal(err)
			}
			if len(runtime.inputs) != 1 || len(said) != 1 || said[0] != "Dạ." || !open() {
				t.Fatalf("%d runs, said %q, session open %t", len(runtime.inputs), said, open())
			}

			// Silence after the answer: its check comes when the timeout is over.
			checks, err := queue.ListScheduledTasks("default", asynq.PageSize(100))
			if err != nil {
				t.Fatal(err)
			}
			last := time.Duration(0)
			for _, check := range checks {
				if check.Type == TypeSessionTimeout && strings.Contains(string(check.Payload), sessionID) {
					last = max(last, time.Until(check.NextProcessAt))
				}
			}
			if last < timeout-5*time.Second {
				t.Errorf("the last idle check comes in %v", last)
			}
			passes(timeout - 20*time.Second)
			if !open() || len(said) != 1 {
				t.Fatalf("closed too early: said %q", said)
			}
			passes(20 * time.Second)
			if open() || len(said) != 2 || said[1] != "Hẹn gặp lại" {
				t.Errorf("after the silence: said %q, session open %t", said, open())
			}
			_, _ = queue.DeleteAllScheduledTasks("default")
		})
	}
}
