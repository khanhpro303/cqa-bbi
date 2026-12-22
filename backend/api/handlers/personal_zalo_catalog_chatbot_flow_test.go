package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/casework"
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
	previousRecord := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previousRecord })
	const linkedReplyID = "catalog-linked-work-0915"
	var linkedCalls atomic.Int32
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, original, originalTurnID string) (casework.ReplyResult, error) {
		if turn.TurnID == linkedReplyID && original == "old-chatbot-note" && originalTurnID == "" {
			linkedCalls.Add(1)
			return casework.ReplyResult{Matched: true}, nil
		}
		return casework.ReplyResult{}, nil
	}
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
		Text: taiDatCatalogPhotoCaption, ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}},
	}
	cfg := &config.Config{
		EncryptionKey: encryptionKey, LangflowAPIKey: "catalog-flow-key", LangflowFlowID: "private-unused",
	}
	searches := installTaiDatCatalogReplay(t, cfg, original, os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"))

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
		if agentstest.Serve(query, tenantID, "Hỗ trợ khách tìm đúng sản phẩm và kiểm tra tồn kho trước khi trả lời.") {
			return
		}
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
				{SettingKey: agentswitch.SettingKey, ValuePlain: "true"},
				{SettingKey: "erp_integration_active", ValuePlain: "true"},
				{SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "catalog-public-flow"},
				{SettingKey: "ai_engine_langflow_token", ValuePlain: "catalog-flow-key"},
				{SettingKey: "ai_agent_erp_token_public", ValuePlain: "catalog-public-erp"},
				{SettingKey: "catalog_image_tool_personal_zalo", ValuePlain: "true"},
			}
		case *models.AppSetting:
			if slices.Contains(query.Statement.Vars, any("ai_agent_erp_token_public")) {
				*row = models.AppSetting{ValuePlain: "catalog-public-erp"}
			}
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
		case *[]models.CachedProduct:
			*row = taiDatCatalogProductRows(tenantID)
		}
	}); err != nil {
		t.Fatal(err)
	}

	var captured struct {
		System string `json:"system"`
		Input  string `json:"input"`
		Tool   string `json:"tool_result"`
	}
	var flowCalls atomic.Int32
	const supplyQuestion = "Em tìm giúp anh 2 miếng lót MX436 bán rời nhé"
	const supplyAction = "Kiểm tra mã lót bán rời cho MX436 hoặc đề nghị thu mua 2 miếng."
	chatbotReply := taiDatCatalogReplayReply(t, "chatbot", "Dạ, mẫu Frontier G.Titanium Red nhân viên báo hết 3XL; mẫu LS2 MX701 Explorer Carbon – Edge Fluo Orange còn 3XL ạ.")
	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-catalog","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		if request.URL.Path != "/api/v1/run/catalog-public-flow" || request.Header.Get("X-API-Key") != "catalog-flow-key" {
			t.Errorf("unexpected chatbot Langflow request: %s", request.URL.Path)
		}
		flowCalls.Add(1)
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
		reply := "Dạ em đã nhận ảnh ạ."
		if strings.Contains(captured.Input, taiDatCatalogQuestion) {
			captured.Tool = runCatalogReplayTool(t, tenantID, captured.System+"\n"+captured.Input, request)
			reply = chatbotReply
		}
		if strings.Contains(captured.Input, supplyQuestion) {
			engine.RecordZaloProductLookupMiss(request.Context(), permission)
			reply = engine.HumanReviewMarker + "\n" + engine.ZaloProductRequestPrefix + " " + supplyAction
		}
		_, _ = fmt.Fprintf(w, `{"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, reply)
	}))
	defer flow.Close()
	cfg.LangflowAPIURL = flow.URL

	followup := original
	followup.RequestID = "catalog-followup-0910"
	followup.MessageID = "catalog-question-0910"
	followup.SentAt = now
	followup.Text = taiDatCatalogQuestion
	followup.ImageAttachments = nil
	followup.ZaloReply = &engine.ZaloReply{MessageID: "old-chatbot-note", SenderName: "Nhân viên thử", Text: "Khách ưu tiên phiên bản có kính màu cam"}
	followup.RecentMessages = []personalZaloRecentMessage{
		{MessageID: original.MessageID, SenderID: customerID, SentAt: original.SentAt, CatalogImageAttachments: original.ImageAttachments},
		{MessageID: "staff-out-of-stock", SenderID: accountID, SenderName: "Nhân viên thử", FromAccount: true,
			SentAt: original.SentAt.Add(33 * time.Minute), Text: "Dạ con này 3X ko còn anh, anh đổi qua 2X nha"},
	}

	const path = "/api/internal/chatbot/personal-zalo"
	router := gin.New()
	replayNow := original.SentAt
	router.POST(path,
		middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(encryptionKey, gatewaySecret), 5*time.Minute),
		newPersonalZaloChatbotHandler(cfg, func() time.Time { return replayNow }))
	first := postSignedCatalogReplayTurn(t, router, path, original, importSecret, gatewaySecret)
	if first.Code != http.StatusOK || searches.Load() != 0 || strings.Contains(captured.System+captured.Input, taiDatCatalogMatch) ||
		!strings.Contains(captured.System+captured.Input, "tin "+original.MessageID) {
		t.Fatalf("the original photo should offer a reference without searching: status=%d searches=%d body=%s", first.Code, searches.Load(), first.Body)
	}
	replayNow = followup.SentAt
	response := postSignedCatalogReplayTurn(t, router, path, followup, importSecret, gatewaySecret)

	var result struct {
		Reply string `json:"reply"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != http.StatusOK || result.Reply != chatbotReply {
		t.Fatalf("signed chatbot follow-up status=%d body=%s err=%v", response.Code, response.Body, err)
	}
	combinedPrompt := captured.System + "\n" + captured.Input
	for _, expected := range []string{taiDatCatalogQuestion, "tin " + original.MessageID,
		`Tin "catalog-question-0910" trả lời tin gốc "old-chatbot-note"`, "Khách ưu tiên phiên bản có kính màu cam",
		"Nhân viên Nhân viên thử: Dạ con này 3X ko còn anh, anh đổi qua 2X nha"} {
		if !strings.Contains(combinedPrompt, expected) {
			t.Errorf("Langflow prompt lost %q:\nsystem=%s\ninput=%s", expected, captured.System, captured.Input)
		}
	}
	if strings.Contains(captured.Input, "Khách ưu tiên phiên bản có kính màu cam") {
		t.Error("Chatbot treated the quoted text as the current message")
	}
	for _, expected := range []string{taiDatCatalogMatch, "SP459968", "Edge Fluo Orange"} {
		if !strings.Contains(captured.Tool, expected) || strings.Contains(combinedPrompt, expected) {
			t.Errorf("expected catalog evidence %q only in the tool response: %s", expected, captured.Tool)
		}
	}
	if captured.System == "" || strings.Contains(captured.System, "Khách trong phiên này chưa xác thực") {
		t.Errorf("verified chatbot received a guest/empty system prompt: %q", captured.System)
	}
	linked := followup
	linked.RequestID, linked.MessageID, linked.Text = linkedReplyID, linkedReplyID, "Có thêm size XXL rồi em"
	beforeLinkedFlow := flowCalls.Load()
	linkedResponse := postSignedCatalogReplayTurn(t, router, path, linked, importSecret, gatewaySecret)
	if linkedResponse.Code != http.StatusNoContent || linkedResponse.Body.Len() != 0 || linkedCalls.Load() != 1 || flowCalls.Load() != beforeLinkedFlow {
		t.Fatalf("old quoted work was not updated quietly before Chatbot: status=%d body=%s linked=%d flow=%d/%d",
			linkedResponse.Code, linkedResponse.Body, linkedCalls.Load(), flowCalls.Load(), beforeLinkedFlow)
	}
	replayCapture := captured
	channel.Metadata = `{"handover_alert_group_id":"fixture-admin","complaint_cases":true}`
	previousTrack := trackPersonalZaloInternalWork
	t.Cleanup(func() { trackPersonalZaloInternalWork = previousTrack })
	var savedTurn engine.InternalWorkTurn
	code := "T123456789012"
	trackPersonalZaloInternalWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
		savedTurn = turn
		return casework.Result{Work: models.CustomerCase{ID: "supply-case", ReceiptCode: &code},
			Event: models.CustomerCaseEvent{ID: "supply-event", CaseID: "supply-case", Kind: "opened"}}, nil
	}
	supply := followup
	supply.RequestID, supply.MessageID, supply.Text, supply.ZaloReply = "supply-request", "supply-message", supplyQuestion, nil
	supplyResponse := postSignedCatalogReplayTurn(t, router, path, supply, importSecret, gatewaySecret)
	if err := json.Unmarshal(supplyResponse.Body.Bytes(), &result); err != nil || supplyResponse.Code != http.StatusOK ||
		!savedTurn.RequireWork || savedTurn.StaffAction != supplyAction || !strings.Contains(result.Reply, "Mã tiếp nhận #"+code) || strings.Contains(result.Reply, supplyAction) {
		t.Fatalf("product request must save the admin action and return only the real receipt: status=%d body=%s work=%+v err=%v",
			supplyResponse.Code, supplyResponse.Body, savedTurn, err)
	}
	if captureDir := os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"); captureDir != "" {
		encoded, err := json.MarshalIndent(replayCapture, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(captureDir, "tai-dat-chatbot-prompt.json"), encoded, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
