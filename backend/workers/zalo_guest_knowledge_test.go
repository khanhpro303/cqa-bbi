package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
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
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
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
	managerGroupID := strconv.FormatInt(time.Now().UnixMicro(), 10)
	var staffAlerts int
	var recordLookup bool
	flowAnswer := answer
	settings := []models.AppSetting{
		{TenantID: tenantID, SettingKey: "chatbot_active", ValuePlain: "true"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_url", ValuePlain: "https://langflow.test"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_token", ValueEncrypted: langflowToken},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_flow_id", ValuePlain: "private"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "public"},
	}
	agentsOn := false
	approvedCustomer := false
	ownerScope := ""
	ownerLookupChecks := 0
	ownerNoticeReply := false
	approvedOnOtherOA := false
	audience := agents.AudienceCustomer
	var agentTools []string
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
			if approvedOnOtherOA {
				if sql := tx.Statement.SQL.String(); !strings.Contains(sql, "zalo_oa_channel_id = ? AND zalo_oa_account_id = ?") ||
					!slices.Contains(tx.Statement.Vars, any(channelID)) || !slices.Contains(tx.Statement.Vars, any(oaID)) {
					t.Errorf("customer lookup did not bind the exact OA: %s %v", sql, tx.Statement.Vars)
				}
				_ = tx.AddError(gorm.ErrRecordNotFound)
			} else if approvedCustomer {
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
			if ownerNoticeReply {
				*row = models.Message{Content: cloudifyorders.OwnerNoticePrefix + " Đơn hàng mẫu", ContentType: "text", SenderExternalID: oaID, SenderName: "OA"}
			} else {
				*row = models.Message{Content: originalText, ContentType: "text", SenderName: "Nhân viên thử"}
			}
		case *[]models.AppSetting:
			*row = settings
		case *models.AppSetting:
			for _, value := range tx.Statement.Vars {
				if value == agents.EnabledSettingKey && agentsOn {
					row.ValuePlain = "true"
				}
			}
		case *models.AITeam:
			*row = models.AITeam{ID: "team", IsActive: true, IsDefault: true}
		case *[]models.AITeamMember:
			*row = []models.AITeamMember{{TeamID: "team", AgentID: "agent", Enabled: true}}
		case *[]models.AIAgent:
			var agent models.AIAgent
			agents.Agent{Key: "bao-hanh", Audience: audience, IsActive: true,
				SystemPrompt: "Tư vấn bảo hành.", Tools: agentTools, KnowledgeTags: []string{"bảo hành"}}.ApplyTo(&agent)
			agent.ID, agent.TenantID = "agent", tenantID
			*row = []models.AIAgent{agent}
		case *int64:
			sql := tx.Statement.SQL.String()
			if strings.Contains(sql, "crm_group_owners") && ownerScope != "" {
				ownerLookupChecks++
				for _, value := range []string{tenantID, channelID, oaID, senderID} {
					if !slices.Contains(tx.Statement.Vars, any(value)) {
						t.Errorf("private-only owner lookup missing scope value %q: %v", value, tx.Statement.Vars)
					}
				}
				if ownerScope == "same-oa" {
					*row, tx.RowsAffected = 1, 1
				}
			}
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
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
		if failNetwork {
			return nil, fmt.Errorf("unexpected network call after durable work reply: %s %s", req.Method, req.URL)
		}
		var body string
		switch req.URL.Host + req.URL.Path {
		case "langflow.test/api/v1/flows/public":
			body = `{"data":{"nodes":[{"id":"Agent-fixture","data":{"node":{"template":{"system_prompt":{}}}}}]}}`
		case "langflow.test/api/v1/run/public":
			flowCalls++
			permission := req.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN")
			scope, err := engine.VerifyPermissionToken(permission, key)
			if err != nil || scope.TenantID != tenantID || scope.AgentType != agents.TierPublic || !scope.DryRun ||
				len(scope.Groups) != 0 || !slices.Equal(scope.AgentTools, []string{"search_knowledge"}) {
				t.Errorf("guest knowledge permission scope = %+v, err = %v", scope, err)
			} else if agentsOn && (scope.AgentKey != "bao-hanh" || !slices.Equal(scope.KnowledgeTags, []string{"bảo hành"})) {
				t.Errorf("guest specialist scope lost agent or tags: %+v", scope)
			} else if !agentsOn && (scope.AgentKey == "" || len(scope.KnowledgeTags) != 0) {
				t.Errorf("legacy guest scope must be limited without filtering knowledge tags: %+v", scope)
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
			if (input.Text != question && !erpQuestion) || input.Tweaks["customer_code"] != nil ||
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
			hasProductAdvice := strings.Contains(prompt, "3–4 gạch đầu dòng thật ngắn") && strings.Contains(prompt, "Giữ nguyên mã tiêu chuẩn")
			if hasProductAdvice == agentsOn {
				t.Errorf("product advice in guest prompt = %t, specialist = %t", hasProductAdvice, agentsOn)
			}
			if !strings.Contains(prompt, engine.KnowledgeImageMarker) {
				t.Error("guest prompt lacks knowledge image rules")
			}
			if !strings.Contains(prompt, engine.KnowledgeGroundingPrompt) {
				t.Error("guest prompt lacks shared knowledge grounding")
			}
			if agentsOn && !strings.Contains(prompt, "Tư vấn bảo hành.") {
				t.Error("guest specialist prompt missing")
			}
			answerText := flowAnswer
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
		approvedCustomer, failNetwork, ownerScope, ownerLookupChecks = true, true, "same-oa", 0
		defer func() { approvedCustomer, failNetwork, ownerScope = false, false, "" }()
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
		if gotOriginal != originalID || gotLegacyTurn == "" || flowCalls != 0 || len(replies) != 0 || ownerLookupChecks != 1 {
			t.Fatalf("original=%q legacy=%q flow=%d replies=%v", gotOriginal, gotLegacyTurn, flowCalls, replies)
		}
	}

	// With no guest activation store, even a valid public-knowledge question
	// stays silent. This is the always-running regression for the old bypass,
	// which answered before checking any session.
	send(question, "user_send_text", true)
	assertResult(question, "", 0)

	for _, tc := range []struct {
		name, scope string
	}{
		{"selected private recipient stays notification-only", "same-oa"},
		{"same Zalo UID selected on another OA gets no scope here", "other-oa"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ownerScope, ownerLookupChecks = tc.scope, 0
			defer func() { ownerScope = "" }()
			resetResult()
			send(question, "user_send_text", true)
			assertResult(question, "", 0)
			if ownerLookupChecks != 1 {
				t.Fatalf("private-only owner lookups = %d, want 1", ownerLookupChecks)
			}
			select {
			case row := <-usageLogs:
				t.Fatalf("notification-only recipient logged AI usage: %+v", row)
			default:
			}
		})
	}
	t.Run("an approved identity on another OA cannot unlock a selected recipient", func(t *testing.T) {
		ownerScope, approvedOnOtherOA = "same-oa", true
		defer func() { ownerScope, approvedOnOtherOA = "", false }()
		resetResult()
		send(question, "user_send_text", true)
		assertResult(question, "", 0)
	})

	t.Run("approved customer reply to automated order notice stays silent", func(t *testing.T) {
		approvedCustomer, ownerNoticeReply = true, true
		defer func() { approvedCustomer, ownerNoticeReply = false, false }()
		resetResult()
		send("Dạ em thấy rồi", "user_send_text", true)
		assertResult("Dạ em thấy rồi", "", 0)
	})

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
	t.Run("selected owner stays silent even in an open guest session", func(t *testing.T) {
		ownerScope = "same-oa"
		defer func() { ownerScope = "" }()
		resetResult()
		send(question, "user_send_text", true)
		assertResult(question, "", 0)
	})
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
		{question, "user_send_text", true, answer, 1, false, "", nil},
		{"FF901 còn size L không?", "user_send_text", true, engine.GuestKnowledgeVerificationReply, 1, false, "", nil},
		{"Công nợ của tôi bao nhiêu?", "user_send_text", true, engine.GuestKnowledgeVerificationReply, 1, false, "", nil},
		{question, "user_send_text", false, "", 0, false, "", nil},
		{question, "user_send_group_text", true, "", 0, false, "", nil},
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

	agentsOn, audience, agentTools = false, agents.AudienceCustomer, nil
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

	t.Run("five-day native reply updates durable work without another handoff", runDurableWork)
}
