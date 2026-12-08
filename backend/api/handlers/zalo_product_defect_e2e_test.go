package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

func TestZaloProductDefectRoutesMySQL(t *testing.T) {
	redisAddr := os.Getenv("TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	previousRedis := db.RedisClient
	client := redis.NewClient(&redis.Options{Addr: redisAddr, DB: 14})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previousRedis; _ = client.Close() })
	database := facebookOAuthTestDatabase(t)
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	const key = stockFixtureSigningKey
	tenant := uuid.NewString()
	const internbotCustomerGroup = "604"
	const report = "em thấy chất lượng dây gài rất kém và đường khâu nữa ạ"
	t.Setenv("JWT_SECRET", key)
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "fixture")
	createFacebookOAuthTenant(t, database, tenant)
	save := func(row any) {
		t.Helper()
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"ai_provider": "openrouter", "ai_base_url": "https://defect-model.test", "ai_api_key_openrouter": "fixture-key",
	} {
		save(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: name, ValuePlain: value})
	}
	oaCredentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"100"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	oa := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "100",
		IsActive: true, AutoReplyEnabled: true, CredentialsEncrypted: oaCredentials}
	staffGroup := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, ChannelID: oa.ID, ZaloGroupID: "888", Name: "Nhóm xử lý"}
	oa.Metadata = fmt.Sprintf(`{"handover_alert_group_id":%q}`, staffGroup.ID)
	save(&oa)
	save(&staffGroup)
	save(&models.ZaloCustomer{ID: uuid.NewString(), TenantID: tenant, ZaloUserID: "601", Name: "Khách OA", Status: "approved"})
	personal := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "200",
		IsActive: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("fixture"), Metadata: oa.Metadata}
	save(&personal)
	now := time.Now().UTC()
	save(&models.PersonalZaloThreadApproval{ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
		ThreadType: personalZaloThreadUser, ThreadID: "602", Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Minute)})
	mode := personalZaloInternbotConfig{Mode: "internbot", Enabled: true, SupervisorGroupID: "999", SupervisorAccountID: "300",
		Version: uuid.NewString(), ActivatedAt: now.Add(-time.Minute)}
	metadata := make(map[string]any)
	writePersonalZaloInternbotConfig(metadata, mode)
	rawMetadata, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	internbot := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "personal_zalo_import",
		ExternalID: mode.SupervisorAccountID, IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: string(rawMetadata)}
	save(&internbot)
	save(&models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, ChannelID: internbot.ID,
		ZaloGroupID: internbotCustomerGroup, Name: "S062", CustomerCode: "S062"})
	save(&models.PersonalZaloInternbotRoster{ChannelID: internbot.ID, AccountExternalID: internbot.ExternalID,
		CapturedAt: now, Groups: `[{"id":"999","name":"Giám sát"}]`})

	var modelCalls, staffSends int
	originalTransport := http.DefaultTransport
	http.DefaultTransport = chatbotFixtureTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Hostname() {
		case "defect-model.test":
			input, err := io.ReadAll(req.Body)
			if err != nil || !strings.Contains(string(input), report) {
				return nil, fmt.Errorf("unexpected product-defect classifier input")
			}
			if strings.Contains(string(input), "PRODUCT_DEFECT") {
				modelCalls++
				body = `{"choices":[{"message":{"content":"PRODUCT_DEFECT"}}]}`
			} else {
				body = `{"choices":[{"message":{"content":"{}"}}]}`
			}
		case "openapi.zalo.me":
			input, err := io.ReadAll(req.Body)
			if err != nil || !strings.Contains(string(input), staffGroup.ZaloGroupID) {
				return nil, fmt.Errorf("unexpected Zalo recipient")
			}
			staffSends++
			body = fmt.Sprintf(`{"error":0,"data":{"group_id":%q,"message_id":"fixture-alert"}}`, staffGroup.ZaloGroupID)
		default:
			return nil, fmt.Errorf("unexpected test transport host: %s", req.URL.Hostname())
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	cfg := &config.Config{EncryptionKey: key}
	assertOnlyComplaint := func(t *testing.T, channelID string) {
		t.Helper()
		var cases []models.CustomerCase
		if err := database.Where("tenant_id = ? AND channel_id = ?", tenant, channelID).Find(&cases).Error; err != nil {
			t.Fatal(err)
		}
		if len(cases) != 1 || cases[0].CaseKind != customercases.CaseKindComplaint ||
			cases[0].Type != "product_defect" || cases[0].Detail != report {
			t.Fatalf("expected one product-defect complaint for this channel, got %+v", cases)
		}
	}
	t.Run("Zalo OA", func(t *testing.T) {
		payload := workers.ZaloWebhookPayload{EventName: "user_send_text", OAID: oa.ExternalID, SignatureVerified: true}
		payload.Sender.ID, payload.Recipient.ID, payload.Message.MsgID, payload.Message.Text = "601", oa.ExternalID, "oa-defect", report
		task, err := workers.NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		handle := workers.HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
		if err := handle(t.Context(), task); err != nil {
			t.Fatal(err)
		}
		if staffSends != 1 {
			t.Fatalf("expected one OA staff handoff, got %d", staffSends)
		}
		assertOnlyComplaint(t, oa.ID)
	})

	callPersonal := func(t *testing.T, channel models.Channel, sender string, internbotMode bool) *httptest.ResponseRecorder {
		t.Helper()
		request := personalZaloChatbotRequest{
			SchemaVersion: personalZaloDirectProtocol, RequestID: "request-" + sender,
			TenantID: tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender,
			MessageID: "defect-" + sender, Text: report, SentAt: now,
		}
		if internbotMode {
			request.SchemaVersion = personalZaloInternbotProtocol
			request.ThreadType, request.ThreadID, request.SourceName = personalZaloThreadGroup, internbotCustomerGroup, "S062"
			request.SupportsInternbot = true
		}
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("internal_request_id", request.RequestID)
		c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		newPersonalZaloChatbotHandler(cfg, func() time.Time { return now })(c)
		return rec
	}
	t.Run("Zalo cá nhân", func(t *testing.T) {
		rec := callPersonal(t, personal, "602", false)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "đã chuyển thông tin") || staffSends != 2 {
			t.Fatalf("expected acknowledgement after staff handoff, got %d %s with %d staff sends", rec.Code, rec.Body, staffSends)
		}
		assertOnlyComplaint(t, personal.ID)
	})
	t.Run("Internbot", func(t *testing.T) {
		before := modelCalls
		for range 2 {
			rec := callPersonal(t, internbot, "603", true)
			var body struct {
				Delivery personalZaloInternbotDelivery `json:"internbot_delivery"`
			}
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil ||
				body.Delivery.GroupID != mode.SupervisorGroupID || body.Delivery.Token == "" ||
				!strings.Contains(body.Delivery.Text, "Đã lưu trong mục Khiếu nại") {
				t.Fatalf("expected signed supervisor-only draft, got %d %s", rec.Code, rec.Body)
			}
		}
		if staffSends != 2 || modelCalls != before+1 {
			t.Fatalf("replay must reuse the saved complaint and keep supervisor-only delivery, got %d staff sends and %d model calls", staffSends, modelCalls-before)
		}
		assertOnlyComplaint(t, internbot.ID)
		var saved models.CustomerCase
		if err := database.Where("tenant_id = ? AND channel_id = ?", tenant, internbot.ID).Take(&saved).Error; err != nil {
			t.Fatal(err)
		}
		if saved.SubjectType != "group" || saved.SubjectID != internbotCustomerGroup || saved.CustomerCode != "S062" {
			t.Fatalf("complaint must belong to the source CRM group, got %s %s %s", saved.SubjectType, saved.SubjectID, saved.CustomerCode)
		}
	})
}
