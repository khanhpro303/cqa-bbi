package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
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
	const acknowledgment = "Đúng rồi ạ"
	const staffUpdate = "Em đã cập nhật phương án giao theo yêu cầu."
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
	var expectBatch, unclassified, internal bool
	sender := customer // the sender of the current case
	if err := database.Callback().Query().After("gorm:query").Register("fixture:oa-chatbot", func(q *gorm.DB) {
		if agentstest.Serve(q, channel.TenantID, "") {
			return
		}
		switch dest := q.Statement.Dest.(type) {
		case *models.Channel:
			*dest = channel
		case *[]models.Channel:
			*dest = []models.Channel{channel}
		case *[]models.CRMGroup:
			if slices.Contains(q.Statement.Vars, any(groupID)) && slices.Contains(q.Statement.Vars, any(channel.ID)) {
				*dest = []models.CRMGroup{{ID: "fixture-crm-group", ChannelID: channel.ID, TenantID: channel.TenantID, ZaloGroupID: groupID, CustomerCode: customerCode}}
				if unclassified || internal {
					(*dest)[0].CustomerCode = ""
					(*dest)[0].BotInternal = internal
				}
			}
		case *models.CRMGroup:
			if slices.Contains(q.Statement.Vars, any(groupID)) {
				*dest = models.CRMGroup{ID: "fixture-crm-group", ChannelID: channel.ID, TenantID: channel.TenantID, ZaloGroupID: groupID, CustomerCode: customerCode}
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
		case *[]string:
			switch q.Statement.Table {
			case "zalo_customers":
				if slices.Contains(q.Statement.Vars, any(customer)) {
					*dest = []string{"fixture-customer"}
				}
			case "crm_group_customer_codes", "zalo_customer_codes":
				if !unclassified && !internal {
					*dest = []string{customerCode}
				}
			}
		case *int64:
			if q.Statement.Table == "crm_group_customers" {
				*dest = 1
				q.RowsAffected = 1
			}
		case *[]models.AppSetting:
			if expectBatch && slices.Contains(q.Statement.Vars, any("ai_provider")) {
				*dest = append(*dest,
					models.AppSetting{SettingKey: "ai_provider", ValuePlain: "openrouter"},
					models.AppSetting{SettingKey: "ai_base_url", ValuePlain: "https://classifier.test"},
					models.AppSetting{SettingKey: "ai_api_key_openrouter", ValuePlain: "fixture"},
				)
			}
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

	var collectionCalls, classifierCalls, flowCalls, sendCalls int
	var rejectSend bool
	checkTimeline := func(input string) error {
		_, timeline, _ := strings.Cut(input, "<tin_oa_trong_batch>\n")
		first := strings.Index(timeline, "Khách trong lượt hiện tại: "+question)
		staff := strings.Index(timeline, "OA đã gửi (chưa xác định người gửi): "+staffUpdate)
		second := strings.Index(timeline, "Khách trong lượt hiện tại: "+acknowledgment)
		if first < 0 || staff <= first || second <= staff || strings.Count(timeline, staffUpdate) != 1 || strings.Contains(timeline, "tin giả") {
			return fmt.Errorf("OA batch did not contain the expected chronological context: %q", timeline)
		}
		return nil
	}
	originalTransport := http.DefaultTransport
	http.DefaultTransport = chatbotFixtureTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Host + r.URL.Path {
		case "classifier.test/chat/completions":
			var input struct{ Messages []struct{ Content string } }
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.Messages) != 2 {
				return nil, fmt.Errorf("invalid classifier request: %v", err)
			}
			if strings.Contains(input.Messages[0].Content, "Chỉ trả về đúng một nhãn PRODUCT_DEFECT hoặc OTHER") {
				body = `{"choices":[{"message":{"content":"OTHER"}}]}`
				break
			}
			if strings.Contains(input.Messages[0].Content, "Chỉ trả đúng một từ WAIT hoặc READY") {
				collectionCalls++
				if !strings.Contains(input.Messages[1].Content, question) || strings.Contains(input.Messages[1].Content, acknowledgment) {
					return nil, fmt.Errorf("collection classifier should see the first customer bubble: %q", input.Messages[1].Content)
				}
				body = `{"choices":[{"message":{"content":"WAIT"}}]}`
				break
			}
			classifierCalls++
			if err := checkTimeline(input.Messages[1].Content); err != nil {
				return nil, err
			}
			body = `{"choices":[{"message":{"content":"{\"label\":\"IN_SCOPE\"}"}}]}`
		case "langflow.test/api/v1/run/fixture-public-flow":
			flowCalls++
			var input struct {
				Text   string         `json:"input_value"`
				Tweaks map[string]any `json:"tweaks"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil ||
				(!strings.Contains(input.Text, question) && !strings.Contains(input.Text, acknowledgment)) ||
				!strings.Contains(input.Text, engine.ZaloQuietReply) {
				return nil, fmt.Errorf("OA request missing the turn or contextual reply guide: %v", err)
			}
			if expectBatch {
				if err := checkTimeline(input.Text); err != nil {
					return nil, err
				}
			}
			token, _ := input.Tweaks["permission_token"].(string)
			permissions, err := engine.VerifyPermissionToken(token, cfg.EncryptionKey)
			if err != nil || permissions.TenantID != channel.TenantID || permissions.ChannelID != channel.ID ||
				permissions.ZaloUserID != sender || permissions.ZaloGroupID != groupID || permissions.AgentType != "public" ||
				permissions.CustomerCode != customerCode {
				return nil, fmt.Errorf("unexpected group permissions: %+v, %v", permissions, err)
			}
			reply := answer
			if strings.Contains(input.Text, acknowledgment) {
				reply = engine.ZaloQuietReply
			}
			body = fmt.Sprintf(`{"usage":{"provider":"openai","model":"fixture-model","input_tokens":5},"outputs":[{"outputs":[{"text":%q}]}]}`, reply)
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
		name, sender                                             string
		badSignature, disabled, selfEcho, reject, runFlow, quiet bool
		unclassified, internal                                   bool
	}{
		{name: "approved sender receives one reply in the source group", sender: customer, runFlow: true},
		{name: "unlinked member is served as the group's customer", sender: "fixture-unlinked", runFlow: true},
		{name: "unclassified group blocks verified customer", sender: customer, unclassified: true},
		{name: "unclassified group ignores defect", sender: "fixture-unlinked", unclassified: true},
		{name: "internal group ignores non-staff defect", sender: "fixture-unlinked", internal: true},
		{name: "disabled channel stays silent", sender: customer, disabled: true},
		{name: "own outbound event does not trigger a response", sender: "fixture-oa", selfEcho: true},
		{name: "invalid signature never reaches the worker", sender: customer, badSignature: true},
		{name: "delivery rejection is reported to the worker", sender: customer, reject: true, runFlow: true},
		{name: "a routed group acknowledgment can stay quiet", sender: customer, runFlow: true, quiet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flowCalls, sendCalls, queued, workerErr = 0, 0, 0, nil
			sender = tc.sender
			channel.AutoReplyEnabled, rejectSend = !tc.disabled, tc.reject
			var event workers.ZaloWebhookPayload
			event.AppID, event.OAID, event.EventName = "fixture-app", "fixture-oa", "user_send_group_text"
			if tc.selfEcho {
				event.EventName = "oa_send_group_text"
			}
			event.Timestamp = strconv.FormatInt(time.Now().UnixMilli(), 10)
			event.Sender.ID, event.Recipient.ID = tc.sender, groupID
			event.Message.Text, event.Message.MsgID = question, tc.name
			unclassified, internal = tc.unclassified, tc.internal
			if unclassified || internal {
				event.Message.Text = "[@fixture-oa] Hàng bị lỗi, ghi nhận khiếu nại giúp tôi"
				old := channel.Metadata
				channel.Metadata = `{"group_assistant_mode":true,"complaint_cases":true}`
				defer func() { channel.Metadata = old; unclassified, internal = false, false }()
			}
			if tc.quiet {
				event.Message.Text = "[@fixture-oa] " + acknowledgment
			}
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
			wantFlow, wantSends := 0, 0
			if tc.runFlow {
				wantFlow = 1
				if !tc.quiet {
					wantSends = 1
				}
				if flowCalls == 1 {
					select {
					case <-usageWritten:
					case <-time.After(2 * time.Second):
						t.Error("chatbot did not record AI usage")
					}
				}
			}
			if flowCalls != wantFlow || sendCalls != wantSends {
				t.Errorf("got %d flow calls and %d sends, want %d and %d", flowCalls, sendCalls, wantFlow, wantSends)
			}
		})
	}

	t.Run("staff send during the batch reaches the reply model once", func(t *testing.T) {
		addr := os.Getenv("TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		t.Setenv("DB_PASSWORD", "fixture")
		t.Setenv("JWT_SECRET", "fixture-jwt-secret-for-oa-batch-test")
		t.Setenv("ENCRYPTION_KEY", cfg.EncryptionKey)
		const fixtureDB = 9
		redisClient := redis.NewClient(&redis.Options{Addr: addr, DB: fixtureDB})
		inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr, DB: fixtureDB})
		previousRedis := db.RedisClient
		db.RedisClient = redisClient
		t.Cleanup(func() {
			db.RedisClient = previousRedis
			_ = inspector.Close()
			_ = redisClient.Close()
		})
		batchConfig := *cfg
		batchConfig.RedisURL = "redis://" + addr + "/9"
		batchConfig.ChatbotSessionTimeout = 20
		worker = workers.HandleZaloWebhookTask(&batchConfig, engine.NewLangflowClient(&batchConfig), nil)
		channel.ID = uuid.NewString()
		appID := uuid.NewString()
		channel.CredentialsEncrypted, err = pkg.Encrypt([]byte(fmt.Sprintf(`{"app_id":%q,"oa_id":"fixture-oa","access_token":"fixture-token"}`, appID)), cfg.EncryptionKey)
		if err != nil {
			t.Fatal(err)
		}
		flowCalls, sendCalls, queued, workerErr = 0, 0, 0, nil
		expectBatch, sender = true, customer
		base := time.Now().Add(-10 * time.Second)
		post := func(name, sender, id, message string, at time.Time, signed bool) int {
			t.Helper()
			var event workers.ZaloWebhookPayload
			event.AppID, event.OAID, event.EventName = appID, "fixture-oa", name
			event.Timestamp = strconv.FormatInt(at.UnixMilli(), 10)
			event.Sender.ID, event.Recipient.ID = sender, groupID
			event.Message.Text, event.Message.MsgID = message, id
			if name == "oa_send_group_text" {
				event.Message.MsgID, event.Message.AlternateID = "", id
			}
			body, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			signature := sha256.Sum256([]byte(event.AppID + string(body) + event.Timestamp + cfg.ZaloOAWebhookSecret))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/zalo", bytes.NewReader(body))
			if signed {
				req.Header.Set("X-ZEvent-Signature", fmt.Sprintf("mac=%x", signature))
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			return response.Code
		}
		firstID, secondID := "batch-first-"+channel.ID, "batch-second-"+channel.ID
		if status := post("user_send_group_text", customer, firstID, question, base, true); status != http.StatusOK || workerErr != nil {
			t.Fatalf("first customer webhook status=%d, worker=%v", status, workerErr)
		}
		for range 2 {
			if status := post("oa_send_group_text", "fixture-oa", "manual-send", staffUpdate, base.Add(time.Second), true); status != http.StatusOK {
				t.Fatalf("staff send status=%d", status)
			}
		}
		if status := post("oa_send_group_text", "fixture-oa", "forged-send", "tin giả", base.Add(time.Second), false); status != http.StatusUnauthorized {
			t.Fatalf("unsigned staff send status=%d", status)
		}
		if status := post("user_send_group_text", customer, secondID, acknowledgment, base.Add(2*time.Second), true); status != http.StatusOK || workerErr != nil {
			t.Fatalf("second customer webhook status=%d, worker=%v", status, workerErr)
		}
		if queued != 2 || flowCalls != 0 || sendCalls != 0 {
			t.Fatalf("webhooks triggered work before the batch closed: queued=%d calls=%d sends=%d", queued, flowCalls, sendCalls)
		}

		scheduled, err := inspector.ListScheduledTasks("default")
		if err != nil {
			t.Fatal(err)
		}
		var flush *asynq.TaskInfo
		var key string
		var encoded []byte
		for _, task := range scheduled {
			var envelope struct {
				Key     string
				Version int
			}
			if json.Unmarshal(task.Payload, &envelope) == nil && strings.HasPrefix(envelope.Key, "zalo_turn:") {
				state, _ := redisClient.Get(t.Context(), envelope.Key).Bytes()
				if !bytes.Contains(state, []byte(secondID)) {
					continue
				}
				t.Cleanup(func() { _ = inspector.DeleteTask("default", task.ID) })
				switch envelope.Version {
				case 1:
					wait := time.Until(task.NextProcessAt)
					if wait < conversationturn.ContinuationWait-5*time.Second || wait > conversationturn.ContinuationWait+time.Second {
						t.Fatalf("first OA bubble did not use the model's WAIT decision: scheduled in %v", wait)
					}
				case 2:
					flush, key, encoded = task, envelope.Key, state
				}
			}
		}
		if flush == nil {
			t.Fatal("second customer message did not extend the scheduled batch")
		}
		var state map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &state); err != nil {
			t.Fatalf("read batch state: %v", err)
		}
		state["due_at_ms"] = json.RawMessage(strconv.FormatInt(time.Now().Add(-time.Second).UnixMilli(), 10))
		encoded, err = json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := redisClient.SetArgs(t.Context(), key, encoded, redis.SetArgs{KeepTTL: true}).Err(); err != nil {
			t.Fatal(err)
		}
		if err := workers.HandleZaloTurnFlushTask(&batchConfig)(t.Context(), asynq.NewTask(flush.Type, flush.Payload)); err != nil {
			t.Fatal(err)
		}
		pending, err := inspector.ListPendingTasks("default")
		pending = slices.DeleteFunc(pending, func(task *asynq.TaskInfo) bool {
			return task.Type != workers.TypeZaloWebhook || !bytes.Contains(task.Payload, []byte(secondID))
		})
		if err != nil || len(pending) != 1 {
			t.Fatalf("expected the one collected webhook: %v, err=%v", pending, err)
		}
		t.Cleanup(func() { _ = inspector.DeleteTask("default", pending[0].ID) })
		if err := worker(t.Context(), asynq.NewTask(pending[0].Type, pending[0].Payload)); err != nil {
			t.Fatal(err)
		}
		if collectionCalls != 1 || classifierCalls != 1 || flowCalls != 1 || sendCalls != 0 {
			t.Fatalf("expected one collection decision and one contextual reply, with no extra send: collection=%d classifier=%d flow=%d sends=%d",
				collectionCalls, classifierCalls, flowCalls, sendCalls)
		}
		select {
		case <-usageWritten:
		case <-time.After(2 * time.Second):
			t.Fatal("chatbot did not record AI usage")
		}
	})
}
