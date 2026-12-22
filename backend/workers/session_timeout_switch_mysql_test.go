package workers

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The idle goodbye of a 1:1 chat is a bot message: with AI Agents off the
// session still closes, but nothing is sent.
func TestIdleGoodbyeFollowsTheAgentSwitchMySQL(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	testDB := chatMemoryScopeTestDB(t)
	previous := db.RedisClient
	db.RedisClient = redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = db.RedisClient.Close(); db.RedisClient = previous })

	const key = "0123456789abcdef0123456789abcdef"
	creds, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"oa"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	now, tenant := time.Now(), pkg.NewUUID()
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "oa-" + tenant[:8], Name: "OA", IsActive: true,
		AutoReplyEnabled: true, Metadata: `{"session_timeout_message":"Tạm biệt"}`, CredentialsEncrypted: creds, CreatedAt: now, UpdatedAt: now}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "t", Slug: "bye-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}, &channel} {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	sent := 0
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "openapi.zalo.me" {
			sent++
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"m"}}`)), Request: req}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })

	run := HandleSessionTimeoutTask(&config.Config{EncryptionKey: key})
	for _, on := range []bool{false, true} {
		if err := agentswitch.Set(testDB, tenant, on); err != nil {
			t.Fatal(err)
		}
		sent = 0
		session := "zalo_session:test-goodbye:" + tenant
		if err := db.RedisClient.Set(t.Context(), session, "s1", 30*time.Second).Err(); err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(SessionTimeoutPayload{SessionKey: session, SessionID: "s1", TenantID: tenant, ChannelID: channel.ID, ZaloUserID: "u"})
		if err := run(t.Context(), asynq.NewTask(TypeSessionTimeout, payload)); err != nil {
			t.Fatal(err)
		}
		if open := db.RedisClient.Exists(t.Context(), session).Val(); open != 0 {
			t.Fatalf("switch on=%t: the idle session stayed open", on)
		}
		if (sent > 0) != on {
			t.Fatalf("switch on=%t: %d goodbyes sent", on, sent)
		}
	}
}
