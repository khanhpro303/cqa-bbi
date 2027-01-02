package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/vietbui/chat-quality-agent/casework"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/intake"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestZaloOAGuestDirectMessageUsesPublicKnowledgeOnly(t *testing.T) {
	key := strings.Repeat("fixture-", 4)
	const (
		question      = gobyQuestion
		answer        = "Dạ, LS2 Goby Man có 3 điểm nổi bật ạ.\n• CE EN 13634:2017, mức 2|2|2|2 WR.\n• Cổ cao bảo vệ mắt cá, gót và ngón chân.\n• Da bò và chi tiết phản quang."
		channelID     = "channel"
		tenantID      = "tenant"
		senderID      = "123456789012345678"
		oaID          = "oa"
		originalID    = "original-oa-message"
		replyID       = "reply-oa-message"
		originalText  = "Nhân viên đã hỏi mẫu LS2 Goby"
		langflowRunID = "019b9890-6c77-7357-b491-e27f8307b59f"
	)
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "fixture@tcp(127.0.0.1:3306)/fixture",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	previousDB, previousRedis := db.DB, db.RedisClient
	db.DB, db.RedisClient = database, nil
	t.Cleanup(func() {
		db.DB, db.RedisClient = previousDB, previousRedis
		_ = pool.Close()
	})

	credentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"oa","app_id":"app"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	langflowToken, err := pkg.Encrypt([]byte("tenant-key"), key)
	if err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{
		ID: channelID, TenantID: tenantID, ChannelType: "zalo_oa", ExternalID: oaID,
		IsActive: true, AutoReplyEnabled: true, CredentialsEncrypted: credentials,
		Metadata: `{"session_keyword":"Chào Bull;Hi Bull","session_end_keyword":"Bye Bull","session_welcome_message":"Em chào anh/chị ạ","session_goodbye_message":"Em chào anh/chị ạ","session_timeout_minutes":30}`,
	}
	// Off until the channel turns it on.
	readsGuestFiles := func() bool {
		return strings.Contains(channel.Metadata, `"guest_file_reading_enabled":true`)
	}
	managerGroupID := strconv.FormatInt(time.Now().UnixMicro(), 10)
	var staffAlerts int
	var staffNotice string
	var recordLookup bool
	flowAnswer := answer
	settings := []models.AppSetting{
		{TenantID: tenantID, SettingKey: agentswitch.SettingKey, ValuePlain: "true"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_url", ValuePlain: "https://langflow.test"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_token", ValueEncrypted: langflowToken},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_flow_id", ValuePlain: "private"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "public"},
	}
	agentsOn, turnOff := true, false
	var duringRun func()
	approvedCustomer := false
	audience := agents.AudienceCustomer
	agentTools := []string{"search_knowledge"}
	agentRuntime := ""
	err = database.Callback().Query().After("gorm:query").Register("test:oa-guest-knowledge", func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *[]models.Channel:
			*row = []models.Channel{channel}
		case *models.CRMGroup:
			if slices.Contains(tx.Statement.Vars, any("fixture-manager")) {
				*row = models.CRMGroup{ID: "fixture-manager", TenantID: tenantID, ChannelID: channelID, ZaloGroupID: managerGroupID}
			} else {
				_ = tx.AddError(gorm.ErrRecordNotFound)
			}
		case *models.ZaloWhitelist:
			_ = tx.AddError(gorm.ErrRecordNotFound)
		case *models.ZaloCustomer:
			if approvedCustomer {
				*row = models.ZaloCustomer{ID: "customer", TenantID: tenantID, ZaloUserID: senderID, Name: "Khách thử", Status: "approved"}
			} else {
				_ = tx.AddError(gorm.ErrRecordNotFound)
			}
		case *models.Message:
			for _, value := range []string{tenantID, channelID, senderID, originalID, replyID} {
				if !slices.Contains(tx.Statement.Vars, any(value)) {
					t.Errorf("OA original lookup missing scope value %q: %v", value, tx.Statement.Vars)
				}
			}
			*row = models.Message{Content: originalText, ContentType: "text", SenderName: "Nhân viên thử"}
		case *[]models.Message:
			if !strings.Contains(tx.Statement.SQL.String(), "$.sender_uid") {
				return // the chat's memory reads messages too
			}
			if !readsGuestFiles() {
				t.Error("the guest's files are looked up while the channel does not read them")
			}
			for _, value := range []string{tenantID, channelID, senderID, replyID} {
				if !slices.Contains(tx.Statement.Vars, any(value)) {
					t.Errorf("the guest's files are looked up without %q: %v", value, tx.Statement.Vars)
				}
			}
			// What the guest sent before: a file of a kind that is not read.
			*row = []models.Message{{ExternalMessageID: "sent-file", ContentType: "file", SentAt: time.Now().Add(-time.Minute),
				Attachments: `[{"type":"file","url":"https://file.zdn.vn/x","name":"bao-hanh.zip"}]`}}
		case *[]models.AppSetting:
			settings[0].ValuePlain = fmt.Sprint(agentsOn)
			*row = settings
		case *models.AppSetting:
			for _, value := range tx.Statement.Vars {
				if value == agentswitch.SettingKey {
					row.ValuePlain = fmt.Sprint(agentsOn)
				}
			}
		case *models.AITeam:
			*row = models.AITeam{ID: "team", IsActive: true, IsDefault: true}
		case *[]models.AITeamMember:
			*row = []models.AITeamMember{{TeamID: "team", AgentID: "agent", Enabled: true}}
		case *[]models.AIAgent:
			var agent models.AIAgent
			agents.Agent{Key: "bao-hanh", Audience: audience, IsActive: true, Runtime: agentRuntime,
				SystemPrompt: "Tư vấn bảo hành.", Tools: agentTools, KnowledgeTags: []string{"bảo hành"}}.ApplyTo(&agent)
			agent.ID, agent.TenantID = "agent", tenantID
			*row = []models.AIAgent{agent}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	usageLogs := make(chan models.AIUsageLog, 2)
	err = database.Callback().Create().After("gorm:create").Register("test:oa-guest-usage", func(tx *gorm.DB) {
		if row, ok := tx.Statement.Dest.(*models.AIUsageLog); ok {
			usageLogs <- *row
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	var replies []string
	flowCalls := 0
	failNetwork := false
	var onSend func()
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
		if onSend != nil {
			onSend()
		}
		if failNetwork {
			return nil, fmt.Errorf("unexpected network call after durable work reply: %s %s", req.Method, req.URL)
		}
		var body string
		switch req.URL.Host + req.URL.Path {
		case "langflow.test/api/v1/flows/public":
			body = `{"data":{"nodes":[{"id":"Agent-fixture","data":{"node":{"template":{"system_prompt":{}}}}}]}}`
		case "langflow.test/api/v1/run/public":
			flowCalls++
			if duringRun != nil {
				duringRun()
			}
			if turnOff {
				agentsOn = false
			}
			permission := req.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN")
			scope, err := engine.VerifyPermissionToken(permission, key)
			if err != nil || scope.TenantID != tenantID || scope.AgentType != agents.TierPublic || !scope.DryRun ||
				len(scope.Groups) != 0 || !slices.Equal(scope.AgentTools, []string{"search_knowledge"}) {
				t.Errorf("guest knowledge permission scope = %+v, err = %v", scope, err)
			} else if scope.AgentKey != "bao-hanh" || !slices.Equal(scope.KnowledgeTags, []string{"bảo hành"}) {
				t.Errorf("guest specialist scope lost agent or tags: %+v", scope)
			}
			if recordLookup {
				if scope == nil || scope.UnansweredLookupID == "" || scope.ZaloUserID != senderID {
					t.Error("handover requires a signed lookup scope for the guest")
				}
				engine.RecordUnansweredLookup(req.Context(), scope)
			}
			if got := req.Header.Get("X-Langflow-Global-Var-CQA_ERP_AGENT_TOKEN"); !strings.HasPrefix(got, "kb-preview:") {
				t.Errorf("guest agent token = %q, want public knowledge preview token", got)
			}
			var input struct {
				Text      string         `json:"input_value"`
				SessionID string         `json:"session_id"`
				Tweaks    map[string]any `json:"tweaks"`
			}
			if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
				return nil, err
			}
			erpQuestion := input.Text == "FF901 còn size L không?" || input.Text == "Công nợ của tôi bao nhiêu?"
			if (strings.TrimPrefix(input.Text, "Chào Bull, ") != question && !erpQuestion) || input.Tweaks["customer_code"] != nil ||
				input.Tweaks["zalo_user_id"] != input.SessionID || !strings.HasPrefix(input.SessionID, "zalo-guest-") ||
				strings.Contains(input.SessionID, senderID) {
				t.Errorf("guest Langflow payload = %+v", input)
			}
			agent, _ := input.Tweaks["Agent-fixture"].(map[string]any)
			prompt, _ := agent["system_prompt"].(string)
			if !strings.Contains(prompt, `Tin "reply-oa-message" trả lời tin gốc "original-oa-message"`) ||
				!strings.Contains(prompt, originalText) {
				t.Errorf("OA Langflow system prompt missing the native reply: %q", prompt)
			}
			if told := strings.Contains(prompt, `- File "bao-hanh.zip", gửi lúc `); told != readsGuestFiles() {
				t.Errorf("the guest's own file is told of = %t, switch = %t: %q", told, readsGuestFiles(), prompt)
			}
			hasProductAdvice := strings.Contains(prompt, "3–4 gạch đầu dòng thật ngắn") && strings.Contains(prompt, "Giữ nguyên mã tiêu chuẩn")
			if wantAdvice := slices.Contains(agentTools, "search_products"); hasProductAdvice != wantAdvice {
				t.Errorf("product advice in guest prompt = %t, agent tools = %v", hasProductAdvice, agentTools)
			}
			if !strings.Contains(prompt, engine.KnowledgeImageMarker) {
				t.Error("guest prompt lacks knowledge image rules")
			}
			if !strings.Contains(prompt, engine.KnowledgeGroundingPrompt) {
				t.Error("guest prompt lacks shared knowledge grounding")
			}
			if !strings.Contains(prompt, "Tư vấn bảo hành.") {
				t.Error("guest specialist prompt missing")
			}
			assertGuestPromptOrder(t, prompt, strings.Contains(channel.Metadata, `"unanswered_handover_enabled":true`))
			// Zalo draws no Markdown.
			answerText := strings.Replace(flowAnswer, "LS2 Goby Man", "**LS2 Goby Man**", 1)
			if erpQuestion { // The guest prompt asks for the verification marker.
				answerText = engine.GuestVerificationMarker
			}
			body = fmt.Sprintf(`{"outputs":[{"outputs":[{"results":{"message":{"text":%q,"run_id":"%s","properties":{"usage":{"input_tokens":23794,"output_tokens":163}}}}}]}]}`, answerText, langflowRunID)
		case "langflow.test/api/v1/monitor/traces/" + langflowRunID:
			body = `{"id":"019b9890-6c77-7357-b491-e27f8307b59f","flowId":"public","spans":[{"type":"agent","outputs":{"logs":[{"message":{"inputs":{"response_metadata":{"model_provider":"openai","model_name":"gpt-5.4-2026-03-05","token_usage":{"prompt_tokens":11408,"completion_tokens":41,"prompt_tokens_details":{"cached_tokens":10880}}}}}},{"message":{"inputs":{"response_metadata":{"model_provider":"openai","model_name":"gpt-5.4-2026-03-05","token_usage":{"prompt_tokens":12386,"completion_tokens":122,"prompt_tokens_details":{"cached_tokens":10880}}}}}}]}}]}`
		case "openapi.zalo.me/v3.0/oa/group/message":
			var notice struct {
				Recipient struct {
					GroupID string `json:"group_id"`
				}
				Message struct{ Text string }
			}
			if err := json.NewDecoder(req.Body).Decode(&notice); err != nil {
				return nil, err
			}
			if notice.Recipient.GroupID != managerGroupID || !strings.Contains(notice.Message.Text, question) {
				t.Errorf("handover did not reach the configured staff group: %+v", notice)
			}
			staffAlerts++
			staffNotice = notice.Message.Text
			body = fmt.Sprintf(`{"error":0,"data":{"group_id":%q,"message_id":"fixture-receipt"}}`, managerGroupID)
		case "openapi.zalo.me/v3.0/oa/message/cs":
			var reply struct {
				Message struct{ Text string }
			}
			if err := json.NewDecoder(req.Body).Decode(&reply); err != nil {
				return nil, err
			}
			replies = append(replies, reply.Message.Text)
			body = `{"error":0}`
		default:
			return nil, fmt.Errorf("unexpected fixture request: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })

	cfg := &config.Config{EncryptionKey: key, ChatbotSessionKeyword: "Chào Bull", ChatbotSessionEndKeyword: "Bye Bull",
		ChatbotSessionWelcomeMessage: "Em chào anh/chị ạ", ChatbotSessionGoodbyeMessage: "Em chào anh/chị ạ", ChatbotSessionTimeout: 30}
	handle := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	sendAt := func(text, event string, signed bool, sentAt time.Time) {
		t.Helper()
		payload := ZaloWebhookPayload{
			AppID: "app", Timestamp: strconv.FormatInt(sentAt.UnixMilli(), 10),
			EventName: event, SignatureVerified: signed,
		}
		payload.Sender.ID, payload.Recipient.ID, payload.Message.Text = senderID, oaID, text
		payload.Message.MsgID, payload.Message.QuoteMsgID = replyID, originalID
		task, err := NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), task); err != nil {
			t.Fatalf("guest message %q: %v", text, err)
		}
	}
	send := func(text, event string, signed bool) {
		sendAt(text, event, signed, time.Now())
	}
	assertResult := func(text string, wantReply string, wantCalls int) {
		t.Helper()
		wantReplies := 0
		if wantReply != "" {
			wantReplies = 1
		}
		if flowCalls != wantCalls || len(replies) != wantReplies || (wantReplies == 1 && replies[0] != wantReply) {
			t.Fatalf("guest message %q: replies=%v flowCalls=%d", text, replies, flowCalls)
		}
	}
	resetResult := func() {
		replies = nil
		flowCalls = 0
	}
	runDurableWork := func(t *testing.T) {
		db.RedisClient = nil
		previous := recordZaloOAReplyWork
		defer func() { recordZaloOAReplyWork = previous }()
		var gotOriginal, gotLegacyTurn string
		recordZaloOAReplyWork = func(_ context.Context, turn engine.InternalWorkTurn, originalMessageID, originalTurnID string) (casework.ReplyResult, error) {
			gotOriginal, gotLegacyTurn = originalMessageID, originalTurnID
			if turn.TurnID == "" || !slices.Equal(turn.MessageIDs, []string{replyID}) || turn.Text != "Có thêm size XXL nhé em" {
				t.Errorf("durable OA reply turn = %+v", turn)
			}
			return casework.ReplyResult{Matched: true}, nil
		}
		approvedCustomer, failNetwork = true, true
		defer func() { approvedCustomer, failNetwork = false, false }()
		flowCalls, replies = 0, nil
		payload := ZaloWebhookPayload{
			AppID: "app", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10),
			EventName: "user_send_text", SignatureVerified: true,
		}
		payload.Sender.ID, payload.Recipient.ID = senderID, oaID
		payload.Message.MsgID, payload.Message.QuoteMsgID = replyID, originalID
		payload.Message.Text = "Có thêm size XXL nhé em"
		task, err := NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), task); err != nil {
			t.Fatal(err)
		}
		if gotOriginal != originalID || gotLegacyTurn == "" || flowCalls != 0 || len(replies) != 0 {
			t.Fatalf("original=%q legacy=%q flow=%d replies=%v", gotOriginal, gotLegacyTurn, flowCalls, replies)
		}
	}

	// With no guest activation store, even a valid public-knowledge question
	// stays silent. This is the always-running regression for the old bypass,
	// which answered before checking any session.
	send(question, "user_send_text", true)
	assertResult(question, "", 0)

	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Run("five-day native reply updates durable work without another handoff", runDurableWork)
		return
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	db.RedisClient = client
	guestKey := zaloOAGuestSessionKey(channelID, senderID)
	standardKey := engine.SessionKey(channelID, senderID, "")
	legacyMemoryKey := "zalo_guest_memory:" + channelID + ":" + senderID
	t.Cleanup(func() {
		client.Del(context.Background(), guestKey, guestKey+":lock", standardKey, legacyMemoryKey)
		_ = client.Close()
	})
	if err := client.Del(t.Context(), guestKey, guestKey+":lock", standardKey, legacyMemoryKey).Err(); err != nil {
		t.Fatal(err)
	}
	// Old standard and guest-memory keys must not authorize the new guest
	// knowledge session.
	if err := client.MSet(t.Context(), standardKey, "standard-session", legacyMemoryKey, "legacy-memory-session").Err(); err != nil {
		t.Fatal(err)
	}
	resetResult()
	send(question, "user_send_text", true)
	assertResult(question, "", 0)
	if client.Exists(t.Context(), guestKey).Val() != 0 {
		t.Fatal("a non-trigger message opened the guest session")
	}

	resetResult()
	send("Chào Bull", "user_send_text", false)
	assertResult("Chào Bull", "", 0)
	if client.Exists(t.Context(), guestKey).Val() != 0 {
		t.Fatal("an unsigned trigger opened the guest session")
	}

	resetResult()
	openedAt := time.Now()
	sendAt("Hi Bull", "user_send_text", true, openedAt)
	assertResult("Hi Bull", "Em chào anh/chị ạ", 0)
	firstSessionID := client.Get(t.Context(), guestKey).Val()
	if firstSessionID == "" || firstSessionID == "standard-session" || firstSessionID == "legacy-memory-session" {
		t.Fatalf("guest session id = %q", firstSessionID)
	}
	if ttl := client.PTTL(t.Context(), guestKey).Val(); ttl <= 0 || ttl > 30*time.Minute {
		t.Fatalf("guest session TTL = %v", ttl)
	}
	resetResult()
	sendAt(question, "user_send_text", true, openedAt.Add(-time.Second))
	assertResult(question, "", 0)

	resetResult()
	send("Chào Bull", "user_send_text", true)
	assertResult("Chào Bull", "", 0)
	if got := client.Get(t.Context(), guestKey).Val(); got != firstSessionID {
		t.Fatalf("repeated trigger replaced guest session %q with %q", firstSessionID, got)
	}

	for _, tc := range []struct {
		text      string
		event     string
		signed    bool
		wantReply string
		wantCalls int
		agentsOn  bool
		audience  string
		tools     []string
	}{
		{question, "user_send_text", true, answer, 1, true, agents.AudienceCustomer, []string{"search_knowledge", "search_products"}},
		{"FF901 còn size L không?", "user_send_text", true, engine.GuestKnowledgeVerificationReply, 1, true, agents.AudienceCustomer, []string{"search_knowledge"}},
		{"Công nợ của tôi bao nhiêu?", "user_send_text", true, engine.GuestKnowledgeVerificationReply, 1, true, agents.AudienceCustomer, []string{"search_knowledge"}},
		{question, "user_send_text", false, "", 0, true, agents.AudienceCustomer, []string{"search_knowledge"}},
		{question, "user_send_group_text", true, "", 0, true, agents.AudienceCustomer, []string{"search_knowledge"}},
		{question, "user_send_text", true, "", 0, false, agents.AudienceCustomer, []string{"search_knowledge"}},
		{question, "user_send_text", true, answer, 1, true, agents.AudienceCustomer, []string{"search_knowledge"}},
		{question, "user_send_text", true, engine.GuestKnowledgeUnavailableReply, 0, true, agents.AudienceCustomer, []string{"lookup_debt"}},
		{"FF901 còn size L không?", "user_send_text", true, engine.GuestKnowledgeUnavailableReply, 0, true, agents.AudienceCustomer, []string{"lookup_debt"}},
		{question, "user_send_text", true, "", 0, true, agents.AudienceStaff, nil},
	} {
		agentsOn, audience, agentTools = tc.agentsOn, tc.audience, tc.tools
		resetResult()
		send(tc.text, tc.event, tc.signed)
		assertResult(tc.text, tc.wantReply, tc.wantCalls)
		if tc.wantCalls == 0 {
			select {
			case row := <-usageLogs:
				t.Fatalf("guest message %q unexpectedly logged AI usage: %+v", tc.text, row)
			default:
			}
			continue
		}
		select {
		case row := <-usageLogs:
			if row.Provider != "openai" || row.Model != "gpt-5.4-2026-03-05" ||
				row.InputTokens != 23794 || row.OutputTokens != 163 ||
				row.CostUSD < 0.012969 || row.CostUSD > 0.012971 {
				t.Fatalf("guest message %q usage = %+v", tc.text, row)
			}
		case <-time.After(time.Second):
			t.Fatalf("guest message %q did not log AI usage", tc.text)
		}
	}

	agentsOn, audience, agentTools = true, agents.AudienceCustomer, []string{"search_knowledge"}
	// Turned off while the agent writes: the answer is not sent.
	turnOff = true
	resetResult()
	send(question, "user_send_text", true)
	assertResult(question, "", 1)
	agentsOn, turnOff = true, false

	t.Run("a slow answer finds its session open", func(t *testing.T) {
		before := channel.Metadata
		defer func() { channel.Metadata, duringRun = before, nil }()
		channel.Metadata = strings.TrimSuffix(before, "}") + `,"session_timeout_minutes":1}`
		var during time.Duration
		duringRun = func() { during = client.PTTL(context.Background(), guestKey).Val() }
		resetResult()
		send(question, "user_send_text", true)
		assertResult(question, answer, 1)
		if during < native.DefaultTurnTimeout {
			t.Errorf("the session would close %v into the answer", during)
		}
		if left := client.PTTL(t.Context(), guestKey).Val(); left > time.Minute || left < 55*time.Second {
			t.Errorf("after the answer the session has %v left, want a minute", left)
		}
	})
	t.Run("the guest's files are read once the channel allows it", func(t *testing.T) {
		before := channel.Metadata
		defer func() { channel.Metadata = before }()
		channel.Metadata = strings.TrimSuffix(before, "}") + `,"guest_file_reading_enabled":true}`
		resetResult()
		send(question, "user_send_text", true)
		assertResult(question, answer, 1)
		<-usageLogs
	})

	t.Run("the run records the guest setup", func(t *testing.T) {
		runtime := &recordingRuntime{text: answer}
		recorded := ""
		runtime.onRun = func(ctx context.Context) {
			recorded = engine.AgentRunMeta(ctx, runtime.inputs[0].PermissionToken, agentsession.Meta{}).Setup
			// A long run: little is left of the lease the lock was taken with.
			db.RedisClient.PExpire(ctx, guestKey+":lock", 5*time.Second)
		}
		var lease time.Duration
		onSend = func() { lease = db.RedisClient.PTTL(context.Background(), guestKey+":lock").Val() }
		defer func() { onSend = nil }()
		agents.RegisterRuntime(agents.RuntimeNative, runtime)
		agentRuntime = agents.RuntimeNative
		defer func() { agentRuntime = ""; agents.RegisterRuntime(agents.RuntimeNative, nil) }()
		resetResult()
		send(question, "user_send_text", true)
		assertResult(question, answer, 0)
		<-usageLogs
		var setup agents.Setup
		if err := json.Unmarshal([]byte(recorded), &setup); err != nil || !setup.Guest || setup.PersonalZalo ||
			setup.Tier != agents.TierPublic || !slices.Equal(setup.Tools(), []string{"search_knowledge"}) {
			t.Fatalf("setup = %+v, %v", setup, err)
		}
		for _, part := range setup.Parts() {
			if !strings.Contains(runtime.inputs[0].SystemPrompt, part.Text) {
				t.Errorf("recorded %s was not in the prompt", part.Key)
			}
		}
		if lease < engine.SessionLockTTL-10*time.Second {
			t.Errorf("the answer was sent with %v left of the session lock", lease)
		}
		if strings.Contains(recorded, question) || strings.Contains(recorded, senderID) {
			t.Error("the setup holds something from the chat")
		}
	})

	goodsLine := engine.ZaloProductRequestPrefix + " tìm kính đen cho mẫu khách hỏi"
	t.Run("internal goods line stays internal without handover", func(t *testing.T) {
		defer func() { flowAnswer = answer }()
		for _, model := range []string{goodsLine, "Dạ, mẫu này có kính trong.\n" + goodsLine, engine.HumanReviewMarker + "\n" + goodsLine} {
			flowAnswer = model
			resetResult()
			send(question, "user_send_text", true)
			assertResult(question, engine.GuestKnowledgeUnavailableReply, 1)
			<-usageLogs
		}
		if staffAlerts != 0 {
			t.Fatalf("a channel without handover sent %d staff alerts", staffAlerts)
		}
	})

	t.Run("guest handover requires a lookup receipt", func(t *testing.T) {
		metadata := channel.Metadata
		channel.Metadata = strings.TrimSuffix(metadata, "}") + `,"unanswered_handover_enabled":true,"handover_alert_group_id":"fixture-manager"}`
		defer func() { channel.Metadata, flowAnswer, recordLookup = metadata, answer, false }()
		for _, tc := range []struct {
			model, want string
			lookup      bool
			alerts      int
		}{
			{engine.HumanReviewMarker, engine.GuestKnowledgeUnavailableReply, false, 0},
			{engine.HumanReviewMarker + "\nCâu thêm của model", engine.GuestKnowledgeUnavailableReply, true, 0},
			{"Anh/chị hỏi mẫu nón nào ạ?", "Anh/chị hỏi mẫu nón nào ạ?", false, 0},
			{goodsLine, engine.GuestKnowledgeUnavailableReply, true, 0},
			{"Dạ, mẫu này có kính trong.\n" + goodsLine, engine.GuestKnowledgeUnavailableReply, true, 0},
			{engine.HumanReviewMarker + "\n" + goodsLine, unansweredCustomerReply(true, true), true, 1},
			{engine.HumanReviewMarker, unansweredCustomerReply(true, true), true, 1},
			{engine.HumanReviewMarker, unansweredCustomerReply(true, true), true, 1},
		} {
			flowAnswer, recordLookup = tc.model, tc.lookup
			resetResult()
			send(question, "user_send_text", true)
			assertResult(question, tc.want, 1)
			if staffAlerts != tc.alerts {
				t.Fatalf("staff alerts = %d, want %d", staffAlerts, tc.alerts)
			}
			if strings.Contains(tc.model, goodsLine) && tc.alerts > 0 && !strings.Contains(staffNotice, "Việc cần làm: tìm kính đen cho mẫu khách hỏi") {
				t.Fatalf("staff alert lacks the goods the guest needs: %q", staffNotice)
			}
			select {
			case <-usageLogs:
			case <-time.After(time.Second):
				t.Fatal("guest answer did not log AI usage")
			}
		}
	})
	resetResult()
	closedAt := time.Now()
	sendAt("Bye Bull", "user_send_text", true, closedAt)
	assertResult("Bye Bull", "Em chào anh/chị ạ", 0)
	closedSessionID, closedFence, err := readZaloOAGuestSession(t.Context(), guestKey)
	if err != nil || closedSessionID != "" || closedFence <= 0 {
		t.Fatalf("closed guest session = id %q fence %d err %v", closedSessionID, closedFence, err)
	}
	resetResult()
	sendAt("Chào Bull", "user_send_text", true, closedAt.Add(-time.Second))
	assertResult("Chào Bull", "", 0)
	if id, fence, err := readZaloOAGuestSession(t.Context(), guestKey); err != nil || id != "" || fence != closedFence {
		t.Fatalf("old opener changed closed guest fence: id %q fence %d err %v", id, fence, err)
	}
	resetResult()
	send(question, "user_send_text", true)
	assertResult(question, "", 0)

	resetResult()
	sendAt("Chào Bull", "user_send_text", true, closedAt.Add(10*time.Millisecond))
	assertResult("Chào Bull", "Em chào anh/chị ạ", 0)
	secondSessionID := client.Get(t.Context(), guestKey).Val()
	if secondSessionID == "" || secondSessionID == firstSessionID {
		t.Fatalf("new guest session id = %q, previous = %q", secondSessionID, firstSessionID)
	}
	if err := client.PExpire(t.Context(), guestKey, 10*time.Millisecond).Err(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for client.Exists(t.Context(), guestKey).Val() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if client.Exists(t.Context(), guestKey).Val() != 0 {
		t.Fatal("guest session did not expire")
	}
	resetResult()
	send(question, "user_send_text", true)
	assertResult(question, "", 0)

	t.Run("the shared session rules", func(t *testing.T) {
		before := channel.Metadata
		settings = append(settings, models.AppSetting{TenantID: tenantID, SettingKey: intake.SessionSetting})
		defer func() { channel.Metadata, settings = before, settings[:len(settings)-1] }()
		for _, tc := range []struct {
			mode, metadata, text, want string
			calls                      int
		}{
			{"staff", before, "Chào Bull, " + question, "", 0}, // a guest is no staff
			{"all", before, "Chào Bull, " + question, answer, 1},
			{"all", before, question, "", 0},
			{"staff", "{}", question, "", 0}, // the default keyword is still needed
			{"all", "{}", question, answer, 1},
			{"all", "{}", "Bye Bull", "", 0},
		} {
			client.Del(t.Context(), guestKey)
			settings[len(settings)-1].ValuePlain, channel.Metadata = tc.mode, tc.metadata
			resetResult()
			send(tc.text, "user_send_text", true)
			assertResult(tc.text, tc.want, tc.calls)
			if opened := strings.Contains(client.Get(t.Context(), guestKey).Val(), "-"); opened != (tc.calls > 0) {
				t.Errorf("%s, %q: session open = %v", tc.mode, tc.text, opened)
			}
			if tc.calls > 0 {
				<-usageLogs
				// What they write next belongs to the same session.
				session := client.Get(t.Context(), guestKey).Val()
				resetResult()
				send(question, "user_send_text", true)
				assertResult(question, answer, 1)
				<-usageLogs
				if client.Get(t.Context(), guestKey).Val() != session {
					t.Error("the next message opened another session")
				}
			}
		}
		client.Del(t.Context(), guestKey)
	})

	t.Run("five-day native reply updates durable work without another handoff", runDurableWork)
}

// The guest rules open the prompt, the line that keeps the rest inside them
// leads the agent's own prompt and the shared reply rules, and the channel's handover and the evidence rules come last.
func assertGuestPromptOrder(t *testing.T, prompt string, handover bool) {
	t.Helper()
	blocks := []string{
		engine.TaskPromptText("tenant", engine.PromptGuestKnowledge),
		engine.TaskPromptText("tenant", engine.PromptPZGuestChannelLead),
		"Tư vấn bảo hành.",
		engine.TaskPromptText("tenant", engine.PromptZaloFollowUp),
		engine.TaskPromptText("tenant", engine.PromptZaloClosingEnding),
	}
	if handover {
		blocks = append(blocks, engine.TaskPromptText("tenant", engine.PromptUnansweredHandover), "Phiên khách OA:")
	} else {
		blocks = append(blocks, engine.GuestNoHandoverGuide)
	}
	blocks = append(blocks, engine.KnowledgeGroundingPrompt)
	at := 0
	for _, block := range blocks {
		i := strings.Index(prompt[at:], block)
		if i < 0 {
			t.Errorf("guest prompt lacks this block, or has it out of order: %.80q", block)
			return
		}
		at += i + len(block)
	}
	if handover && strings.Contains(prompt, engine.GuestNoHandoverGuide) {
		t.Error("guest prompt of a channel with handover forbids it")
	}
	for _, key := range []string{engine.PromptOrderRequest, engine.PromptZaloStockFollowUp} {
		if strings.Contains(prompt, engine.TaskPromptText("tenant", key)) {
			t.Errorf("guest prompt has %s, about tools the guest does not have", key)
		}
	}
}

func TestGuestHandoverRequest(t *testing.T) {
	goods := engine.ZaloProductRequestPrefix + " tìm kính đen"
	for _, tc := range []struct {
		name, reply, action string
		ok                  bool
	}{
		{"marker alone", engine.HumanReviewMarker, "", true},
		{"marker and the goods line", engine.HumanReviewMarker + "\n" + goods, "tìm kính đen", true},
		{"marker and a blank line before the goods", engine.HumanReviewMarker + "\n\n" + goods, "tìm kính đen", true},
		{"marker and other text", engine.HumanReviewMarker + "\nCâu thêm của model", "", false},
		{"text after the goods line", engine.HumanReviewMarker + "\n" + goods + "\nCâu thêm", "", false},
		{"text before the marker", "Dạ\n" + engine.HumanReviewMarker, "", false},
		{"ordinary answer", "Dạ, bảo hành 12 tháng ạ.", "", false},
	} {
		if action, ok := guestHandoverRequest(tc.reply); action != tc.action || ok != tc.ok {
			t.Errorf("%s: got %q %t, want %q %t", tc.name, action, ok, tc.action, tc.ok)
		}
	}
}
