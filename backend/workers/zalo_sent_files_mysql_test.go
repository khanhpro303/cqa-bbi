package workers

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The files a staff member sends the OA in their own chat are remembered for
// their assistants, whatever becomes of the message; nobody else's are, nor
// any that is not signed.
func TestZaloOANotesSentFilesMySQL(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	f := newAssistantChat(t, models.Channel{ChannelType: "zalo_oa", AutoReplyEnabled: true})
	t.Cleanup(func() {
		for _, m := range []any{&models.Message{}, &models.Conversation{}} {
			f.db.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	const key = "12345678901234567890123456789012"
	oa := strconv.FormatInt(time.Now().UnixNano(), 10) // no other test's OA
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"`+oa+`","access_token":"x"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&f.channel).Updates(models.Channel{ExternalID: oa, CredentialsEncrypted: credentials, Metadata: `{"session_keyword":"chào bull"}`}).Error; err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("no network in this test: %s", r.URL.Host)
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	cfg := &config.Config{EncryptionKey: key}
	handle := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	process := func(p ZaloWebhookPayload) {
		t.Helper()
		task, err := NewZaloWebhookTask(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), task); err != nil {
			t.Fatalf("%s from %s: %v", p.EventName, p.Sender.ID, err)
		}
	}
	send := func(sender, event string, signed bool) ZaloWebhookPayload {
		t.Helper()
		p := ZaloWebhookPayload{AppID: "app", OAID: oa, EventName: event, Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: signed}
		p.Sender.ID, p.Recipient.ID, p.Message.MsgID = sender, oa, pkg.NewUUID()
		var file ZaloWebhookAttachment
		file.Type, file.Payload.URL, file.Payload.Name, file.Payload.Type = "file", "https://file.zdn.vn/"+p.Message.MsgID, "gia "+event+".xlsx", "xlsx"
		p.Message.Attachments = append(p.Message.Attachments, file)
		process(p)
		return p
	}
	kept := func(sender, user string) (names []string) {
		t.Helper()
		chat := agents.PersonalChat{TenantID: f.tenant, ChannelID: f.channel.ID, SenderID: sender, UserID: user}
		files, err := chat.SentFiles(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			names = append(names, file.Name)
		}
		return names
	}
	send("10001", "user_send_file", false)
	send("10001", "user_send_group_file", true)
	if got := kept("10001", f.staff); len(got) != 0 {
		t.Fatalf("an unsigned file or one from a group is kept: %v", got)
	}
	sent := send("10001", "user_send_file", true)
	send("10002", "user_send_file", true)
	send("10003", "user_send_file", true)
	if got := kept("10001", f.staff); !slices.Equal(got, []string{"gia user_send_file.xlsx"}) {
		t.Errorf("kept %v", got)
	}
	if got := append(kept("10002", f.clerk), kept("10003", "")...); len(got) != 0 {
		t.Errorf("kept for people without assistants: %v", got)
	}

	// The turn collected from those messages is told of files up to its last.
	turn, ok := mergeZaloTurn(zaloTurnState{SessionID: "s", Messages: []ZaloWebhookPayload{sent}})
	if !ok {
		t.Fatal("no turn")
	}
	channel := f.channel
	channel.ExternalID = oa
	grant := zaloOAAssistants(t.Context(), turn, channel, channels.ZaloOACredentials{AppID: "app", OAId: oa}, "s", "")
	if grant == nil || strconv.FormatInt(grant.SentAt.UnixMilli(), 10) != sent.Timestamp {
		t.Errorf("the turn's grant = %+v, want its message's time %s", grant, sent.Timestamp)
	}

	// A file that cannot be remembered has the message handled again.
	down := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	db.RedisClient = down
	lost := sent
	lost.Message.MsgID = pkg.NewUUID()
	task, err := NewZaloWebhookTask(lost)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(t.Context(), task); err == nil || !strings.Contains(err.Error(), "remember the files") {
		t.Errorf("a file that is lost goes unnoticed: %v", err)
	}
	if err := noteZaloOASentFiles(t.Context(), sent, f.channel, f.clerk, "m-lost", time.Now()); err != nil {
		t.Errorf("a member without assistants waits for Redis: %v", err)
	}
	db.RedisClient = client
	_ = down.Close()

	// The account is linked to a colleague. The message comes once more, and one
	// sent before that comes for the first time.
	if err := f.db.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.clerk).Update("permissions", `{"personal_assistants":"rw"}`).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.ZaloWhitelist{}).Where("channel_id = ? AND zalo_user_id = ?", f.channel.ID, "10001").Update("user_id", f.clerk).Error; err != nil {
		t.Fatal(err)
	}
	process(sent)
	process(lost)
	if got := kept("10001", f.clerk); len(got) != 0 {
		t.Errorf("a colleague got %v", got)
	}
	later := sent
	later.Message.MsgID, later.Message.Text, later.Timestamp = pkg.NewUUID(), "đọc file này", strconv.FormatInt(time.Now().UnixMilli(), 10)
	before := sent
	before.Message.Text = "chào em"
	for i, words := range [][]ZaloWebhookPayload{{later}, {before, later}, {sent, later}, {sent}} {
		turn, _ := mergeZaloTurn(zaloTurnState{SessionID: "s", Messages: words})
		if grant := zaloOAAssistants(t.Context(), turn, channel, channels.ZaloOACredentials{AppID: "app", OAId: oa}, "s", ""); (grant != nil) != (i == 0) {
			t.Errorf("the colleague's turn of %d messages = %+v", len(words), grant)
		}
	}
	send("10001", "user_send_file", true)
	if got := kept("10001", f.clerk); len(got) != 1 {
		t.Errorf("the colleague's own file: %v", got)
	}
}
