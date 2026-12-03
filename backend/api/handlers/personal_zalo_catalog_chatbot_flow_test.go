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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPersonalZaloCatalogImageChatbotFlowAfterFortyMinutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		encryptionKey = "0123456789abcdef0123456789abcdef"
		importSecret  = "catalog-chatbot-import-secret"
		gatewaySecret = "catalog-chatbot-gateway-secret-32bytes"
		tenantID      = "FIXTURE79"
		channelID     = "catalog-chatbot-channel"
		accountID     = "7900"
		customerID    = "7901"
		customerCode  = "FIXTURE79"
		groupID       = "catalog-buyers"
	)

	credentials, err := pkg.Encrypt([]byte(`{"import_secret":"`+importSecret+`"}`), encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	channel := models.Channel{
		ID: channelID, TenantID: tenantID, ChannelType: "personal_zalo_import", ExternalID: accountID,
		CredentialsEncrypted: credentials, IsActive: true, AutoReplyEnabled: true, PersonalZaloAutoReplyEnabled: true, Metadata: "{}",
	}
	now := time.Now().UTC().Truncate(time.Second)
	original := personalZaloChatbotRequest{
		SchemaVersion: personalZaloDirectProtocol, RequestID: "catalog-original", TenantID: tenantID,
		ChannelID: channelID, AccountExternalID: accountID, ThreadType: personalZaloThreadUser,
		ThreadID: customerID, SenderID: customerID, MessageID: "tai-dat-image-0830", SentAt: now.Add(-40 * time.Minute),
	}
	cfg := &config.Config{
		EncryptionKey: encryptionKey, LangflowAPIKey: "catalog-flow-key", LangflowFlowID: "private-unused",
	}
	installTaiDatCatalogReplay(t, cfg, original, os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"))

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

	verifiedAt := now.Add(-24 * time.Hour)
	linkedSender := customerID
	if err := database.Callback().Query().After("gorm:query").Register("test:catalog-chatbot-flow", func(query *gorm.DB) {
		switch row := query.Statement.Dest.(type) {
		case *models.Channel:
			if !slices.Contains(query.Statement.Vars, any(channelID)) || !slices.Contains(query.Statement.Vars, any(tenantID)) {
				query.AddError(gorm.ErrRecordNotFound)
				return
			}
			*row = channel
		case *models.PersonalZaloThreadApproval:
			*row = models.PersonalZaloThreadApproval{FirstSeenAt: now.Add(-48 * time.Hour)}
		case *[]models.AppSetting:
			*row = []models.AppSetting{
				{SettingKey: "chatbot_active", ValuePlain: "true"},
				{SettingKey: "erp_integration_active", ValuePlain: "true"},
				{SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "catalog-public-flow"},
				{SettingKey: "ai_engine_langflow_token", ValuePlain: "catalog-flow-key"},
				{SettingKey: "ai_agent_erp_token_public", ValuePlain: "catalog-public-erp"},
				{SettingKey: "ai_engine_system_prompt", ValuePlain: "Hỗ trợ khách tìm đúng sản phẩm và kiểm tra tồn kho trước khi trả lời."},
			}
		case *models.AppSetting:
			// Agent teams are disabled for this single-bot fixture.
		case *models.ZaloWhitelist:
			query.AddError(gorm.ErrRecordNotFound)
		case *[]models.PersonalZaloIdentityLink:
			*row = []models.PersonalZaloIdentityLink{{
				ID: "catalog-customer-link", Kind: personalZaloCustomerIdentity, TargetID: "catalog-customer",
				SenderID: &linkedSender, VerifiedAt: &verifiedAt,
			}}
		case *models.ZaloCustomer:
			*row = models.ZaloCustomer{ID: "catalog-customer", TenantID: tenantID, Status: "approved", CustomerCode: customerCode}
		case *[]string:
			*row = []string{customerCode}
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{{ID: groupID, TenantID: tenantID, Name: "Khách catalog thử nghiệm"}}
		case *[]models.ERPEndpoint:
			*row = []models.ERPEndpoint{
				{TenantID: tenantID, GroupID: groupID, Resource: "products", IsEnabled: true, ScopeType: "own", ProductGroups: "Mũ", Brands: "LS2"},
				{TenantID: tenantID, GroupID: groupID, Resource: "inventory", IsEnabled: true, ScopeType: "own", ProductGroups: "Mũ", Brands: "LS2"},
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	var captured struct {
		System string `json:"system"`
		Input  string `json:"input"`
	}
	chatbotReply := taiDatCatalogReplayReply(t, "chatbot", "Dạ, mẫu Frontier G.Titanium Red nhân viên báo hết 3XL; mẫu LS2 MX701 Explorer Carbon – Edge Fluo Orange còn 3XL ạ.")
	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-catalog","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		if request.URL.Path != "/api/v1/run/catalog-public-flow" || request.Header.Get("X-API-Key") != "catalog-flow-key" {
			t.Errorf("unexpected chatbot Langflow request: %s", request.URL.Path)
		}
		var payload struct {
			Input  string         `json:"input_value"`
			Tweaks map[string]any `json:"tweaks"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode Langflow request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		agent, _ := payload.Tweaks["Agent-catalog"].(map[string]any)
		captured.Input = payload.Input
		captured.System, _ = agent["system_prompt"].(string)
		permission, err := engine.VerifyPermissionToken(request.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"), encryptionKey)
		if err != nil || permission.AgentType != "public" || permission.CustomerCode != customerCode {
			t.Errorf("chatbot did not receive the verified customer grant: %+v (%v)", permission, err)
		} else {
			for _, resource := range []string{"products", "inventory"} {
				if allowed, scope, _ := permission.IsResourceAllowed(resource); !allowed || scope != "own" {
					t.Errorf("%s permission = %t/%s, want true/own", resource, allowed, scope)
				}
			}
		}
		_, _ = fmt.Fprintf(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, chatbotReply)
	}))
	defer flow.Close()
	cfg.LangflowAPIURL = flow.URL

	followup := original
	followup.RequestID = "catalog-followup-0910"
	followup.MessageID = "catalog-question-0910"
	followup.SentAt = now
	followup.Text = taiDatCatalogQuestion
	followup.RecentMessages = []personalZaloRecentMessage{
		{MessageID: original.MessageID, SenderID: customerID, SentAt: original.SentAt},
		{MessageID: "staff-out-of-stock", SenderID: accountID, SenderName: "Nhân viên thử", FromAccount: true,
			SentAt: original.SentAt.Add(33 * time.Minute), Text: "Dạ con này 3X ko còn anh, anh đổi qua 2X nha"},
	}

	const path = "/api/internal/chatbot/personal-zalo"
	router := gin.New()
	router.POST(path,
		middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(encryptionKey, gatewaySecret), 5*time.Minute),
		NewPersonalZaloChatbotHandler(cfg))
	body, err := json.Marshal(followup)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	sign := func(secret string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(mac, "%s.%s.", timestamp, followup.RequestID)
		mac.Write(body)
		return hex.EncodeToString(mac.Sum(nil))
	}
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CQA-Request-Id", followup.RequestID)
	request.Header.Set("X-CQA-Timestamp", timestamp)
	request.Header.Set("X-CQA-Signature", sign(importSecret))
	request.Header.Set("X-CQA-Chatbot-Signature", sign(gatewaySecret))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	var result struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != http.StatusOK || result.Reply != chatbotReply {
		t.Fatalf("signed chatbot follow-up status=%d body=%s err=%v", response.Code, response.Body, err)
	}
	combinedPrompt := captured.System + "\n" + captured.Input
	for _, expected := range []string{taiDatCatalogQuestion, taiDatCatalogMatch, "SP459968", "Edge Fluo Orange", "Tin ảnh " + original.MessageID,
		"Nhân viên Nhân viên thử: Dạ con này 3X ko còn anh, anh đổi qua 2X nha"} {
		if !strings.Contains(combinedPrompt, expected) {
			t.Errorf("Langflow prompt lost %q:\nsystem=%s\ninput=%s", expected, captured.System, captured.Input)
		}
	}
	if captured.System == "" || strings.Contains(captured.System, "Khách trong phiên này chưa xác thực") {
		t.Errorf("verified chatbot received a guest/empty system prompt: %q", captured.System)
	}
	if captureDir := os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"); captureDir != "" {
		encoded, err := json.MarshalIndent(captured, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(captureDir, "tai-dat-chatbot-prompt.json"), encoded, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
