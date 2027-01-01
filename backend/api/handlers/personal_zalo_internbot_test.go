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
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/conversationturn"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestPersonalZaloInternbotSignedDelivery(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	const importSecret = "test-internbot-personal-zalo-channel-secret"
	const gatewaySecret = "test-internbot-deployment-gateway-signing-secret"
	const base = "/api/internal/chatbot/personal-zalo"
	const usageModel = "internbot-signed-delivery-fixture"
	const stockThread = "56000"
	const stockQuestion = "túi duffal, holldall có sẵn ko ạ"
	const stockPhoto = "LS2 Duffle 50L và LS2 Holdall 40L"
	const stockERPToken = "fixture-internbot-public-erp"
	const photoQuestion = "bên mình còn cái nón bảo hiểm nhỏ cho mèo nào như dzị ko?"
	const photoCustomerReply = "Dạ, em sẽ nhờ nhân viên kiểm tra mẫu đó giúp chị ạ."
	const photoStaffAction = "Kiểm tra BBI có **nón nhỏ** dành cho mèo giống ảnh và còn hàng không."
	t.Setenv("JWT_SECRET", gatewaySecret)
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "fixture")
	credentials, err := pkg.Encrypt([]byte(`{"import_secret":"`+importSecret+`"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	mode := personalZaloInternbotConfig{
		Mode: "internbot", Enabled: true, SupervisorGroupID: "777", SupervisorAccountID: "123",
		Version: uuid.NewString(), ActivatedAt: now.Add(-time.Second),
	}
	channel := models.Channel{
		ID: "channel", TenantID: "tenant", ExternalID: "123", ChannelType: "personal_zalo_import",
		IsActive: true, CredentialsEncrypted: credentials,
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
	originalDB := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = originalDB; _ = pool.Close() })
	usageLogged := make(chan struct{}, 1)
	if err := database.Callback().Create().After("gorm:create").Register("test:internbot-usage", func(q *gorm.DB) {
		if row, ok := q.Statement.Dest.(*models.AIUsageLog); ok && row.Model == usageModel {
			usageLogged <- struct{}{}
		}
	}); err != nil {
		t.Fatal(err)
	}
	redisAddr := os.Getenv("TEST_REDIS_ADDR")
	if redisAddr != "" {
		client := redis.NewClient(&redis.Options{Addr: redisAddr})
		originalRedis := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() { db.RedisClient = originalRedis; _ = client.Close() })
	}

	roster := `[{"id":"777","name":"Giám thị"}]`
	staff := false
	const staffDirectReply = "Dạ, mẫu mũ đang còn hàng ở kho chính ạ."
	var classifierCalls, orderClassifierCalls atomic.Int32
	const staffWait = "Để chị liên hệ bên giao hàng rồi báo em sau nhé"
	const staffQuestion = "Em xác nhận gửi về địa chỉ cũ giúp chị nhé"
	const acknowledgmentText = "Đúng rồi ạ"
	const shopQuestion = "C định gửi bên DVVC nào vậy ạ?"
	const shopWait = "Xem phí trước để kho xin duyệt xong rồi mình hẵng bấm đặt nha."
	const warehouseQuestion = "Mình check giúp em xem kho bên nào nếu ship không qua thì bên em chủ động chở sang ạ"
	const shopStaffID = "90009"
	const warehouseWorkEvidence = "Ff805 3 mũ, E31 đen bóng S-M"
	const packingEvidence = "nhờ kho soạn giúp c 1 áo XL"
	const packingAction = "Phối hợp kho soạn 1 áo Apollo XL, 1 áo Apollo XXL và 1 quần Apollo XXL. Báo khách khi hàng sẵn sàng để book ship về CL."
	const packingUpdate = packingAction + " Khách nhắc cần ưu tiên soạn sớm."
	const packingReply = "Dạ chị, em ghi nhận mình cần soạn gấp áo và quần Apollo đã nhờ. Em xin kiểm tra với kho và báo lại chị để chị đặt ship về CL ạ."
	var workModelCalls atomic.Int32
	var changedDuringAI, changeOnNextCall atomic.Bool
	var defectClassifierCalls atomic.Int32
	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var requestBody struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil || len(requestBody.Messages) != 2 {
			t.Error("invalid classifier request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		system, input := requestBody.Messages[0].Content, requestBody.Messages[1].Content
		writeModel := func(content string) { _, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, content) }
		if strings.Contains(system, "Chỉ trả về đúng một nhãn PRODUCT_DEFECT hoặc OTHER") {
			defectClassifierCalls.Add(1)
			if strings.Contains(input, "đổi quyền lúc phân loại") {
				changedDuringAI.Store(true)
				writeModel("PRODUCT_DEFECT")
				return
			}
			writeModel("OTHER")
			return
		}
		if strings.Contains(system, "Chỉ trả đúng một từ WAIT hoặc READY") {
			if strings.Contains(input, stockQuestion) && !strings.Contains(input, stockPhoto) {
				writeModel("WAIT")
			} else {
				writeModel("READY")
			}
			return
		}
		if strings.Contains(system, "Chỉ xuất ba dòng trên") {
			reply := "Phản hồi dự phòng cho kiểm thử định dạng cũ."
			if strings.Contains(input, stockQuestion) {
				if !strings.Contains(input, stockPhoto) || !strings.Contains(system, "công cụ không cho phép tra") {
					t.Error("blocked lookup handoff lost the image evidence or trusted denial")
				}
				reply = engine.HumanReviewMarker + "\nPhản hồi khách: Anh/chị gửi lại tên mẫu giúp em.\nViệc cần làm: Kiểm tra tồn " + stockPhoto + "."
			}
			if strings.Contains(input, packingEvidence) {
				reply = engine.HumanReviewMarker + "\nPhản hồi khách: Dạ chị, em ghi nhận yêu cầu soạn hàng.\nViệc cần làm: " + packingAction
			}
			if strings.Contains(input, "Spx ý em") {
				if !strings.Contains(input, "Nhân viên Mia: "+shopWait) || !strings.Contains(input, "Nhân viên Mia: "+shopQuestion) || !strings.Contains(input, "64,55,51") {
					t.Errorf("S062 handoff did not see the packaging and staff's later reply: %q", input)
				}
				reply = engine.HumanReviewMarker + "\nPhản hồi khách: Dạ, em ghi nhận kiện 64 × 55 × 51 và danh sách hàng lỗi. Em nhờ kho xác nhận cách gửi phù hợp ạ.\nViệc cần làm: Kiểm tra cách gửi và chờ kho duyệt trước khi đặt."
			}
			writeModel(reply)
			return
		}
		if strings.Contains(system, "Xác định lượt khách đang xử lý có thực sự nối tiếp") {
			workModelCalls.Add(1)
			_, candidates, _ := strings.Cut(input, "\n- ")
			ref, _, _ := strings.Cut(candidates, " ")
			_, current, _ := strings.Cut(input, "Lượt khách đang xử lý:\n")
			decision := internbotWorkDecision{}
			if strings.Contains(current, "Gấp lắm") || strings.Contains(current, "Soạn sớm giúp c với") {
				if !strings.Contains(candidates, packingAction) || !strings.Contains(input, "người nhắn lượt này đã tham gia việc") {
					t.Errorf("work matcher did not see the recorded action and participant: %q", input)
				}
				if _, focus, ok := strings.Cut(input, "Đầu việc gắn với tin trước ngay của người nhắn này (đã được hệ thống đối chiếu): "); ok {
					ref, _, _ = strings.Cut(focus, "\n")
				}
				decision = internbotWorkDecision{Ref: ref, Evidence: packingAction, ContextOnly: true, CurrentEvidence: "Gấp lắm",
					Brief: packingUpdate, CustomerReply: packingReply}
				if strings.Contains(current, "Soạn sớm giúp c với") {
					decision.CurrentEvidence = "Soạn sớm giúp c với"
					decision.Brief, decision.CustomerReply = "", ""
				}
			} else if strings.Contains(input, warehouseQuestion) {
				decision = internbotWorkDecision{Ref: ref, Evidence: warehouseWorkEvidence, CurrentEvidence: warehouseQuestion,
					Brief: "Kiện 64 × 55 × 51, hàng chưa qua sử dụng. Bổ sung găng Snow Man 2XL bị lỗi. Nhờ kho/bảo hành xác nhận cách gửi và kho nhận trực tiếp nếu hãng vận chuyển không nhận."}
			} else if strings.Contains(input, shopQuestion) && strings.Contains(input, "Spx ý em") {
				decision = internbotWorkDecision{Ref: ref, Evidence: "chờ kho duyệt trước khi đặt", CurrentEvidence: "Spx ý em"}
				if strings.Contains(candidates, "kho nhận trực tiếp") {
					decision.Evidence = "kho nhận trực tiếp"
				}
			}
			data, _ := json.Marshal(decision)
			writeModel(string(data))
			return
		}
		if strings.Contains(system, "Phân loại lượt chat hiện tại cho danh sách Việc nội bộ CQA") {
			writeModel(`{"action":"ignore"}`)
			return
		}
		if strings.Contains(system, "Đặt tên ngắn gọn cho một đầu việc nội bộ CQA") {
			writeModel("Kiểm tra tồn các mẫu khách hỏi")
			return
		}
		if system == zaloHandoverOrderPrompt {
			orderClassifierCalls.Add(1)
			// The stock and warehouse requests in this fixture do not refer
			// to existing ERP orders.
			writeModel(`{"existing_order":false}`)
			return
		}
		if strings.Contains(system, "Chatbot doanh nghiệp BBI") {
			// The OA's 1:1 small-talk check: these 1:1 turns are business.
			writeModel(`{"label":"IN_SCOPE"}`)
			return
		}
		classifierCalls.Add(1)
		if !strings.Contains(system, "Xác định tin mới đang đáp lại ai") {
			t.Error("the classifier prompt did not include the contextual decision rule")
		}
		if !strings.HasPrefix(input, "Chế độ Zalo cá nhân: Internbot\n") {
			t.Errorf("invalid classifier mode: %q", input)
		}
		label := "IN_SCOPE"
		if strings.Contains(input, acknowledgmentText) && !strings.Contains(input, "Nhân viên Mia: "+staffQuestion) {
			label = "CASUAL"
		}
		if strings.Contains(input, staffWait) && !strings.Contains(input, "Nhân viên Mia: "+staffWait) {
			t.Errorf("classifier did not see the preceding staff line: %q", input)
		}
		if strings.Contains(input, "Dạ em hiểu ý chị rồi") {
			label = "UNRECOGNIZED"
		}
		if strings.Contains(input, packingEvidence) {
			label = "HANDOVER"
		}
		if strings.Contains(input, "Nhóm thử") || strings.Contains(input, "Spx ý em") || strings.Contains(input, warehouseQuestion) {
			label = "CASUAL"
			if strings.Contains(input, "Toàn bộ lượt khách theo thứ tự:") && strings.Contains(input, "Ff805 3 mũ") && !strings.Contains(input, warehouseQuestion) {
				label = "HANDOVER"
			}
		}
		writeModel(fmt.Sprintf(`{"label":%q}`, label))
	}))
	t.Cleanup(classifier.Close)
	var supervisorServesCustomer bool
	var replayGroup, allowDefect bool
	if err := database.Callback().Query().After("gorm:query").Register("test:internbot", func(q *gorm.DB) {
		if agentstest.Serve(q, channel.TenantID, "Hướng dẫn tiếng Việt của tenant") {
			return
		}
		table := q.Statement.Table
		if q.Statement.Schema != nil {
			table = q.Statement.Schema.Table
		}
		switch row := q.Statement.Dest.(type) {
		case *models.Channel:
			if !slices.Contains(q.Statement.Vars, any(channel.ID)) || !slices.Contains(q.Statement.Vars, any(channel.TenantID)) {
				q.AddError(gorm.ErrRecordNotFound)
				return
			}
			if strings.Contains(q.Statement.SQL.String(), "personal_zalo_auto_reply_enabled = ?") && !channel.PersonalZaloAutoReplyEnabled {
				q.AddError(gorm.ErrRecordNotFound)
				return
			}
			*row = channel
			config := mode
			if changedDuringAI.Load() {
				config.Version = "changed-during-ai"
			}
			data, err := json.Marshal(config)
			if err != nil {
				q.AddError(err)
			}
			row.Metadata = string(data)
			if allowDefect {
				row.Metadata = strings.Replace(row.Metadata, "{", `{"complaint_cases":true,`, 1)
			}
		case *models.PersonalZaloInternbotRoster:
			if !slices.Contains(q.Statement.Vars, any(channel.ID)) || !slices.Contains(q.Statement.Vars, any(channel.ExternalID)) {
				t.Error("supervisor membership query must be scoped to the channel and account")
			}
			*row = models.PersonalZaloInternbotRoster{ChannelID: channel.ID, AccountExternalID: channel.ExternalID, CapturedAt: now, Groups: roster}
		case *[]models.CRMGroup:
			switch {
			case slices.Contains(q.Statement.Vars, any("62022")):
				*row = []models.CRMGroup{{ID: "replay-group", CustomerCode: "S062"}}
			case slices.Contains(q.Statement.Vars, any(stockThread)):
				*row = []models.CRMGroup{{ID: "stock-fixture-group", CustomerCode: "S056"}}
			case slices.Contains(q.Statement.Vars, any("789")):
				*row = []models.CRMGroup{{ID: "fixture-group", CustomerCode: "S001"}}
			}
		case *models.CRMGroup:
			if slices.Contains(q.Statement.Vars, any("replay-group")) {
				*row = models.CRMGroup{ID: "replay-group", CustomerCode: "S062"}
			} else if slices.Contains(q.Statement.Vars, any("fixture-group")) {
				*row = models.CRMGroup{ID: "fixture-group", CustomerCode: "S001"}
			} else {
				*row = models.CRMGroup{ID: "stock-fixture-group", CustomerCode: "S056"}
			}
		case *[]models.ERPEndpoint:
			*row = []models.ERPEndpoint{{Resource: "orders", IsEnabled: true, ScopeType: "own"}}
		case *models.AppSetting:
			if slices.Contains(q.Statement.Vars, any("ai_agent_erp_token_public")) {
				*row = models.AppSetting{ValuePlain: stockERPToken}
			}
		case *[]models.AppSetting:
			*row = []models.AppSetting{
				{SettingKey: agentswitch.SettingKey, ValuePlain: "true"},
				{SettingKey: "ai_engine_langflow_public_flow_id", ValuePlain: "tenant-public"},
				{SettingKey: "ai_engine_langflow_flow_id", ValuePlain: "internal-flow"},
				{SettingKey: "ai_engine_langflow_token", ValuePlain: "tenant-flow-key"},
				{SettingKey: "ai_provider", ValuePlain: "openrouter"},
				{SettingKey: "ai_base_url", ValuePlain: classifier.URL},
				{SettingKey: "ai_api_key_openrouter", ValuePlain: "fixture"},
				{SettingKey: "erp_integration_active", ValuePlain: "true"},
				{SettingKey: "ai_agent_erp_token_public", ValuePlain: stockERPToken},
			}
		case *[]models.ZaloWhitelist:
			if slices.Contains(q.Statement.Vars, any("staff")) {
				*row = []models.ZaloWhitelist{{ID: "staff", Status: "active"}}
			}
		case *[]models.PersonalZaloIdentityLink:
			var target, sender string
			switch {
			case slices.Contains(q.Statement.Vars, any("345")):
				target, sender = "replay-a", "345"
			case slices.Contains(q.Statement.Vars, any("456")) && replayGroup:
				target, sender = "replay-b", "456"
			case slices.Contains(q.Statement.Vars, any("458")):
				target, sender = "fixture-customer", "458"
			case slices.Contains(q.Statement.Vars, any("56001")):
				target, sender = "stock-customer", "56001"
			}
			if target != "" {
				*row = []models.PersonalZaloIdentityLink{{Kind: personalZaloCustomerIdentity, TargetID: target, SenderID: &sender, VerifiedAt: &now}}
			}
		case *models.ZaloCustomer:
			if slices.Contains(q.Statement.Vars, any("stock-customer")) {
				*row = models.ZaloCustomer{ID: "stock-customer", TenantID: channel.TenantID, Status: "approved", CustomerCode: "S056"}
			} else if slices.Contains(q.Statement.Vars, any("fixture-customer")) {
				*row = models.ZaloCustomer{ID: "fixture-customer", TenantID: channel.TenantID, Status: "approved", CustomerCode: "S001"}
			}
		case *[]string:
			switch {
			case table == "peer" && (staff || slices.Contains(q.Statement.Vars, any(shopStaffID))):
				// The shared staff definition (engine.ZaloStaffID) reads db.ZaloStaffPeers.
				*row = []string{"staff"}
			case table == "zalo_customers" && slices.Contains(q.Statement.Vars, any("replay-a")):
				*row = []string{"replay-a"}
			case table == "zalo_customers" && slices.Contains(q.Statement.Vars, any("replay-b")):
				*row = []string{"replay-b"}
			case table == "zalo_customer_codes" && (slices.Contains(q.Statement.Vars, any("replay-a")) || slices.Contains(q.Statement.Vars, any("replay-b"))):
				*row = []string{"S062"}
			case table == "crm_group_customer_codes" && slices.Contains(q.Statement.Vars, any("replay-group")):
				*row = []string{"S062"}
			case table == "zalo_customers" && slices.Contains(q.Statement.Vars, any("stock-customer")):
				*row = []string{"stock-customer"}
			case table == "zalo_customers" && slices.Contains(q.Statement.Vars, any("fixture-customer")):
				*row = []string{"fixture-customer"}
			case table == "crm_group_customer_codes" && slices.Contains(q.Statement.Vars, any("stock-fixture-group")):
				*row = []string{"S056"}
			case table == "crm_group_customer_codes" && slices.Contains(q.Statement.Vars, any("fixture-group")):
				*row = []string{"S001"}
			case table == "zalo_customer_codes" && slices.Contains(q.Statement.Vars, any("stock-customer")):
				*row = []string{"S056"}
			case table == "zalo_customer_codes" && slices.Contains(q.Statement.Vars, any("fixture-customer")):
				*row = []string{"S001"}
			}
		case *int64:
			switch {
			case table == "crm_group_customers" && slices.Contains(q.Statement.Vars, any("replay-group")) && (slices.Contains(q.Statement.Vars, any("replay-a")) || slices.Contains(q.Statement.Vars, any("replay-b"))):
				*row, q.RowsAffected = 1, 1
			case slices.Contains(q.Statement.Vars, any("stock-fixture-group")) &&
				(slices.Contains(q.Statement.Vars, any("stock-customer")) || slices.Contains(q.Statement.Vars, any("56001"))):
				*row = 1
				q.RowsAffected = 1
			case slices.Contains(q.Statement.Vars, any("fixture-group")) &&
				(slices.Contains(q.Statement.Vars, any("fixture-customer")) || slices.Contains(q.Statement.Vars, any("458"))):
				*row = 1
				q.RowsAffected = 1
			case supervisorServesCustomer && slices.Contains(q.Statement.Vars, any(mode.SupervisorGroupID)):
				*row = 1
				q.RowsAffected = 1
			}
		case *models.OrderAction:
			t.Error("Internbot must not look up a confirmable order action")
		case *models.PersonalZaloThreadApproval:
			t.Error("Internbot must use its own enabled-mode guard instead of Chatbot thread approval")
		case *models.CRMGroupZaloMember:
			switch {
			case slices.Contains(q.Statement.Vars, any(stockThread)):
				*row = models.CRMGroupZaloMember{GroupID: "stock-fixture-group", ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ZaloGroupID: stockThread, SenderID: "56001"}
			default:
				*row = models.CRMGroupZaloMember{GroupID: "fixture-group", ChannelID: channel.ID, AccountExternalID: channel.ExternalID, ZaloGroupID: "789", SenderID: "458"}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}

	var flowCalls atomic.Int32
	var flowInput atomic.Value
	var flowPrompt atomic.Value
	mcp := ERPMCPHandler()
	flow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = fmt.Fprint(w, `{"data":{"nodes":[{"id":"Agent-fixture","data":{"node":{"template":{"system_prompt":{}}}}}]}}`)
			return
		}
		flowCalls.Add(1)
		if changeOnNextCall.Swap(false) {
			changedDuringAI.Store(true)
		}
		if (r.URL.Path != "/api/v1/run/tenant-public" && r.URL.Path != "/api/v1/run/internal-flow") || r.Header.Get("X-API-Key") != "tenant-flow-key" {
			t.Error("Internbot did not resolve the existing tenant Langflow configuration")
		}
		var requestBody struct {
			Input  string         `json:"input_value"`
			Tweaks map[string]any `json:"tweaks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Error(err)
		}
		flowInput.Store(requestBody.Input)
		agent, _ := requestBody.Tweaks["Agent-fixture"].(map[string]any)
		prompt, _ := agent["system_prompt"].(string)
		flowPrompt.Store(prompt)
		if r.URL.Path == "/api/v1/run/internal-flow" {
			// A linked staff member's 1:1 turn: the internal flow with the
			// Internbot rules for a colleague, not those of a customer's draft.
			if !staff || !strings.Contains(prompt+requestBody.Input, "Ở lượt này người nhắn là nhân viên của BBI") ||
				strings.Contains(prompt+requestBody.Input, "Nếu xác định được đầu việc, thêm một dòng ngắn") ||
				strings.Contains(prompt+requestBody.Input, "123456") {
				t.Error("staff 1:1 turn did not run the Internbot draft on the internal flow")
			}
			_, _ = fmt.Fprintf(w, `{"provider":"openai","model":%q,"input_tokens":1,"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, usageModel, "Dạ, mẫu mũ **đang còn hàng** ở kho chính ạ.") // Zalo draws no Markdown
			return
		}
		if !strings.Contains(prompt, "Hướng dẫn tiếng Việt của tenant") ||
			!strings.Contains(prompt, "Nếu xác định được đầu việc, thêm một dòng ngắn") {
			t.Error("draft prompt omitted tenant instructions or the handover rule")
		}
		token := r.Header.Get("X-LANGFLOW-GLOBAL-VAR-CQA_ERP_AGENT_TOKEN")
		permission := r.Header.Get("X-LANGFLOW-GLOBAL-VAR-ERP_PERMISSION_TOKEN")
		if requestBody.Input != stockQuestion {
			grant, err := engine.VerifyPermissionToken(permission, key)
			if err == nil && len(grant.Groups) == 0 && grant.CustomerCode == "" {
				if resolveKnowledgePreviewAgent(key, channel.TenantID, token) != "public" || !strings.Contains(prompt, "Khách trong phiên này chưa xác thực") ||
					!slices.Equal(grant.AgentTools, []string{"search_knowledge"}) {
					t.Errorf("unverified direct customer did not get a knowledge-only credential: %+v", grant)
				}
			} else if err != nil || !((grant.ZaloGroupID == "789" && grant.CustomerCode == "S001") || (grant.ZaloGroupID == "62022" && grant.CustomerCode == "S062")) {
				t.Errorf("verified group turn did not get its scoped CRM grant: %+v / %v", grant, err)
			}
		}
		reply := "Đây là phản hồi thử."
		switch requestBody.Input {
		case "Khách gửi ảnh đính kèm.":
			if strings.Contains(prompt, photoQuestion) {
				if !strings.Contains(prompt, "KHI KHÁCH HỎI SẢN PHẨM QUA ẢNH") ||
					!strings.Contains(prompt, "nguồn BBI không xác minh được mẫu phù hợp, bắt buộc chuyển nhân viên") {
					t.Error("the S084 draft prompt lost catalog grounding or its handover rule")
				}
				reply = engine.HumanReviewMarker + "\nPhản hồi khách: " + photoCustomerReply + "\nViệc cần làm: " + photoStaffAction
			}
		case stockQuestion:
			if !strings.Contains(prompt, stockPhoto) {
				t.Error("the single collected stock turn did not receive the photo evidence")
			}
			call := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+channel.TenantID, strings.NewReader(
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_products","arguments":{"search":"LS2 Duffle 50L"}}}`))
			call.Header.Set("Content-Type", "application/json")
			call.Header.Set("X-Agent-Token", token)
			call.Header.Set("X-Permission-Token", permission)
			response := httptest.NewRecorder()
			mcp.ServeHTTP(response, call)
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "forbidden_scope") {
				t.Errorf("expected a real ERP scope refusal, got %d %s", response.Code, response.Body)
			}
			reply = "Quyền tra cứu bị từ chối. Anh/chị gửi mã sản phẩm giúp em ạ."
		case "@Bbi Hậu chị ơi cho em xin mã vận đơn với ạ":
			reply = "**" + engine.HumanReviewMarker + "**\nKiểm tra và gửi mã vận đơn cho khách."
		case "Chị kiểm tra đơn giúp em, cho em xin mã vận đơn với ạ":
			reply = engine.GuestVerificationMarker
		case "Nhờ BBI xác nhận đã nhận tiền cọc đơn DH02 ạ":
			reply = engine.HumanReviewMarker + "\nĐối soát tiền cọc của đơn DH02 trước khi xác nhận. OTP: 123456\nDòng ngoài định dạng."
		case "Em đổi ngày giao đơn DH03 sang ngày mai được không?":
			reply = engine.HumanReviewMarker + "\nKiểm tra lịch giao và xác nhận ngày mới với khách."
		case "Kho nhận hàng trả lại chưa ạ?":
			reply = "Cần hỗ trợ\n" + engine.HumanReviewMarker + "\nDòng ngoài định dạng."
		case "Cho em xin mã vận đơn của đơn DH01 ạ":
			reply = "Dạ, mã vận đơn của đơn DH01 là **GHN123456** ạ."
		case "Mẫu này có đổi được không ạ?":
			reply = "Dạ, anh/chị đang hỏi đổi mẫu nào ạ?"
		case "Dạ em hiểu ý chị rồi":
			if !strings.Contains(prompt, engine.ZaloQuietReply) || !strings.Contains(prompt, "Nhân viên Mia: "+staffWait) {
				t.Error("the draft model did not receive the fallback decision rule and context")
			}
			reply = engine.ZaloQuietReply
		case acknowledgmentText:
			switch {
			case strings.Contains(prompt, "Nhân viên Mia: "+staffQuestion):
				reply = "Dạ, em ghi nhận anh/chị xác nhận dùng địa chỉ giao cũ ạ."
			case !strings.Contains(prompt, engine.ZaloQuietReply):
				t.Error("the draft model needs the no-reply rule even when classification permits a reply")
			default:
				reply = engine.ZaloQuietReply
			}
		}
		_, _ = fmt.Fprintf(w, `{"provider":"openai","model":%q,"input_tokens":1,"outputs":[{"outputs":[{"results":{"message":{"text":%q}}}]}]}`, usageModel, reply)
	}))
	t.Cleanup(flow.Close)
	t.Cleanup(func() {
		// Langflow logs usage asynchronously. Keep the fixture DB installed until
		// each successful mock run has reached its usage insert.
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for range flowCalls.Load() {
			select {
			case <-usageLogged:
			case <-deadline.C:
				t.Error("timed out waiting for Langflow usage logs")
				return
			}
		}
	})
	router := gin.New()
	auth := middleware.InternalHMACAuth(middleware.PersonalZaloChatbotSecretResolver(key, gatewaySecret), 5*time.Minute)
	cfg := &config.Config{EncryptionKey: key, LangflowAPIURL: flow.URL, LangflowFlowID: "internal-flow"}
	router.POST(base, auth, NewPersonalZaloChatbotHandler(cfg))
	router.POST(base+"/internbot/delivery", auth, NewPersonalZaloInternbotDeliveryHandler(cfg))

	post := func(path string, req personalZaloChatbotRequest, target string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req.RequestID = uuid.NewString()
		body, err := json.Marshal(struct {
			personalZaloChatbotRequest
			Target string `json:"supervisor_group_id,omitempty"`
		}{req, target})
		if err != nil {
			t.Fatal(err)
		}
		ts := fmt.Sprint(time.Now().Unix())
		sign := func(secret string) string {
			mac := hmac.New(sha256.New, []byte(secret))
			fmt.Fprintf(mac, "%s.%s.", ts, req.RequestID)
			mac.Write(body)
			return hex.EncodeToString(mac.Sum(nil))
		}
		request := httptest.NewRequest(http.MethodPost, base+path, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CQA-Request-Id", req.RequestID)
		request.Header.Set("X-CQA-Timestamp", ts)
		request.Header.Set("X-CQA-Signature", sign(importSecret))
		request.Header.Set("X-CQA-Chatbot-Signature", sign(gatewaySecret))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != want {
			t.Fatalf("%s: status = %d, want %d: %s", path, response.Code, want, response.Body)
		}
		return response
	}
	decode := func(response *httptest.ResponseRecorder) personalZaloInternbotDelivery {
		t.Helper()
		var body struct {
			Internbot personalZaloInternbotDelivery `json:"internbot_delivery"`
			Reply     string                        `json:"reply"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Reply != "" ||
			body.Internbot.GroupID != mode.SupervisorGroupID || body.Internbot.Token == "" {
			t.Fatalf("response must use supervisor-only protocol: %s", response.Body)
		}
		return body.Internbot
	}
	checkDelivery := func(req personalZaloChatbotRequest, delivery personalZaloInternbotDelivery, target, digest string, want int) {
		t.Helper()
		req.DeliveryToken, req.DeliveryPart, req.DeliveryDigest = delivery.Token, "text", digest
		post("/internbot/delivery", req, target, want)
	}

	direct := personalZaloChatbotRequest{
		SchemaVersion: personalZaloDirectProtocol, SupportsInternbot: true,
		TenantID: channel.TenantID, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
		ThreadType: "user", ThreadID: "456", SenderID: "456", MessageID: "direct-1",
		SentAt: now, Text: "Giới thiệu mẫu mũ. OTP: 123456", SenderName: "Khách thử",
	}
	if redisAddr != "" {
		key := internbotWorkKey(direct)
		if err := db.RedisClient.Del(t.Context(), key).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.RedisClient.Del(context.Background(), key).Err() })
	}
	draft := decode(post("", direct, "", http.StatusOK))
	if !strings.Contains(draft.Text, "Đây là phản hồi thử.") || !strings.Contains(draft.Text, "Khách thử") || strings.Contains(draft.Text, "123456") {
		t.Fatalf("wrong draft or unredacted source text: %q", draft.Text)
	}
	digest := personalZaloIdentityDigest(draft.Text)
	checkDelivery(direct, draft, "777", digest, http.StatusOK)
	checkDelivery(direct, draft, "778", digest, http.StatusNoContent)
	checkDelivery(direct, draft, "777", personalZaloIdentityDigest("changed text"), http.StatusNoContent)
	differentSource := direct
	differentSource.ThreadID, differentSource.SenderID = "457", "457"
	checkDelivery(differentSource, draft, "777", digest, http.StatusNoContent)

	group := direct
	group.SchemaVersion, group.ThreadType, group.ThreadID, group.SenderID, group.MessageID = "personal-zalo-chatbot-v2", "group", "789", "458", "group-1"
	group.Text, group.SourceName = "Nhờ gặp nhân viên", "Nhóm có OA"
	for _, origin := range []personalZaloChatbotRequest{direct, group} {
		origin.MessageID += "-old-order-confirmation"
		origin.Text = "XÁC NHẬN CQA-12345678ABCD"
		post("", origin, "", http.StatusNoContent)
	}
	groupDraft := decode(post("", group, "", http.StatusOK))
	if !strings.Contains(groupDraft.Text, "Nhóm có OA") || !strings.Contains(groupDraft.Text, "Cần nhân viên xử lý") {
		t.Fatalf("group handover simulation missing from supervisor: %q", groupDraft.Text)
	}
	checkDelivery(group, groupDraft, "777", personalZaloIdentityDigest(groupDraft.Text), http.StatusOK)
	for _, tc := range []struct {
		question string
		action   string
	}{
		{"@Bbi Hậu chị ơi cho em xin mã vận đơn với ạ", "Kiểm tra và gửi mã vận đơn cho khách."},
		{"Chị kiểm tra đơn giúp em, cho em xin mã vận đơn với ạ", ""},
		{"Nhờ BBI xác nhận đã nhận tiền cọc đơn DH02 ạ", "Đối soát tiền cọc của đơn DH02 trước khi xác nhận."},
		{"Em đổi ngày giao đơn DH03 sang ngày mai được không?", "Kiểm tra lịch giao và xác nhận ngày mới với khách."},
		{"Kho nhận hàng trả lại chưa ạ?", ""},
	} {
		request := direct
		request.Text, request.MessageID = tc.question, uuid.NewString()
		draft := decode(post("", request, "", http.StatusOK))
		if !strings.Contains(draft.Text, "Tin nhắn: "+tc.question) ||
			!strings.Contains(draft.Text, "Cần nhân viên xử lý") ||
			!strings.Contains(draft.Text, "Phản hồi đề xuất:\nDạ, em xin phép nhờ nhân viên phụ trách tiếp tục hỗ trợ anh/chị ạ.") ||
			strings.Contains(draft.Text, engine.HumanReviewMarker) ||
			strings.Contains(draft.Text, "123456") || strings.Contains(draft.Text, "Dòng ngoài định dạng.") {
			t.Fatalf("invalid handover draft: %q", draft.Text)
		}
		_, action, _ := strings.Cut(draft.Text, "Việc cần làm: ")
		if tc.action == "" {
			if strings.Contains(action, " | ") {
				t.Fatalf("bare handover should not invent a staff action: %q", draft.Text)
			}
		} else if !strings.Contains(action, tc.action) {
			t.Fatalf("missing staff action %q in %q", tc.action, draft.Text)
		}
		checkDelivery(request, draft, "777", personalZaloIdentityDigest(draft.Text), http.StatusOK)
	}
	confirmed := direct
	confirmed.Text, confirmed.MessageID = "Cho em xin mã vận đơn của đơn DH01 ạ", "tracking-confirmed"
	confirmed.RecentMessages = []personalZaloRecentMessage{{
		MessageID: "staff-tracking", FromAccount: true, SentAt: now.Add(-time.Minute),
		Text: "Mã vận đơn của đơn DH01 là GHN123456",
	}}
	confirmedDraft := decode(post("", confirmed, "", http.StatusOK))
	if !strings.Contains(confirmedDraft.Text, "Phản hồi đề xuất:\nDạ, mã vận đơn của đơn DH01 là GHN123456 ạ.") ||
		strings.Contains(confirmedDraft.Text, "Cần nhân viên xử lý") || strings.Contains(confirmedDraft.Text, "Việc cần làm") {
		t.Fatalf("confirmed tracking draft should be a customer reply: %q", confirmedDraft.Text)
	}
	if prompt, _ := flowPrompt.Load().(string); !strings.Contains(prompt, "Nhân viên: "+confirmed.RecentMessages[0].Text) {
		t.Fatal("Langflow did not receive the employee's tracking confirmation")
	}
	clarification := direct
	clarification.Text, clarification.MessageID = "Mẫu này có đổi được không ạ?", "needs-detail"
	clarificationDraft := decode(post("", clarification, "", http.StatusOK))
	if !strings.Contains(clarificationDraft.Text, "Phản hồi đề xuất:\nDạ, anh/chị đang hỏi đổi mẫu nào ạ?") ||
		strings.Contains(clarificationDraft.Text, "Cần nhân viên xử lý") || strings.Contains(clarificationDraft.Text, "Việc cần làm") {
		t.Fatalf("answerable request with missing details should ask one clarifying question: %q", clarificationDraft.Text)
	}
	acknowledgment := group
	acknowledgment.Text, acknowledgment.MessageID = acknowledgmentText, "group-ack"
	classified, generated := classifierCalls.Load(), flowCalls.Load()
	post("", acknowledgment, "", http.StatusNoContent)
	acknowledgment.RecentMessages = []personalZaloRecentMessage{{
		MessageID: "staff-wait", SenderID: "123", SenderName: "Mia", FromAccount: true,
		SentAt: now.Add(-2 * time.Minute), Text: staffWait,
	}}
	post("", acknowledgment, "", http.StatusNoContent)
	if classifierCalls.Load() != classified+2 || flowCalls.Load() != generated {
		t.Fatal("the model must classify both acknowledgments without running draft generation")
	}
	wantFlowCalls := int32(9)
	if redisAddr != "" {
		confirmation := acknowledgment
		confirmation.MessageID = "group-confirmation"
		confirmation.RecentMessages = []personalZaloRecentMessage{{
			MessageID: "staff-question", SenderID: "123", SenderName: "Mia", FromAccount: true,
			SentAt: now.Add(-time.Minute), Text: staffQuestion,
		}}
		draft := decode(post("", confirmation, "", http.StatusOK))
		if !strings.Contains(draft.Text, "xác nhận dùng địa chỉ giao cũ") || flowInput.Load() != confirmation.Text {
			t.Fatalf("an acknowledgment answering a request for confirmation should reach Langflow: %q", draft.Text)
		}
		fallback := acknowledgment
		fallback.MessageID, fallback.Text = "group-fallback", "Dạ em hiểu ý chị rồi"
		post("", fallback, "", http.StatusNoContent)

		called := acknowledgment
		called.MessageID, called.BotMentioned = "group-bot-mentioned", true
		classified := classifierCalls.Load()
		post("", called, "", http.StatusNoContent)
		if classifierCalls.Load() != classified {
			t.Fatal("a native bot mention must bypass group classification")
		}

		groupQuestion := group
		groupQuestion.SchemaVersion = personalZaloInternbotProtocol
		groupQuestion.InternbotText = `[tag Zalo: "@Bbi Hậu"] hàng kí gửi gì e nhỉ`
		groupQuestion.Text, groupQuestion.MessageID = "@Bbi Hậu hàng kí gửi gì e nhỉ", "group-2"
		draft = decode(post("", groupQuestion, "", http.StatusOK))
		if input := flowInput.Load(); input != groupQuestion.InternbotText {
			t.Fatalf("Langflow got %q, want the question with its annotated Zalo tag", input)
		}
		if prompt, _ := flowPrompt.Load().(string); !strings.Contains(prompt, personalZaloInternbotTagGuide) {
			t.Fatal("Langflow did not receive instructions for interpreting Zalo tags")
		}
		if !strings.Contains(draft.Text, groupQuestion.Text) {
			t.Fatalf("supervisor draft omitted the original Zalo message: %q", draft.Text)
		}
		groupQuestion.SchemaVersion = "personal-zalo-chatbot-v2"
		groupQuestion.InternbotText = ""
		checkDelivery(groupQuestion, draft, "777", personalZaloIdentityDigest(draft.Text), http.StatusOK)
		wantFlowCalls += 4
	}
	supervisor := group
	supervisor.ThreadID = "777"
	post("", supervisor, "", http.StatusNoContent)

	staff = true
	// Linked staff 1:1: Internbot answers the staff member directly, as a
	// Chatbot reply with the staff role, never through the supervisor group.
	staffDirect := direct
	staffDirect.MessageID = "staff-direct-1"
	var staffAnswer struct {
		Reply         string `json:"reply"`
		DeliveryToken string `json:"delivery_token"`
		Internbot     any    `json:"internbot_delivery"`
	}
	if err := json.Unmarshal(post("", staffDirect, "", http.StatusOK).Body.Bytes(), &staffAnswer); err != nil ||
		staffAnswer.Reply != staffDirectReply || staffAnswer.DeliveryToken == "" || staffAnswer.Internbot != nil {
		t.Fatalf("staff 1:1 turn must get a direct reply: %+v (%v)", staffAnswer, err)
	}
	var staffClaims personalZaloDeliveryClaims
	if _, _, err := jwt.NewParser().ParseUnverified(staffAnswer.DeliveryToken, &staffClaims); err != nil || staffClaims.Role != "private" {
		t.Fatalf("staff reply must be signed for the staff role: %+v (%v)", staffClaims, err)
	}
	wantFlowCalls++
	staffPreflight := staffDirect
	staffPreflight.DeliveryToken, staffPreflight.DeliveryPart = staffAnswer.DeliveryToken, "text"
	staffPreflight.DeliveryDigest = personalZaloIdentityDigest(staffAnswer.Reply)
	if allowed := post("", staffPreflight, "", http.StatusOK); !strings.Contains(allowed.Body.String(), `"allowed":true`) {
		t.Fatalf("staff reply delivery was not authorized: %s", allowed.Body)
	}
	changedPreflight := staffPreflight
	changedPreflight.DeliveryDigest = personalZaloIdentityDigest("changed text")
	post("", changedPreflight, "", http.StatusNoContent)
	post("", group, "", http.StatusNoContent)
	checkDelivery(direct, draft, "777", digest, http.StatusNoContent)
	staff = false
	// The sender is no longer linked staff: the reply is not sent.
	post("", staffPreflight, "", http.StatusNoContent)
	roster = `[]`
	checkDelivery(direct, draft, "777", digest, http.StatusNoContent)
	roster = `[{"id":"777","name":"Giám thị"}]`
	supervisorServesCustomer = true
	post("", group, "", http.StatusNoContent)
	checkDelivery(direct, draft, "777", digest, http.StatusNoContent)
	supervisorServesCustomer = false
	legacy := direct
	legacy.SupportsInternbot = false
	post("", legacy, "", http.StatusNoContent)
	tooOld := direct
	tooOld.SentAt = now.Add(-2 * time.Second)
	post("", tooOld, "", http.StatusNoContent)

	changeOnNextCall.Store(true)
	post("", direct, "", http.StatusNoContent)
	checkDelivery(direct, draft, "777", digest, http.StatusNoContent)
	changedDuringAI.Store(false)
	allowDefect = true
	defectRevoke := group
	defectRevoke.RequestID, defectRevoke.MessageID = "defect-revoke", "defect-revoke"
	defectRevoke.Text = "Kính bị nứt, đổi quyền lúc phân loại"
	beforeDefect, beforeFlow := defectClassifierCalls.Load(), flowCalls.Load()
	post("", defectRevoke, "", http.StatusNoContent)
	allowDefect = false
	if defectClassifierCalls.Load() != beforeDefect+1 || flowCalls.Load() != beforeFlow {
		t.Fatalf("revoked product defect continued after classification: classifiers=%d flows=%d", defectClassifierCalls.Load()-beforeDefect, flowCalls.Load()-beforeFlow)
	}
	changedDuringAI.Store(false)
	mode.Mode = personalZaloChatbotMode
	mode.Enabled = false
	channel.PersonalZaloAutoReplyEnabled = true
	manualOverlap := direct
	manualOverlap.SchemaVersion = personalZaloInternbotProtocol
	post("", manualOverlap, "", http.StatusNoContent)
	if calls := flowCalls.Load(); calls != wantFlowCalls {
		t.Fatalf("Langflow executions = %d, want %d", calls, wantFlowCalls)
	}
	t.Run("collected photo-only Internbot turn and delivery", func(t *testing.T) {
		mode.Mode, mode.Enabled = personalZaloInternbotMode, true
		channel.PersonalZaloAutoReplyEnabled = false
		stubPersonalPhotoReader(t, testPersonalPhotoDescription, nil)
		request := direct
		request.MessageID, request.Text = "733", ""
		request.SupportsTurnCollection, request.TurnCollectionMode = true, "internbot"
		request.ImageAttachments = []personalZaloPhoto{{URL: testPersonalPhotoURL}}
		request.TurnMessages = []personalZaloRecentMessage{{
			MessageID: request.MessageID, SenderID: request.SenderID, SentAt: request.SentAt,
		}}
		delivery := decode(post("", request, "", http.StatusOK))
		prompt, _ := flowPrompt.Load().(string)
		if !strings.Contains(prompt, testPersonalPhotoDescription) || flowInput.Load() != "Khách gửi ảnh đính kèm." {
			t.Fatal("Internbot draft did not receive photo evidence as turn context")
		}
		request.TurnMessages, request.ImageAttachments = nil, nil
		request.TurnCollectionMode = ""
		checkDelivery(request, delivery, "777", personalZaloIdentityDigest(delivery.Text), http.StatusOK)
	})
	// Whoever writes just before their session closes is answered in it, with
	// all they wrote before.
	sessionKeyOf := func(req personalZaloChatbotRequest) string {
		if req.ThreadType == personalZaloThreadGroup {
			access, err := engine.ResolveZaloGroupAccess(context.Background(), channel, req.ThreadID, req.SenderID)
			if err != nil {
				t.Fatal(err)
			}
			bindPersonalGroupHistory(&req, &access)
		}
		return internbotSessionKey(req, mode)
	}
	sessionNearlyOver := func(req personalZaloChatbotRequest) {
		if redisAddr == "" {
			return
		}
		key := sessionKeyOf(req)
		if err := db.RedisClient.Set(context.Background(), key, "open", 10*time.Second).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.RedisClient.Del(context.Background(), key).Err() })
	}
	sessionStaysFor := func(t *testing.T, req personalZaloChatbotRequest, d time.Duration) {
		t.Helper()
		if redisAddr == "" {
			return
		}
		if left := db.RedisClient.PTTL(context.Background(), sessionKeyOf(req)).Val(); left < d {
			t.Errorf("the session closes in %v, before the turn is collected", left)
		}
	}
	t.Run("linked staff 1:1 turn is collected, then answered directly", func(t *testing.T) {
		staff = true
		t.Cleanup(func() { staff = false })
		first := direct
		first.MessageID, first.Text, first.SupportsTurnCollection = "741", "Kiểm tra giúp em mẫu mũ FF399", true
		sessionNearlyOver(first)
		var deferred struct {
			Defer struct {
				Mode string `json:"mode"`
				Idle int64  `json:"idle_ms"`
			} `json:"conversation_defer"`
		}
		if err := json.Unmarshal(post("", first, "", http.StatusAccepted).Body.Bytes(), &deferred); err != nil ||
			deferred.Defer.Mode != "chatbot" || deferred.Defer.Idle < 1000 {
			t.Fatalf("staff turn must be collected like a customer's, in the mode that allows a direct reply: %+v (%v)", deferred, err)
		}
		sessionStaysFor(t, first, conversationturn.MaxWait)
		second := first
		second.MessageID, second.Text, second.TurnCollectionMode = "742", "size L còn không ạ", "chatbot"
		second.TurnMessages = []personalZaloRecentMessage{
			{MessageID: first.MessageID, SenderID: first.SenderID, SentAt: first.SentAt, Text: first.Text},
			{MessageID: second.MessageID, SenderID: second.SenderID, SentAt: second.SentAt, Text: second.Text},
		}
		var answer struct {
			Reply         string `json:"reply"`
			DeliveryToken string `json:"delivery_token"`
		}
		if err := json.Unmarshal(post("", second, "", http.StatusOK).Body.Bytes(), &answer); err != nil ||
			answer.Reply != staffDirectReply || answer.DeliveryToken == "" {
			t.Fatalf("collected staff turn must get a direct reply: %+v (%v)", answer, err)
		}
		if input, _ := flowInput.Load().(string); !strings.Contains(input, first.Text) || !strings.Contains(input, second.Text) {
			t.Fatalf("collected staff turn lost a bubble: %q", input)
		}
		staff = false
		post("", second, "", http.StatusNoContent)
	})
	t.Run("S084 product photo without a confirmed match", func(t *testing.T) {
		installZaloHandoverNoteRedis(t)
		stubPersonalPhotoReader(t, `Ảnh chụp hội thoại có ảnh vật hình nón nhiều màu. Khách hỏi: `+photoQuestion, nil)
		request := group
		request.MessageID, request.Text, request.SourceName = "734", "", "S084 - BBI - CHỢ BẢO HỘ"
		request.ImageAttachments = []personalZaloPhoto{{URL: testPersonalPhotoURL}}
		previousTrack := trackPersonalZaloInternalWork
		t.Cleanup(func() { trackPersonalZaloInternalWork = previousTrack })
		trackPersonalZaloInternalWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
			if !turn.Handover || turn.StaffAction != photoStaffAction || len(turn.Attachments) != 1 {
				t.Errorf("S084 handover did not preserve the staff action and image: %+v", turn)
			}
			return casework.Result{}, nil
		}
		delivery := decode(post("", request, "", http.StatusOK))
		for _, want := range []string{"[Ảnh đính kèm]", "Cần nhân viên xử lý", photoCustomerReply, strings.ReplaceAll(photoStaffAction, "**", "")} {
			if !strings.Contains(delivery.Text, want) {
				t.Errorf("S084 handover missing %q: %s", want, delivery.Text)
			}
		}
		checkDelivery(request, delivery, "777", personalZaloIdentityDigest(delivery.Text), http.StatusOK)
	})
	t.Run("semantic collection and a blocked ERP lookup in the combined text and photo", func(t *testing.T) {
		mode.ActivatedAt = now.Add(-20 * time.Minute)
		first := group
		first.ThreadID, first.SenderID, first.MessageID = stockThread, "56001", "56010"
		first.Text, first.SentAt, first.SupportsTurnCollection = stockQuestion, now.Add(-time.Minute), true
		checkWait := func(req personalZaloChatbotRequest, wait time.Duration) {
			t.Helper()
			res := post("", req, "", http.StatusAccepted)
			var body struct {
				Defer struct {
					Mode string `json:"mode"`
					Idle int64  `json:"idle_ms"`
				} `json:"conversation_defer"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body.Defer.Mode != "internbot" || body.Defer.Idle != wait.Milliseconds() {
				t.Fatalf("wanted an Internbot wait of %v, got %s", wait, res.Body)
			}
		}
		sessionNearlyOver(first)
		checkWait(first, conversationturn.ContinuationWait)
		sessionStaysFor(t, first, conversationturn.MaxWait)
		inContext := first
		inContext.RecentMessages = []personalZaloRecentMessage{{
			MessageID: "56009", SenderID: channel.ExternalID, FromAccount: true, Text: stockPhoto, SentAt: first.SentAt.Add(-time.Second),
		}}
		checkWait(inContext, conversationturn.ShortWait)
		if redisAddr == "" {
			t.Skip("TEST_REDIS_ADDR not set for the ERP handoff")
		}
		stubPersonalPhotoReader(t, stockPhoto, nil)
		combined := first
		combined.SchemaVersion, combined.TurnCollectionMode = personalZaloInternbotProtocol, "internbot"
		combined.MessageID, combined.Text, combined.SentAt = "56011", "", now
		combined.ImageAttachments = []personalZaloPhoto{{URL: testPersonalPhotoURL}}
		combined.TurnMessages = []personalZaloRecentMessage{
			{MessageID: first.MessageID, SenderID: first.SenderID, Text: first.Text, SentAt: first.SentAt},
			{MessageID: combined.MessageID, SenderID: combined.SenderID, SentAt: combined.SentAt},
		}
		workKey := internbotWorkKey(combined)
		if err := db.RedisClient.Del(t.Context(), workKey).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.RedisClient.Del(context.Background(), workKey).Err() })
		oldTrack := trackPersonalZaloInternalWork
		t.Cleanup(func() { trackPersonalZaloInternalWork = oldTrack })
		var writeAttempts int
		var workRef string
		trackPersonalZaloInternalWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
			writeAttempts++
			if turn.Source != "internbot" || !turn.PermissionFollowUp || !turn.Handover ||
				!strings.Contains(turn.Text, stockQuestion) || !strings.Contains(turn.StaffAction, "bị chặn quyền") ||
				!slices.Contains(turn.MessageIDs, first.MessageID) {
				t.Fatalf("blocked lookup was not sent to work tracking: %+v", turn)
			}
			if writeAttempts == 1 {
				workRef = turn.Ref
				return casework.Result{}, fmt.Errorf("temporary work database error")
			}
			if workRef == "" || turn.Ref != workRef {
				t.Fatalf("retry changed the work reference: %q to %q", workRef, turn.Ref)
			}
			return casework.Result{Work: models.CustomerCase{ID: "saved-work-for-fixture", WorkRef: workRef}, Event: models.CustomerCaseEvent{ID: "saved-event", CaseID: "saved-work-for-fixture", Kind: "opened"}}, nil
		}
		before, beforeOrder := flowCalls.Load(), orderClassifierCalls.Load()
		post("", combined, "", http.StatusServiceUnavailable)
		delivery := decode(post("", combined, "", http.StatusOK))
		if flowCalls.Load() != before+1 || writeAttempts != 2 {
			t.Fatalf("retry must save the pending permission handoff without rerunning the draft flow: flows=%d, previous=%d, writes=%d", flowCalls.Load(), before, writeAttempts)
		}
		if orderClassifierCalls.Load() != beforeOrder {
			t.Fatal("the permission handoff must not attempt the optional order lookup")
		}
		handover := engine.TaskPromptText(channel.TenantID, engine.PromptPZInternbotHandover)
		for _, want := range []string{stockQuestion + " [Ảnh đính kèm]", "Cần nhân viên xử lý", handover, "Kiểm tra tồn " + stockPhoto, "Việc #" + workRef} {
			if !strings.Contains(delivery.Text, want) {
				t.Errorf("draft missing %q: %s", want, delivery.Text)
			}
		}
		if strings.Contains(delivery.Text, "gửi mã sản phẩm") || strings.Contains(delivery.Text, "gửi lại tên mẫu") || strings.Contains(delivery.Text, "Quyền tra cứu") {
			t.Fatalf("raw model output escaped the handoff after permission denial: %s", delivery.Text)
		}
	})
	t.Run("S062–LS22 replay", func(t *testing.T) {
		if redisAddr == "" {
			t.Skip("TEST_REDIS_ADDR not set")
		}
		mode.Mode, mode.Enabled = personalZaloInternbotMode, true
		mode.ActivatedAt = now.Add(-20 * time.Minute)
		channel.PersonalZaloAutoReplyEnabled = false
		anchor := now.Add(-210 * time.Second)
		start := group
		replayGroup = true
		start.ThreadID, start.SenderID, start.MessageID = "62022", "345", "106"
		start.SupportsTurnCollection = true
		start.SourceName, start.Text, start.SentAt = "S062 - LS22 - BBI Scoyco VN", "Spx ý em", now
		calls := classifierCalls.Load()
		post("", start, "", http.StatusAccepted)
		if calls != classifierCalls.Load() {
			t.Fatal("collection negotiation must not run the draft classifier")
		}
		member := func(id, sender, name, message string, seconds int) personalZaloRecentMessage {
			return personalZaloRecentMessage{MessageID: id, SenderID: sender, SenderName: name,
				FromAccount: sender == channel.ExternalID, Text: message, SentAt: anchor.Add(time.Duration(seconds) * time.Second)}
		}
		start.SchemaVersion, start.SentAt = personalZaloInternbotProtocol, anchor
		start.TurnCollectionMode = "internbot"
		start.TurnMessages = []personalZaloRecentMessage{
			member("101", "345", "Khách A", "Ff805 3 mũ, E31 đen bóng S-M, 1 đôi ADV nâu sz 43, găng Snow Man 2XL lỗi trả hãng", -82),
			member("102", "345", "Khách A", "Gồm có các sản phẩm này em à @Bbi Mia", -64),
			member("106", "345", "Khách A", start.Text, 0),
		}
		start.RecentMessages = []personalZaloRecentMessage{
			member("103", "456", "Khách B", "Kích thước 64,55,51 ạ", -26),
			member("104", "456", "Khách B", "Em đóng thành 1 kiện to rồi", -16),
			member("105", shopStaffID, "Mia", shopQuestion, -14),
			member("107", "678", "Khách C", "SPX không nhận bưu phẩm to", 43),
			member("108", shopStaffID, "Mia", shopWait, 75),
			member("109", shopStaffID, "Mia", "Nếu k đóng nguyên kiện to được mình đóng mũ từng kiện nhỏ giúp em", 97),
		}
		stateless := start
		stateless.SchemaVersion = "personal-zalo-chatbot-v2"
		stateless.TurnCollectionMode = ""
		post("", stateless, "", http.StatusNoContent)
		invalid := start
		invalid.TurnMessages = append([]personalZaloRecentMessage(nil), start.TurnMessages...)
		invalid.TurnMessages[0].SenderID = "456"
		post("", invalid, "", http.StatusNoContent)

		ctx := context.Background()
		workKey := internbotWorkKey(start)
		if err := db.RedisClient.Del(ctx, workKey).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.RedisClient.Del(ctx, workKey).Err() })
		first := decode(post("", start, "", http.StatusOK))
		if !strings.Contains(first.Text, "em ghi nhận kiện 64 × 55 × 51") || !strings.Contains(first.Text, "chờ kho duyệt trước khi đặt") || strings.Contains(first.Text, "Dạ chị tạo bên SPX") {
			t.Fatalf("unexpected contextual draft: %q", first.Text)
		}
		state, err := readInternbotWork(ctx, db.RedisClient, workKey)
		if err != nil || len(state.Items) != 0 || first.WorkEventReceipt {
			t.Fatalf("a draft without a saved CRM event must not become an update target: %+v, %v", state, err)
		}
		follow := start
		follow.SenderID, follow.MessageID, follow.Text = "456", "113", "Và 1 đôi Snow Man sz 2XL lỗi trả hãng ạ"
		follow.TurnMessages = []personalZaloRecentMessage{
			member("110", "456", "Khách B", "Em xin báo lại tình trạng 4 mũ: FF805 hỏng ron nước, E31 hỏng khóa, ADV đứt dây thít.", -214),
			member("112", "456", "Khách B", warehouseQuestion, -47),
			member("113", "456", "Khách B", follow.Text, 0),
		}
		oldTrack := trackPersonalZaloInternalWork
		t.Cleanup(func() { trackPersonalZaloInternalWork = oldTrack })
		code := "T12345"
		trackPersonalZaloInternalWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
			if turn.TurnID != follow.MessageID || !strings.Contains(turn.Text, follow.Text) {
				t.Fatalf("work tracker lost current follow-up: %+v", turn)
			}
			return casework.Result{
				Work:  models.CustomerCase{ID: "new-work", ReceiptCode: &code},
				Event: models.CustomerCaseEvent{ID: "new-event", CaseID: "new-work", Kind: "opened", Text: follow.Text},
			}, nil
		}
		update := decode(post("", follow, "", http.StatusOK))
		if !update.WorkEventReceipt || !strings.Contains(update.Text, "Việc #T12345") || strings.Contains(update.Text, "Cập nhật việc") {
			t.Fatalf("unlinked follow-up was not routed as a saved new work item: %q", update.Text)
		}
	})

}

func TestInternbotWorkDecisionRequiresEvidenceFromSelectedWork(t *testing.T) {
	const brief = "Đang chờ bộ phận kế toán đối soát khoản thanh toán."
	const current = "Bên mình có cập nhật gì chưa em?"
	item := internbotWorkItem{Ref: "payment", Senders: []string{"customer-a"}, Brief: brief}
	other := internbotWorkItem{Ref: "shipping", Senders: []string{"customer-a"}, Brief: "Bên giao hàng đang xác nhận lịch lấy hàng."}
	contextual := internbotWorkDecision{Ref: item.Ref, Evidence: brief, CurrentEvidence: current, ContextOnly: true}
	bound, conflicting := contextual, contextual
	bound.PreviousWork, conflicting.PreviousWork = item.Ref, other.Ref
	for _, tc := range []struct {
		name, sender, current string
		items                 []internbotWorkItem
		decision              internbotWorkDecision
		want                  string
	}{
		{"contextual progress request", "customer-a", current, []internbotWorkItem{item}, contextual, item.Ref},
		{"same sender has multiple pending items", "customer-a", current, []internbotWorkItem{item, other}, contextual, ""},
		{"preceding message binds one of several items", "customer-a", current, []internbotWorkItem{item, other}, bound, item.Ref},
		{"model selection conflicts with preceding message", "customer-a", current, []internbotWorkItem{item, other}, conflicting, ""},
		{"different sender needs specific evidence", "customer-b", current, []internbotWorkItem{item}, contextual, ""},
		{"new request cannot use earlier current evidence", "customer-a", "Cho em hỏi giá mẫu mới", []internbotWorkItem{item}, contextual, ""},
		{"model chose the wrong stored item", "customer-a", current, []internbotWorkItem{other}, contextual, ""},
		{"model quoted text outside selected work", "customer-a", current, []internbotWorkItem{{Ref: item.Ref, Senders: item.Senders, Brief: other.Brief}}, contextual, ""},
		{"specific follow-up can name one of several items", "customer-a", "Khoản thanh toán kế toán đối soát đến đâu rồi em?", []internbotWorkItem{item, other},
			internbotWorkDecision{Ref: item.Ref, Evidence: "kế toán đối soát", CurrentEvidence: "kế toán đối soát"}, item.Ref},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if decision := engine.ValidateConversationWorkMatch(tc.decision, tc.current, internbotWorkCandidates(tc.items), tc.sender); decision.Ref != tc.want {
				t.Fatalf("selected work = %q, want %q", decision.Ref, tc.want)
			}
		})
	}
}

func TestPersonalZaloInternbotDraftShowsWorkActionOnce(t *testing.T) {
	const workRef = "8231461891e0"
	const action = "Phối hợp kho soạn 1 áo Apollo XL, 1 áo Apollo XXL, 1 quần Apollo XXL và phản hồi khách khi hàng đã sẵn sàng để book ship về CL."
	req := personalZaloChatbotRequest{
		Text: "Nhờ kho soạn 1 áo XL, 1 áo XXL | 1 quần XXL\nXong báo chị book ship về CL nha.",
	}
	const workHeading = "Việc cần làm: Việc #" + workRef + " — Nhờ kho soạn 1 áo XL, 1 áo XXL | 1 quần XXL Xong báo chị book ship về CL nha."
	longAction := action + " " + strings.Repeat("x", 100)
	legacyNotice := strings.TrimPrefix(workHeading, "Việc cần làm: ") + " | " + clipPersonalZaloInternbotText(longAction, 220)
	for _, tc := range []struct {
		name, recordedAction, draftAction, wantSuffix, savedNotice string
	}{
		{"recorded action", action, action, " | " + action, ""},
		{"later draft action", "", action, "\n" + action, ""},
		{"replayed work", action, "Kiểm tra kho.", " | " + action, ""},
		{"full action beyond stored brief limit", longAction, longAction, " | " + longAction, ""},
		{"legacy receipt with clipped action", "", longAction, " | " + longAction, legacyNotice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, receipt := applyInternbotWorkDecision(nil, req, workRef, time.Now(), true, tc.recordedAction, internbotWorkDecision{})
			if tc.savedNotice != "" {
				receipt.Notice.Text = tc.savedNotice
			}
			staffAction := receipt.Notice.draftStaffAction(req.Text, tc.draftAction)
			draft := formatPersonalZaloInternbotDraft(req, "Dạ, em ghi nhận ạ.", true, "", staffAction)
			if !strings.HasSuffix(draft, workHeading+tc.wantSuffix) || strings.Count(draft, action) != 1 {
				t.Fatalf("draft should show the work reference and a single complete action: %q", draft)
			}
		})
	}
}

func TestInternbotDeliveryUsesSavedWorkReference(t *testing.T) {
	code := "T12345"
	work := models.CustomerCase{ID: "saved-work", WorkRef: "legacy", ReceiptCode: &code}
	event := models.CustomerCaseEvent{ID: "saved-event", CaseID: work.ID, Kind: "followup", Text: "Thêm ảnh kho giao"}
	outcome := casework.Result{Work: work, Event: event, Repeated: true}
	provisional := internbotWorkNotice{Text: "Cập nhật việc #wrong — Nội dung cũ", Update: true, CustomerReply: "Nháp cũ"}
	notice := provisional.withSavedWork(outcome)
	if !notice.Update || notice.Text != "Cập nhật việc #T12345 — Thêm ảnh kho giao" || notice.CustomerReply != "" {
		t.Fatalf("notice = %+v", notice)
	}
	notes, ids := internbotSavedWorkUpdates([]casework.Result{outcome, outcome})
	if notes != notice.Text || !slices.Equal(ids, []string{event.ID}) {
		t.Fatalf("retry notices = %q, ids = %v", notes, ids)
	}
	outcome.Event.StaffNotified = true
	if notes, ids := internbotSavedWorkUpdates([]casework.Result{outcome}); notes != "" || len(ids) != 0 {
		t.Fatalf("sent event repeated: %q, %v", notes, ids)
	}
	if got := provisional.withSavedWork(casework.Result{}); got != (internbotWorkNotice{}) {
		t.Fatalf("unsaved notice = %+v", got)
	}
}

func TestPersonalZaloInternbotDraftFitsZaloTextLimit(t *testing.T) {
	draft := formatPersonalZaloInternbotDraft(personalZaloChatbotRequest{
		ThreadType: "group", ThreadID: "789", Text: strings.Repeat("😃", 400), SentAt: time.Now(),
	}, strings.Repeat("🛡", 2000), true, "", "Kiểm tra lại trước khi xác nhận với khách.")
	if personalZaloTextBoundary(draft, personalZaloTextLimit) != len(draft) ||
		!strings.HasSuffix(draft, "…\n\nViệc cần làm: Kiểm tra lại trước khi xác nhận với khách.") {
		t.Fatal("draft exceeded the Zalo UTF-16 limit or lost the truncation marker or staff action")
	}
}

// The default frame in AI Engine reproduces the draft the code built before
// the frame became editable.
func TestPersonalZaloInternbotDefaultFrameMatchesTheOldDraft(t *testing.T) {
	sent := time.Date(2026, 11, 28, 2, 5, 0, 0, time.UTC)
	for _, handover := range []bool{false, true} {
		for _, req := range []personalZaloChatbotRequest{
			{ThreadType: "user", ThreadID: "456", SenderID: "456", SenderName: "Khách  A", Text: "còn {phan_hoi} FF399?\nsize L", SentAt: sent},
			{ThreadType: "group", ThreadID: "789", SenderID: "111", SourceName: "Đại lý B", Text: "hello", SentAt: sent},
			{ThreadType: "group", ThreadID: "789", SenderID: "111", Text: strings.Repeat("a", 500), SentAt: sent},
		} {
			reply := "Dạ còn ạ."
			status := ""
			if handover {
				status = "\nCần nhân viên xử lý"
			}
			source := map[string]string{"user": "Chat 1:1", "group": "Nhóm 789"}[req.ThreadType]
			if req.SourceName != "" {
				source = req.SourceName
			}
			sender := strings.Join(strings.Fields(req.SenderName), " ")
			if sender == "" {
				sender = req.SenderID
			}
			want := "Internbot · " + source + "\nKhách: " + sender + " · 09:05\nTin nhắn: " +
				clipPersonalZaloInternbotText(req.Text, 400) + status + "\n\nPhản hồi đề xuất:\n" + reply
			if got := formatPersonalZaloInternbotDraft(req, reply, handover, "", ""); got != want {
				t.Fatalf("handover=%v draft:\n%q\nwant\n%q", handover, got, want)
			}
		}
	}
}

func TestPersonalZaloInternbotCustomFrame(t *testing.T) {
	req := personalZaloChatbotRequest{ThreadType: "user", ThreadID: "456", SenderID: "456", SenderName: "An", Text: "giá?",
		SentAt: time.Date(2026, 11, 28, 2, 5, 0, 0, time.UTC)}
	frame := "[{gio}] {khach}: {tin_nhan}\n⚠️ {neu_can_nhan_vien}Gọi khách ngay\n> {phan_hoi}\n({nhom})"
	if got := fillPersonalZaloInternbotDraft(frame, req, "Dạ 100k ạ.", false, "", ""); got != "[09:05] An: giá?\n> Dạ 100k ạ.\n(Chat 1:1)" {
		t.Fatalf("draft = %q", got)
	}
	if got := fillPersonalZaloInternbotDraft(frame, req, "Nhờ nhân viên.", true, "", "Kiểm tra mục {phan_hoi}."); got != "[09:05] An: giá?\n⚠️ Gọi khách ngay\n> Nhờ nhân viên.\n(Chat 1:1)\n\nViệc cần làm: Kiểm tra mục {phan_hoi}." {
		t.Fatalf("handover draft = %q", got)
	}
	// A reply placed mid-frame, or twice, still fits the Zalo limit and the
	// text after it survives.
	got := fillPersonalZaloInternbotDraft("{phan_hoi}\n---\n{phan_hoi}\nHết", req, strings.Repeat("🛡", 2000), false, "", "")
	if personalZaloTextBoundary(got, personalZaloTextLimit) != len(got) || !strings.HasSuffix(got, "…\nHết") {
		t.Fatalf("long draft does not fit or lost its ending: %d bytes, ends %q", len(got), got[len(got)-12:])
	}
}

func TestPersonalZaloInternbotSignsOnlyAnEffectiveERPGrant(t *testing.T) {
	const key = "fixture-internbot-signing-key"
	req := personalZaloChatbotRequest{ThreadType: "user", ThreadID: "456"}
	mode := personalZaloInternbotConfig{SupervisorGroupID: "777", Version: "version"}
	identity := personalZaloERPIdentity{AgentType: "public", ID: "customer"}
	delivery, err := buildPersonalZaloInternbotDelivery(key, req, mode, identity,
		personalZaloDirectGrant{grantHash: "hash-with-no-ERP-groups", agentToken: "preview-token"}, "Bản nháp", nil)
	if err != nil {
		t.Fatal(err)
	}
	var claims personalZaloInternbotClaims
	_, err = jwt.ParseWithClaims(delivery.Token, &claims, func(*jwt.Token) (any, error) {
		return personalZaloInternbotSigningKey(key), nil
	})
	if err != nil || claims.IdentityID != identity.ID || claims.Permissions != "" || claims.Credential != "" {
		t.Fatal("a verified customer without ERP access must still be allowed to receive a knowledge-only draft")
	}
}
