package workers

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// The bot is told of the sender's own earlier files as the live paths archive
// them: in a session, outside one, and for a guest whose session is open.
func TestZaloOAChatFilesMySQL(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	testDB := chatMemoryScopeTestDB(t)
	client, previous := redis.NewClient(&redis.Options{Addr: addr}), db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })
	ctx, now, tenant := t.Context(), time.Now(), pkg.NewUUID()
	cfg := &config.Config{ChatbotSessionTimeout: 30}
	cfg.ChatMemory.Enabled = true
	creds := channels.ZaloOACredentials{AppID: "app", OAId: "oa-" + tenant[:8]}
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: creds.OAId, Name: "OA",
		CredentialsEncrypted: []byte("x"), Metadata: `{}`, CreatedAt: now, UpdatedAt: now}
	for _, row := range []any{&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now}, &channel} {
		if err := testDB.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
	// A kind of file that is not read: it is told of without a download.
	message := func(event, sender, name string, ago time.Duration) ZaloWebhookPayload {
		p := zaloTurnTestPayload(event, sender, pkg.NewUUID(), "", true)
		p.AppID, p.OAID, p.Recipient.ID = creds.AppID, creds.OAId, creds.OAId
		p.Timestamp = strconv.FormatInt(now.Add(-ago).UnixMilli(), 10)
		if name != "" {
			var file ZaloWebhookAttachment
			file.Type, file.Payload.URL, file.Payload.Name = "file", "https://file.zdn.vn/"+p.Message.MsgID, name
			p.Message.Attachments = []ZaloWebhookAttachment{file}
		}
		return p
	}
	expect := func(what, groupID, sender string, groupUpdated time.Time, want ...string) {
		t.Helper()
		var updated int64
		if !groupUpdated.IsZero() {
			updated = groupUpdated.UnixMilli()
		}
		got := zaloOAChatFiles(ctx, cfg, channel, groupID, updated, message("user_send_text", sender, "", 0), false)
		if n := strings.Count(got, "- File \""); n != len(want) {
			t.Errorf("%s: %d files, want %v\n%s", what, n, want, got)
		}
		for _, name := range want {
			if !strings.Contains(got, fmt.Sprintf("- File %q, gửi lúc ", name)) {
				t.Errorf("%s: %s is missing in\n%s", what, name, got)
			}
		}
	}

	customer := "zu-khach-" + tenant[:6]
	inSession := message("user_send_file", customer, "trong-phien.zip", time.Hour)
	startChatMemoryTurn(ctx, chatMemoryTurn(tenant, channel.ID, pkg.NewUUID(), customer, "", "", "", "KH01", nil, false), inSession, "[Tệp đính kèm]", "")
	archiveZaloOADirectInboundLine(ctx, channel, creds, message("user_send_file", customer, "ngoai-phien.zip", 2*time.Hour), "")
	archiveZaloOADirectInboundLine(ctx, channel, creds, message("user_send_file", customer, "cu.zip", 7*time.Hour), "")
	expect("customer", "", customer, time.Time{}, "trong-phien.zip", "ngoai-phien.zip")

	group := "gr-" + tenant[:6]
	for sender, name := range map[string]string{customer: "cua-khach.zip", "zu-khac-" + tenant[:6]: "cua-nguoi-khac.zip"} {
		recordGroupLineOutsideSession(ctx, tenant, channel.ID, message("user_send_group_file", sender, name, time.Hour), group, "Nhóm", "[Tệp đính kèm]", "", false)
	}
	expect("group", group, customer, time.Time{}, "cua-khach.zip")
	expect("group given to another customer", group, customer, now.Add(-time.Minute))

	guest := "zu-guest-" + tenant[:6]
	reads := ChannelMetadata{GuestFileReadingEnabled: true}
	keepZaloOAGuestFile(ctx, channel, creds, reads, message("user_send_file", guest, "khong-phien.zip", time.Minute))
	expect("guest without a session", "", guest, time.Time{})
	key := zaloOAGuestSessionKey(channel.ID, guest)
	if err := client.Set(ctx, key, pkg.NewUUID()+":"+strconv.FormatInt(now.UnixMilli(), 10), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Del(ctx, key) })
	unsigned := message("user_send_file", guest, "khong-ky.zip", time.Minute)
	unsigned.SignatureVerified = false
	keepZaloOAGuestFile(ctx, channel, creds, reads, unsigned)
	// A channel that was never set up for it keeps nothing.
	keepZaloOAGuestFile(ctx, channel, creds, ChannelMetadata{}, message("user_send_file", guest, "chua-bat.zip", time.Minute))
	expect("guest, switch off", "", guest, time.Time{})
	keepZaloOAGuestFile(ctx, channel, creds, reads, message("user_send_file", guest, "bao-hanh.zip", time.Minute))
	expect("guest", "", guest, time.Time{}, "bao-hanh.zip")
}
