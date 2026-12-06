package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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
	const (
		key           = "0123456789abcdef0123456789abcdef"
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
	}
	settings := []models.AppSetting{
		{TenantID: tenantID, SettingKey: "chatbot_active", ValuePlain: "true"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_url", ValuePlain: "https://langflow.test"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_token", ValueEncrypted: langflowToken},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_flow_id", ValuePlain: "private"},
		{TenantID: tenantID, SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "public"},
	}
	agentsOn := false
	approvedCustomer := false
	audience := agents.AudienceCustomer
	var agentTools []string
	err = database.Callback().Query().After("gorm:query").Register("test:oa-guest-knowledge", func(tx *gorm.DB) {
		switch row := tx.Statement.Dest.(type) {
		case *[]models.Channel:
			*row = []models.Channel{channel}
		case *models.CRMGroup, *models.ZaloWhitelist:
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
			if agentsOn {
				scope, err := engine.VerifyPermissionToken(permission, key)
				if err != nil || scope.TenantID != tenantID || scope.AgentType != agents.TierPublic || scope.AgentKey != "bao-hanh" ||
					!scope.DryRun || len(scope.Groups) != 0 || strings.Join(scope.KnowledgeTags, ",") != "bảo hành" ||
					!scope.ToolAllowed("search_knowledge") || scope.ToolAllowed("inventory_by_sku") {
					t.Errorf("guest specialist permission scope = %+v, err = %v", scope, err)
				}
			} else if permission != "" {
				t.Error("legacy guest carried a permission token")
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
			if input.Text != question || input.Tweaks["customer_code"] != nil ||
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
			if agentsOn && !strings.Contains(prompt, "Tư vấn bảo hành.") {
				t.Error("guest specialist prompt missing")
			}
			body = fmt.Sprintf(`{"outputs":[{"outputs":[{"results":{"message":{"text":%q,"run_id":"%s","properties":{"usage":{"input_tokens":23794,"output_tokens":163}}}}}]}]}`, answer, langflowRunID)
		case "langflow.test/api/v1/monitor/traces/" + langflowRunID:
			body = `{"id":"019b9890-6c77-7357-b491-e27f8307b59f","flowId":"public","spans":[{"type":"agent","outputs":{"logs":[{"message":{"inputs":{"response_metadata":{"model_provider":"openai","model_name":"gpt-5.4-2026-03-05","token_usage":{"prompt_tokens":11408,"completion_tokens":41,"prompt_tokens_details":{"cached_tokens":10880}}}}}},{"message":{"inputs":{"response_metadata":{"model_provider":"openai","model_name":"gpt-5.4-2026-03-05","token_usage":{"prompt_tokens":12386,"completion_tokens":122,"prompt_tokens_details":{"cached_tokens":10880}}}}}}]}}]}`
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

	cfg := &config.Config{EncryptionKey: key}
	handle := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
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
		{"FF901 còn size L không?", "user_send_text", true, engine.GuestKnowledgeVerificationReply, 0, false, "", nil},
		{"Công nợ của tôi bao nhiêu?", "user_send_text", true, engine.GuestKnowledgeVerificationReply, 0, false, "", nil},
		{question, "user_send_text", false, "", 0, false, "", nil},
		{question, "user_send_group_text", true, "", 0, false, "", nil},
		{question, "user_send_text", true, answer, 1, true, agents.AudienceCustomer, []string{"search_knowledge"}},
		{question, "user_send_text", true, engine.GuestKnowledgeUnavailableReply, 0, true, agents.AudienceCustomer, []string{"lookup_debt"}},
		{"FF901 còn size L không?", "user_send_text", true, engine.GuestKnowledgeVerificationReply, 0, true, agents.AudienceCustomer, []string{"lookup_debt"}},
		{question, "user_send_text", true, "", 0, true, agents.AudienceStaff, nil},
	} {
		agentsOn, audience, agentTools = tc.agentsOn, tc.audience, tc.tools
		payload := ZaloWebhookPayload{
			AppID: "app", Timestamp: strconv.FormatInt(time.Now().UnixMilli(), 10),
			EventName: tc.event, SignatureVerified: tc.signed,
		}
		payload.Sender.ID, payload.Recipient.ID, payload.Message.Text = senderID, oaID, tc.text
		payload.Message.MsgID, payload.Message.QuoteMsgID = replyID, originalID
		task, err := NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		replies = nil
		flowCalls = 0
		if err := handle(context.Background(), task); err != nil {
			t.Fatalf("guest message %q: %v", tc.text, err)
		}
		wantReplies := 0
		if tc.wantReply != "" {
			wantReplies = 1
		}
		if flowCalls != tc.wantCalls || len(replies) != wantReplies || (wantReplies == 1 && replies[0] != tc.wantReply) {
			t.Fatalf("guest message %q: replies=%v flowCalls=%d", tc.text, replies, flowCalls)
		}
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

	t.Run("five-day native reply updates durable work without another handoff", func(t *testing.T) {
		previous := recordZaloOAReplyWork
		defer func() { recordZaloOAReplyWork = previous }()
		var gotOriginal, gotLegacyTurn string
		recordZaloOAReplyWork = func(_ context.Context, turn engine.InternalWorkTurn, originalMessageID, originalTurnID string) (bool, error) {
			gotOriginal, gotLegacyTurn = originalMessageID, originalTurnID
			if turn.TurnID == "" || !slices.Equal(turn.MessageIDs, []string{replyID}) || turn.Text != "Có thêm size XXL nhé em" {
				t.Errorf("durable OA reply turn = %+v", turn)
			}
			return true, nil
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
	})
}
