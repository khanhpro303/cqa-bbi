package chatmemory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestInternbotSummaryFallsBackAfterNineRouterQuotaMySQL(t *testing.T) {
	connectTestMySQL(t)
	SetEnabled(true)
	t.Cleanup(func() { SetEnabled(false) })

	const (
		nineRouterModel = "cx/summary-primary"
		openRouterModel = "openai/summary-backup"
	)
	var nineRouterCalls, openRouterCalls atomic.Int32
	nineRouter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nineRouterCalls.Add(1)
		assertSummaryProviderRequest(t, r, "nine-key", nineRouterModel)
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{"message": "quota exhausted", "code": http.StatusForbidden},
		})
	}))
	t.Cleanup(nineRouter.Close)
	openRouter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openRouterCalls.Add(1)
		assertSummaryProviderRequest(t, r, "openrouter-key", openRouterModel)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "openai/summary-backup-v2",
			"choices": []any{map[string]any{"message": map[string]any{
				"content": `{"summary":"Khách hỏi tình trạng giao hàng, nhân viên đã xác nhận.","intents":["giao hàng"],"products":[],"outcome":"answered","sentiment":"neutral","issues":[],"profile":{"address_form":"chị"},"card":"Xưng chị, quan tâm tiến độ giao hàng."}`,
			}}},
			"usage": map[string]any{"prompt_tokens": 12, "completion_tokens": 4, "cost": 0.001},
		})
	}))
	t.Cleanup(openRouter.Close)

	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Tenant{
		ID: tenantID, Name: "fallback-test", Slug: "fallback-" + tenantID[:8],
		Settings: "{}", CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Channel{
		ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", Name: "Zalo fallback",
		CredentialsEncrypted: []byte("x"), Metadata: "{}", CreatedAt: now, UpdatedAt: now,
	}).Error; err != nil {
		t.Fatal(err)
	}
	settings := []models.AppSetting{
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderAPIKeySettingKey("9router"), ValuePlain: "nine-key"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderBaseURLSettingKey("9router"), ValuePlain: nineRouter.URL + "/v1"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderAPIKeySettingKey("openrouter"), ValuePlain: "openrouter-key"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderBaseURLSettingKey("openrouter"), ValuePlain: openRouter.URL + "/v1"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: engine.AITaskModelSettingPrefix + engine.PromptChatMemorySummary,
			ValuePlain: `{"provider":"9router","model":"` + nineRouterModel + `","fallbacks":[{"provider":"openrouter","model":"` + openRouterModel + `"}]}`},
	}
	if err := db.DB.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}

	userID := "fallback-" + pkg.NewUUID()[:8]
	start := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	for _, at := range []time.Time{start, start.Add(10 * time.Minute)} {
		TouchPersonalSession(context.Background(), PersonalTurn{
			TenantID: tenantID, ChannelID: channelID, Source: models.ChatSessionSourceInternbot,
			ThreadType: "user", ThreadID: userID, SenderID: userID, Name: "Chị Mai",
			CustomerCode: "KH-FALLBACK", AgentType: "public", At: at,
		})
	}
	var session models.ChatSession
	if err := db.DB.Where("tenant_id = ? AND source = ?", tenantID, models.ChatSessionSourceInternbot).First(&session).Error; err != nil {
		t.Fatal(err)
	}
	ingest := engine.NewIngestService()
	if _, err := ingest.IngestConversationBatch(tenantID, channelID, channels.SyncedConversation{
		ExternalID: PersonalConversationExternalID("user", userID), ExternalUserID: userID,
		CustomerName: "Chị Mai", LastMessageAt: start.Add(10 * time.Minute),
		Metadata: map[string]interface{}{"thread_type": "user"},
	}, []channels.SyncedMessage{
		{ExternalID: "fallback-m1-" + session.ID, SenderType: "customer", SenderName: "Chị Mai", Content: "Đơn của chị giao chưa em?", SentAt: start},
		{ExternalID: "fallback-m2-" + session.ID, SenderType: "agent", SenderName: "Lan", Content: "Dạ đơn đang giao chị nhé", SentAt: start.Add(3 * time.Minute)},
		{ExternalID: "fallback-m3-" + session.ID, SenderType: "customer", SenderName: "Chị Mai", Content: "Ừ em kiểm tra giúp chị", SentAt: start.Add(10 * time.Minute)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.ChatSession{}).Where("id = ?", session.ID).
		Update("updated_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{ChatbotSessionTimeout: 30, AIMaxTokens: 1000}
	cfg.ChatMemory = config.ChatMemoryConfig{Enabled: true, VectorStore: "none"}
	NewService(cfg).RunOnce(context.Background())

	if err := db.DB.First(&session, "id = ?", session.ID).Error; err != nil {
		t.Fatal(err)
	}
	if session.Status != "summarized" || session.SummaryModel != "openai/summary-backup-v2" ||
		!strings.Contains(session.Summary, "tình trạng giao hàng") {
		t.Fatalf("fallback summary = status %q model %q summary %q error %q",
			session.Status, session.SummaryModel, session.Summary, session.SummaryError)
	}
	if nineRouterCalls.Load() != 1 || openRouterCalls.Load() != 1 {
		t.Fatalf("provider calls = 9router %d, openrouter %d, want one each", nineRouterCalls.Load(), openRouterCalls.Load())
	}
	var usage models.AIUsageLog
	if err := db.DB.Where("tenant_id = ? AND task = ?", tenantID, engine.PromptChatMemorySummary).
		Order("created_at DESC").First(&usage).Error; err != nil {
		t.Fatal(err)
	}
	if usage.Provider != "openrouter" || usage.Model != "openai/summary-backup-v2" {
		t.Fatalf("successful usage = %s/%s, want openrouter/openai/summary-backup-v2", usage.Provider, usage.Model)
	}
}

func assertSummaryProviderRequest(t *testing.T, r *http.Request, apiKey, model string) {
	t.Helper()
	if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+apiKey {
		t.Errorf("summary request = %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
	}
	var body struct {
		Model string `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != model {
		t.Errorf("summary model = %q, want %q: %v", body.Model, model, err)
	}
}
