package handlers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/zaloimage"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPersonalZaloChatbotSignedTurn(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	const secret = "test-personal-zalo-channel-secret"
	const gatewaySecret = "test-deployment-gateway-signing-secret"
	const imageID = "cea6c2f1-40bc-4c42-a256-e2f676d24e9d"
	const staffGroupID = "fixture-staff-group"
	const staffZaloID = "2001"
	const staffAction = "Kiểm tra dữ liệu và phản hồi khách."
	const gobyQuestion = "Bull ơi, cho tôi thông tin giày goby với"
	const gobyAnswer = "Dạ, LS2 Goby Man có 3 điểm nổi bật ạ.\n• CE EN 13634:2017, mức 2|2|2|2 WR.\n• Cổ cao bảo vệ mắt cá, gót và ngón chân.\n• Da bò và chi tiết phản quang."
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 3, 4))); err != nil {
		t.Fatal(err)
	}
	credentials, err := pkg.Encrypt([]byte(`{"import_secret":"`+secret+`"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	oaCredentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture-oa-token"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{
		ID: "channel", TenantID: "tenant", ChannelType: "personal_zalo_import",
		ExternalID: "123", CredentialsEncrypted: credentials,
		AutoReplyEnabled: true, IsActive: true, PersonalZaloAutoReplyEnabled: true,
	}
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: "fixture@tcp(127.0.0.1:3306)/fixture", SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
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

	masterEnabled := true
	oaLinkedGroup := false
	publicFlow := "public-flow"
	var collectionModelURL string
	var pauseDuringFlow atomic.Bool
	var denyApproval atomic.Bool
	var knowledgeImage atomic.Bool // the model attaches a document image
	var requestHandover atomic.Bool
	var staffVerified atomic.Bool
	var customerVerified atomic.Bool
	var customerERP atomic.Bool
	var denyERPRead atomic.Bool
	var erpPaused atomic.Bool
	var disableERPDuringNextTurn atomic.Bool
	var revokeOnNextTurn atomic.Bool
	twoCustomerAgents := false
	customerVerified.Store(true)
	imagePrivate := false
	imageReads := 0
	var recordedOrder *models.OrderAction
	var preparesOrder func(*engine.GroupPermissionContext) // what the ERP turn stages, if set
	if err := database.Callback().Query().After("gorm:query").Register("test:personal_zalo_chatbot", func(q *gorm.DB) {
		table := q.Statement.Table
		if q.Statement.Schema != nil {
			table = q.Statement.Schema.Table
		}
		switch row := q.Statement.Dest.(type) {
		case *models.Channel:
			if slices.Contains(q.Statement.Vars, any("fixture-oa")) && slices.Contains(q.Statement.Vars, any(channel.TenantID)) {
				*row = models.Channel{ID: "fixture-oa", TenantID: channel.TenantID, ChannelType: "zalo_oa", IsActive: true, CredentialsEncrypted: oaCredentials}
				return
			}
			tenantMatches := slices.Contains(q.Statement.Vars, any(channel.TenantID))
			channelMatches := slices.Contains(q.Statement.Vars, any(channel.ID))
			eligible := channel.IsActive && channel.PersonalZaloAutoReplyEnabled && !pauseDuringFlow.Load()
			if !tenantMatches || !channelMatches ||
				(strings.Contains(q.Statement.SQL.String(), "personal_zalo_auto_reply_enabled = ?") && !eligible) {
				q.AddError(gorm.ErrRecordNotFound)
				return
			}
			*row = channel
		case *[]models.Channel:
			if slices.Contains(q.Statement.Vars, any("fixture-oa")) {
				*row = []models.Channel{{ID: "fixture-oa", CredentialsEncrypted: oaCredentials}}
			}
		case *models.PersonalZaloThreadApproval:
			if !slices.Contains(q.Statement.Vars, any(channel.ID)) ||
				!slices.Contains(q.Statement.Vars, any(channel.ExternalID)) ||
				!slices.Contains(q.Statement.Vars, any(personalZaloApproved)) {
				t.Error("approval lookup must pin the channel, account and approved status")
			}
			if denyApproval.Load() {
				q.AddError(gorm.ErrRecordNotFound)
			}
		case *models.AppSetting:
			if denyERPRead.Load() && slices.Contains(q.Statement.Vars, any("ai_agent_erp_token_public")) {
				row.ValuePlain = "fixture-public-erp"
			}
			if slices.Contains(q.Statement.Vars, any(agentswitch.SettingKey)) {
				row.ValuePlain = strconv.FormatBool(masterEnabled)
			}
		case *models.AITeam:
			*row = models.AITeam{ID: "test-team", DefaultAgentID: "first-agent", IsActive: true}
		case *[]models.AITeamMember:
			*row = []models.AITeamMember{{AgentID: "first-agent"}, {AgentID: "second-agent"}}
		case *[]models.AIAgent:
			if !twoCustomerAgents {
				customers, staff := agentstest.Agent("Hỗ trợ khách hàng."), agentstest.Agent("Hỗ trợ nhân viên.")
				customers.ID, customers.Key, customers.Audience = "first-agent", "first", agents.AudienceCustomer
				staff.ID, staff.Key, staff.Audience = "second-agent", "second", agents.AudienceStaff
				*row = []models.AIAgent{agentstest.Row(customers, channel.TenantID), agentstest.Row(staff, channel.TenantID)}
				return
			}
			*row = []models.AIAgent{
				{ID: "first-agent", Key: "first", Audience: agents.AudienceCustomer, IsActive: true},
				{ID: "second-agent", Key: "second", Audience: agents.AudienceCustomer, IsActive: true},
			}
		case *[]models.AppSetting:
			if !slices.Contains(q.Statement.Vars, any(channel.TenantID)) {
				t.Error("settings query did not scope to tenant")
			}
			*row = []models.AppSetting{
				{SettingKey: agentswitch.SettingKey, ValuePlain: strconv.FormatBool(masterEnabled)},
				{SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: publicFlow},
				{SettingKey: "ai_engine_langflow_token", ValuePlain: "fixture-langflow-key"},
			}
			if collectionModelURL != "" {
				*row = append(*row,
					models.AppSetting{SettingKey: "ai_provider", ValuePlain: "openrouter"},
					models.AppSetting{SettingKey: "ai_base_url", ValuePlain: collectionModelURL},
					models.AppSetting{SettingKey: "ai_api_key_openrouter", ValuePlain: "fixture"},
				)
			}
			for _, flag := range []string{"erp_integration_active", "erp_private_active"} {
				if slices.Contains(q.Statement.Vars, any(flag)) {
					*row = append(*row, models.AppSetting{SettingKey: flag, ValuePlain: strconv.FormatBool(!erpPaused.Load())})
				}
			}
			if staffVerified.Load() {
				*row = append(*row, models.AppSetting{SettingKey: "ai_agent_erp_token_private", ValuePlain: "fixture-private-erp"})
			}
			if customerERP.Load() {
				*row = append(*row, models.AppSetting{SettingKey: "ai_agent_erp_token_public", ValuePlain: "fixture-public-erp"})
			}
		case *[]models.ZaloWhitelist:
			if staffVerified.Load() && slices.Contains(q.Statement.Vars, any("staff")) {
				*row = []models.ZaloWhitelist{{ID: "staff", TenantID: channel.TenantID, ChannelID: channel.ID, ZaloUserID: "456", Status: "active"}}
			}
		case *[]models.PersonalZaloIdentityLink:
			if !customerVerified.Load() {
				return
			}
			sender, now := "456", time.Now()
			*row = []models.PersonalZaloIdentityLink{{ID: "link", Kind: "customer", TargetID: "customer", SenderID: &sender, VerifiedAt: &now}}
		case *[]string:
			switch {
			case oaLinkedGroup && strings.Contains(q.Statement.SQL.String(), "crm_groups.zalo_group_id"):
				*row = []string{"oa-linked-group"}
			case table == "peer":
				if !slices.Contains(q.Statement.Vars, any(channel.ID)) {
					t.Error("staff lookup must pin the personal channel")
				}
				if staffVerified.Load() && (slices.Contains(q.Statement.Vars, any("789")) || slices.Contains(q.Statement.Vars, any("456"))) {
					*row = []string{"staff"}
				}
			case table == "zalo_customers" && customerVerified.Load() && slices.Contains(q.Statement.Vars, any("customer")):
				*row = []string{"customer"}
			case (table == "zalo_customer_codes" || table == "crm_group_customer_codes") && customerVerified.Load():
				*row = []string{"S001"}
			}
		case *models.ZaloCustomer:
			*row = models.ZaloCustomer{ID: "customer", TenantID: channel.TenantID, Status: "approved", CustomerCode: "S001"}
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{{ID: "customer-group", Name: "Test customers", CustomerCode: "S001"}}
		case *int64:
			if slices.Contains(q.Statement.Vars, any("customer-group")) &&
				((customerVerified.Load() && slices.Contains(q.Statement.Vars, any("customer"))) ||
					(staffVerified.Load() && (slices.Contains(q.Statement.Vars, any("staff")) || slices.Contains(q.Statement.Vars, any("789"))))) {
				*row = 1
				q.RowsAffected = 1
			}
		case *models.CRMGroupZaloMember:
			if customerVerified.Load() {
				*row = models.CRMGroupZaloMember{GroupID: "customer-group", ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
					ZaloGroupID: "456", SenderID: "789"}
			}
		case *[]models.ERPEndpoint:
			ep := models.ERPEndpoint{Resource: "orders", ScopeType: "all", IsEnabled: true, GroupID: "customer-group"}
			if staffVerified.Load() {
				ep.GroupID = "private_bot"
			}
			*row = []models.ERPEndpoint{ep}
			if recordedOrder != nil {
				*row = append(*row, models.ERPEndpoint{Resource: "order_create", ScopeType: "own", IsEnabled: true, GroupID: ep.GroupID})
			}
		case *models.OrderAction:
			if recordedOrder == nil || !slices.Contains(q.Statement.Vars, any(recordedOrder.WorkKey)) {
				q.AddError(gorm.ErrRecordNotFound)
				return
			}
			*row = *recordedOrder
		case *models.CRMGroup:
			if !slices.Contains(q.Statement.Vars, any(staffGroupID)) {
				q.AddError(gorm.ErrRecordNotFound)
				return
			}
			*row = models.CRMGroup{ID: staffGroupID, ChannelID: "fixture-oa", ZaloGroupID: staffZaloID}
		case *[]models.KnowledgeDocumentImage:
			imageReads++
			if !strings.Contains(q.Statement.SQL.String(), "d.audience = ?") ||
				!slices.Contains(q.Statement.Vars, any("public")) ||
				!slices.Contains(q.Statement.Vars, any(imageID)) ||
				!slices.Contains(q.Statement.Vars, any(channel.TenantID)) {
				t.Error("image lookup did not enforce selected ID, tenant, and customer visibility")
			}
			if !imagePrivate {
				*row = []models.KnowledgeDocumentImage{{ID: imageID, Data: pngData.Bytes()}}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	var flowCalls, guestERPCalls atomic.Int32
	guestERPQuestions := map[string]bool{"Báo giá LS2 FF901": true, "Còn hàng không?": true,
		"Đơn hàng của tôi tới đâu?": true, "Xem công nợ": true, "Kiểm tra đơn hàng giúp em ạ": true}
	var sessionDuringERP atomic.Value
	var pauseOnNextTurn atomic.Bool
	mcp := ERPMCPHandler()
	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-fixture","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		// The guest prompt, not a keyword list, turns an ERP question into
		// the verification marker. Those calls are counted on their own.
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var peek struct {
			Text string `json:"input_value"`
		}
		_ = json.Unmarshal(raw, &peek)
		if !staffVerified.Load() && !customerVerified.Load() && guestERPQuestions[peek.Text] {
			guestERPCalls.Add(1)
			_, _ = fmt.Fprintf(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, engine.GuestVerificationMarker)
			return
		}
		flowCalls.Add(1)
		if pauseOnNextTurn.Swap(false) {
			pauseDuringFlow.Store(true)
		}
		staff := staffVerified.Load()
		if revokeOnNextTurn.Swap(false) {
			staffVerified.Store(false)
			customerVerified.Store(false)
		}
		var input struct {
			Text      string         `json:"input_value"`
			SessionID string         `json:"session_id"`
			Tweaks    map[string]any `json:"tweaks"`
		}
		wantFlow := "/api/v1/run/public-flow"
		if staff {
			wantFlow = "/api/v1/run/private-flow"
		}
		wantSessionPrefix := "personal-zalo-"
		guest := !staff && !customerVerified.Load()
		if guest {
			wantSessionPrefix = "zalo-guest-"
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || r.URL.Path != wantFlow ||
			!strings.HasPrefix(input.SessionID, wantSessionPrefix) || input.Tweaks["zalo_user_id"] != input.SessionID {
			t.Errorf("unexpected Langflow request: %s (want %s, decode err=%v)", r.URL.Path, wantFlow, err)
		}
		if r.Header.Get("X-API-Key") != "fixture-langflow-key" {
			t.Error("Langflow credentials were not passed")
		}
		reply := "Chào bạn!"
		token := r.Header.Get("X-LANGFLOW-GLOBAL-VAR-CQA_ERP_AGENT_TOKEN")
		if guest {
			tweak, _ := input.Tweaks["Agent-fixture"].(map[string]any)
			prompt, _ := tweak["system_prompt"].(string)
			scope, err := engine.VerifyPermissionToken(r.Header.Get("X-LANGFLOW-GLOBAL-VAR-ERP_PERMISSION_TOKEN"), key)
			if err != nil || !slices.Equal(scope.AgentTools, []string{"search_knowledge"}) || len(scope.Groups) != 0 || scope.CustomerCode != "" {
				t.Errorf("guest turn may only search documents: %+v (%v)", scope, err)
			}
			if resolveKnowledgePreviewAgent(key, channel.TenantID, token) != "public" || input.Tweaks["customer_code"] != nil ||
				strings.TrimPrefix(input.Text, "chào bull, ") != gobyQuestion || !strings.Contains(prompt, "Khách trong phiên này chưa xác thực") ||
				!strings.Contains(prompt, "3–4 gạch đầu dòng thật ngắn") {
				t.Error("guest flow did not receive only the public knowledge credential and guest prompt")
			}
			reply = gobyAnswer
			if requestHandover.Load() {
				if !strings.Contains(prompt, "Nếu xác định được đầu việc") {
					t.Error("guest flow did not receive the shared handover rule")
				}
				reply = personalZaloAIHandoverMarker + "\n" + staffAction
			}
		} else if (staff || customerERP.Load()) && !erpPaused.Load() {
			sessionDuringERP.Store(input.SessionID)
			if disableERPDuringNextTurn.Swap(false) {
				erpPaused.Store(true)
			}
			signed, _ := input.Tweaks["permission_token"].(string)
			permissions, err := engine.VerifyPermissionToken(signed, key)
			wantAgent, wantScope := "public", "own"
			if staff {
				wantAgent, wantScope = "private", "all"
			}
			tweak, _ := input.Tweaks["Agent-fixture"].(map[string]any)
			prompt, _ := tweak["system_prompt"].(string)
			wantPrompt := "Hỗ trợ khách hàng."
			if staff {
				wantPrompt = "Hỗ trợ nhân viên."
			}
			if !strings.HasPrefix(prompt, wantPrompt) || !strings.Contains(prompt, "chào ngắn gọn") ||
				!strings.Contains(prompt, "3–4 gạch đầu dòng thật ngắn") {
				t.Errorf("%s flow received the wrong prompt", wantAgent)
			}
			if err != nil || permissions == nil || !permissions.PersonalZalo || permissions.AgentType != wantAgent ||
				permissions.TenantID != channel.TenantID || permissions.ChannelID != channel.ID || permissions.ZaloUserID != "456" ||
				permissions.PersonalZaloSessionID != input.SessionID ||
				!strings.HasPrefix(permissions.TurnID, "personal-zalo-erp:") || token != "fixture-"+wantAgent+"-erp" {
				t.Errorf("Langflow did not receive the signed %s personal ERP grant (err=%v)", wantAgent, err)
			} else if allowed, scope, _ := permissions.IsResourceAllowed("orders"); !allowed || scope != wantScope ||
				(!staff && !slices.Equal(permissions.CustomerCodes, []string{"S001"})) {
				t.Errorf("orders permission has scope %q (allowed=%t), want %q", scope, allowed, wantScope)
			}
			if preparesOrder != nil && permissions != nil {
				preparesOrder(permissions)
			}
			if denyERPRead.Load() {
				call := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+channel.TenantID, strings.NewReader(
					`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_products","arguments":{"search":"Kính âm MX702","intent":"price"}}}`))
				call.Header.Set("Content-Type", "application/json")
				call.Header.Set("X-Agent-Token", token)
				call.Header.Set("X-Permission-Token", signed)
				response := httptest.NewRecorder()
				mcp.ServeHTTP(response, call)
				if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "forbidden_scope") {
					t.Errorf("expected ERP to refuse the signed lookup: status=%d", response.Code)
				}
				// The worker must use the ERP receipt even without the handover marker.
				reply = "Em chưa xem được giá ạ."
			}
		} else {
			// Documents only: the agent's signed scope without any ERP grant.
			signed, _ := input.Tweaks["permission_token"].(string)
			permissions, err := engine.VerifyPermissionToken(signed, key)
			if err != nil || permissions.AgentKey == "" || len(permissions.Groups) != 0 || permissions.CustomerCode != "" || input.Tweaks["customer_code"] != nil {
				t.Errorf("knowledge-only turn must have no ERP permission or customer code: %+v (%v)", permissions, err)
			}
			wantRole := "public"
			if staff {
				wantRole = "private"
			}
			if resolveKnowledgePreviewAgent(key, channel.TenantID, token) != wantRole {
				t.Errorf("Langflow did not receive a %s knowledge-only token", wantRole)
			}
			tweak, _ := input.Tweaks["Agent-fixture"].(map[string]any)
			prompt, _ := tweak["system_prompt"].(string)
			if !strings.Contains(prompt, "XỬ LÝ TIN NỐI TIẾP TRÊN ZALO") || !strings.Contains(prompt, "[KB_IMAGE:") {
				t.Error("Langflow did not receive the shared reply rules or the knowledge-image instructions")
			}
			photo := strings.HasSuffix(input.Text, "Khách gửi ảnh đính kèm.")
			switch {
			case erpPaused.Load():
				if sessionDuringERP.Load() == input.SessionID {
					t.Error("ERP-disabled conversation reused ERP memory")
				}
			case requestHandover.Load():
				if channel.Metadata != "{}" && !strings.Contains(prompt, "Nếu xác định được đầu việc") {
					t.Error("verified flow did not receive the shared handover rule")
				}
				reply = personalZaloAIHandoverMarker + "\n" + staffAction
			case photo && !strings.Contains(prompt+input.Text, testPersonalPhotoDescription):
				t.Error("Langflow did not get the input photo description")
			}
			if knowledgeImage.Load() {
				reply += "\n[KB_IMAGE:" + imageID + "]"
			}
		}
		if strings.HasSuffix(input.Text, "Đúng rồi ạ") &&
			strings.Contains(string(raw), "Nhân viên: Anh/chị chọn size M màu đen phải không ạ?") {
			reply = "Dạ, em ghi nhận anh/chị chọn **màu đen** ạ." // Zalo draws no Markdown
		}
		_, _ = fmt.Fprintf(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, reply)
	}))
	defer flow.Close()

	cfg := &config.Config{EncryptionKey: key, LangflowAPIURL: flow.URL, LangflowAPIKey: "fixture-langflow-key", LangflowFlowID: "private-flow"}
	if redisAddr := os.Getenv("TEST_REDIS_ADDR"); redisAddr != "" {
		cfg.RedisURL = "redis://" + redisAddr + "/0"
	}
	router := gin.New()
	const path = "/api/internal/chatbot/personal-zalo"
	router.POST(path, middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(key, gatewaySecret), 5*time.Minute), NewPersonalZaloChatbotHandler(cfg))

	fresh := personalZaloChatbotRequest{
		SchemaVersion: personalZaloDirectProtocol, TenantID: channel.TenantID, ChannelID: channel.ID,
		AccountExternalID: "123", ThreadID: "456", MessageID: "msg-1", Text: " Tra giúp sản phẩm ", SentAt: time.Now(),
	}
	submit := func(req personalZaloChatbotRequest, signingSecret, serviceSecret string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		httpReq := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		httpReq.Header.Set("Content-Type", "application/json")
		if signingSecret != "" {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			sign := func(secret string) string {
				mac := hmac.New(sha256.New, []byte(secret))
				fmt.Fprintf(mac, "%s.%s.", ts, req.RequestID)
				mac.Write(body)
				return hex.EncodeToString(mac.Sum(nil))
			}
			httpReq.Header.Set("X-CQA-Request-Id", req.RequestID)
			httpReq.Header.Set("X-CQA-Timestamp", ts)
			httpReq.Header.Set("X-CQA-Signature", sign(signingSecret))
			if serviceSecret != "" {
				httpReq.Header.Set("X-CQA-Chatbot-Signature", sign(serviceSecret))
			}
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httpReq)
		return response
	}
	for _, tc := range []struct {
		name, signingSecret string
		want                int
		setup               func(*personalZaloChatbotRequest) func()
	}{
		{name: "legacy direct gateway cannot deliver protected replies", signingSecret: secret, want: http.StatusNoContent, setup: func(r *personalZaloChatbotRequest) func() { r.SchemaVersion = "personal-zalo-chatbot-v1"; return nil }},
		{name: "missing signature", want: http.StatusUnauthorized},
		{name: "wrong channel secret", signingSecret: "other-secret", want: http.StatusUnauthorized},
		{name: "different tenant", signingSecret: secret, want: http.StatusUnauthorized, setup: func(r *personalZaloChatbotRequest) func() { r.TenantID = "other-tenant"; return nil }},
		{name: "different account", signingSecret: secret, want: http.StatusNoContent, setup: func(r *personalZaloChatbotRequest) func() { r.AccountExternalID = "900"; return nil }},
		{name: "direct not approved", signingSecret: secret, want: http.StatusNoContent, setup: func(r *personalZaloChatbotRequest) func() {
			denyApproval.Store(true)
			return func() { denyApproval.Store(false) }
		}},
		{name: "mentioned group not approved", signingSecret: secret, want: http.StatusNoContent, setup: func(r *personalZaloChatbotRequest) func() {
			r.SchemaVersion, r.ThreadType, r.SenderID, r.BotMentioned = "personal-zalo-chatbot-v2", "group", "789", true
			channel.Metadata = `{"personal_zalo_group_reply_enabled":true}`
			denyApproval.Store(true)
			return func() { channel.Metadata = ""; denyApproval.Store(false) }
		}},
		{name: "old message", signingSecret: secret, want: http.StatusNoContent, setup: func(r *personalZaloChatbotRequest) func() { r.SentAt = time.Now().Add(-3 * time.Minute); return nil }},
		{name: "self conversation", signingSecret: secret, want: http.StatusNoContent, setup: func(r *personalZaloChatbotRequest) func() { r.ThreadID = r.AccountExternalID; return nil }},
		{name: "legacy opt-in off", signingSecret: secret, want: http.StatusNoContent, setup: func(_ *personalZaloChatbotRequest) func() {
			channel.PersonalZaloAutoReplyEnabled = false
			return func() { channel.PersonalZaloAutoReplyEnabled = true }
		}},
		{name: "group-only channel", signingSecret: secret, want: http.StatusNoContent, setup: func(_ *personalZaloChatbotRequest) func() {
			channel.Metadata = `{"sync_scope":"group"}`
			return func() { channel.Metadata = "" }
		}},
		{name: "group replies default off", signingSecret: secret, want: http.StatusNoContent, setup: func(req *personalZaloChatbotRequest) func() {
			req.SchemaVersion, req.ThreadType, req.SenderID, req.Text, req.BotMentioned = "personal-zalo-chatbot-v2", "group", "789", "", true
			return nil
		}},
		{name: "personal tag in OA-linked group", signingSecret: secret, want: http.StatusNoContent, setup: func(req *personalZaloChatbotRequest) func() {
			req.SchemaVersion, req.ThreadType, req.SenderID, req.Text, req.BotMentioned = "personal-zalo-chatbot-v2", "group", "789", "", true
			channel.Metadata = `{"personal_zalo_group_reply_enabled":true}`
			oaLinkedGroup = true
			return func() { channel.Metadata, oaLinkedGroup = "", false }
		}},
		{name: "direct chat cannot carry a group tag", signingSecret: secret, want: http.StatusNoContent, setup: func(req *personalZaloChatbotRequest) func() {
			req.BotMentioned = true
			return nil
		}},
		{name: "group with direct sync scope", signingSecret: secret, want: http.StatusNoContent, setup: func(req *personalZaloChatbotRequest) func() {
			req.SchemaVersion, req.ThreadType, req.SenderID, req.Text = "personal-zalo-chatbot-v2", "group", "789", "Bot ơi"
			channel.Metadata = `{"personal_zalo_group_reply_enabled":true,"sync_scope":"direct"}`
			return func() { channel.Metadata = "" }
		}},
		{name: "native staff request skips call and collection", signingSecret: secret, want: http.StatusOK, setup: func(req *personalZaloChatbotRequest) func() {
			req.SchemaVersion, req.ThreadType, req.SenderID, req.Text = "personal-zalo-chatbot-v2", "group", "789", "Cho em gặp nhân viên @Lan"
			req.SupportsTurnCollection = true
			req.Mentions = []engine.InternalWorkMention{{UserID: "20003", DisplayName: "Lan"}}
			channel.Metadata = `{"personal_zalo_group_reply_enabled":true}`
			return func() { channel.Metadata = "" }
		}},
		{name: "a staff tag without a request is ordinary group talk", signingSecret: secret, want: http.StatusNoContent, setup: func(req *personalZaloChatbotRequest) func() {
			req.SchemaVersion, req.ThreadType, req.SenderID, req.Text = "personal-zalo-chatbot-v2", "group", "789", "@Lan kiểm tra giúp em"
			req.Mentions = []engine.InternalWorkMention{{UserID: "20003", DisplayName: "Lan"}}
			channel.Metadata = `{"personal_zalo_group_reply_enabled":true}`
			return func() { channel.Metadata = "" }
		}},
		{name: "ambient group talk", signingSecret: secret, want: http.StatusNoContent, setup: func(req *personalZaloChatbotRequest) func() {
			req.SchemaVersion, req.ThreadType, req.SenderID, req.Text = "personal-zalo-chatbot-v2", "group", "789", "Cho tôi gặp nhân viên"
			channel.Metadata = `{"personal_zalo_group_reply_enabled":true}`
			return func() { channel.Metadata = "" }
		}},
		{name: "master disabled", signingSecret: secret, want: http.StatusNoContent, setup: func(_ *personalZaloChatbotRequest) func() {
			masterEnabled = false
			return func() { masterEnabled = true }
		}},
		{name: "missing public flow", signingSecret: secret, want: http.StatusOK, setup: func(_ *personalZaloChatbotRequest) func() {
			publicFlow = ""
			return func() { publicFlow = "public-flow" }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := fresh
			req.RequestID = tc.name
			if tc.setup != nil {
				if cleanup := tc.setup(&req); cleanup != nil {
					defer cleanup()
				}
			}
			if response := submit(req, tc.signingSecret, gatewaySecret); response.Code != tc.want {
				t.Fatalf("status=%d, want %d, body=%s", response.Code, tc.want, response.Body.String())
			}
		})
	}
	t.Run("semantic wait uses the same prompt as Internbot", func(t *testing.T) {
		t.Setenv("JWT_SECRET", gatewaySecret)
		t.Setenv("ENCRYPTION_KEY", key)
		t.Setenv("DB_PASSWORD", "fixture")
		var classifierCalls atomic.Int32
		classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			classifierCalls.Add(1)
			var req struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 {
				t.Errorf("unexpected collection request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !strings.Contains(req.Messages[0].Content, "Chỉ trả đúng một từ WAIT hoặc READY") {
				t.Error("chatbot did not use the shared collection prompt")
			}
			input := req.Messages[1].Content
			if !strings.Contains(input, "Đơn gồm hai mũ cỡ M") {
				t.Error("collection classifier did not receive recent chat context")
			}
			decision := "READY"
			switch {
			case strings.Contains(input, "Em còn gửi thêm danh sách"):
				decision = "WAIT"
			case strings.Contains(input, "Kết quả khác"):
				decision = "WAIT please"
			}
			_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, decision)
		}))
		defer classifier.Close()
		collectionModelURL = classifier.URL
		defer func() { collectionModelURL = "" }()

		for index, tc := range []struct {
			text string
			want time.Duration
		}{
			{"Em còn gửi thêm danh sách", conversationturn.ContinuationWait},
			{"Đơn này đã đủ:", conversationturn.ShortWait},
			{"Kết quả khác", conversationturn.ShortWait},
		} {
			req := fresh
			req.RequestID, req.MessageID = fmt.Sprintf("collect-%d", index), fmt.Sprintf("collect-msg-%d", index)
			req.Text, req.SupportsTurnCollection = tc.text, true
			req.RecentMessages = []personalZaloRecentMessage{{
				MessageID: "earlier-message", SenderID: req.ThreadID, Text: "Đơn gồm hai mũ cỡ M", SentAt: req.SentAt.Add(-time.Second),
			}}
			res := submit(req, secret, gatewaySecret)
			var body struct {
				Defer struct {
					Mode string `json:"mode"`
					Idle int64  `json:"idle_ms"`
					Max  int64  `json:"max_wait_ms"`
				} `json:"conversation_defer"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != http.StatusAccepted ||
				body.Defer.Mode != "chatbot" || body.Defer.Idle != tc.want.Milliseconds() ||
				body.Defer.Max != conversationturn.MaxWait.Milliseconds() {
				t.Fatalf("%q want collection wait %v, status=%d body=%s", tc.text, tc.want, res.Code, res.Body)
			}
		}
		if got := classifierCalls.Load(); got != 3 {
			t.Fatalf("collection classifier calls=%d, want 3", got)
		}
	})
	if calls := flowCalls.Load(); calls != 0 {
		t.Fatalf("ineligible requests called Langflow %d times", calls)
	}
	customerVerified.Store(false)
	knowledgeImage.Store(true)
	for i, question := range []string{"Báo giá LS2 FF901", "Còn hàng không?", "Đơn hàng của tôi tới đâu?", "Xem công nợ"} {
		fresh.RequestID, fresh.Text = fmt.Sprintf("guest-erp-%d", i), question
		if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusOK ||
			!strings.Contains(response.Body.String(), engine.GuestKnowledgeVerificationReply) || flowCalls.Load() != 0 ||
			guestERPCalls.Load() != int32(i+1) {
			t.Fatalf("guest ERP request %q: status=%d calls=%d/%d body=%s", question, response.Code, flowCalls.Load(), guestERPCalls.Load(), response.Body)
		}
	}
	channel.Metadata = `{"session_keyword":" ; \u00a0 ","session_timeout_minutes":7}`
	fresh.RequestID, fresh.Text = "guest-goby-knowledge", gobyQuestion
	guestResponse := submit(fresh, secret, gatewaySecret)
	var guestReply struct{ Reply string }
	if err := json.Unmarshal(guestResponse.Body.Bytes(), &guestReply); err != nil ||
		guestResponse.Code != http.StatusOK || guestReply.Reply != gobyAnswer ||
		!strings.Contains(guestResponse.Body.String(), "delivery_token") || flowCalls.Load() != 1 {
		t.Fatalf("guest knowledge: status=%d calls=%d body=%s", guestResponse.Code, flowCalls.Load(), guestResponse.Body)
	}
	channel.Metadata = ""
	knowledgeImage.Store(false)
	customerVerified.Store(true)
	fresh.RequestID, fresh.Text = "public-greeting", "Hello"
	// A greeting reaches the agent like any other message, as on the OA:
	// no word list answers it with a fixed text.
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusOK ||
		strings.Contains(response.Body.String(), personalZaloDirectGreeting("public")) || flowCalls.Load() != 2 {
		t.Fatalf("a greeting must be answered by the agent (status=%d, calls=%d, body=%s)", response.Code, flowCalls.Load(), response.Body)
	}
	fresh.Text = "Đúng rồi ạ"
	fresh.RequestID = "valid-turn"
	fresh.RecentMessages = []personalZaloRecentMessage{
		{MessageID: "prior-selection", Text: "Nhờ giữ màu đen cho em", SentAt: fresh.SentAt.Add(-2 * time.Minute)},
		{MessageID: "prior-staff", Text: "Anh/chị chọn size M màu đen phải không ạ?", FromAccount: true, SentAt: fresh.SentAt.Add(-time.Minute)},
	}
	if response := submit(fresh, secret, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("channel import secret alone returned %d", response.Code)
	}
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"reply":"Dạ, em ghi nhận anh/chị chọn màu đen ạ."`) || strings.Contains(response.Body.String(), `"images"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusConflict || flowCalls.Load() != 3 {
		t.Fatalf("replay status=%d, Langflow calls=%d", response.Code, flowCalls.Load())
	}
	fresh.RecentMessages = nil
	fresh.Text = "Tra giúp sản phẩm"
	pauseOnNextTurn.Store(true)
	fresh.RequestID, fresh.MessageID = "paused-turn", "msg-2"
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusNoContent || flowCalls.Load() != 4 {
		t.Fatalf("paused status=%d, Langflow calls=%d", response.Code, flowCalls.Load())
	}

	pauseDuringFlow.Store(false)
	knowledgeImage.Store(true)
	fresh.RequestID, fresh.MessageID = "public-image", "msg-3"
	response := submit(fresh, secret, gatewaySecret)
	var output struct {
		Reply  string                       `json:"reply"`
		Images []personalZaloKnowledgeImage `json:"images"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &output); err != nil || response.Code != http.StatusOK ||
		output.Reply != "Chào bạn!" || len(output.Images) != 1 {
		t.Fatalf("public image response status=%d body=%s err=%v", response.Code, response.Body.String(), err)
	}
	attachment := output.Images[0]
	if attachment.ID != imageID || attachment.Width != 3 || attachment.Height != 4 ||
		attachment.MediaType != "image/png" || attachment.FileName != "image.png" ||
		!bytes.Equal(attachment.Data, pngData.Bytes()) || imageReads != 2 {
		t.Fatalf("unexpected image metadata or visibility checks: %+v (reads: %d)", attachment, imageReads)
	}

	// Simulate text and image leaving the durable gateway queue at different times.
	var queued struct {
		Token string `json:"delivery_token"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &queued); err != nil || queued.Token == "" {
		t.Fatal("protected reply missing delivery token")
	}
	pending := fresh
	pending.DeliveryToken = queued.Token
	pending.DeliveryPart = "text"
	pending.DeliveryDigest = personalZaloIdentityDigest(output.Reply)
	checkSend := func(request personalZaloChatbotRequest, id string, want int) {
		t.Helper()
		request.RequestID = id
		calls := flowCalls.Load()
		got := submit(request, secret, gatewaySecret)
		if got.Code != want || (want == http.StatusOK && got.Body.String() != `{"allowed":true}`) || flowCalls.Load() != calls {
			t.Fatalf("%s returned %d (expected %d), flow calls %d -> %d", id, got.Code, want, calls, flowCalls.Load())
		}
	}
	checkSend(pending, "queue-text", http.StatusOK)
	wrong := pending
	wrong.MessageID += "-other"
	checkSend(wrong, "queue-other-turn", http.StatusNoContent)
	wrong = pending
	wrong.DeliveryDigest = personalZaloIdentityDigest("other content")
	checkSend(wrong, "queue-other-content", http.StatusNoContent)
	customerVerified.Store(false)
	checkSend(pending, "queue-revoked", http.StatusNoContent)
	customerVerified.Store(true)
	masterEnabled = false
	checkSend(pending, "queue-disabled", http.StatusNoContent)
	masterEnabled = true
	pending.DeliveryPart = "image"
	pending.DeliveryDigest = personalZaloIdentityDigest(string(attachment.Data))
	checkSend(pending, "queue-image", http.StatusOK)
	imagePrivate = true
	checkSend(pending, "queue-image-now-private", http.StatusNoContent)
	fresh.RequestID, fresh.MessageID = "private-image", "msg-4"
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"reply":"Chào bạn!"`) || strings.Contains(response.Body.String(), `"images"`) {
		t.Fatalf("private image response status=%d body=%s", response.Code, response.Body.String())
	}

	imagePrivate = false
	requestHandover.Store(true)
	t.Run("claimed customer handover skips reclassification on retry", func(t *testing.T) {
		addr := os.Getenv("TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		client := redis.NewClient(&redis.Options{Addr: addr})
		originalRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = originalRedis; _ = client.Close() })

		req := fresh
		req.SchemaVersion, req.ThreadType, req.ThreadID, req.SenderID = "personal-zalo-chatbot-v2", "group", "retry-group", "789"
		req.RequestID, req.MessageID, req.Text, req.BotMentioned = uuid.NewString(), uuid.NewString(), "Nội dung đã đổi phân loại", true
		previousMetadata := channel.Metadata
		channel.Metadata = `{"personal_zalo_group_reply_enabled":true}`
		t.Cleanup(func() { channel.Metadata = previousMetadata })
		confirmed, _ := engine.DeliverTaggedZaloHandover(t.Context(), cfg, engine.HandoverAlert{
			TenantID: channel.TenantID, Channel: channel,
		}, personalZaloTaggedHandoverTurnID(req), nil, func(context.Context) (bool, bool) { return true, true })
		if !confirmed {
			t.Fatal("fixture could not claim the original customer handover")
		}
		calls := flowCalls.Load()
		response := submit(req, secret, gatewaySecret)
		if response.Code != http.StatusNoContent || response.Body.Len() != 0 || flowCalls.Load() != calls {
			t.Fatalf("retry was reprocessed: status=%d body=%s flow calls %d -> %d", response.Code, response.Body.String(), calls, flowCalls.Load())
		}
	})
	channel.Metadata = `{"handover_alert_group_id":"unavailable-group"}`
	fresh.RequestID, fresh.MessageID = "handover-with-image", "msg-5"
	readsBeforeHandover := imageReads
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), personalZaloHandoverUnavailable) || strings.Contains(response.Body.String(), imageID) ||
		strings.Contains(response.Body.String(), staffAction) || strings.Contains(response.Body.String(), personalZaloAIHandoverMarker) ||
		imageReads != readsBeforeHandover {
		t.Fatalf("handover must suppress images and internal output. status=%d body=%s", response.Code, response.Body.String())
	}

	channel.Metadata = "{}"
	fresh.RequestID, fresh.MessageID = "handover-without-target", "msg-no-target"
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("handover without a recipient exposed internal output: status=%d body=%s", response.Code, response.Body.String())
	}

	channel.Metadata = `{"handover_alert_group_id":"unavailable-group"}`
	customerVerified.Store(false)
	guestERP := fresh
	guestERP.RequestID, guestERP.MessageID, guestERP.Text = "guest-erp-with-handover", "msg-guest-erp", "Kiểm tra đơn hàng giúp em ạ"
	beforeGuestERP, beforeGuestAgent := flowCalls.Load(), guestERPCalls.Load()
	if response := submit(guestERP, secret, gatewaySecret); response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), engine.GuestKnowledgeVerificationReply) || flowCalls.Load() != beforeGuestERP ||
		guestERPCalls.Load() != beforeGuestAgent+1 {
		t.Fatalf("guest ERP must get the agent's verification answer: status=%d body=%s", response.Code, response.Body.String())
	}
	guestHandover := fresh
	guestHandover.RequestID, guestHandover.MessageID, guestHandover.Text = "guest-handover", "msg-guest-handover", gobyQuestion
	if response := submit(guestHandover, secret, gatewaySecret); response.Code != http.StatusOK ||
		!strings.Contains(response.Body.String(), personalZaloHandoverUnavailable) ||
		strings.Contains(response.Body.String(), staffAction) || strings.Contains(response.Body.String(), personalZaloAIHandoverMarker) {
		t.Fatalf("guest handover exposed internal output: status=%d body=%s", response.Code, response.Body.String())
	}
	customerVerified.Store(true)
	t.Run("sends action to staff only", func(t *testing.T) {
		addr := os.Getenv("TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		client := redis.NewClient(&redis.Options{Addr: addr})
		originalRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = originalRedis; _ = client.Close() })

		var alertText string
		originalTransport := http.DefaultTransport
		http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Hostname() != "openapi.zalo.me" {
				return originalTransport.RoundTrip(r)
			}
			var payload struct {
				Recipient struct {
					GroupID string `json:"group_id"`
				} `json:"recipient"`
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Recipient.GroupID != staffZaloID {
				t.Errorf("handoff alert sent to the wrong recipient: %q, err: %v", payload.Recipient.GroupID, err)
			}
			alertText = payload.Message.Text
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"error":0,"data":{"group_id":%q,"message_id":"fixture-alert"}}`, staffZaloID)))}, nil
		})
		t.Cleanup(func() { http.DefaultTransport = originalTransport })

		channel.Metadata = `{"handover_alert_group_id":"fixture-staff-group"}`
		t.Cleanup(func() { channel.Metadata = `{"handover_alert_group_id":"unavailable-group"}` })
		req := fresh
		req.RequestID = uuid.NewString()
		req.MessageID = req.RequestID
		res := submit(req, secret, gatewaySecret)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "em đã chuyển tin này") ||
			strings.Contains(res.Body.String(), staffAction) || strings.Contains(res.Body.String(), personalZaloAIHandoverMarker) {
			t.Fatalf("customer response = %d %s", res.Code, res.Body)
		}
		if !strings.Contains(alertText, req.Text) || !strings.Contains(alertText, "Việc cần làm: "+staffAction) ||
			strings.Contains(alertText, personalZaloAIHandoverMarker) {
			t.Fatalf("staff alert = %q", alertText)
		}

		t.Run("ERP permission denial saves work without a model handover marker", func(t *testing.T) {
			t.Setenv("JWT_SECRET", gatewaySecret)
			t.Setenv("ENCRYPTION_KEY", key)
			t.Setenv("DB_PASSWORD", "fixture")
			requestHandover.Store(false)
			customerERP.Store(true)
			denyERPRead.Store(true)
			t.Cleanup(func() {
				requestHandover.Store(true)
				customerERP.Store(false)
				denyERPRead.Store(false)
			})
			oldTrack, oldPrepare := trackPersonalZaloInternalWork, preparePersonalZaloHandoverWork
			t.Cleanup(func() { trackPersonalZaloInternalWork, preparePersonalZaloHandoverWork = oldTrack, oldPrepare })
			preparePersonalZaloHandoverWork = func(_ context.Context, _ engine.ZaloHandoverScope, _, _, _ string, open bool) engine.ZaloHandoverWork {
				if open {
					t.Fatal("saved permission work was matched to earlier draft handovers")
				}
				return engine.ZaloHandoverWork{}
			}
			req := fresh
			req.RequestID, req.MessageID, req.Text = uuid.NewString(), uuid.NewString(), "Kính âm MX702 giá bán lẻ bao nhiêu ạ?"
			const savedRef = "ca111d300002"
			writes := 0
			failWrite := true
			trackPersonalZaloInternalWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
				writes++
				if !turn.PermissionFollowUp || !turn.Handover || turn.Source != "personal_zalo" ||
					turn.TurnID != req.MessageID || turn.Text != req.Text || turn.StaffAction != engine.ZaloERPPermissionHandoverAction {
					t.Fatalf("permission handover work = %+v", turn)
				}
				if failWrite {
					return casework.Result{}, fmt.Errorf("fixture work unavailable")
				}
				return casework.Result{Work: models.CustomerCase{ID: "saved-erp-follow-up", WorkRef: savedRef}, Event: models.CustomerCaseEvent{ID: "saved-event", CaseID: "saved-erp-follow-up", Kind: "opened"}}, nil
			}

			alertText = ""
			if res := submit(req, secret, gatewaySecret); res.Code != http.StatusServiceUnavailable || alertText != "" || writes != 1 {
				t.Fatalf("unsaved work sent a staff alert: status=%d body=%s alert=%q writes=%d", res.Code, res.Body, alertText, writes)
			}
			failWrite = false
			req.RequestID = uuid.NewString()
			res := submit(req, secret, gatewaySecret)
			if res.Code != http.StatusNoContent || strings.Contains(res.Body.String(), savedRef) ||
				strings.Contains(res.Body.String(), engine.ZaloERPPermissionHandoverAction) {
				t.Fatalf("customer response = %d %s", res.Code, res.Body)
			}
			if writes != 2 || !strings.Contains(alertText, "Việc #"+savedRef) || !strings.Contains(alertText, engine.ZaloERPPermissionHandoverAction) {
				t.Fatalf("staff alert = %q, writes = %d", alertText, writes)
			}
		})
	})
	requestHandover.Store(false)
	customerERP.Store(true)
	fresh.RequestID = "verified-customer-erp"
	response = submit(fresh, secret, gatewaySecret)
	if response.Code != http.StatusOK {
		t.Fatalf("verified customer turn should use public ERP: %s", response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &queued); err != nil {
		t.Fatal(err)
	}
	pending = fresh
	pending.DeliveryToken, pending.DeliveryPart, pending.DeliveryDigest = queued.Token, "text", personalZaloIdentityDigest("Chào bạn!")
	checkSend(pending, "queue-erp-active", http.StatusOK)
	erpPaused.Store(true)
	checkSend(pending, "queue-public-integration-paused", http.StatusNoContent)
	fresh.RequestID = "customer-erp-paused"
	if res := submit(fresh, secret, gatewaySecret); res.Code != http.StatusOK {
		t.Errorf("knowledge conversation with ERP disabled: %d %s", res.Code, res.Body)
	}
	erpPaused.Store(false)
	checkSend(pending, "queue-erp-reenabled", http.StatusOK)
	t.Run("an order to confirm goes out as it was staged", func(t *testing.T) {
		client := redis.NewClient(&redis.Options{Addr: "fixture"})
		client.AddHook(&catalogReplayRedis{values: make(map[string]string)})
		originalRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient, recordedOrder, preparesOrder = originalRedis, nil, nil; _ = client.Close() })
		req := fresh
		req.ThreadType, req.SenderID = personalZaloThreadUser, req.ThreadID
		req.RequestID, req.MessageID, req.SentAt, req.Text = uuid.NewString(), uuid.NewString(), time.Now(), "Lên đơn giúp em"
		// The marks belong to the names in the ERP. The confirmation is compared with the draft.
		recordedOrder = &models.OrderAction{ID: uuid.NewString(), TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID,
			CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute), AgentType: "public", CustomerCode: "S001",
			Kind: orderactions.KindCreate, Status: orderactions.StatusPending,
			Summary: "1. Áo **VIP** _đen_ x 2" + orderactions.ConfirmationFooter(orderactions.DraftTTL)}
		preparesOrder = func(p *engine.GroupPermissionContext) {
			recordedOrder.WorkKey = chatOrderWorkKey(p)
			if err := client.Set(context.Background(), personalZaloOrderReceiptKey(p.TurnID), recordedOrder.ID, time.Minute).Err(); err != nil {
				t.Error(err)
			}
		}
		res := submit(req, secret, gatewaySecret)
		var delivery struct {
			Reply   string `json:"reply"`
			Receipt string `json:"delivery_receipt"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &delivery); err != nil || delivery.Reply != strings.TrimSpace(recordedOrder.Summary) || delivery.Receipt == "" {
			t.Fatalf("status=%d body=%s err=%v", res.Code, res.Body, err)
		}
	})
	t.Run("direct order confirmation replays the saved result with signed delivery", func(t *testing.T) {
		req := fresh
		req.ThreadType, req.SenderID = personalZaloThreadUser, req.ThreadID
		req.RequestID, req.MessageID, req.SentAt = uuid.NewString(), uuid.NewString(), time.Now()
		identity, err := personalZaloOrderIdentity(t.Context(), channel, req)
		if err != nil || identity.OrderScope == "" {
			t.Fatalf("missing verified order scope: %+v, %v", identity, err)
		}
		p := engine.GroupPermissionContext{PersonalZalo: true, ChannelID: req.ChannelID, ZaloUserID: req.SenderID,
			PersonalZaloOrderScope: identity.OrderScope}
		recordedOrder = &models.OrderAction{ID: uuid.NewString(), TenantID: req.TenantID, ChannelID: req.ChannelID, ZaloUserID: req.SenderID,
			CreatedAt: req.SentAt.Add(-time.Minute), ExpiresAt: req.SentAt.Add(time.Minute), AgentType: "public",
			CustomerCode: "S001", Kind: orderactions.KindCreate, Status: orderactions.StatusDone, OrderCode: "CQA-FIXTURE-ORDER",
			WorkKey: chatOrderWorkKey(&p), Summary: "Bản nháp tạo đơn" + orderactions.ConfirmationFooter(orderactions.DraftTTL)}
		t.Cleanup(func() { recordedOrder = nil })
		client := redis.NewClient(&redis.Options{Addr: "fixture"})
		client.AddHook(&catalogReplayRedis{values: make(map[string]string)})
		originalRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = originalRedis; _ = client.Close() })
		req.Text = orderactions.ConfirmText
		if res := submit(req, secret, gatewaySecret); res.Code != http.StatusOK ||
			!strings.Contains(res.Body.String(), orderactions.ConfirmationUnavailableText) || strings.Contains(res.Body.String(), recordedOrder.OrderCode) {
			t.Fatalf("unacknowledged draft: status=%d body=%s", res.Code, res.Body)
		}
		req.RequestID = uuid.NewString()
		if err := orderactions.MarkConfirmationDelivered(t.Context(), recordedOrder.ID, req.SentAt.Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		calls := flowCalls.Load()
		res := submit(req, secret, gatewaySecret)
		var delivery struct {
			Reply string `json:"reply"`
			Token string `json:"delivery_token"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &delivery); err != nil || res.Code != http.StatusOK ||
			delivery.Token == "" || !strings.Contains(delivery.Reply, recordedOrder.OrderCode) || flowCalls.Load() != calls {
			t.Fatalf("confirmation replay: status=%d body=%s err=%v", res.Code, res.Body, err)
		}
		req.DeliveryToken, req.DeliveryPart, req.DeliveryDigest = delivery.Token, "text", personalZaloIdentityDigest(delivery.Reply)
		checkSend(req, "order-result-current-access", http.StatusOK)
		erpPaused.Store(true)
		checkSend(req, "order-result-paused-access", http.StatusNoContent)
		erpPaused.Store(false)
	})
	customerERP.Store(false)
	checkSend(pending, "queue-erp-token-disabled", http.StatusNoContent)
	staffVerified.Store(true)
	fresh.RequestID = "verified-staff-erp"
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusOK {
		t.Fatalf("verified staff turn should use private ERP: %s", response.Body.String())
	}
	disableERPDuringNextTurn.Store(true)
	fresh.RequestID = "pause-staff-erp-during-flow"
	if res := submit(fresh, secret, gatewaySecret); res.Code != http.StatusNoContent {
		t.Errorf("in-flight response after disabling ERP: %d %s", res.Code, res.Body)
	}
	erpPaused.Store(false)
	revokeOnNextTurn.Store(true)
	fresh.RequestID = "revoked-staff-erp"
	if response := submit(fresh, secret, gatewaySecret); response.Code != http.StatusNoContent {
		t.Fatalf("an in-flight turn may not deliver after the sender loses access: %s", response.Body.String())
	}

	t.Run("photo-only chatbot turn and delivery", func(t *testing.T) {
		channel.Metadata, publicFlow = "", "public-flow"
		staffVerified.Store(false)
		customerVerified.Store(true)
		customerERP.Store(false)
		knowledgeImage.Store(false)
		erpPaused.Store(false)
		reads := 0
		stubPersonalPhotoReader(t, testPersonalPhotoDescription, func(_ []zaloimage.PersonalPhoto) { reads++ })
		request := fresh
		request.RequestID, request.MessageID, request.Text = "photo-chatbot", "700", ""
		request.SentAt = time.Now()
		request.ImageAttachments = []personalZaloPhoto{{URL: testPersonalPhotoURL}}
		denied := request
		denied.RequestID = "photo-chatbot-denied"
		denyApproval.Store(true)
		rejected := submit(denied, secret, gatewaySecret)
		denyApproval.Store(false)
		if rejected.Code != http.StatusNoContent || reads != 0 {
			t.Fatalf("unapproved photo was processed: status=%d, reads=%d", rejected.Code, reads)
		}
		got := submit(request, secret, gatewaySecret)
		var reply struct {
			Text  string `json:"reply"`
			Token string `json:"delivery_token"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &reply); got.Code != http.StatusOK || err != nil || reply.Token == "" || reads != 1 {
			t.Fatalf("photo turn status=%d reads=%d body=%s err=%v", got.Code, reads, got.Body, err)
		}
		request.ImageAttachments = nil
		request.DeliveryToken, request.DeliveryPart, request.DeliveryDigest = reply.Token, "text", personalZaloIdentityDigest(reply.Text)
		checkSend(request, "photo-chatbot-validation", http.StatusOK)
	})

	t.Run("configured session gates direct replies", func(t *testing.T) {
		addr := os.Getenv("TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		client := redis.NewClient(&redis.Options{Addr: addr})
		if err := client.Ping(t.Context()).Err(); err != nil {
			t.Fatal(err)
		}
		originalRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = originalRedis; _ = client.Close() })
		customerVerified.Store(false)
		staffVerified.Store(false)
		// Guests are answered only from the tenant's own public flow and key;
		// the photo subtest above switched the tenant key off.
		knowledgeImage.Store(true)
		req := fresh
		req.ThreadType, req.SenderID = personalZaloThreadUser, req.ThreadID
		sessionKey := personalZaloSessionKey(req)
		t.Cleanup(func() { _ = client.Del(context.WithoutCancel(t.Context()), sessionKey).Err() })

		send := func(id, message string, status int, reply string, flowCallsAdded int32) {
			t.Helper()
			req.RequestID, req.MessageID, req.Text = "direct-session-"+id, id, message
			calls := flowCalls.Load()
			response := submit(req, secret, gatewaySecret)
			if response.Code != status || flowCalls.Load()-calls != flowCallsAdded {
				t.Fatalf("%s: status=%d body=%s, flow calls=%d", id, response.Code, response.Body, flowCalls.Load()-calls)
			}
			if status == http.StatusOK {
				var output struct {
					Reply string `json:"reply"`
					Token string `json:"delivery_token"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &output); err != nil || output.Reply != reply || output.Token == "" {
					t.Fatalf("%s: unexpected reply or delivery token: %s", id, response.Body)
				}
			}
		}

		const handoverRequest = "Cho tôi gặp nhân viên"
		for _, sender := range []struct {
			name            string
			customer, staff bool
		}{
			{name: "guest"},
			{name: "customer", customer: true},
			{name: "staff", staff: true},
		} {
			customerVerified.Store(sender.customer)
			staffVerified.Store(sender.staff)
			channel.Metadata = `{"session_keyword":"chào bull","handover_alert_group_id":"unavailable-group"}`
			send(sender.name+"-handover-before-opening", handoverRequest, http.StatusNoContent, "", 0)
			channel.Metadata = `{"session_keyword":"chào bull","complaint_cases":true}`
			send(sender.name+"-complaint-before-opening", handoverRequest, http.StatusNoContent, "", 0)
		}
		customerVerified.Store(false)
		staffVerified.Store(false)
		channel.Metadata = `{"session_keyword":"chào bull; bắt đầu","session_end_keyword":"kết thúc","session_welcome_message":"Mời anh/chị đặt câu hỏi","session_goodbye_message":"Hẹn gặp lại"}`
		send("keyword-with-question", "chào bull, "+gobyQuestion, http.StatusOK, gobyAnswer, 1)
		send("close-after-question", "kết thúc", http.StatusOK, "Hẹn gặp lại", 0)
		send("verify-before-opening", "verify", http.StatusOK, personalZaloInvalidPairingReply, 0)
		send("open", " CHÀO BULL ", http.StatusOK, "Mời anh/chị đặt câu hỏi", 0)
		send("follow-up", gobyQuestion, http.StatusOK, gobyAnswer, 1)
		send("close", "kết thúc", http.StatusOK, "Hẹn gặp lại", 0)
		send("closed-follow-up", gobyQuestion, http.StatusNoContent, "", 0)
		closedPhoto := req
		closedPhoto.RequestID, closedPhoto.MessageID, closedPhoto.Text = "closed-photo", "701", ""
		closedPhoto.SentAt = time.Now()
		closedPhoto.ImageAttachments = []personalZaloPhoto{{URL: testPersonalPhotoURL}}
		stubPersonalPhotoReader(t, "", func(_ []zaloimage.PersonalPhoto) { t.Error("closed session read a customer's photo") })
		if got := submit(closedPhoto, secret, gatewaySecret); got.Code != http.StatusNoContent {
			t.Fatalf("closed photo should stay silent: %d %s", got.Code, got.Body)
		}
		send("reopen", "bắt đầu", http.StatusOK, "Mời anh/chị đặt câu hỏi", 0)
		if err := client.Expire(t.Context(), sessionKey, -time.Second).Err(); err != nil {
			t.Fatal(err)
		}
		send("expired-follow-up", gobyQuestion, http.StatusNoContent, "", 0)

		customerVerified.Store(true)
		channel.Metadata = `{"session_keyword":"chào bull; nói chuyện với nhân viên","session_welcome_message":"Mời anh/chị đặt câu hỏi","handover_alert_group_id":"unavailable-group"}`
		send("open-with-handover-phrase", "nói chuyện với nhân viên", http.StatusOK, "Mời anh/chị đặt câu hỏi", 0)
		send("handover-in-open-session", handoverRequest, http.StatusOK, personalZaloHandoverUnavailable, 0)
		send("handover-after-session-closed", handoverRequest, http.StatusNoContent, "", 0)

		t.Run("explicitly disabled request does not use complaint or work recipients", func(t *testing.T) {
			oldTrack := trackPersonalZaloInternalWork
			t.Cleanup(func() { trackPersonalZaloInternalWork = oldTrack })
			trackPersonalZaloInternalWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
				if turn.TurnID != "explicitly-disabled-request" {
					return casework.Result{}, nil
				}
				if !turn.Handover || !turn.SuppressAlert {
					t.Errorf("explicit customer request should suppress default work alerts: %+v", turn)
				}
				work := models.CustomerCase{ID: "existing-work", WorkRef: "existing-ref"}
				return casework.Result{Work: work, Event: models.CustomerCaseEvent{ID: "follow-up", CaseID: work.ID, Kind: "followup"}}, nil
			}
			channel.Metadata = `{"session_keyword":"chào bull","session_welcome_message":"Mời anh/chị đặt câu hỏi",
				"complaint_cases":true,"handover_alert_group_id":"unavailable-group","staff_request_zalo_recipient":{"kind":"none"}}`
			send("open-for-disabled-request", "chào bull", http.StatusOK, "Mời anh/chị đặt câu hỏi", 0)
			send("explicitly-disabled-request", handoverRequest, http.StatusOK, personalZaloHandoverUnavailable, 0)
		})

		twoCustomerAgents = true
		customerVerified.Store(false)
		if !personalZaloAgentPlan(t.Context(), req, personalZaloERPIdentity{}).NeedsRouting() {
			t.Fatal("fixture must enable routing with two eligible agents")
		}
		previousAsk := agentRouterAsk
		t.Cleanup(func() {
			twoCustomerAgents = false
			agentRouterAsk = previousAsk
		})
		var routerCalls int
		agentRouterAsk = func(*config.Config, string) agents.AskFunc {
			return func(context.Context, string, string) (string, error) {
				routerCalls++
				return `{"agent":"second"}`, nil
			}
		}
		send("agents-closed-session", gobyQuestion, http.StatusNoContent, "", 0)
		send("agents-open-session", "chào bull", http.StatusOK, "Mời anh/chị đặt câu hỏi", 0)
		if routerCalls != 0 {
			t.Fatalf("coordinator called %d times before a flow was permitted", routerCalls)
		}
	})
}

func TestPersonalZaloTextBoundaryCountsUTF16(t *testing.T) {
	text := strings.Repeat("ắ", 1998) + "🙂x"
	fit := text[:personalZaloTextBoundary(text, personalZaloTextLimit)]
	if fit != strings.TrimSuffix(text, "x") {
		t.Fatal("2000 UTF-16 units should include the whole emoji")
	}
	shorter := text[:personalZaloTextBoundary(text, personalZaloTextLimit-1)]
	if shorter != strings.TrimSuffix(text, "🙂x") {
		t.Fatal("a two-unit emoji should never be partially included")
	}
}
