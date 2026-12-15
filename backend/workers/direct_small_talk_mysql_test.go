package workers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// A personal Zalo 1:1 turn runs through the same classifier and small-talk
// budget as an OA 1:1 turn: within the main-bot turns small talk goes to the
// agent, past them the short prompt answers, and a business turn resets the
// run.
func TestAnswerDirectSmallTalkSharesOABudgetMySQL(t *testing.T) {
	testDB := chatMemoryScopeTestDB(t)
	const key = "0123456789abcdef0123456789abcdef"
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("JWT_SECRET", key)
	t.Setenv("DB_PASSWORD", "fixture")
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = client.Close()
	})

	var classifierCalls, casualCalls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		content := `{"label":"CASUAL"}`
		if strings.Contains(string(body), "luot_cuoi") {
			casualCalls.Add(1)
			content = "Dạ không có gì ạ"
		} else {
			classifierCalls.Add(1)
			if strings.Contains(string(body), "FF805") {
				content = `{"label":"IN_SCOPE"}`
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "openai/small-talk",
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 3},
		})
	}))
	t.Cleanup(provider.Close)

	tenantID := pkg.NewUUID()
	now := time.Now()
	if err := testDB.Create(&models.Tenant{ID: tenantID, Name: "small-talk", Slug: "small-talk-" + tenantID[:8],
		Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	settings := []models.AppSetting{
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderAPIKeySettingKey("openrouter"), ValuePlain: "key"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderBaseURLSettingKey("openrouter"), ValuePlain: provider.URL + "/v1"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: engine.AITaskModelSettingPrefix + engine.PromptIntentClassifier,
			ValuePlain: `{"provider":"openrouter","model":"openai/classifier"}`},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: engine.AITaskModelSettingPrefix + engine.PromptCasualReply,
			ValuePlain: `{"provider":"openrouter","model":"openai/small-talk"}`},
	}
	if err := testDB.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}

	workKey := engine.BuildSessionKey("pz-channel-"+tenantID[:8], "customer", "")
	t.Cleanup(func() { engine.ResetCasualStreak(context.Background(), workKey) })
	turn := func(id, text string) DirectSmallTalkResult {
		return AnswerDirectSmallTalk(context.Background(), DirectSmallTalk{
			TenantID: tenantID, ChannelMetadata: `{"casual_full_agent_turns":1,"casual_quiet_after":0}`,
			WorkKey: workKey, TurnID: id, SenderID: "customer", TimeoutMinutes: 30, Message: text,
			Deadline: time.Now().Add(5 * time.Second),
		})
	}

	if got := turn("m1", "cảm ơn em"); got.Label != "CASUAL" || got.Reply != "" || got.Quiet || got.Called {
		t.Fatalf("first small talk = %+v, want the main bot", got)
	}
	if got := turn("m2", "haha ok em"); got.Reply != "Dạ không có gì ạ" || !got.Called || !got.Usage.HasUsage {
		t.Fatalf("second small talk = %+v, want the short prompt's reply", got)
	}
	// A lookup (the classifier's call, no keyword shortcut) ends the run.
	if got := turn("m3", "FF805 còn hàng không"); got.Label != "IN_SCOPE" || got.Reply != "" {
		t.Fatalf("business turn = %+v", got)
	}
	if got := turn("m4", "dạ vâng"); got.Reply != "" || got.Called {
		t.Fatalf("small talk after business = %+v, want the main bot again", got)
	}
	if classifierCalls.Load() != 4 || casualCalls.Load() != 1 {
		t.Fatalf("classifier calls = %d, small-talk calls = %d", classifierCalls.Load(), casualCalls.Load())
	}
}
