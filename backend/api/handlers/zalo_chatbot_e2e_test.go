package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type chatbotFixtureTransport func(*http.Request) (*http.Response, error)

func (f chatbotFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Establish the behavior any future transport must match without connecting to
// Zalo, Langflow, ERP, MySQL or Redis. The signed HTTP webhook and worker are real.
func TestOAGroupChatbotReplyEndToEnd(t *testing.T) {
	const question = "Bên mình có mẫu mũ nửa đầu che tai không, giá tầm nào?"
	const answer = "Dạ, em cần thêm thông tin mẫu mũ anh/chị đang quan tâm."
	const customer = "fixture-zalo-customer"
	const groupID = "fixture-zalo-group"
	const customerCode = "fixture-customer-code"

	cfg := &config.Config{
		EncryptionKey:        "0123456789abcdef0123456789abcdef",
		ZaloOAWebhookSecret:  "fixture-secret",
		LangflowAPIURL:       "https://langflow.test",
		LangflowPublicFlowID: "fixture-public-flow",
	}
	creds, err := pkg.Encrypt([]byte(`{"app_id":"fixture-app","oa_id":"fixture-oa","access_token":"fixture-token"}`), cfg.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	originalDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = originalDB; _ = pool.Close() })
	channel := models.Channel{
		ID: "fixture-channel", TenantID: "fixture-tenant", ChannelType: "zalo_oa", ExternalID: "fixture-oa",
		IsActive: true, AutoReplyEnabled: true, CredentialsEncrypted: creds, Metadata: `{"group_assistant_mode":true}`,
	}
	if err := database.Callback().Query().After("gorm:query").Register("fixture:oa-chatbot", func(q *gorm.DB) {
		switch dest := q.Statement.Dest.(type) {
		case *[]models.Channel:
			*dest = []models.Channel{channel}
		case *models.CRMGroup:
			if slices.Contains(q.Statement.Vars, any(groupID)) {
				*dest = models.CRMGroup{ID: "fixture-crm-group", ChannelID: channel.ID, TenantID: channel.TenantID, ZaloGroupID: groupID, CustomerCode: "other-customer"}
			} else {
				q.AddError(gorm.ErrRecordNotFound)
			}
		case *models.ZaloCustomer:
			if slices.Contains(q.Statement.Vars, any(customer)) {
				*dest = models.ZaloCustomer{ID: "fixture-customer", Name: "Khách thử nghiệm", CustomerCode: customerCode, Status: "approved"}
			} else {
				q.AddError(gorm.ErrRecordNotFound)
			}
		case *models.ZaloWhitelist:
			q.AddError(gorm.ErrRecordNotFound)
		}
	}); err != nil {
		t.Fatal(err)
	}
	usageWritten := make(chan struct{}, 4)
	if err := database.Callback().Create().After("gorm:create").Register("fixture:chatbot-usage", func(q *gorm.DB) {
		if usage, ok := q.Statement.Dest.(*models.AIUsageLog); ok && usage.ChannelID == channel.ID {
			usageWritten <- struct{}{}
		}
	}); err != nil {
		t.Fatal(err)
	}

	var flowCalls, sendCalls int
	var rejectSend bool
	originalTransport := http.DefaultTransport
	http.DefaultTransport = chatbotFixtureTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Host + r.URL.Path {
		case "langflow.test/api/v1/run/fixture-public-flow":
			flowCalls++
			var input struct {
				Text   string         `json:"input_value"`
				Tweaks map[string]any `json:"tweaks"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || !strings.Contains(input.Text, question) {
				return nil, fmt.Errorf("question missing from Langflow request: %v", err)
			}
			token, _ := input.Tweaks["permission_token"].(string)
			permissions, err := engine.VerifyPermissionToken(token, cfg.EncryptionKey)
			if err != nil || permissions.TenantID != channel.TenantID || permissions.ChannelID != channel.ID ||
				permissions.ZaloUserID != customer || permissions.ZaloGroupID != groupID || permissions.AgentType != "public" ||
				permissions.CustomerCode != customerCode || !permissions.GroupGuest {
				return nil, fmt.Errorf("unexpected guest permissions: %+v, %v", permissions, err)
			}
			body = fmt.Sprintf(`{"usage":{"provider":"openai","model":"fixture-model","input_tokens":5},"outputs":[{"outputs":[{"text":%q}]}]}`, answer)
		case "openapi.zalo.me/v3.0/oa/group/message":
			sendCalls++
			var output struct {
				Recipient struct {
					GroupID string `json:"group_id"`
					UserID  string `json:"user_id"`
				} `json:"recipient"`
				Message struct{ Text string } `json:"message"`
			}
			if err := json.NewDecoder(r.Body).Decode(&output); err != nil || output.Recipient.GroupID != groupID ||
				output.Recipient.UserID != "" || output.Message.Text != answer {
				return nil, fmt.Errorf("unexpected outgoing reply: %+v, %v", output, err)
			}
			body = `{"error":0,"data":{"group_id":"fixture-zalo-group","message_id":"fixture-reply"}}`
			if rejectSend {
				body = `{"error":123,"message":"fixture send rejected"}`
			}
		default:
			return nil, fmt.Errorf("blocked unexpected test HTTP request to %s", r.URL.Host+r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = originalTransport })

	worker := workers.HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	var workerErr error
	var queued int
	oldSink := zaloWebhookSink
	zaloWebhookSink = func(event workers.ZaloWebhookPayload) {
		queued++
		task, err := workers.NewZaloWebhookTask(event)
		if err != nil {
			workerErr = err
			return
		}
		workerErr = worker(t.Context(), task)
	}
	t.Cleanup(func() { zaloWebhookSink = oldSink })
	router := gin.New()
	router.POST("/api/v1/webhooks/zalo", ZaloWebhookHandler(cfg))

	for _, tc := range []struct {
		name, sender                                      string
		badSignature, disabled, selfEcho, reject, runFlow bool
	}{
		{name: "approved sender receives one reply in the source group", sender: customer, runFlow: true},
		{name: "unlinked sender is ignored", sender: "fixture-unlinked"},
		{name: "disabled channel stays silent", sender: customer, disabled: true},
		{name: "own outbound event does not trigger a response", sender: "fixture-oa", selfEcho: true},
		{name: "invalid signature never reaches the worker", sender: customer, badSignature: true},
		{name: "delivery rejection is reported to the worker", sender: customer, reject: true, runFlow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flowCalls, sendCalls, queued, workerErr = 0, 0, 0, nil
			channel.AutoReplyEnabled, rejectSend = !tc.disabled, tc.reject
			var event workers.ZaloWebhookPayload
			event.AppID, event.OAID, event.EventName = "fixture-app", "fixture-oa", "user_send_group_text"
			if tc.selfEcho {
				event.EventName = "oa_send_group_text"
			}
			event.Timestamp = strconv.FormatInt(time.Now().UnixMilli(), 10)
			event.Sender.ID, event.Recipient.ID = tc.sender, groupID
			event.Message.Text, event.Message.MsgID = question, tc.name
			body, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			signature := sha256.Sum256([]byte(event.AppID + string(body) + event.Timestamp + cfg.ZaloOAWebhookSecret))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/zalo", bytes.NewReader(body))
			if !tc.badSignature {
				req.Header.Set("X-ZEvent-Signature", fmt.Sprintf("mac=%x", signature))
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if tc.badSignature {
				if response.Code != http.StatusUnauthorized || queued != 0 {
					t.Fatalf("invalid signature reached worker: status=%d queued=%d", response.Code, queued)
				}
				return
			}
			wantQueued := 1
			if tc.selfEcho {
				wantQueued = 0
			}
			if response.Code != http.StatusOK || queued != wantQueued {
				t.Fatalf("webhook status=%d queued=%d, want %d queued", response.Code, queued, wantQueued)
			}
			if tc.reject {
				if workerErr == nil || !strings.Contains(workerErr.Error(), "fixture send rejected") {
					t.Errorf("expected delivery rejection, got %v", workerErr)
				}
			} else if workerErr != nil {
				t.Errorf("unexpected worker error: %v", workerErr)
			}
			wantCalls := 0
			if tc.runFlow {
				wantCalls = 1
				if flowCalls == 1 && sendCalls == 1 {
					select {
					case <-usageWritten:
					case <-time.After(2 * time.Second):
						t.Error("chatbot did not record AI usage")
					}
				}
			}
			if flowCalls != wantCalls || sendCalls != wantCalls {
				t.Errorf("got %d flow calls and %d sends, want %d each", flowCalls, sendCalls, wantCalls)
			}
		})
	}
}
