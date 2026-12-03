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
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPersonalZaloInternbotCatalogImageFollowup(t *testing.T) {
	const (
		encryptionKey     = "0123456789abcdef0123456789abcdef"
		importSecret      = "catalog-internbot-import-secret"
		gatewaySecret     = "catalog-internbot-gateway-secret"
		base              = "/api/internal/chatbot/personal-zalo"
		staffReply        = "Dạ con này 3X ko còn anh, anh đổi qua 2X nha"
		defaultStockReply = "Dạ anh, mẫu trong ảnh đã hết 3XL. Hiện Nón Đường Núi A17 và Nón Đường Núi B26 còn size 3XL, anh xem giúp em mẫu nào phù hợp nhé."
	)
	t.Setenv("JWT_SECRET", gatewaySecret)
	t.Setenv("ENCRYPTION_KEY", encryptionKey)
	t.Setenv("DB_PASSWORD", "fixture")

	now := time.Now().UTC().Truncate(time.Millisecond)
	credentials, err := pkg.Encrypt([]byte(`{"import_secret":"`+importSecret+`"}`), encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	mode := personalZaloInternbotConfig{
		Mode: "internbot", Enabled: true, SupervisorGroupID: "777", SupervisorAccountID: "123",
		Version: uuid.NewString(), ActivatedAt: now.Add(-time.Hour),
	}
	channel := models.Channel{
		ID: "catalog-channel", TenantID: "catalog-tenant", ExternalID: "123", ChannelType: "personal_zalo_import",
		IsActive: true, CredentialsEncrypted: credentials,
	}
	original := personalZaloChatbotRequest{
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: "79021", SenderID: "79022",
		MessageID: "tai-dat-image-0830", SentAt: now.Add(-40 * time.Minute),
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
	previousDB := db.DB
	db.DB = database
	t.Cleanup(func() {
		db.DB = previousDB
		_ = pool.Close()
	})

	modeJSON, err := json.Marshal(mode)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Callback().Query().After("gorm:query").Register("test:catalog-internbot", func(q *gorm.DB) {
		switch row := q.Statement.Dest.(type) {
		case *models.Channel:
			*row = channel
			row.Metadata = string(modeJSON)
		case *models.PersonalZaloInternbotRoster:
			*row = models.PersonalZaloInternbotRoster{
				ChannelID: channel.ID, AccountExternalID: channel.ExternalID, CapturedAt: now,
				Groups: `[{"id":"777","name":"Giám thị"}]`,
			}
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{{ID: "tai-dat-crm", Name: "Tài Đạt", CustomerCode: "S079"}}
		case *models.CRMGroup:
			*row = models.CRMGroup{ID: "tai-dat-crm", Name: "Tài Đạt", CustomerCode: "S079"}
		case *[]models.CRMGroupCustomerCode:
			*row = []models.CRMGroupCustomerCode{{GroupID: "tai-dat-crm", CustomerCode: "S079", IsPrimary: true}}
		case *[]models.ERPEndpoint:
			*row = []models.ERPEndpoint{
				{GroupID: "tai-dat-crm", Resource: "products", IsEnabled: true, ScopeType: "own"},
				{GroupID: "tai-dat-crm", Resource: "inventory", IsEnabled: true, ScopeType: "own"},
			}
		case *[]models.AppSetting:
			*row = []models.AppSetting{
				{SettingKey: "chatbot_active", ValuePlain: "true"},
				{SettingKey: "ai_engine_system_prompt", ValuePlain: "Trả lời dựa trên dữ liệu sản phẩm và tồn kho đã được cấp quyền."},
				{SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "catalog-public"},
				{SettingKey: "ai_engine_langflow_token", ValuePlain: "catalog-flow-key"},
				{SettingKey: "ai_provider", ValuePlain: "openrouter"},
				{SettingKey: "ai_agent_erp_token_public", ValuePlain: "catalog-public-erp"},
				{SettingKey: "erp_integration_active", ValuePlain: "true"},
			}
		case *models.AppSetting:
			if slices.Contains(q.Statement.Vars, any("ai_agent_erp_token_public")) {
				*row = models.AppSetting{ValuePlain: "catalog-public-erp"}
			}
		case *models.ZaloWhitelist:
			q.AddError(gorm.ErrRecordNotFound)
		}
	}); err != nil {
		t.Fatal(err)
	}

	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
			t.Errorf("invalid group classifier request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.Contains(request.Messages[0].Content, "Phân loại lượt chat hiện tại cho danh sách Việc nội bộ CQA") {
			_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"ignore\"}"}}]}`)
			return
		}
		if !strings.Contains(request.Messages[1].Content, taiDatCatalogQuestion) ||
			!strings.Contains(request.Messages[1].Content, staffReply) ||
			!strings.Contains(request.Messages[1].Content, taiDatCatalogMatch) {
			t.Errorf("classifier lost the question, staff stock fact, or catalog match: %s", request.Messages[1].Content)
		}
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"label\":\"IN_SCOPE\"}"}}]}`)
	}))
	t.Cleanup(classifier.Close)

	var flowCalls atomic.Int32
	var captured struct {
		System string `json:"system"`
		Input  string `json:"input"`
	}
	modelReply := taiDatCatalogReplayReply(t, "internbot", defaultStockReply)
	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-catalog","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		flowCalls.Add(1)
		if r.URL.Path != "/api/v1/run/catalog-public" || r.Header.Get("X-API-Key") != "catalog-flow-key" {
			t.Errorf("unexpected Langflow request: %s key=%q", r.URL.Path, r.Header.Get("X-API-Key"))
		}
		var request struct {
			Input  string         `json:"input_value"`
			Tweaks map[string]any `json:"tweaks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		agent, _ := request.Tweaks["Agent-catalog"].(map[string]any)
		captured.System, _ = agent["system_prompt"].(string)
		captured.Input = request.Input
		permission, err := engine.VerifyPermissionToken(r.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"), encryptionKey)
		if err != nil || permission.AgentType != "public" || permission.CustomerCode != "S079" {
			t.Errorf("Internbot did not receive the CRM group's ERP grant: %+v (%v)", permission, err)
		} else {
			for _, resource := range []string{"products", "inventory"} {
				if allowed, scope, _ := permission.IsResourceAllowed(resource); !allowed || scope != "own" {
					t.Errorf("%s permission = %t/%s, want true/own", resource, allowed, scope)
				}
			}
		}
		_, _ = fmt.Fprintf(w, `{"provider":"openai","model":"catalog-internbot-fixture","input_tokens":1,"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, modelReply)
	}))
	t.Cleanup(flow.Close)

	cfg := &config.Config{EncryptionKey: encryptionKey, LangflowAPIURL: flow.URL, LangflowFlowID: "catalog-internal"}
	installTaiDatCatalogReplay(t, cfg, original, os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"))
	// The classifier URL is tenant data in production. Add it after installing the
	// catalog replay, which only changes image-search and Redis configuration.
	if err := database.Callback().Query().After("test:catalog-internbot").Register("test:catalog-internbot-classifier", func(q *gorm.DB) {
		if rows, ok := q.Statement.Dest.(*[]models.AppSetting); ok {
			*rows = append(*rows, models.AppSetting{SettingKey: "ai_base_url", ValuePlain: classifier.URL},
				models.AppSetting{SettingKey: "ai_api_key_openrouter", ValuePlain: "fixture"})
		}
	}); err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	auth := middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(encryptionKey, gatewaySecret), 5*time.Minute)
	router.POST(base, auth, NewPersonalZaloChatbotHandler(cfg))

	followup := personalZaloChatbotRequest{
		SchemaVersion: personalZaloInternbotProtocol, SupportsInternbot: true,
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: original.ThreadID, SenderID: original.SenderID,
		MessageID: "tai-dat-followup-0910", SentAt: now, Text: taiDatCatalogQuestion,
		SourceName: "HỖ TRỢ - S079 - LS21 - LS23 - EG01 - EG05 Tài Đạt", SenderName: "Youen Dat",
		RecentMessages: []personalZaloRecentMessage{
			{MessageID: original.MessageID, SenderID: original.SenderID, SentAt: original.SentAt},
			{MessageID: "staff-0903", SenderID: channel.ExternalID, SenderName: "Châu", FromAccount: true,
				SentAt: now.Add(-7 * time.Minute), Text: staffReply},
		},
	}
	followup.RequestID = uuid.NewString()
	body, err := json.Marshal(followup)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := fmt.Sprint(time.Now().Unix())
	sign := func(secret string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(mac, "%s.%s.", timestamp, followup.RequestID)
		mac.Write(body)
		return hex.EncodeToString(mac.Sum(nil))
	}
	request := httptest.NewRequest(http.MethodPost, base, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CQA-Request-Id", followup.RequestID)
	request.Header.Set("X-CQA-Timestamp", timestamp)
	request.Header.Set("X-CQA-Signature", sign(importSecret))
	request.Header.Set("X-CQA-Chatbot-Signature", sign(gatewaySecret))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("signed Internbot follow-up returned %d: %s", response.Code, response.Body)
	}

	var result struct {
		Delivery personalZaloInternbotDelivery `json:"internbot_delivery"`
		Reply    string                        `json:"reply"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Internbot · HỖ TRỢ - S079 - LS21 - LS23 - EG01 - EG05 Tài Đạt",
		"Khách: Youen Dat ·", "Tin nhắn: " + taiDatCatalogQuestion,
		"Phản hồi đề xuất:\n" + modelReply,
	} {
		if !strings.Contains(result.Delivery.Text, want) {
			t.Errorf("Internbot delivery omitted %q: %s", want, result.Delivery.Text)
		}
	}
	if result.Reply != "" || result.Delivery.GroupID != mode.SupervisorGroupID || result.Delivery.Token == "" {
		t.Fatalf("reply must stay in the signed supervisor-only envelope: %s", response.Body)
	}
	if flowCalls.Load() != 1 || captured.Input != taiDatCatalogQuestion {
		t.Fatalf("Langflow calls=%d input=%q", flowCalls.Load(), captured.Input)
	}
	for _, want := range []string{
		taiDatCatalogMatch, "SP459968", "Nón bảo hiểm", "Tin ảnh " + original.MessageID,
		staffReply, "độ giống không xác minh size, tồn kho hoặc lựa chọn của khách",
	} {
		if !strings.Contains(captured.System, want) {
			t.Errorf("outgoing Langflow system prompt omitted %q: %s", want, captured.System)
		}
	}

	if fixtureDir := os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"); fixtureDir != "" {
		if err := os.MkdirAll(fixtureDir, 0o700); err != nil {
			t.Fatal(err)
		}
		capture, err := json.MarshalIndent(captured, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixtureDir, "tai-dat-internbot-prompt.json"), capture, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
