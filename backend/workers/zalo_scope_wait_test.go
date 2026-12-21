package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestZaloScopeWaitQueuesOnceFromVerifiedCustomerTime(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	opt := asynq.RedisClientOpt{Addr: addr}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	channel := models.Channel{ID: uuid.NewString(), TenantID: "tenant", ExternalID: "oa"}
	creds := channels.ZaloOACredentials{AppID: "app", OAId: "oa"}
	msgID := uuid.NewString()
	p := zaloTurnTestPayload("user_send_text", "customer", msgID, "Ngày mai có mưa không?", false)
	p.AppID, p.Recipient.ID = "app", "oa"
	at := time.Now().Add(-20 * time.Second).Truncate(time.Millisecond)
	p.Timestamp = strconv.FormatInt(at.UnixMilli(), 10)
	if _, ok := zaloScopeWaitForEvent(client, channel, creds, models.CRMGroup{}, engine.ZaloGroupAccess{}, p); ok {
		t.Fatal("unsigned request may not queue a customer notice")
	}
	p.SignatureVerified = true
	wait, ok := zaloScopeWaitForEvent(client, channel, creds, models.CRMGroup{}, engine.ZaloGroupAccess{}, p)
	if !ok {
		t.Fatal("signed request in the matching chat was rejected")
	}
	turnID := complaintTurnID(channel.ID, p)
	for range 2 {
		if err := enqueueZaloScopeWait(t.Context(), client, wait, turnID); err != nil {
			t.Fatal(err)
		}
	}
	task, err := inspector.GetTaskInfo("default", "zalo-scope-wait:"+turnID)
	if err != nil {
		t.Fatal(err)
	}
	due := at.Add(2 * time.Minute)
	if task.Type != typeZaloScopeWait || task.NextProcessAt.Before(due) || !task.NextProcessAt.Before(due.Add(2*time.Second)) {
		t.Fatalf("unexpected scheduled wait %+v for source time %v", task, at)
	}
}

func TestZaloScopeWaitChecksForStaffInTheOriginalChat(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	const key = "12345678901234567890123456789012"
	ctx := t.Context()
	client := redis.NewClient(&redis.Options{Addr: addr})
	fixture, err := gorm.Open(mysql.New(mysql.Config{DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := fixture.DB()
	if err != nil {
		t.Fatal(err)
	}
	oldDB, oldRedis, oldTransport := db.DB, db.RedisClient, http.DefaultTransport
	db.DB, db.RedisClient = fixture, client
	t.Cleanup(func() {
		db.DB, db.RedisClient, http.DefaultTransport = oldDB, oldRedis, oldTransport
		_ = client.Close()
		_ = pool.Close()
	})
	const oa, channelID, tenantID = "test-oa", "test-channel", "test-tenant"
	app := uuid.NewString()
	creds, err := pkg.Encrypt([]byte(fmt.Sprintf(`{"access_token":"fixture","oa_id":%q,"app_id":%q}`, oa, app)), key)
	if err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{ID: channelID, TenantID: tenantID, ExternalID: oa, CredentialsEncrypted: creds}
	prompt, ok := engine.LookupTaskPrompt(engine.PromptZaloScopeWaitMessage)
	if !ok {
		t.Fatal("wait message is missing from Task Prompts")
	}
	var override string
	var masterOff bool
	verifiedDirect := true
	// The chat is read for the send only once the wait is over: for a guest,
	// while the session lock is held.
	var lockKey string
	var readOutsideLock bool
	var onChannelRead func()
	err = fixture.Callback().Query().After("gorm:query").Register("test:scope-wait", func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *models.Channel:
			if lockKey != "" && client.Exists(ctx, lockKey).Val() == 0 {
				readOutsideLock = true
			}
			*row = channel
			if read := onChannelRead; read != nil {
				onChannelRead = nil
				read()
			}
		case *[]models.Channel:
			if slices.Contains(tx.Statement.Vars, any("verified-group-staff")) {
				*row = []models.Channel{channel}
			}
		case *models.AppSetting:
			if !masterOff {
				row.ValuePlain = "true"
			}
		case *models.ZaloCustomer:
			if verifiedDirect {
				row.ID = "verified-customer"
			} else {
				_ = tx.AddError(gorm.ErrRecordNotFound)
			}
		case *models.ZaloWhitelist:
			_ = tx.AddError(gorm.ErrRecordNotFound)
		case *[]models.AppSetting:
			if !slices.Contains(tx.Statement.Vars, any(tenantID)) || !slices.Contains(tx.Statement.Vars, any(prompt.SettingKey())) {
				t.Errorf("message query must be scoped to its tenant and task: %v", tx.Statement.Vars)
			}
			if override != "" {
				*row = []models.AppSetting{{SettingKey: prompt.SettingKey(), ValuePlain: override}}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	var sent int
	wantMessage := prompt.Instructions
	http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
		var body struct{ Message struct{ Text string } }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Message.Text != wantMessage {
			t.Fatalf("expected literal notice %q, got %q, error=%v", wantMessage, body.Message.Text, err)
		}
		sent++
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"notice"}}`))}, nil
	})
	at := time.Now().Add(-3 * time.Minute).Truncate(time.Millisecond)
	wait := zaloScopeWaitPayload{TenantID: tenantID, ChannelID: channelID, AppID: app, OAID: oa,
		SenderID: "customer", SentAtMS: at.UnixMilli(), MessageIDs: []string{"customer-q"}}
	run := func(payload zaloScopeWaitPayload, want int) {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		sent = 0
		if err := handleZaloScopeWait(&config.Config{EncryptionKey: key})(ctx, asynq.NewTask(typeZaloScopeWait, body)); err != nil || sent != want {
			t.Fatalf("sent=%d, want=%d, error=%v", sent, want, err)
		}
	}
	managerReply := func(event, recipient, id, admin, quote string, at time.Time) {
		t.Helper()
		p := zaloTurnTestPayload(event, oa, id, "Nhân viên đã trả lời", true)
		p.AppID, p.OAID, p.Recipient.ID, p.Sender.AdminID = app, oa, recipient, admin
		p.Timestamp, p.Message.QuoteMsgID = strconv.FormatInt(at.UnixMilli(), 10), quote
		if err := RecordZaloOAOutboundContext(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	managerReply("oa_send_text", wait.SenderID, "before", "manager", "", at.Add(-time.Second))
	managerReply("oa_send_text", wait.SenderID, "bot", "", "", at.Add(time.Second))
	managerReply("oa_send_text", "different-customer", "other", "manager", "", at.Add(time.Second))
	run(wait, 1)
	managerReply("oa_send_text", wait.SenderID, "after", "manager", "", at.Add(time.Second))
	managerReply("oa_send_text", wait.SenderID, "older-replay", "manager", "", at.Add(-time.Second))
	run(wait, 0)
	// A staff reply that lands while the chat is read for the send still
	// stops the notice: the reply mark is read last, right before the send.
	late := wait
	late.SenderID = "customer-late"
	onChannelRead = func() { managerReply("oa_send_text", late.SenderID, "late", "manager", "", at.Add(time.Second)) }
	run(late, 0)
	if onChannelRead != nil {
		t.Fatal("the chat was not read for the send")
	}

	verifiedDirect = false
	guest := wait
	guest.SenderID = "guest-" + app
	run(guest, 0) // A notice queued before activation IDs were added.
	guest.GuestSessionID = "first-activation"
	run(guest, 0) // No session.
	guestKey := zaloOAGuestSessionKey(channelID, guest.SenderID)
	t.Cleanup(func() { client.Del(context.Background(), guestKey) })
	if err := client.Set(ctx, guestKey, guest.GuestSessionID+":"+strconv.FormatInt(at.UnixMilli(), 10), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	lockKey = guestKey + ":lock"
	run(guest, 1)
	if readOutsideLock {
		t.Fatal("the channel was read for the send before the guest session lock was held")
	}
	lockKey = ""
	if err := client.Set(ctx, guestKey, "new-activation:"+strconv.FormatInt(at.UnixMilli(), 10), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	run(guest, 0) // A previous session's notice cannot reach the new one.

	// The already queued turn must use the latest override, as literal text.
	override = `{"text":"Bên em đang kiểm tra, anh/chị chờ giúp em nhé"}`
	wantMessage = override
	wait.GroupID = "group"
	run(wait, 0) // A group wait queued without its arrival access is dropped.
	wait.GroupAccess = &engine.ZaloGroupAccess{Allowed: true, CRMGroupID: "crm", CustomerCodes: []string{"KH01"}}
	managerReply("oa_send_group_text", wait.GroupID, "other-quote", "", "different-q", at.Add(time.Second))
	run(wait, 0) // The group is no longer classified as the turn's group.
	managerReply("oa_send_group_text", wait.GroupID, "matching-quote", "", "customer-q", at.Add(time.Second))
	run(wait, 0)

	wait.GroupID = "staff-group"
	staff := zaloTurnTestPayload("user_send_group_text", "verified-group-staff", "staff-answer", "Dạ, em đang xử lý", true)
	staff.AppID, staff.Recipient.ID, staff.OAID = app, wait.GroupID, oa
	staff.Timestamp = strconv.FormatInt(at.Add(time.Second).UnixMilli(), 10)
	if err := RecordZaloOAGroupStaffReply(ctx, staff, key); err != nil {
		t.Fatal(err)
	}
	run(wait, 0)

	wait.GroupID, masterOff = "other-group", true
	run(wait, 0)
}
