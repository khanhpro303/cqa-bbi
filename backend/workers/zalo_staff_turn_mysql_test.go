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
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Staff who write to the OA are staff in all the agent reads, whether their
// message came alone or was merged from several, and also when their Zalo names
// no CQA account: the agent is then told why it has no internal work tools.
func TestZaloOAStaffTurnMySQL(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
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
	// Nam also runs a shop: that customer record says nothing about a staff turn.
	shop := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ZaloUserID: "10001", Name: "Shop riêng của Nam", CustomerCode: "S001", Status: "approved"}
	if err := f.db.Create(&shop).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Delete(&shop) })
	const key = "12345678901234567890123456789012"
	oa := strconv.FormatInt(time.Now().UnixNano(), 10)
	credentials, err := pkg.Encrypt([]byte(`{"app_id":"app","oa_id":"`+oa+`","access_token":"x"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&f.channel).Updates(models.Channel{ExternalID: oa, CredentialsEncrypted: credentials, Metadata: `{"complaint_cases":true}`}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND zalo_user_id = ?", f.tenant, "10002").Update("user_id", "").Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&models.AIAgent{}).Where("tenant_id = ?", f.tenant).Updates(map[string]any{"runtime": agents.RuntimeNative, "provider": "openai", "model": "fixture",
		"system_prompt": "Bạn là trợ lý nội bộ.", "tools": `["` + agents.ToolInternalWorkCommit + `","` + agents.ToolComplaintRecord + `"]`}).Error; err != nil {
		t.Fatal(err)
	}
	runtime := &recordingRuntime{text: "Dạ."}
	agents.RegisterRuntime(agents.RuntimeNative, runtime)
	t.Cleanup(func() { agents.RegisterRuntime(agents.RuntimeNative, nil) })
	var lockKey string
	var lease time.Duration
	runtime.onRun = func(ctx context.Context) {
		// A long run: little is left of the lease the lock was taken with.
		if ok, err := client.PExpire(ctx, lockKey, 5*time.Second).Result(); err != nil || !ok {
			t.Errorf("the agent runs without the session lock: %v", err)
		}
	}
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "openapi.zalo.me" {
			return nil, fmt.Errorf("no network in this test: %s", r.URL)
		}
		if strings.Contains(r.URL.Path, "/message") {
			lease = client.PTTL(context.Background(), lockKey).Val()
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"sent"}}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	cfg := &config.Config{EncryptionKey: key}
	unlinked := engine.TaskPromptText(f.tenant, engine.PromptInternalWorkUnlinked)
	staffGuide := engine.TaskPromptText(f.tenant, engine.PromptComplaintStaff)

	for _, c := range []struct {
		name, sender string
		merged       bool
		told         bool // why there are no internal work tools
		photo        bool
	}{
		{"no account, one message", "10002", false, true, false},
		{"no account, merged messages", "10002", true, true, false},
		{"with an account", "10001", false, false, false},
		{"a photo", "10001", false, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			session, sessionID := engine.BuildSessionKey(f.channel.ID, c.sender, ""), pkg.NewUUID()
			t.Cleanup(func() { _ = engine.ClearSessionState(context.Background(), session) })
			if err := client.Set(t.Context(), session, sessionID, time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
			message := func(text string) ZaloWebhookPayload {
				p := ZaloWebhookPayload{AppID: "app", OAID: oa, EventName: "user_send_text", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10), SignatureVerified: true}
				p.Sender.ID, p.Recipient.ID, p.Message.MsgID, p.Message.Text = c.sender, oa, pkg.NewUUID(), text
				return p
			}
			p := message("giao việc cho Mia")
			if c.photo {
				p.EventName = "user_send_image"
				p.Message.Attachments = []ZaloWebhookAttachment{{Type: "image"}}
				p.Message.Attachments[0].Payload.URL = "https://f4-zpc.zdn.vn/photo.jpg"
			}
			if c.merged {
				var ok bool
				if p, ok = mergeZaloTurn(zaloTurnState{SessionID: sessionID, Messages: []ZaloWebhookPayload{p, message("đếm kho chiều nay")}}); !ok {
					t.Fatal("could not merge the turn")
				}
			}
			// As the collector queues it: a public webhook cannot say it is merged.
			body, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			task := asynq.NewTask(TypeZaloWebhook, body)
			runtime.inputs, lockKey, lease = nil, session+":lock", 0
			if err := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)(t.Context(), task); err != nil || len(runtime.inputs) != 1 {
				t.Fatalf("%d runs, %v", len(runtime.inputs), err)
			}
			if lease < engine.SessionLockTTL-10*time.Second {
				t.Errorf("the answer was sent with %v left of the session lock", lease)
			}
			in := runtime.inputs[0]
			if in.Tier != agents.TierPrivate || strings.Contains(in.SystemPrompt, unlinked) != c.told {
				t.Errorf("tier %s, told of the missing account = %v", in.Tier, !c.told)
			}
			if strings.Contains(in.Input, "khách gửi") || strings.Contains(in.Input, "[Ảnh nhân viên gửi: ") != c.photo {
				t.Errorf("input = %q", in.Input)
			}
			if in.CustomerCode != "" || strings.Contains(in.Input+in.SystemPrompt, shop.Name) || strings.Contains(in.Input+in.SystemPrompt, shop.CustomerCode) {
				t.Errorf("the turn is their own shop's: code %q, input %q", in.CustomerCode, in.Input)
			}
			grant, err := engine.VerifyPermissionToken(in.PermissionToken, key)
			if err != nil || grant.CustomerCode != "" || len(grant.CustomerCodes) != 0 || grant.VerifiedZaloCustomerID != "" {
				t.Errorf("the token acts for their own shop: %+v, %v", grant, err)
			}
			if !strings.Contains(in.SystemPrompt, staffGuide) {
				t.Error("the complaint guide takes staff for the customer")
			}
		})
	}
}
