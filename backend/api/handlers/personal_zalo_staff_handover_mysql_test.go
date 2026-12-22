package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

func TestPersonalZaloWhitelistStaffHandoverMySQL(t *testing.T) {
	const (
		oa      = "oa-staff-tag-probe"
		account = "700007"
		staff   = "700008"
		group   = "700009"
		team    = "700011"
	)
	tenant, channel := pkg.NewUUID(), pkg.NewUUID()
	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(keyBytes[:])
	signer, erpToken := rand.Text(), rand.Text()
	var gatewayBytes [32]byte
	if _, err := rand.Read(gatewayBytes[:]); err != nil {
		t.Fatal(err)
	}
	gateway := hex.EncodeToString(gatewayBytes[:])
	t.Setenv("JWT_SECRET", gateway)
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "fixture")
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.AIAgent{}, &models.AIAgentRevision{}, &models.AITeam{}, &models.AITeamMember{}, &models.CRMGroup{}, &models.CRMGroupCustomerCode{},
		&models.ERPEndpoint{}, &models.CachedProduct{}, &models.ERPGroupRateLimit{}, &models.ERPAuditLog{}, &models.ProductAdvisory{}, &models.PersonalZaloThreadApproval{},
		&models.CRMGroupCustomer{}, &models.CRMGroupEmployee{}, &models.CRMGroupOwner{},
		&models.ZaloWhitelist{}, &models.PersonalZaloIdentityLink{}, &models.CustomerCase{},
		&models.CustomerCaseEvent{}, &models.InternalWorkMessageLink{}, &models.NotificationLog{},
		&models.Conversation{}, &models.Message{}, &models.AIUsageLog{}, &models.OrderAction{}); err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: os.Getenv("TEST_REDIS_ADDR"), DB: 5})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	previousRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previousRedis; _ = client.Close() })
	createFacebookOAuthTenant(t, database, tenant)
	seal := func(raw string) []byte {
		encrypted, err := pkg.Encrypt([]byte(raw), key)
		if err != nil {
			t.Fatal(err)
		}
		return encrypted
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	const startMetadata = `{"personal_zalo_group_reply_enabled":true,"group_staff_call_only":true,"handover_alert_group_id":"internal"}`
	for _, row := range []any{
		&models.Channel{ID: channel, TenantID: tenant, ChannelType: "personal_zalo_import", Name: "Zalo thử", ExternalID: account, Metadata: startMetadata, IsActive: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: seal(`{"import_secret":"` + signer + `"}`)},
		&models.Channel{ID: oa, TenantID: tenant, ChannelType: "zalo_oa", Name: "OA thử", ExternalID: "700010", IsActive: true, Metadata: "{}", CredentialsEncrypted: seal(`{"access_token":"fixture","oa_id":"700010"}`)},
		&models.ZaloWhitelist{ID: "explicit-staff", TenantID: tenant, ChannelID: oa, ZaloUserID: "800008", Status: "active", Name: "NV thử"},
		&models.PersonalZaloIdentityLink{ID: "staff-link", TenantID: tenant, ChannelID: channel, AccountExternalID: account, Kind: personalZaloStaffIdentity, TargetID: "explicit-staff", SenderID: func() *string { v := staff; return &v }(), VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)},
		&models.CRMGroup{ID: "dealers", TenantID: tenant, ChannelID: channel, ZaloGroupID: group, Name: "Đại lý thử", CustomerCode: "FIXTURE01"},
		&models.CRMGroupEmployee{GroupID: "dealers", ZaloWhitelistID: "explicit-staff"},
		&models.CRMGroup{ID: "internal-bot", TenantID: tenant, ChannelID: channel, ZaloGroupID: "700012", Name: "Nội bộ thử", BotInternal: true},
		&models.CRMGroup{ID: "internal", TenantID: tenant, ChannelID: oa, ZaloGroupID: team, Name: "Điều phối thử"},
		&models.PersonalZaloThreadApproval{ChannelID: channel, AccountExternalID: account, ThreadType: "group", ThreadID: group, Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Hour)},
		&models.PersonalZaloThreadApproval{ChannelID: channel, AccountExternalID: account, ThreadType: "group", ThreadID: "700012", Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Hour)},
		&models.PersonalZaloThreadApproval{ChannelID: channel, AccountExternalID: account, ThreadType: "group", ThreadID: "700013", Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Hour)},
		&models.ERPEndpoint{ID: "products", TenantID: tenant, GroupID: "dealers", Resource: "products", ScopeType: "own", IsEnabled: true},
		&models.ERPEndpoint{ID: "inventory", TenantID: tenant, GroupID: "dealers", Resource: "inventory", ScopeType: "own", IsEnabled: true},
		&models.ERPEndpoint{ID: "debt", TenantID: tenant, GroupID: "dealers", Resource: "debt", ScopeType: "own", IsEnabled: true},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	product := taiDatCatalogProductRows(tenant)[0]
	product.TEN_DONG_BO_WEB, product.TEN, product.DON_GIA_BAN = "Mũ LS2 thử nghiệm", "Mũ LS2 thử nghiệm đỏ", 1250000
	if err := database.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	if recognized, err := isPersonalZaloGroupStaff(t.Context(), models.Channel{ID: channel, TenantID: tenant, ExternalID: account, ChannelType: "personal_zalo_import", Metadata: startMetadata}, staff); err != nil || !recognized {
		t.Fatalf("linked employee was not recognized: %t / %v", recognized, err)
	}
	const taskText = "Nhờ soạn 2 áo mẫu thử trước 15h"
	const followUpText = "Nhờ người kiểm tra công nợ giúp"
	var flowCalls atomic.Int32
	var sendAttempts atomic.Int32
	var deliveryRejected atomic.Bool
	var failSave atomic.Bool
	if err := database.Callback().Create().Before("gorm:create").Register("test:fail-staff-handover-save", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*models.CustomerCase); ok && failSave.Load() {
			tx.AddError(errors.New("test work storage unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	var delivered atomic.Value
	delivered.Store("")
	mcp := gin.New()
	mcp.POST("/mcp/erp/:tenantId", ERPMCP)
	mcpCall := func(r *http.Request, permission, tool, args string) string {
		request := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+tenant, strings.NewReader(
			fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, tool, args)))
		request = request.WithContext(r.Context())
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Agent-Token", r.Header.Get("X-Langflow-Global-Var-CQA_ERP_AGENT_TOKEN"))
		request.Header.Set("X-Permission-Token", permission)
		response := httptest.NewRecorder()
		mcp.ServeHTTP(response, request)
		return response.Body.String()
	}
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "chat/completions") {
			payload, _ := io.ReadAll(r.Body)
			input := strings.ReplaceAll(string(payload), "\\u003e", ">")
			content := `{"action":"ignore"}`
			if strings.Contains(input, "assignment_evidence") && strings.Contains(input, "Ảnh túi lô vừa nhập") {
				t.Error("ordinary receipt answer was classified as a staff task")
			}
			if strings.Contains(input, "assignment_evidence") && strings.Contains(input, taskText) {
				content = `{"action":"create","title":"Soạn hai áo mẫu thử","detail":"Soạn hai áo mẫu thử trước 15h.","evidence":"Nhờ soạn 2 áo mẫu thử trước 15h"}`
			}
			if !strings.Contains(input, "assignment_evidence") && strings.Contains(input, "work_ref") && strings.Contains(input, followUpText) {
				content = `{"work_ref":"","topic":"công nợ","staff_action":"Kiểm tra công nợ và phản hồi."}`
			}
			_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, content)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-sim","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		flowCalls.Add(1)
		var payload struct {
			Input  string         `json:"input_value"`
			Tweaks map[string]any `json:"tweaks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		permission, _ := payload.Tweaks["permission_token"].(string)
		grant, err := engine.VerifyPermissionToken(permission, key)
		internalTurn := strings.Contains(payload.Input, "Sản phẩm khách báo bị nứt")
		if internalTurn {
			// The agent may still search documents, with no customer or group data.
			if err != nil || len(grant.Groups) != 0 || grant.CustomerCode != "" || !slices.Equal(grant.AgentTools, []string{"search_knowledge"}) {
				t.Errorf("internal staff discussion received a customer ERP grant: %+v / %v", grant, err)
			}
		} else if err != nil || grant.AgentType != "public" || grant.ZaloUserID != staff || grant.CustomerCode != "FIXTURE01" {
			t.Errorf("tagged group must carry public group grant: %+v / %v", grant, err)
		}
		reply := "Dạ đã rõ."
		switch {
		case strings.Contains(payload.Input, "Ảnh túi lô vừa nhập"):
			if !engine.RecordRecentArrivalSKUs(r.Context(), grant, []string{product.MA}) {
				t.Error("expected signed personal Zalo arrival scope")
			}
			reply = "Dạ em tìm thấy túi trong lô này."
		case strings.Contains(payload.Input, "Giá mẫu giả lập"):
			args := fmt.Sprintf(`{"search":%q,"intent":"price","exact_web_name":true}`, product.TEN_DONG_BO_WEB)
			result := mcpCall(r, permission, "search_products", args)
			if !strings.Contains(result, product.TEN_DONG_BO_WEB) || strings.Contains(result, `"isError":true`) {
				t.Errorf("signed product lookup did not return fixture product: %s", result)
			}
			reply = "Dạ em tìm thấy mẫu giả lập."
		case strings.Contains(payload.Input, "Tra công nợ mẫu thử"):
			result := mcpCall(r, permission, "lookup_debt", `{"search":"FIXTURE01"}`)
			if !strings.Contains(result, "forbidden_scope") && !strings.Contains(result, "tool_not_allowed") && !strings.Contains(result, "permission") {
				t.Errorf("expected signed group debt denial: %s", result)
			}
			reply = "Dạ nhóm này chưa có quyền tra công nợ."
		case strings.Contains(payload.Input, "Nhiệm vụ ngoài phạm vi"):
			reply = engine.ZaloScopeWaitMarker
		case strings.Contains(payload.Input, taskText):
			reply = "Dạ việc này cần kho xử lý."
		case strings.Contains(payload.Input, followUpText):
			reply = engine.HumanReviewMarker + "\nKiểm tra công nợ và phản hồi."
		}
		_, _ = fmt.Fprintf(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, reply)
	}))
	t.Cleanup(fixture.Close)
	for k, v := range map[string]string{
		"erp_integration_active": "true", "ai_agent_erp_token_public": erpToken,
		"ai_engine_langflow_public_flow_id": "public-fixture", "ai_engine_langflow_token": "fake-flow-key",
		"ai_engine_system_prompt": "Trợ lý nhóm thử.", "ai_provider": "openrouter", "ai_base_url": fixture.URL,
		"ai_api_key_openrouter": "fake-provider-key",
	} {
		if err := database.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: k, ValuePlain: v}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := agents.SetEnabled(t.Context(), tenant, "test", true); err != nil {
		t.Fatal(err)
	}
	agentsActive := func(active bool) {
		t.Helper()
		if err := database.Model(&models.AIAgent{}).Where("tenant_id = ?", tenant).Update("is_active", active).Error; err != nil {
			t.Fatal(err)
		}
	}
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == strings.TrimPrefix(fixture.URL, "http://") {
			return transport.RoundTrip(r)
		}
		if r.URL.Hostname() != "openapi.zalo.me" {
			return nil, fmt.Errorf("blocked external network to %s", r.URL.Hostname())
		}
		sendAttempts.Add(1)
		var msg struct {
			Recipient struct {
				GroupID string `json:"group_id"`
			}
			Message struct{ Text string }
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil || msg.Recipient.GroupID != team {
			t.Errorf("alert from employee sent to wrong group: %+v / %v", msg, err)
		}
		body := `{"error":-1,"message":"mock target refused"}`
		if !deliveryRejected.Load() {
			// Check persistence inside the notification call, before it can succeed.
			_, marker, found := strings.Cut(msg.Message.Text, "Việc #")
			ref, _, _ := strings.Cut(marker, "\n")
			var saved models.CustomerCase
			if !found || ref == "" || database.Where("tenant_id = ? AND receipt_code = ? AND case_kind = ?", tenant, ref, "internal_work").Take(&saved).Error != nil || saved.Status != "open" {
				t.Errorf("notification was attempted before an open work item was saved: %q", msg.Message.Text)
			}
			delivered.Store(msg.Message.Text)
			body = fmt.Sprintf(`{"error":0,"data":{"group_id":%q,"message_id":"mock-alert"}}`, team)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	cfg := &config.Config{EncryptionKey: key, LangflowAPIURL: fixture.URL, LangflowFlowID: "private-unused",
		ChatbotSessionWelcomeMessage: "Bull xin chào", RedisURL: "redis://" + os.Getenv("TEST_REDIS_ADDR") + "/5"}
	router := gin.New()
	const route = "/api/internal/chatbot/personal-zalo"
	router.POST(route, middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(key, gateway), 5*time.Minute), NewPersonalZaloChatbotHandler(cfg))
	submitFrom := func(t *testing.T, groupID, senderID, text string, tagged bool) *httptest.ResponseRecorder {
		t.Helper()
		id := pkg.NewUUID()
		messageID := personalZaloIdentityDigest(text)[:32]
		req := personalZaloChatbotRequest{SchemaVersion: "personal-zalo-chatbot-v2", RequestID: id, TenantID: tenant, ChannelID: channel,
			AccountExternalID: account, ThreadType: "group", ThreadID: groupID, SenderID: senderID, SenderName: "NV thử", MessageID: messageID,
			SentAt: time.Now(), Text: text, BotMentioned: tagged}
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodPost, route, bytes.NewReader(body))
		ts := fmt.Sprint(time.Now().Unix())
		sign := func(secret string) string {
			mac := hmac.New(sha256.New, []byte(secret))
			fmt.Fprintf(mac, "%s.%s.", ts, id)
			mac.Write(body)
			return hex.EncodeToString(mac.Sum(nil))
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CQA-Request-Id", id)
		request.Header.Set("X-CQA-Timestamp", ts)
		request.Header.Set("X-CQA-Signature", sign(signer))
		request.Header.Set("X-CQA-Chatbot-Signature", sign(gateway))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	submit := func(t *testing.T, text string, tagged bool) *httptest.ResponseRecorder {
		return submitFrom(t, group, staff, text, tagged)
	}
	workCount := func(t *testing.T) int64 {
		t.Helper()
		var count int64
		if err := database.Model(&models.CustomerCase{}).Where("tenant_id = ? AND case_kind = ?", tenant, "internal_work").Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		return count
	}
	complaintCount := func(t *testing.T) int64 {
		t.Helper()
		var count int64
		if err := database.Model(&models.CustomerCase{}).Where("tenant_id = ? AND case_kind = ?", tenant, "complaint").Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		return count
	}
	t.Run("no tag ignored and tag alone greets", func(t *testing.T) {
		if res := submit(t, "Nội dung trao đổi trong nhóm", false); res.Code != http.StatusNoContent || flowCalls.Load() != 0 {
			t.Fatalf("ambient result: %d %s", res.Code, res.Body)
		}
		if res := submit(t, "", true); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Bull xin chào") || flowCalls.Load() != 0 {
			t.Fatalf("tag-only result: %d %s", res.Code, res.Body)
		}
	})
	t.Run("unclassified group and unverified internal member stay silent", func(t *testing.T) {
		calls, works := flowCalls.Load(), workCount(t)
		if res := submitFrom(t, "700013", staff, taskText, true); res.Code != http.StatusNoContent {
			t.Fatalf("unclassified group result: %d %s", res.Code, res.Body)
		}
		if res := submitFrom(t, "700012", "700099", taskText, true); res.Code != http.StatusNoContent {
			t.Fatalf("unverified internal member result: %d %s", res.Code, res.Body)
		}
		if flowCalls.Load() != calls || workCount(t) != works {
			t.Fatal("denied group turn reached AI or created internal work")
		}
	})
	t.Run("verified staff may call the bot in an internal group", func(t *testing.T) {
		if res := submitFrom(t, "700012", staff, "", true); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Bull xin chào") {
			t.Fatalf("verified internal staff result: %d %s", res.Code, res.Body)
		}
		before := complaintCount(t)
		if res := submitFrom(t, "700012", staff, "Sản phẩm khách báo bị nứt", true); res.Code != http.StatusOK {
			t.Fatalf("internal staff discussion result: %d %s", res.Code, res.Body)
		}
		if complaintCount(t) != before {
			t.Fatal("internal staff discussion was recorded as a customer complaint")
		}
	})
	t.Run("tagged employee's product lookup calls signed MCP", func(t *testing.T) {
		before := flowCalls.Load()
		if res := submit(t, "Giá mẫu giả lập?", true); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "em tìm thấy mẫu") || flowCalls.Load() != before+1 {
			t.Fatalf("tagged lookup result: %d %s, calls=%d", res.Code, res.Body, flowCalls.Load())
		}
		if workCount(t) != 0 || sendAttempts.Load() != 0 {
			t.Fatal("a successful lookup created work or a staff alert")
		}
	})
	t.Run("answered arrival avoids redundant work classification", func(t *testing.T) {
		res := submit(t, "Ảnh túi lô vừa nhập?", true)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "tìm thấy túi") || workCount(t) != 0 || sendAttempts.Load() != 0 {
			t.Fatalf("recent arrival result: %d %s", res.Code, res.Body)
		}
	})
	assertDeliveredWork := func(t *testing.T, count int64) string {
		t.Helper()
		alert := delivered.Load().(string)
		_, marker, found := strings.Cut(alert, "Việc #")
		ref, _, _ := strings.Cut(marker, "\n")
		var saved models.CustomerCase
		if !found || ref == "" {
			t.Fatalf("staff did not receive a durable work reference: %q", alert)
		}
		if err := database.Where("tenant_id = ? AND receipt_code = ? AND case_kind = ?", tenant, ref, "internal_work").Take(&saved).Error; err != nil || saved.Status != "open" {
			t.Fatalf("alert reference %s did not resolve to open work: %+v / %v", ref, saved, err)
		}
		if got := workCount(t); got != count {
			t.Fatalf("work count=%d, want=%d", got, count)
		}
		return ref
	}
	t.Run("confirmed MCP refusal saves work before notifying even without a marker", func(t *testing.T) {
		res := submit(t, "Tra công nợ mẫu thử", true)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "đã chuyển") || sendAttempts.Load() != 1 {
			t.Fatalf("refusal handover: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
		}
		assertDeliveredWork(t, 1)
	})
	t.Run("classified staff instruction is saved and sent even when ordinary alerts are off", func(t *testing.T) {
		res := submit(t, taskText, true)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "đã chuyển") || sendAttempts.Load() != 2 {
			t.Fatalf("classified staff task: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
		}
		assertDeliveredWork(t, 2)
	})
	t.Run("explicit handover persists and deduplicates even when the classifier ignores it", func(t *testing.T) {
		const message = followUpText + " lần A"
		for range 2 {
			res := submit(t, message, true)
			if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "đã chuyển") || sendAttempts.Load() != 3 {
				t.Fatalf("handover or retry: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
			}
			assertDeliveredWork(t, 3)
		}
	})
	t.Run("failed save blocks delivery", func(t *testing.T) {
		failSave.Store(true)
		defer failSave.Store(false)
		for _, message := range []string{followUpText + " lỗi lưu", taskText + " lỗi lưu"} {
			res := submit(t, message, true)
			if res.Code != http.StatusServiceUnavailable || sendAttempts.Load() != 3 || workCount(t) != 3 {
				t.Fatalf("failed persistence: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
			}
		}
	})
	t.Run("rejected delivery preserves work without claiming transfer", func(t *testing.T) {
		deliveryRejected.Store(true)
		defer deliveryRejected.Store(false)
		res := submit(t, followUpText+" lỗi gửi", true)
		if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "đã chuyển") || workCount(t) != 4 || sendAttempts.Load() != 4 {
			t.Fatalf("rejected notification: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
		}
	})
	t.Run("missing destination leaves open work", func(t *testing.T) {
		value := `{"personal_zalo_group_reply_enabled":true,"group_staff_call_only":true}`
		if err := database.Model(&models.Channel{}).Where("id = ?", channel).Update("metadata", value).Error; err != nil {
			t.Fatal(err)
		}
		res := submit(t, followUpText+" thiếu nơi nhận", true)
		if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "đã chuyển") || sendAttempts.Load() != 4 || workCount(t) != 5 {
			t.Fatalf("missing destination: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
		}
	})
	t.Run("no answering agent still routes a classified staff task", func(t *testing.T) {
		if err := database.Model(&models.Channel{}).Where("id = ?", channel).Update("metadata", startMetadata).Error; err != nil {
			t.Fatal(err)
		}
		agentsActive(false)
		before := flowCalls.Load()
		res := submit(t, taskText+" giúp kho", true)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "đã chuyển") || flowCalls.Load() != before || sendAttempts.Load() != 5 {
			t.Fatalf("silent agent fallback: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
		}
		assertDeliveredWork(t, 6)
	})

	t.Run("out-of-scope staff request persists before sending", func(t *testing.T) {
		agentsActive(true)
		res := submit(t, "Nhiệm vụ ngoài phạm vi", true)
		if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "đã chuyển") || sendAttempts.Load() != 6 {
			t.Fatalf("out-of-scope result: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
		}
		assertDeliveredWork(t, 7)
		failSave.Store(true)
		defer failSave.Store(false)
		res = submit(t, "Nhiệm vụ ngoài phạm vi lỗi lưu", true)
		if res.Code != http.StatusServiceUnavailable || sendAttempts.Load() != 6 || workCount(t) != 7 {
			t.Fatalf("failed out-of-scope save: %d %s, sends=%d", res.Code, res.Body, sendAttempts.Load())
		}
	})
}
