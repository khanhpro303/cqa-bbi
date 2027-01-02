package workers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// oaWorkAlertChat is an OA with one open work item whose person in charge
// (Zalo 10001) received its alert privately as message "alert-1".
type oaWorkAlertChat struct {
	oa    string
	fixed assistantChat
	work  models.CustomerCase
	sent  []string
	send  func(edit func(*ZaloWebhookPayload))
}

func newOAWorkAlertChat(t *testing.T) *oaWorkAlertChat {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	chat := &oaWorkAlertChat{oa: strconv.FormatInt(time.Now().UnixNano(), 10)}
	chat.fixed = newAssistantChat(t, models.Channel{ChannelType: "zalo_oa", AutoReplyEnabled: true})
	f := chat.fixed
	if err := f.db.AutoMigrate(&models.CRMGroup{}, &models.CRMGroupEmployee{}, &models.CustomerCase{}, &models.CustomerCaseEvent{},
		&models.InternalWorkMessageLink{}, &models.InternalWorkAttachment{}, &models.InternalWorkAlertMessage{}); err != nil {
		t.Fatal(err)
	}
	const key = "12345678901234567890123456789012"
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"`+chat.oa+`","access_token":"x"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&f.channel).Updates(models.Channel{ExternalID: chat.oa, CredentialsEncrypted: credentials, Metadata: `{"group_staff_call_only":true,"session_keyword":"chào bull"}`}).Error; err != nil {
		t.Fatal(err)
	}
	var staff models.ZaloWhitelist
	if err := f.db.Where("channel_id = ? AND zalo_user_id = ?", f.channel.ID, "10001").Take(&staff).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	chat.work = models.CustomerCase{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel.ID, CaseKind: casework.Kind, WorkRef: "O" + pkg.NewUUID()[:8],
		SubjectType: "group", SubjectID: "g-" + chat.oa, ZaloGroupID: "g-" + chat.oa, ZaloUserID: "99999", Title: "Tìm link shop", Images: "[]", Status: "open",
		AssigneeWhitelistID: staff.ID, AssigneeID: f.staff, CreatedAt: now, UpdatedAt: now}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelID: f.channel.ID, ZaloGroupID: "g-" + chat.oa, Name: "Đại lý", CustomerCode: "KH001"}
	t.Cleanup(func() {
		f.db.Where("group_id = ?", group.ID).Delete(&models.CRMGroupEmployee{})
		for _, m := range []any{&models.Message{}, &models.Conversation{}, &models.InternalWorkAlertMessage{}, &models.CustomerCaseEvent{}, &models.CustomerCase{}, &models.CRMGroup{}} {
			f.db.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	for _, row := range []any{&chat.work, &group, &models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: staff.ID}} {
		if err := f.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := casework.SaveAlertMessage(t.Context(), chat.work, f.channel.ID, "10001", "alert-1"); err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil && strings.Contains(r.URL.Path, "/message") {
			var body struct{ Message struct{ Text string } }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			chat.sent = append(chat.sent, body.Message.Text)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"m"}}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	cfg := &config.Config{EncryptionKey: key}
	handle := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	chat.send = func(edit func(*ZaloWebhookPayload)) {
		t.Helper()
		p := ZaloWebhookPayload{AppID: "app", OAID: chat.oa, EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
		p.Sender.ID, p.Recipient.ID, p.Message.MsgID = "10001", chat.oa, pkg.NewUUID()
		p.Message.Text, p.Message.QuoteMsgID = "Cho em xin link shop", "alert-1"
		if edit != nil {
			edit(&p)
		}
		task, err := NewZaloWebhookTask(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), task); err != nil {
			t.Fatal(err)
		}
	}
	return chat
}

func (chat *oaWorkAlertChat) notes(t *testing.T) (texts []string) {
	t.Helper()
	if err := chat.fixed.db.Model(&models.CustomerCaseEvent{}).Where("case_id = ?", chat.work.ID).Pluck("text", &texts).Error; err != nil {
		t.Fatal(err)
	}
	return texts
}

func TestZaloOAReplyToWorkAlertNeedsNoKeywordMySQL(t *testing.T) {
	chat := newOAWorkAlertChat(t)

	chat.send(nil)

	if notes := chat.notes(t); len(notes) != 1 || notes[0] != "Cho em xin link shop" {
		t.Fatalf("notes=%q", notes)
	}
	if len(chat.sent) != 1 || !strings.Contains(chat.sent[0], "Đã ghi chú vào việc #"+chat.work.WorkRef) {
		t.Fatalf("sent=%q", chat.sent)
	}
}

func TestZaloOAReplyToWorkAlertKeepsTheOpenSessionAndAcknowledgesOnceMySQL(t *testing.T) {
	chat := newOAWorkAlertChat(t)
	key := engine.SessionKey(chat.fixed.channel.ID, "10001", "")
	sessionID, messageID := pkg.NewUUID(), pkg.NewUUID()
	if err := db.RedisClient.Set(t.Context(), key, sessionID, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.RedisClient.Del(context.Background(), key)
		chat.fixed.db.Where("tenant_id = ? AND id = ?", chat.fixed.tenant, sessionID).Delete(&models.ChatSession{})
	})

	chat.send(func(p *ZaloWebhookPayload) { p.Message.MsgID, p.Message.AlternateID = "", messageID })
	chat.send(func(p *ZaloWebhookPayload) { p.Message.MsgID = messageID })

	var stored models.Message
	if err := chat.fixed.db.Where("tenant_id = ? AND external_message_id = ?", chat.fixed.tenant, messageID).Take(&stored).Error; err != nil {
		t.Errorf("inbound message missing from chat history: %v", err)
	} else if !strings.Contains(stored.RawData, sessionID) {
		t.Error("inbound message is missing its open session")
	}
	if notes := chat.notes(t); len(notes) != 1 || len(chat.sent) != 1 {
		t.Fatalf("notes=%q acknowledgements=%q", notes, chat.sent)
	}
}

func TestZaloOAOtherPrivateMessagesAreNotWorkNotesMySQL(t *testing.T) {
	chat := newOAWorkAlertChat(t)
	for name, edit := range map[string]func(*ZaloWebhookPayload){
		"a quote of another message": func(p *ZaloWebhookPayload) { p.Message.QuoteMsgID = "something-else" },
		"no quote":                   func(p *ZaloWebhookPayload) { p.Message.QuoteMsgID = "" },
		"an unsigned message":        func(p *ZaloWebhookPayload) { p.SignatureVerified = false },
	} {
		t.Run(name, func(t *testing.T) {
			chat.send(edit)

			if notes := chat.notes(t); len(notes) != 0 || strings.Contains(strings.Join(chat.sent, "\n"), "ghi chú") {
				t.Fatalf("notes=%q sent=%q", notes, chat.sent)
			}
		})
	}
}

func TestZaloOAGroupStaffQuoteIsRecordedSilentlyMySQL(t *testing.T) {
	chat := newOAWorkAlertChat(t)
	previous := recordZaloOAReplyWork
	t.Cleanup(func() { recordZaloOAReplyWork = previous })
	var quoted []string
	recordZaloOAReplyWork = func(_ context.Context, turn engine.InternalWorkTurn, originalID, _ string) (casework.ReplyResult, error) {
		quoted = append(quoted, turn.SenderID+" "+turn.ThreadID+" "+originalID)
		return casework.ReplyResult{Matched: true, Work: chat.work,
			Event: models.CustomerCaseEvent{ID: pkg.NewUUID(), CaseID: chat.work.ID, Kind: "followup", Text: turn.Text}}, nil
	}

	chat.send(func(p *ZaloWebhookPayload) {
		p.EventName, p.Recipient.ID, p.Message.QuoteMsgID = "user_send_group_text", "g-"+chat.oa, "group-line"
	})

	if len(quoted) != 1 || quoted[0] != "10001 g-"+chat.oa+" group-line" {
		t.Fatalf("recorded=%q", quoted)
	}
	if len(chat.sent) != 0 {
		t.Fatalf("the bot spoke up about a colleague's note: %q", chat.sent)
	}
}

func TestZaloOAStaffTalksToGroup(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	key := "zalo_session:" + pkg.NewUUID()
	engaged := key + ":engaged"
	markStaffEngaged(t.Context(), engaged, "10001")
	t.Cleanup(func() { clearStaffEngaged(context.Background(), engaged, "10001") })
	signed := ZaloWebhookPayload{SignatureVerified: true}
	signed.Sender.ID = "10001"
	meta := ChannelMetadata{SessionKeyword: "bibi ơi", GroupBotNames: "Bibiai"}
	for _, tc := range []struct {
		name                          string
		payload                       ZaloWebhookPayload
		key, group, text              string
		staff, mentioned, open, gated bool
		want                          bool
	}{
		{"no session", signed, key, "g", "xong rồi", true, false, false, false, true},
		{"a session the sender is not part of", signed, key, "g", "xong rồi", true, false, true, true, true},
		{"talking to the bot", signed, engaged, "g", "xong rồi", true, false, true, true, false},
		{"a session anyone may use", signed, key, "g", "xong rồi", true, false, true, false, false},
		{"tags the bot", signed, key, "g", "xong rồi", true, true, false, true, false},
		{"names the bot", signed, key, "g", "Bibiai xem giúp", true, false, false, true, false},
		{"a customer", signed, key, "g", "xong rồi", false, false, false, true, false},
		{"a private chat", signed, key, "", "xong rồi", true, false, false, true, false},
		{"unsigned", ZaloWebhookPayload{}, key, "g", "xong rồi", true, false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := zaloOAStaffTalksToGroup(t.Context(), tc.payload, meta, tc.key, tc.group, tc.text, tc.staff, tc.mentioned, tc.open, tc.gated); got != tc.want {
				t.Fatalf("got %t", got)
			}
		})
	}
}
