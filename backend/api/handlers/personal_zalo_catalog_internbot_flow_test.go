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
	previousRecord := recordPersonalZaloInternalWorkReply
	t.Cleanup(func() { recordPersonalZaloInternalWorkReply = previousRecord })
	const linkedReplyID = "internbot-linked-work-0915"
	var linkedCalls atomic.Int32
	recordPersonalZaloInternalWorkReply = func(_ context.Context, turn engine.InternalWorkTurn, original, originalTurnID string) (casework.ReplyResult, error) {
		if turn.TurnID == linkedReplyID && original == "old-internbot-note" && originalTurnID == "" {
			linkedCalls.Add(1)
			return casework.ReplyResult{Matched: true}, nil
		}
		return casework.ReplyResult{}, nil
	}
	const (
		encryptionKey     = "0123456789abcdef0123456789abcdef"
		importSecret      = "catalog-internbot-import-secret"
		gatewaySecret     = "catalog-internbot-gateway-secret"
		base              = "/api/internal/chatbot/personal-zalo"
		staffReply        = "Dạ con này 3X ko còn anh, anh đổi qua 2X nha"
		defaultStockReply = "Dạ anh, mẫu trong ảnh đã hết 3XL. Hiện Nón Đường Núi A17 và Nón Đường Núi B26 còn size 3XL, anh xem giúp em mẫu nào phù hợp nhé."
		supplyQuestion    = "Anh cần 2 chốt kính MX436 bán rời, em tìm giúp anh"
		supplyAction      = "Kiểm tra khả năng tách 2 chốt kính MX436 từ bộ hoặc đề nghị thu mua."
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
		SchemaVersion: personalZaloInternbotProtocol, SupportsInternbot: true, RequestID: uuid.NewString(),
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: "79021", SenderID: "79022",
		MessageID: "tai-dat-image-0830", SentAt: now.Add(-40 * time.Minute),
		Text: taiDatCatalogPhotoCaption, ImageAttachments: []personalZaloPhoto{{URL: testPersonalPhotoURL}},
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
		if agentstest.Serve(q, channel.TenantID, "Trả lời dựa trên dữ liệu sản phẩm và tồn kho đã được cấp quyền.") {
			return
		}
		table := q.Statement.Table
		if q.Statement.Schema != nil {
			table = q.Statement.Schema.Table
		}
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
			*row = []models.CRMGroup{{ID: "tai-dat-crm", Name: "Nhân viên thử", CustomerCode: "FIXTURE79"}}
		case *models.CRMGroup:
			*row = models.CRMGroup{ID: "tai-dat-crm", Name: "Nhân viên thử", CustomerCode: "FIXTURE79"}
		case *[]models.CRMGroupCustomerCode:
			*row = []models.CRMGroupCustomerCode{{GroupID: "tai-dat-crm", CustomerCode: "FIXTURE79", IsPrimary: true}}
		case *[]models.ERPEndpoint:
			*row = []models.ERPEndpoint{
				{GroupID: "tai-dat-crm", Resource: "products", IsEnabled: true, ScopeType: "own"},
				{GroupID: "tai-dat-crm", Resource: "inventory", IsEnabled: true, ScopeType: "own"},
			}
		case *[]models.CachedProduct:
			*row = taiDatCatalogProductRows(channel.TenantID)
		case *[]models.AppSetting:
			*row = []models.AppSetting{
				{SettingKey: agentswitch.SettingKey, ValuePlain: "true"},
				{SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "catalog-public"},
				{SettingKey: "ai_engine_langflow_token", ValuePlain: "catalog-flow-key"},
				{SettingKey: "ai_provider", ValuePlain: "openrouter"},
				{SettingKey: "ai_agent_erp_token_public", ValuePlain: "catalog-public-erp"},
				{SettingKey: "catalog_image_tool_internbot", ValuePlain: "true"},
				{SettingKey: "erp_integration_active", ValuePlain: "true"},
			}
		case *models.AppSetting:
			if slices.Contains(q.Statement.Vars, any("ai_agent_erp_token_public")) {
				*row = models.AppSetting{ValuePlain: "catalog-public-erp"}
			}
		case *models.ZaloWhitelist:
			q.AddError(gorm.ErrRecordNotFound)
		case *[]models.PersonalZaloIdentityLink:
			sender := original.SenderID
			*row = []models.PersonalZaloIdentityLink{{Kind: personalZaloCustomerIdentity, TargetID: "tai-dat-customer", SenderID: &sender, VerifiedAt: &now}}
		case *models.ZaloCustomer:
			*row = models.ZaloCustomer{ID: "tai-dat-customer", TenantID: channel.TenantID, Status: "approved", CustomerCode: "FIXTURE79"}
		case *[]string:
			switch {
			case table == "zalo_customers" && slices.Contains(q.Statement.Vars, any("tai-dat-customer")):
				*row = []string{"tai-dat-customer"}
			case table == "crm_group_customer_codes" && slices.Contains(q.Statement.Vars, any("tai-dat-crm")):
				*row = []string{"FIXTURE79"}
			case table == "zalo_customer_codes" && slices.Contains(q.Statement.Vars, any("tai-dat-customer")):
				*row = []string{"FIXTURE79"}
			}
		case *int64:
			if slices.Contains(q.Statement.Vars, any("tai-dat-crm")) &&
				(slices.Contains(q.Statement.Vars, any("tai-dat-customer")) || slices.Contains(q.Statement.Vars, any(original.SenderID))) {
				*row = 1
				q.RowsAffected = 1
			}
		case *models.PersonalZaloThreadApproval:
			*row = models.PersonalZaloThreadApproval{Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Hour)}
		case *models.CRMGroupZaloMember:
			*row = models.CRMGroupZaloMember{GroupID: "tai-dat-crm", ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
				ZaloGroupID: original.ThreadID, SenderID: original.SenderID}
		}
	}); err != nil {
		t.Fatal(err)
	}
	var workClassifierSawReply atomic.Bool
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
		if strings.Contains(request.Messages[0].Content, "Chỉ trả về đúng một nhãn PRODUCT_DEFECT hoặc OTHER") {
			_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"OTHER"}}]}`)
			return
		}
		if strings.Contains(request.Messages[0].Content, "Phân loại lượt chat hiện tại cho danh sách Việc nội bộ CQA") {
			input := request.Messages[1].Content
			if strings.Contains(input, "Lượt hiện tại: "+taiDatCatalogQuestion+"\n") &&
				strings.Contains(input, `Tin "tai-dat-followup-0910" trả lời tin gốc "old-internbot-note"`) &&
				strings.Contains(input, "Khách dặn giữ nguyên màu khi đổi size") {
				workClassifierSawReply.Store(true)
			}
			_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"action\":\"ignore\"}"}}]}`)
			return
		}
		if originalPhoto := strings.Contains(request.Messages[1].Content, taiDatCatalogPhotoCaption); !originalPhoto &&
			!strings.Contains(request.Messages[1].Content, supplyQuestion) &&
			(!strings.Contains(request.Messages[1].Content, taiDatCatalogQuestion) || !strings.Contains(request.Messages[1].Content, staffReply)) {
			t.Errorf("classifier lost the question or staff stock fact: %s", request.Messages[1].Content)
		}
		if strings.Contains(request.Messages[1].Content, taiDatCatalogMatch) || strings.Contains(request.Messages[1].Content, "ung_vien_anh_catalog") {
			t.Errorf("classifier received catalog metadata before permissions were resolved: %s", request.Messages[1].Content)
		}
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"label\":\"IN_SCOPE\"}"}}]}`)
	}))
	t.Cleanup(classifier.Close)

	var flowCalls atomic.Int32
	var captured struct {
		System string `json:"system"`
		Input  string `json:"input"`
		Tool   string `json:"tool_result"`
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
		if err != nil || permission.AgentType != "public" || permission.CustomerCode != "FIXTURE79" {
			t.Errorf("Internbot did not receive the CRM group's ERP grant: %+v (%v)", permission, err)
		} else {
			for _, resource := range []string{"products", "inventory"} {
				if allowed, scope, _ := permission.IsResourceAllowed(resource); !allowed || scope != "own" {
					t.Errorf("%s permission = %t/%s, want true/own", resource, allowed, scope)
				}
			}
		}
		reply := "Dạ em đã nhận ảnh ạ."
		if strings.Contains(captured.Input, taiDatCatalogQuestion) {
			captured.Tool = runCatalogReplayTool(t, channel.TenantID, captured.System+"\n"+captured.Input, r)
			reply = modelReply
		}
		if strings.Contains(captured.Input, supplyQuestion) {
			engine.RecordZaloProductLookupMiss(r.Context(), permission)
			reply = engine.HumanReviewMarker + "\nPhản hồi khách: Dạ, em sẽ nhờ nhân viên kiểm tra ạ.\nViệc cần làm: " + engine.ZaloProductRequestPrefix + " " + supplyAction
		}
		_, _ = fmt.Fprintf(w, `{"provider":"openai","model":"catalog-internbot-fixture","input_tokens":1,"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, reply)
	}))
	t.Cleanup(flow.Close)

	cfg := &config.Config{EncryptionKey: encryptionKey, LangflowAPIURL: flow.URL, LangflowFlowID: "catalog-internal"}
	searches := installTaiDatCatalogReplay(t, cfg, original, os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"))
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
	replayNow := original.SentAt
	router.POST(base, auth, newPersonalZaloChatbotHandler(cfg, func() time.Time { return replayNow }))

	followup := personalZaloChatbotRequest{
		SchemaVersion: personalZaloInternbotProtocol, SupportsInternbot: true,
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: original.ThreadID, SenderID: original.SenderID,
		MessageID: "tai-dat-followup-0910", SentAt: now, Text: taiDatCatalogQuestion,
		SourceName: "Nhóm hỗ trợ thử", SenderName: "Khách thử",
		ZaloReply: &engine.ZaloReply{MessageID: "old-internbot-note", SenderName: "Nhân viên thử", Text: "Khách dặn giữ nguyên màu khi đổi size"},
		RecentMessages: []personalZaloRecentMessage{
			{MessageID: original.MessageID, SenderID: original.SenderID, SentAt: original.SentAt, CatalogImageAttachments: original.ImageAttachments},
			{MessageID: "staff-0903", SenderID: channel.ExternalID, SenderName: "Nhân viên thử", FromAccount: true,
				SentAt: now.Add(-7 * time.Minute), Text: staffReply},
		},
	}
	first := postSignedCatalogReplayTurn(t, router, base, original, importSecret, gatewaySecret)
	if first.Code != http.StatusOK || searches.Load() != 0 || strings.Contains(captured.System, taiDatCatalogMatch) ||
		!strings.Contains(captured.System, "tin "+original.MessageID) {
		t.Fatalf("the original photo should offer a reference without searching: status=%d searches=%d body=%s", first.Code, searches.Load(), first.Body)
	}
	followup.RequestID = uuid.NewString()
	replayNow = followup.SentAt
	response := postSignedCatalogReplayTurn(t, router, base, followup, importSecret, gatewaySecret)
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
		"Internbot · Nhóm hỗ trợ thử",
		"Khách: Khách thử ·", "Tin nhắn: " + taiDatCatalogQuestion,
		"Phản hồi đề xuất:\n" + modelReply,
	} {
		if !strings.Contains(result.Delivery.Text, want) {
			t.Errorf("Internbot delivery omitted %q: %s", want, result.Delivery.Text)
		}
	}
	if result.Reply != "" || result.Delivery.GroupID != mode.SupervisorGroupID || result.Delivery.Token == "" {
		t.Fatalf("reply must stay in the signed supervisor-only envelope: %s", response.Body)
	}
	if !workClassifierSawReply.Load() {
		t.Fatal("internal work classifier did not receive the original reply context separately from the current turn")
	}
	if flowCalls.Load() != 2 || captured.Input != taiDatCatalogQuestion {
		t.Fatalf("Langflow calls=%d input=%q", flowCalls.Load(), captured.Input)
	}
	linked := followup
	linked.RequestID, linked.MessageID, linked.Text = uuid.NewString(), linkedReplyID, "Có thêm size XXL rồi em"
	beforeLinkedFlow := flowCalls.Load()
	linkedResponse := postSignedCatalogReplayTurn(t, router, base, linked, importSecret, gatewaySecret)
	if linkedResponse.Code != http.StatusNoContent || linkedResponse.Body.Len() != 0 || linkedCalls.Load() != 1 || flowCalls.Load() != beforeLinkedFlow {
		t.Fatalf("old quoted work was not updated quietly before Internbot: status=%d body=%s linked=%d flow=%d/%d",
			linkedResponse.Code, linkedResponse.Body, linkedCalls.Load(), flowCalls.Load(), beforeLinkedFlow)
	}
	for _, want := range []string{
		"tin " + original.MessageID,
		`Tin "tai-dat-followup-0910" trả lời tin gốc "old-internbot-note"`, "Khách dặn giữ nguyên màu khi đổi size",
		staffReply, "độ giống không xác minh size, tồn kho hoặc lựa chọn của khách",
	} {
		if !strings.Contains(captured.System, want) {
			t.Errorf("outgoing Langflow system prompt omitted %q: %s", want, captured.System)
		}
	}
	for _, want := range []string{taiDatCatalogMatch, "SP459968", "Nón bảo hiểm"} {
		if !strings.Contains(captured.Tool, want) || strings.Contains(captured.System, want) {
			t.Errorf("expected catalog evidence %q only in the tool response: %s", want, captured.Tool)
		}
	}

	replayCapture := captured
	previousTrack := trackPersonalZaloInternalWork
	t.Cleanup(func() { trackPersonalZaloInternalWork = previousTrack })
	var savedTurn engine.InternalWorkTurn
	code := "T123456789012"
	trackPersonalZaloInternalWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
		savedTurn = turn
		return casework.Result{Work: models.CustomerCase{ID: "supply-case", ReceiptCode: &code},
			Event: models.CustomerCaseEvent{ID: "supply-event", CaseID: "supply-case", Kind: "opened", Text: supplyAction}}, nil
	}
	supply := followup
	supply.RequestID, supply.MessageID, supply.Text, supply.ZaloReply = uuid.NewString(), "supply-message", supplyQuestion, nil
	supplyResponse := postSignedCatalogReplayTurn(t, router, base, supply, importSecret, gatewaySecret)
	if err := json.Unmarshal(supplyResponse.Body.Bytes(), &result); err != nil || supplyResponse.Code != http.StatusOK ||
		!savedTurn.RequireWork || savedTurn.StaffAction != supplyAction || result.Reply != "" || result.Delivery.GroupID != mode.SupervisorGroupID ||
		!strings.Contains(result.Delivery.Text, "Việc #"+code) || !strings.Contains(result.Delivery.Text, supplyAction) {
		t.Fatalf("product request must reach supervisor with the saved receipt: status=%d body=%s work=%+v err=%v",
			supplyResponse.Code, supplyResponse.Body, savedTurn, err)
	}

	if fixtureDir := os.Getenv("CQA_CAPTURE_CATALOG_REPLAY"); fixtureDir != "" {
		if err := os.MkdirAll(fixtureDir, 0o700); err != nil {
			t.Fatal(err)
		}
		capture, err := json.MarshalIndent(replayCapture, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fixtureDir, "tai-dat-internbot-prompt.json"), capture, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
