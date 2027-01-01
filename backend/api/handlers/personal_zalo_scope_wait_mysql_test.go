package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

// The personal Zalo scope wait acknowledges a group turn under the access it
// arrived with: it reaches the group while the group still matches, and stays
// quiet once the group was relinked to another CRM record, even one with the
// same mã KH.
func TestPersonalZaloGroupScopeWaitKeepsArrivalAccessMySQL(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	testRedis(t)
	t.Setenv("DB_PASSWORD", "fixture")
	saved := db.DB
	if err := db.Connect(dsn, false); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB = saved })

	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	now := time.Now()
	const encryptionKey, importSecret, gatewaySecret = "0123456789abcdef0123456789abcdef",
		"scope-wait-fixture-import-secret", "scope-wait-fixture-gateway-secret-32b"
	credentials, err := pkg.Encrypt([]byte(`{"import_secret":"`+importSecret+`"}`), encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	db.DB.Create(&models.Tenant{ID: tenant, Name: "t", Slug: "t-" + tenant[:8], Settings: "{}", CreatedAt: now, UpdatedAt: now})
	db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: "chatbot_active", ValuePlain: "true", CreatedAt: now, UpdatedAt: now})
	if err := db.DB.Create(&models.Channel{ID: channel, TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "100", Name: "Zalo", IsActive: true,
		PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: credentials,
		Metadata: `{"personal_zalo_group_reply_enabled":true}`, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, ZaloGroupID: "123", Name: "CRM dealer", CustomerCode: "KH01"}
	if err := db.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: channel, AccountExternalID: "100", ThreadType: "group",
		ThreadID: group.ZaloGroupID, DisplayName: group.Name, Status: "approved", Present: true, FirstSeenAt: now.Add(-time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Unscoped().Where("tenant_id = ?", tenant).Delete(&models.CRMGroup{})
		db.DB.Where("channel_id = ?", channel).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.Channel{})
		db.DB.Where("tenant_id = ?", tenant).Delete(&models.AppSetting{})
		db.DB.Where("id = ?", tenant).Delete(&models.Tenant{})
	})

	var mu sync.Mutex
	var notices []personalZaloSessionNotice
	var cfg *config.Config
	// relinkInLimiter relinks the group while the notice waits in the
	// gateway's rate limiter, after CQA's own pre-send check.
	var relinkInLimiter atomic.Bool
	// relinkDuringLookup relinks the group to a new CRM record (same mã KH)
	// while CQA looks up the gateway account, just before the send.
	var relinkDuringLookup atomic.Bool
	relink := func() error {
		if err := db.DB.Unscoped().Where("tenant_id = ? AND zalo_group_id = ?", tenant, group.ZaloGroupID).Delete(&models.CRMGroup{}).Error; err != nil {
			return err
		}
		return db.DB.Create(&models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel, ZaloGroupID: group.ZaloGroupID,
			Name: group.Name, CustomerCode: "KH01"}).Error
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/accounts":
			if relinkDuringLookup.CompareAndSwap(true, false) {
				if err := relink(); err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
			}
			_ = json.NewEncoder(w).Encode(personalZaloGatewayListResponse{Accounts: []personalZaloGatewayAccountRecord{{
				ID: "gateway-account", TenantID: tenant, ChannelID: channel, AccountExternalID: "100", ZaloUID: "100", Status: "connected",
			}}})
		case "/api/v1/accounts/gateway-account/chatbot/session-notice":
			var body personalZaloSessionNotice
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if relinkInLimiter.CompareAndSwap(true, false) {
				if err := relink(); err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
			}
			// Right before its send the gateway asks CQA again.
			status := callPersonalZaloNoticeCheck(t, cfg, tenant, channel, "100", body, importSecret, gatewaySecret)
			switch status {
			case http.StatusOK:
				mu.Lock()
				notices = append(notices, body)
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "sent"})
			case http.StatusNoContent:
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "skipped_access"})
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	cfg = &config.Config{PersonalZaloGatewayBaseURL: gateway.URL, EncryptionKey: encryptionKey}
	sent := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(notices)
	}

	var latest models.Channel
	if err := db.DB.Take(&latest, "id = ?", channel).Error; err != nil {
		t.Fatal(err)
	}
	req := personalZaloChatbotRequest{TenantID: tenant, ChannelID: channel, AccountExternalID: "100", SenderID: "456",
		ThreadID: group.ZaloGroupID, ThreadType: personalZaloThreadGroup, MessageID: "m1", SentAt: now.UTC().Truncate(time.Millisecond)}
	arrival, err := engine.ResolveZaloGroupAccess(t.Context(), latest, group.ZaloGroupID, req.SenderID)
	if err != nil || !arrival.Allowed || arrival.Staff {
		t.Fatalf("arrival access: %+v %v", arrival, err)
	}

	// Scheduling keeps the arrival access in the job, and a group turn
	// without one is not queued.
	opt := asynq.RedisClientOpt{Addr: os.Getenv("TEST_REDIS_ADDR"), DB: 11}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	if err := schedulePersonalZaloScopeWait(client, req, latest); err == nil {
		t.Fatal("a group wait was queued without the turn's arrival access")
	}
	bindPersonalGroupHistory(&req, &arrival)
	if err := schedulePersonalZaloScopeWait(client, req, latest); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(tenant + "\x00" + channel + "\x00100\x00" + req.MessageID))
	taskID := fmt.Sprintf("personal-zalo-scope-wait:%x", digest)
	t.Cleanup(func() { _ = inspector.DeleteTask("default", taskID) })
	info, err := inspector.GetTaskInfo("default", taskID)
	if err != nil {
		t.Fatal(err)
	}
	var queued workers.PersonalZaloScopeWaitPayload
	if err := json.Unmarshal(info.Payload, &queued); err != nil || queued.GroupAccess == nil || !reflect.DeepEqual(*queued.GroupAccess, engine.ZaloGroupAccess{
		CustomerCodes: arrival.CustomerCodes, Allowed: arrival.Allowed, CRMGroupID: arrival.CRMGroupID, GroupUpdatedMillis: arrival.GroupUpdatedMillis,
	}) {
		t.Fatalf("queued wait lost the arrival access: %+v err=%v", queued.GroupAccess, err)
	}

	run := func(payload workers.PersonalZaloScopeWaitPayload) error {
		payload.SentAt = time.Now().Add(-engine.ZaloScopeWaitDelay - time.Minute).UTC()
		task, err := workers.NewPersonalZaloScopeWaitTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		return HandlePersonalZaloScopeWaitTask(cfg)(t.Context(), task)
	}

	// A group wait queued before arrival access was kept stays quiet.
	legacy := queued
	legacy.GroupAccess = nil
	if err := run(legacy); err != nil || sent() != 0 {
		t.Fatalf("legacy group wait: err=%v notices=%d", err, sent())
	}

	// The group still matches: the acknowledgement reaches it.
	message, err := engine.ResolveZaloScopeWaitMessage(t.Context(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(queued); err != nil || sent() != 1 || notices[0].ThreadID != group.ZaloGroupID ||
		notices[0].ThreadType != personalZaloThreadGroup || notices[0].Text != message || !notices[0].WhileCollecting {
		t.Fatalf("matching group wait: err=%v notices=%v", err, notices)
	}

	// The group is relinked to a new CRM record with the same mã KH right
	// before the send (while the gateway account is looked up): the old
	// turn's acknowledgement is not sent, then or on a later run.
	relinkDuringLookup.Store(true)
	if err := run(queued); err != nil || sent() != 1 || relinkDuringLookup.Load() {
		t.Fatalf("group relinked before the send: err=%v notices=%d", err, sent())
	}
	if err := run(queued); err != nil || sent() != 1 {
		t.Fatalf("relinked group wait: err=%v notices=%d", err, sent())
	}

	// A new turn under the new link: CQA's pre-send check passes, then the
	// group is relinked again while the notice waits in the gateway's rate
	// limiter. The gateway's last check (CQA, from the recheck token) sees
	// it and nothing is sent.
	if err := db.DB.Take(&latest, "id = ?", channel).Error; err != nil {
		t.Fatal(err)
	}
	current, err := engine.ResolveZaloGroupAccess(t.Context(), latest, group.ZaloGroupID, req.SenderID)
	if err != nil || !current.Allowed {
		t.Fatalf("current access: %+v %v", current, err)
	}
	fresh := queued
	fresh.MessageID, fresh.GroupAccess = "m2", &current
	relinkInLimiter.Store(true)
	if err := run(fresh); err != nil || sent() != 1 || relinkInLimiter.Load() {
		t.Fatalf("group relinked in the gateway limiter: err=%v notices=%d", err, sent())
	}
}

// callPersonalZaloNoticeCheck plays the gateway's callback through the real
// route auth: both HMAC signatures (the account's import secret and the
// gateway deployment secret). A request missing either is refused first.
func callPersonalZaloNoticeCheck(t *testing.T, cfg *config.Config, tenant, channel, account string, notice personalZaloSessionNotice,
	importSecret, gatewaySecret string) int {
	t.Helper()
	digest := sha256.Sum256([]byte(notice.Text))
	requestID := pkg.NewUUID()
	body, _ := json.Marshal(map[string]string{
		"request_id": requestID, "tenant_id": tenant, "channel_id": channel, "account_external_id": account,
		"thread_type": notice.ThreadType, "thread_id": notice.ThreadID,
		"text_digest": fmt.Sprintf("%x", digest), "notice_token": notice.RecheckToken,
	})
	gin.SetMode(gin.TestMode)
	router := gin.New()
	auth := middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(cfg.EncryptionKey, gatewaySecret), 5*time.Minute)
	router.POST("/session-notice", auth, NewPersonalZaloSessionNoticeCheckHandler(cfg))
	post := func(withChannel, withGateway bool) int {
		timestamp := fmt.Sprint(time.Now().Unix())
		sign := func(secret string) string {
			mac := hmac.New(sha256.New, []byte(secret))
			fmt.Fprintf(mac, "%s.%s.", timestamp, requestID)
			mac.Write(body)
			return hex.EncodeToString(mac.Sum(nil))
		}
		request := httptest.NewRequest(http.MethodPost, "/session-notice", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CQA-Request-Id", requestID)
		request.Header.Set("X-CQA-Timestamp", timestamp)
		if withChannel {
			request.Header.Set("X-CQA-Signature", sign(importSecret))
		}
		if withGateway {
			request.Header.Set("X-CQA-Chatbot-Signature", sign(gatewaySecret))
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if code := post(false, true); code != http.StatusUnauthorized {
		t.Fatalf("callback without the account signature: %d", code)
	}
	if code := post(true, false); code != http.StatusUnauthorized {
		t.Fatalf("callback without the gateway signature: %d", code)
	}
	return post(true, true)
}
