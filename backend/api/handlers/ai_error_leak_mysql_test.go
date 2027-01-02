package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workers"
)

// errAIAccountRefused is what a provider answers when the company's account
// is not paid: details that are for staff in the app and for nobody outside.
var errAIAccountRefused = errors.New(`all AI models failed: agent tro-ly model openai/gpt-5.4: openai API HTTP 429: {"error":{"message":"Your account is not active, please check your billing details on our website. key sk-fixture","type":"billing_not_active","code":"billing_not_active"}}`)

// aiErrorWords are words that only an AI provider error brings into a chat.
var aiErrorWords = []string{"openai", "gpt", "billing", "account", "http", "429", "api", "sk-", "model", "khóa", "khoá", "gói dịch vụ", "thanh toán", "nhà cung cấp", "error", "lỗi"}

func wantNoAIError(t *testing.T, where, text string) {
	t.Helper()
	lower := strings.ToLower(text)
	for _, word := range aiErrorWords {
		if strings.Contains(lower, word) {
			t.Errorf("%s: the chat was told about the AI provider (%q): %s", where, word, text)
		}
	}
}

// Whoever writes to the bot, and wherever, never reads why the company's AI
// failed: not a customer, not a stranger, and not staff either, whose chat is
// outside the app too.
func TestAIErrorNeverReachesZaloMySQL(t *testing.T) {
	const customer, stranger, customerGroup = "700955", "700956", "700957"
	eachZaloGroupChannel(t, func(t *testing.T, chat *groupWorkChat) {
		for _, row := range []any{
			&models.ZaloCustomer{ID: "leak-" + chat.channel.ID[:8], TenantID: chat.tenant, ZaloUserID: customer, Name: "Khách", CustomerCode: "KH01", Status: "approved"},
			&models.CRMGroup{ID: "leakg-" + chat.channel.ID[:8], TenantID: chat.tenant, ChannelID: chat.channel.ID, ZaloGroupID: customerGroup, Name: "Nhóm khách", CustomerCode: "KH01"},
		} {
			if err := db.DB.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() {
			db.DB.Where("tenant_id = ?", chat.tenant).Delete(&models.ZaloCustomer{})
			db.DB.Unscoped().Where("zalo_group_id = ?", customerGroup).Delete(&models.CRMGroup{})
		})
		if chat.channel.ChannelType == "personal_zalo_import" {
			for thread, kind := range map[string]string{customerGroup: personalZaloThreadGroup, customer: personalZaloThreadUser, stranger: personalZaloThreadUser} {
				if err := db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: chat.channel.ID, AccountExternalID: dongNghiepFixtureOA,
					ThreadType: kind, ThreadID: thread, Present: true, Status: personalZaloApproved, FirstSeenAt: time.Now().Add(-time.Hour)}).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		chat.down = true
		// The agents serve customers too, and two words open a 1:1 session.
		for _, err := range []error{
			db.DB.Model(&models.AIAgent{}).Where("tenant_id = ?", chat.tenant).Update("audience", agents.AudienceAll).Error,
			db.DB.Model(&models.Channel{}).Where("id = ?", chat.channel.ID).Update("metadata",
				`{"sync_scope":"all","personal_zalo_group_reply_enabled":true,"group_assistant_mode":true,"session_keyword":"chào bot"}`).Error,
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		// Without a queue each message is answered at once.
		cfg := &config.Config{EncryptionKey: dongNghiepFixtureKey}
		worker := workers.HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
		chat.oa = func(payload workers.ZaloWebhookPayload) {
			task, err := workers.NewZaloWebhookTask(payload)
			if err != nil {
				t.Fatal(err)
			}
			if err := worker(t.Context(), task); err != nil {
				t.Logf("worker: %v", err)
			}
		}
		asked := 0
		for _, tc := range []struct{ name, sender, group string }{
			{"staff 1:1", dongNghiepFixtureMia, ""},
			{"customer 1:1", customer, ""},
			{"stranger 1:1", stranger, ""},
			{"staff in an internal group", dongNghiepFixtureMia, groupWorkFixtureGroup},
			{"customer in their group", customer, customerGroup},
			{"stranger in a customer's group", stranger, customerGroup},
		} {
			before := len(chat.agents)
			id := "leak-" + strings.ReplaceAll(tc.name, " ", "-")
			if tc.group == "" {
				chat.raw(t, tc.sender, "", id+"-open", "chào bot")
			}
			said := chat.raw(t, tc.sender, tc.group, id, "bên mình có mũ bảo hiểm LS2 size L không, giá bao nhiêu?")
			t.Logf("%s: agent asked %d times, chat got %q", tc.name, len(chat.agents)-before, said)
			asked += len(chat.agents) - before
			wantNoAIError(t, tc.name, said)
		}
		if asked < 3 {
			t.Fatalf("the failing agent was asked only %d times", asked)
		}
	})
}

// raw sends a message to the bot, 1:1 when group is empty, and returns all
// that leaves the backend for the chat, error answers to the gateway included.
func (chat *groupWorkChat) raw(t *testing.T, sender, group, messageID, text string) string {
	t.Helper()
	if chat.channel.ChannelType == "zalo_oa" {
		chat.written = nil
		var event workers.ZaloWebhookPayload
		event.AppID, event.OAID, event.EventName, event.SignatureVerified = "111", dongNghiepFixtureOA, "user_send_text", true
		event.Timestamp = strconv.FormatInt(time.Now().UnixMilli(), 10)
		event.Sender.ID, event.Recipient.ID = sender, dongNghiepFixtureOA
		if group != "" {
			event.EventName, event.Recipient.ID, text = "user_send_group_text", group, "[@"+dongNghiepFixtureOA+"] "+text
		}
		event.Message.MsgID, event.Message.Text = messageID, text
		chat.oa(event)
		// The hand-over notice goes to staff 1:1 and may say that the bot has a
		// technical error, without its cause.
		for i, sent := range chat.written {
			if strings.HasPrefix(sent, "🔔 Khách cần nhân viên hỗ trợ") {
				chat.written[i] = strings.ReplaceAll(sent, "Bot gặp lỗi kỹ thuật nên chưa trả lời được.", "")
			}
		}
		return strings.Join(chat.written, "\n")
	}
	req := chat.request(sender, personalZaloRecentMessage{MessageID: messageID, SentAt: time.Now(), Text: text})
	req.ThreadID, req.BotMentioned = group, true
	if group == "" {
		req.SchemaVersion, req.ThreadType, req.ThreadID, req.BotMentioned = personalZaloDirectProtocol, personalZaloThreadUser, sender, false
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	chat.router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/chatbot", bytes.NewReader(body)))
	// The gateway reads the code of a failure and sends nothing. The delivery
	// token is random letters.
	var answer map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &answer)
	delete(answer, "delivery_token")
	if answer["error"] == "chatbot_reply_failed" {
		delete(answer, "error")
	}
	left, _ := json.Marshal(answer)
	return string(left)
}
