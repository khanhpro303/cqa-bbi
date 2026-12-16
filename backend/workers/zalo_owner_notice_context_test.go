package workers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func ownerNoticeClassifierFixture(t *testing.T, response func(string) string) (models.Channel, time.Time, *atomic.Int32) {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", strings.Repeat("k", 32))
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("DB_PASSWORD", "fixture")
	database := chatMemoryScopeTestDB(t)
	if err := database.AutoMigrate(&models.CloudifyOwnerNoticeMessage{}); err != nil {
		t.Fatal(err)
	}
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	channel := models.Channel{ID: channelID, TenantID: tenantID, ChannelType: "zalo_oa", ExternalID: "oa-" + channelID[:8], Name: "OA", CredentialsEncrypted: []byte("fixture"), Metadata: "{}", CreatedAt: now, UpdatedAt: now}
	if err := database.Create(&models.Tenant{ID: tenantID, Name: "owner-notice", Slug: "owner-notice-" + tenantID[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "openai/owner-notice-test",
			"choices": []any{map[string]any{"message": map[string]any{"content": response(string(body))}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 2},
		})
	}))
	t.Cleanup(provider.Close)
	settings := []models.AppSetting{
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderAPIKeySettingKey("openrouter"), ValuePlain: "test-key"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: ai.ProviderBaseURLSettingKey("openrouter"), ValuePlain: provider.URL + "/v1"},
		{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: engine.AITaskModelSettingPrefix + engine.PromptIntentClassifier, ValuePlain: `{"provider":"openrouter","model":"openai/owner-notice-test"}`},
	}
	if err := database.Create(&settings).Error; err != nil {
		t.Fatal(err)
	}
	return channel, now, &calls
}

func recordOwnerNoticeFixture(t *testing.T, channel models.Channel, peer string, sentAt time.Time) {
	t.Helper()
	if err := cloudifyorders.RecordOwnerNoticeMessage(t.Context(), db.DB, channel, peer, strings.Repeat("a", 64), "notice-"+peer, sentAt); err != nil {
		t.Fatal(err)
	}
}

func TestClassifyZaloOwnerNoticeReplyUsesChronologyForVagueAcknowledgement(t *testing.T) {
	channel, now, calls := ownerNoticeClassifierFixture(t, func(body string) string {
		earlier := strings.Index(body, "Khách: Em chờ chút")
		notice := strings.LastIndex(body, "Bot: Thông báo đơn hàng tự động đã được gửi")
		current := strings.Index(body, "Tin mới: Dạ em nhận rồi")
		if earlier < 0 || notice <= earlier || current <= notice || strings.Contains(body, "Tổng tiền mẫu 1.000.000") {
			t.Errorf("classifier input lost chronological scope: %s", body)
		}
		return `{"label":"OWNER_NOTICE_REPLY"}`
	})
	recordOwnerNoticeFixture(t, channel, "peer-1", now)
	live := []ZaloOwnerNoticeTurn{
		{SenderType: "customer", Text: "Em chờ chút", SentAt: now.Add(-time.Minute)},
		{SenderType: "agent", Text: cloudifyorders.OwnerNoticePrefix + " Tổng tiền mẫu 1.000.000", SentAt: now},
	}
	if !ClassifyZaloOwnerNoticeReply(t.Context(), channel, "peer-1", "Dạ em nhận rồi", now.Add(time.Minute), live) {
		t.Fatal("vague acknowledgement should be suppressed")
	}
	if calls.Load() != 1 {
		t.Fatalf("provider calls = %d, want 1", calls.Load())
	}
}

func TestClassifyZaloOwnerNoticeReplyPreservesCareAndInvalidOutput(t *testing.T) {
	channel, now, calls := ownerNoticeClassifierFixture(t, func(body string) string {
		if strings.Contains(body, "Tin mới: Dạ") {
			notice := strings.LastIndex(body, "Bot: Thông báo đơn hàng tự động đã được gửi")
			question := strings.Index(body, "Bot: Anh chọn size L đúng không?")
			if question <= notice || strings.Contains(body, "Nội dung đã thu hồi") {
				t.Errorf("classifier did not get the live competing question in sequence: %s", body)
			}
			return `{"label":"NORMAL_CUSTOMER_MESSAGE"}`
		}
		if strings.Contains(body, "size L không?") {
			return `{"label":"NORMAL_CUSTOMER_MESSAGE"}`
		}
		return "not-json"
	})
	recordOwnerNoticeFixture(t, channel, "peer-2", now)
	conversation := models.Conversation{ID: pkg.NewUUID(), TenantID: channel.TenantID, ChannelID: channel.ID, ExternalConversationID: "peer-2", Metadata: "{}"}
	if err := db.DB.Create(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	for _, message := range []models.Message{
		{Content: "Anh chọn size L đúng không?", RawData: `{}`},
		{Content: "Nội dung đã thu hồi", RawData: `{"deleted":true}`},
	} {
		message.ID, message.TenantID, message.ConversationID = pkg.NewUUID(), channel.TenantID, conversation.ID
		message.ExternalMessageID, message.SenderType, message.Attachments = message.ID, "agent", `[]`
		message.SentAt, message.ContentType = now.Add(15*time.Second), "text"
		if err := db.DB.Create(&message).Error; err != nil {
			t.Fatal(err)
		}
	}
	if ClassifyZaloOwnerNoticeReply(t.Context(), channel, "peer-2", "Dạ", now.Add(time.Minute), nil) {
		t.Fatal("an answer to a later care question must not be suppressed")
	}
	if ClassifyZaloOwnerNoticeReply(t.Context(), channel, "peer-2", "Em nhận rồi. Bên mình còn size L không?", now.Add(time.Minute), nil) {
		t.Fatal("a mixed turn with a new care question must not be suppressed")
	}
	if ClassifyZaloOwnerNoticeReply(t.Context(), channel, "peer-2", "ok em", now.Add(2*time.Minute), nil) {
		t.Fatal("invalid model output must fail open")
	}
	if calls.Load() != 3 {
		t.Fatalf("provider calls = %d, want 3", calls.Load())
	}
}

func TestClassifyZaloOwnerNoticeReplyRequiresRecentSameScope(t *testing.T) {
	channel, now, calls := ownerNoticeClassifierFixture(t, func(string) string { return `{"label":"OWNER_NOTICE_REPLY"}` })
	recordOwnerNoticeFixture(t, channel, "peer-3", now)
	live := []ZaloOwnerNoticeTurn{{SenderType: "agent", Text: cloudifyorders.OwnerNoticePrefix + " Đơn DH3", SentAt: now}}
	if ClassifyZaloOwnerNoticeReply(t.Context(), channel, "other-peer", "ok", now.Add(time.Minute), live) {
		t.Fatal("different peer must not classify")
	}
	other := channel
	other.ExternalID = "different-account"
	if ClassifyZaloOwnerNoticeReply(t.Context(), other, "peer-3", "ok", now.Add(time.Minute), live) {
		t.Fatal("different account must not classify")
	}
	if ClassifyZaloOwnerNoticeReply(t.Context(), channel, "peer-3", "ok", now.Add(cloudifyorders.OwnerNoticeReplyWindow+time.Second), live) {
		t.Fatal("expired notice must not classify")
	}
	if calls.Load() != 0 {
		t.Fatalf("provider calls = %d, want 0 for rejected scopes/expiry", calls.Load())
	}
}
