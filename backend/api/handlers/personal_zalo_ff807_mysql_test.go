package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestInternbotFF807HandoverCreatesOneWorkAssignedToMiaMySQL(t *testing.T) {
	if os.Getenv("CQA_TEST_MYSQL_DSN") == "" || os.Getenv("TEST_REDIS_ADDR") == "" {
		t.Skip("FF807 integration requires CQA_TEST_MYSQL_DSN and TEST_REDIS_ADDR")
	}
	t.Setenv("MESSENGER_LABELS_TEST_DSN", os.Getenv("CQA_TEST_MYSQL_DSN"))
	const (
		encryptionKey  = "0123456789abcdef0123456789abcdef"
		importSecret   = "ff807-internbot-import-secret"
		gatewaySecret  = "ff807-internbot-gateway-secret-32"
		path           = "/api/internal/chatbot/personal-zalo"
		accountID      = "1000111000000000001"
		customerID     = "6111223003617412888"
		miaID          = "7111223003617412888"
		groupID        = "1000111000000000002"
		question       = "Cho mình hỏi nón ff807 có tặng kèm kính đen sẵn trong hộp đúng ko ạ @Bbi Mia"
		fallbackAction = "Kiểm tra FF807 bên BBI bán có kèm kính đen trong hộp không."
	)
	t.Setenv("JWT_SECRET", gatewaySecret)
	t.Setenv("ENCRYPTION_KEY", encryptionKey)
	t.Setenv("DB_PASSWORD", "ff807-fixture")

	database := facebookOAuthTestDatabase(t)
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{Addr: os.Getenv("TEST_REDIS_ADDR")})
	if err := cache.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	previousRedis := db.RedisClient
	db.RedisClient = cache
	t.Cleanup(func() {
		db.RedisClient = previousRedis
		_ = cache.Close()
	})

	now := time.Now().UTC().Truncate(time.Millisecond)
	tenantID, channelID := pkg.NewUUID(), pkg.NewUUID()
	crmGroupID, oaChannelID, miaWhitelistID := pkg.NewUUID(), pkg.NewUUID(), pkg.NewUUID()
	mode := personalZaloInternbotConfig{
		Mode:                personalZaloInternbotMode,
		Enabled:             true,
		SupervisorGroupID:   "7777333384038156961",
		SupervisorAccountID: accountID,
		Version:             uuid.NewString(),
		ActivatedAt:         now.Add(-time.Hour),
	}
	metadata, err := json.Marshal(mode)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := pkg.Encrypt([]byte(fmt.Sprintf(`{"import_secret":%q}`, importSecret)), encryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := now.Add(-time.Hour)
	miaSender := miaID
	rows := []any{
		&models.Tenant{ID: tenantID, Name: "FF807 fixture", Slug: "ff807-" + tenantID[:8], Settings: "{}"},
		&models.Channel{ID: channelID, TenantID: tenantID, Name: "Karien", ChannelType: "personal_zalo_import", ExternalID: accountID, Metadata: string(metadata), IsActive: true, CredentialsEncrypted: credentials},
		&models.Channel{ID: oaChannelID, TenantID: tenantID, Name: "BBI", ChannelType: "zalo_oa", ExternalID: "oa-ff807", Metadata: "{}", IsActive: true, CredentialsEncrypted: []byte("fixture")},
		&models.PersonalZaloInternbotRoster{ChannelID: channelID, AccountExternalID: accountID, CapturedAt: now, Groups: `[{"id":"7777333384038156961","name":"Giám thị Chatbot BBI"}]`},
		&models.CRMGroup{ID: crmGroupID, TenantID: tenantID, ChannelID: channelID, ZaloGroupID: groupID, Name: "Nhóm kiểm thử S056", CustomerCode: "S056"},
		&models.ZaloWhitelist{ID: miaWhitelistID, TenantID: tenantID, ChannelID: oaChannelID, ZaloUserID: "oa-mia-ff807", Name: "Sales Admin Công Nợ", Status: "active"},
		&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: accountID, Kind: personalZaloStaffIdentity, TargetID: miaWhitelistID, SenderID: &miaSender, VerifiedAt: &verifiedAt, ExpiresAt: now.Add(24 * time.Hour)},
	}
	for _, row := range rows {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
			t.Errorf("invalid classifier request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		system := body.Messages[0].Content
		answer := `{"label":"IN_SCOPE"}`
		switch {
		case strings.Contains(system, "Chỉ trả về đúng một nhãn PRODUCT_DEFECT hoặc OTHER"):
			answer = "OTHER"
		case strings.Contains(system, "Phân loại lượt chat hiện tại cho danh sách Việc nội bộ CQA"):
			answer = `{"action":"ignore"}`
		case strings.Contains(system, "Đặt tên ngắn gọn cho một đầu việc nội bộ CQA"):
			answer = "Kiểm tra phụ kiện kèm nón FF807"
		}
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, answer)
	}))
	t.Cleanup(classifier.Close)
	settings := map[string]string{
		"chatbot_active":                    "true",
		"ai_engine_system_prompt":           "Trợ lý BBI kiểm thử.",
		"ai_engine_langflow_public_flow_id": "ff807-public",
		"ai_engine_langflow_token":          "ff807-flow-key",
		"ai_agent_erp_token_public":         "ff807-public-erp",
		"ai_provider":                       "openrouter",
		"ai_base_url":                       classifier.URL,
		"ai_api_key_openrouter":             "fixture",
	}
	for key, value := range settings {
		if err := database.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}

	replayText := engine.HumanReviewMarker + "\nPhản hồi khách: Dạ, em nhờ nhân viên kiểm tra giúp anh/chị ạ.\nViệc cần làm: " + fallbackAction
	clarificationReplay := "Bạn cho mình xin mã mẫu nón giúp mình ạ, ví dụ FF807 hay FF808?"
	if replayFile := os.Getenv("FF807_REPLAY_OUTPUT_FILE"); replayFile != "" {
		data, err := os.ReadFile(replayFile)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var row struct {
				Bot  string `json:"bot"`
				Case string `json:"case"`
				Text string `json:"text"`
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatalf("invalid FF807 replay row: %v", err)
			}
			if row.Bot == "Internbot" && row.Case == "thiếu_căn_cứ" {
				replayText = row.Text
			}
			if row.Bot == "Internbot" && row.Case == "cần_hỏi_mẫu" {
				clarificationReplay = row.Text
			}
		}
	}
	handover, _, expectedAction := parsePersonalZaloInternbotHandover(replayText)
	if !handover || expectedAction == "" {
		t.Fatalf("FF807 replay must contain actionable Internbot handover: %q", replayText)
	}

	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-ff807","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		var body struct {
			Input string `json:"input_value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		expected := `[tag Zalo: "@Bbi Mia"] Cho mình hỏi nón ff807 có tặng kèm kính đen sẵn trong hộp đúng ko ạ`
		clarificationInput := `[tag Zalo: "@Bbi Mia"] Cho mình hỏi nón này có tặng kèm kính đen sẵn trong hộp không ạ`
		if body.Input != expected && body.Input != clarificationInput {
			t.Errorf("Langflow input = %q", body.Input)
		}
		answer := replayText
		if body.Input == clarificationInput {
			answer = clarificationReplay
		}
		_, _ = fmt.Fprintf(w, `{"provider":"openai","model":"ff807-fixture","input_tokens":1,"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, answer)
	}))
	t.Cleanup(flow.Close)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	auth := middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(encryptionKey, gatewaySecret), 5*time.Minute)
	cfg := &config.Config{EncryptionKey: encryptionKey, LangflowAPIURL: flow.URL, LangflowPublicFlowID: "ff807-public"}
	router.POST(path, auth, newPersonalZaloChatbotHandler(cfg, func() time.Time { return now }))
	turn := personalZaloChatbotRequest{
		SchemaVersion: personalZaloInternbotProtocol, SupportsInternbot: true, RequestID: uuid.NewString(),
		TenantID: tenantID, ChannelID: channelID, AccountExternalID: accountID,
		ThreadType: personalZaloThreadGroup, ThreadID: groupID, SenderID: customerID,
		MessageID: "1000111000000000010", SentAt: now, Text: question,
		InternbotText: `[tag Zalo: "@Bbi Mia"] Cho mình hỏi nón ff807 có tặng kèm kính đen sẵn trong hộp đúng ko ạ`,
		SourceName:    "Nhóm kiểm thử S056", SenderName: "Khách thử",
		Mentions: []engine.InternalWorkMention{{UserID: miaID, DisplayName: "Bbi Mia"}},
	}
	workKey := internbotWorkKey(turn)
	_ = cache.Del(t.Context(), workKey).Err()
	t.Cleanup(func() { _ = cache.Del(context.Background(), workKey).Err() })
	post := func() *httptest.ResponseRecorder {
		t.Helper()
		turn.RequestID = uuid.NewString()
		return postSignedCatalogReplayTurn(t, router, path, turn, importSecret, gatewaySecret)
	}

	// A guest in the same CRM group must not enter the Internbot pipeline.
	if guest := post(); guest.Code != http.StatusNoContent {
		t.Fatalf("unlinked customer status=%d", guest.Code)
	}
	customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenantID, ZaloUserID: "oa-ff807-customer", Name: "Khách thử", Status: "approved", CustomerCode: "S056"}
	customerSender := customerID
	for _, row := range []any{
		&customer, &models.CRMGroupCustomer{GroupID: crmGroupID, ZaloCustomerID: customer.ID},
		&models.PersonalZaloIdentityLink{ID: pkg.NewUUID(), TenantID: tenantID, ChannelID: channelID, AccountExternalID: accountID, Kind: "customer", TargetID: customer.ID, SenderID: &customerSender, VerifiedAt: &verifiedAt, ExpiresAt: now.Add(24 * time.Hour)},
	} {
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	response := post()
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Cần nhân viên xử lý") || !strings.Contains(response.Body.String(), "FF807") {
		t.Fatalf("FF807 handover status=%d, contains_handover=%t, contains_model=%t", response.Code, strings.Contains(response.Body.String(), "Cần nhân viên xử lý"), strings.Contains(response.Body.String(), "FF807"))
	}
	var work []models.CustomerCase
	workQuery := database.Where("tenant_id = ? AND channel_id = ? AND subject_id = ? AND case_kind = ?", tenantID, channelID, groupID, "internal_work")
	if err := workQuery.Find(&work).Error; err != nil {
		t.Fatal(err)
	}
	if len(work) != 1 || work[0].AssigneeWhitelistID != miaWhitelistID || work[0].AssigneeZaloID != miaID || work[0].Detail != expectedAction {
		t.Fatalf("saved FF807 work = %+v", work)
	}

	response = post()
	if response.Code != http.StatusOK {
		t.Fatalf("FF807 retry status=%d", response.Code)
	}
	var count int64
	if err := workQuery.Model(&models.CustomerCase{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("FF807 retry saved %d works; want 1", count)
	}

	clarification := turn
	clarification.RequestID = uuid.NewString()
	clarification.MessageID = "1000111000000000011"
	clarification.Text = "Cho mình hỏi nón này có tặng kèm kính đen sẵn trong hộp không ạ @Bbi Mia"
	clarification.InternbotText = `[tag Zalo: "@Bbi Mia"] Cho mình hỏi nón này có tặng kèm kính đen sẵn trong hộp không ạ`
	clarificationKey := internbotWorkKey(clarification)
	_ = cache.Del(t.Context(), clarificationKey).Err()
	t.Cleanup(func() { _ = cache.Del(context.Background(), clarificationKey).Err() })
	response = postSignedCatalogReplayTurn(t, router, path, clarification, importSecret, gatewaySecret)
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, "xin mã mẫu nón") || strings.Contains(body, "Cần nhân viên xử lý") || strings.Contains(body, "Việc #") {
		t.Fatalf("clarification status=%d, contains_question=%t, contains_work=%t", response.Code, strings.Contains(body, "xin mã mẫu nón"), strings.Contains(body, "Cần nhân viên xử lý") || strings.Contains(body, "Việc #"))
	}
	if err := workQuery.Model(&models.CustomerCase{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("clarification changed work count to %d; want 1", count)
	}
}
