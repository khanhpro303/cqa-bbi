package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workers"
)

func TestZaloProductDefectRoutesMySQL(t *testing.T) {
	redisAddr := os.Getenv("TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	previousRedis := db.RedisClient
	client := redis.NewClient(&redis.Options{Addr: redisAddr, DB: 14})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previousRedis; _ = client.Close() })
	database := facebookOAuthTestDatabase(t)
	if err := db.AutoMigrate(); err != nil {
		t.Fatal(err)
	}
	const key = stockFixtureSigningKey
	tenant := uuid.NewString()
	const internbotCustomerGroup = "604"
	const report = "em thấy chất lượng dây gài rất kém và đường khâu nữa ạ"
	t.Setenv("JWT_SECRET", key)
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("DB_PASSWORD", "fixture")
	createFacebookOAuthTenant(t, database, tenant)
	if err := agentstest.TurnOn(t.Context(), tenant); err != nil {
		t.Fatal(err)
	}
	save := func(row any) {
		t.Helper()
		if err := database.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{
		"ai_provider": "openrouter", "ai_base_url": "https://defect-model.test", "ai_api_key_openrouter": "fixture-key",
	} {
		save(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: name, ValuePlain: value})
	}
	oaCredentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"100"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	oa := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "100",
		IsActive: true, AutoReplyEnabled: true, CredentialsEncrypted: oaCredentials}
	staffGroup := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, ChannelID: oa.ID, ZaloGroupID: "888", Name: "Nhóm xử lý"}
	oa.Metadata = fmt.Sprintf(`{"complaint_cases":true,"complaint_fallback_group_id":%q,"handover_alert_group_id":"unrelated"}`, staffGroup.ID)
	save(&oa)
	save(&staffGroup)
	oaCustomerGroup := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, ChannelID: oa.ID, ZaloGroupID: "777", Name: "Nhóm khách OA"}
	save(&oaCustomerGroup)
	oaCustomer := models.ZaloCustomer{ID: uuid.NewString(), TenantID: tenant, ZaloUserID: "601", Name: "Khách OA", Status: "approved", CustomerCode: "S077"}
	save(&oaCustomer)
	save(&models.CRMGroupCustomer{GroupID: oaCustomerGroup.ID, ZaloCustomerID: oaCustomer.ID})
	personal := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "personal_zalo_import", ExternalID: "200",
		IsActive: true, PersonalZaloAutoReplyEnabled: true, CredentialsEncrypted: []byte("fixture"), Metadata: oa.Metadata}
	save(&personal)
	now := time.Now().UTC()
	save(&models.PersonalZaloThreadApproval{ChannelID: personal.ID, AccountExternalID: personal.ExternalID,
		ThreadType: personalZaloThreadUser, ThreadID: "602", Status: personalZaloApproved, Present: true, FirstSeenAt: now.Add(-time.Minute)})
	mode := personalZaloInternbotConfig{Mode: "internbot", Enabled: true, SupervisorGroupID: "999", SupervisorAccountID: "300",
		Version: uuid.NewString(), ActivatedAt: now.Add(-time.Minute)}
	metadata := map[string]any{"complaint_cases": true}
	writePersonalZaloInternbotConfig(metadata, mode)
	rawMetadata, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	internbot := models.Channel{ID: uuid.NewString(), TenantID: tenant, ChannelType: "personal_zalo_import",
		ExternalID: mode.SupervisorAccountID, IsActive: true, CredentialsEncrypted: []byte("fixture"), Metadata: string(rawMetadata)}
	save(&internbot)
	staffUID := "20003"
	staff := models.ZaloWhitelist{ID: uuid.NewString(), TenantID: tenant, ChannelID: oa.ID, ZaloUserID: "90003", Name: "Bbi - Châu", Status: "active"}
	save(&staff)
	save(&models.PersonalZaloIdentityLink{ID: uuid.NewString(), TenantID: tenant, ChannelID: internbot.ID,
		AccountExternalID: internbot.ExternalID, SenderID: &staffUID, Kind: "staff", TargetID: staff.ID,
		VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)})
	internGroup := models.CRMGroup{ID: uuid.NewString(), TenantID: tenant, ChannelID: internbot.ID,
		ZaloGroupID: internbotCustomerGroup, Name: "S062", CustomerCode: "S062"}
	save(&internGroup)
	internCustomer := models.ZaloCustomer{ID: uuid.NewString(), TenantID: tenant, Name: "Khách Internbot", Status: "approved", CustomerCode: internGroup.CustomerCode}
	save(&internCustomer)
	save(&models.CRMGroupCustomer{GroupID: internGroup.ID, ZaloCustomerID: internCustomer.ID})
	sender := "603"
	save(&models.PersonalZaloIdentityLink{ID: uuid.NewString(), TenantID: tenant, ChannelID: internbot.ID,
		AccountExternalID: internbot.ExternalID, SenderID: &sender, Kind: "customer", TargetID: internCustomer.ID,
		VerifiedAt: &now, ExpiresAt: now.Add(time.Hour)})
	save(&models.PersonalZaloInternbotRoster{ChannelID: internbot.ID, AccountExternalID: internbot.ExternalID,
		CapturedAt: now, Groups: `[{"id":"999","name":"Giám sát"}]`})

	var modelCalls, staffSends int
	var lastStaffNotice string
	originalTransport := http.DefaultTransport
	http.DefaultTransport = chatbotFixtureTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Hostname() {
		case "defect-model.test":
			input, err := io.ReadAll(req.Body)
			if err != nil || !strings.Contains(string(input), report) {
				return nil, fmt.Errorf("unexpected product-defect classifier input")
			}
			if strings.Contains(string(input), "PRODUCT_DEFECT") {
				modelCalls++
				body = `{"choices":[{"message":{"content":"PRODUCT_DEFECT"}}]}`
			} else {
				body = `{"choices":[{"message":{"content":"{}"}}]}`
			}
		case "openapi.zalo.me":
			input, err := io.ReadAll(req.Body)
			if err != nil || !strings.Contains(string(input), staffGroup.ZaloGroupID) {
				return nil, fmt.Errorf("unexpected Zalo recipient")
			}
			staffSends++
			lastStaffNotice = string(input)
			body = fmt.Sprintf(`{"error":0,"data":{"group_id":%q,"message_id":"fixture-alert"}}`, staffGroup.ZaloGroupID)
		default:
			return nil, fmt.Errorf("unexpected test transport host: %s", req.URL.Hostname())
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	cfg := &config.Config{EncryptionKey: key}
	assertOnlyComplaint := func(t *testing.T, channelID string) models.CustomerCase {
		t.Helper()
		var cases []models.CustomerCase
		if err := database.Where("tenant_id = ? AND channel_id = ?", tenant, channelID).Find(&cases).Error; err != nil {
			t.Fatal(err)
		}
		if len(cases) != 1 || cases[0].CaseKind != customercases.CaseKindComplaint ||
			cases[0].Type != "product_defect" || !strings.Contains(cases[0].Detail, report) ||
			cases[0].ReceiptCode == nil || *cases[0].ReceiptCode == "" {
			t.Fatalf("expected one product-defect complaint for this channel, got %+v", cases)
		}
		return cases[0]
	}
	t.Run("Zalo OA", func(t *testing.T) {
		payload := workers.ZaloWebhookPayload{EventName: "user_send_group_text", OAID: oa.ExternalID, SignatureVerified: true}
		payload.Sender.ID, payload.Recipient.ID = "601", oaCustomerGroup.ZaloGroupID
		payload.Message.MsgID, payload.Message.Text = "oa-defect", "[@"+staff.ZaloUserID+"] "+report
		task, err := workers.NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		handle := workers.HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
		if err := handle(t.Context(), task); err != nil {
			t.Fatal(err)
		}
		var cases int64
		if err := database.Model(&models.CustomerCase{}).Where("tenant_id = ? AND channel_id = ?", tenant, oa.ID).Count(&cases).Error; err != nil || cases != 0 || staffSends != 0 || modelCalls != 0 {
			t.Fatalf("unclassified group triggered work: cases=%d alerts=%d model=%d err=%v", cases, staffSends, modelCalls, err)
		}
		if err := database.Model(&oaCustomerGroup).Update("customer_code", oaCustomer.CustomerCode).Error; err != nil {
			t.Fatal(err)
		}
		payload.Message.MsgID = "oa-defect-linked"
		task, err = workers.NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		if err := handle(t.Context(), task); err != nil {
			t.Fatal(err)
		}
		if staffSends != 1 {
			t.Fatalf("expected one OA staff handoff, got %d", staffSends)
		}
		saved := assertOnlyComplaint(t, oa.ID)
		if saved.AssigneeWhitelistID != staff.ID || !strings.Contains(lastStaffNotice, "#"+saved.DisplayRef()) {
			t.Fatalf("OA staff alert must carry the saved reference and use the verified tag: %+v, %s", saved, lastStaffNotice)
		}
	})

	callPersonal := func(t *testing.T, channel models.Channel, sender string, internbotMode bool) *httptest.ResponseRecorder {
		t.Helper()
		request := personalZaloChatbotRequest{
			SchemaVersion: personalZaloDirectProtocol, RequestID: "request-" + sender,
			TenantID: tenant, ChannelID: channel.ID, AccountExternalID: channel.ExternalID,
			ThreadType: personalZaloThreadUser, ThreadID: sender, SenderID: sender,
			MessageID: "defect-" + sender, Text: report, SentAt: now,
		}
		if internbotMode {
			request.SchemaVersion = personalZaloInternbotProtocol
			request.ThreadType, request.ThreadID, request.SourceName = personalZaloThreadGroup, internbotCustomerGroup, "S062"
			request.SupportsInternbot = true
			request.Text = "@Bbi - Châu " + request.Text
			request.Mentions = []engine.InternalWorkMention{{UserID: staffUID, DisplayName: "Bbi - Châu"}}
		}
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set("internal_request_id", request.RequestID)
		c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		newPersonalZaloChatbotHandler(cfg, func() time.Time { return now })(c)
		return rec
	}
	t.Run("Zalo cá nhân", func(t *testing.T) {
		rec := callPersonal(t, personal, "602", false)
		saved := assertOnlyComplaint(t, personal.ID)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "đã chuyển thông tin") || staffSends != 2 {
			t.Fatalf("expected acknowledgement after staff handoff, got %d %s with %d staff sends", rec.Code, rec.Body, staffSends)
		}
		if strings.Contains(rec.Body.String(), saved.ID) || strings.Contains(rec.Body.String(), saved.DisplayRef()) {
			t.Fatalf("customer acknowledgement exposes a complaint reference: %s", rec.Body)
		}
		if !strings.Contains(lastStaffNotice, "#"+saved.DisplayRef()) {
			t.Fatalf("Personal Zalo staff alert is missing the saved complaint reference: %s", lastStaffNotice)
		}
	})
	t.Run("Internbot", func(t *testing.T) {
		before := modelCalls
		for range 2 {
			rec := callPersonal(t, internbot, "603", true)
			saved := assertOnlyComplaint(t, internbot.ID)
			var body struct {
				Delivery personalZaloInternbotDelivery `json:"internbot_delivery"`
			}
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil ||
				body.Delivery.GroupID != mode.SupervisorGroupID || body.Delivery.Token == "" ||
				!strings.Contains(body.Delivery.Text, "Việc cần làm: Khiếu nại #"+saved.DisplayRef()+" đã lưu. Phụ trách: Bbi - Châu.") {
				t.Fatalf("expected signed supervisor-only draft, got %d %s", rec.Code, rec.Body)
			}
		}
		if staffSends != 2 || modelCalls != before+1 {
			t.Fatalf("replay must reuse the saved complaint and keep supervisor-only delivery, got %d staff sends and %d model calls", staffSends, modelCalls-before)
		}
		saved := assertOnlyComplaint(t, internbot.ID)
		if saved.AssigneeWhitelistID != staff.ID || saved.AssigneeZaloID != staffUID {
			t.Fatalf("complaint must use the verified staff identity, got %+v", saved)
		}
		if saved.SubjectType != "group" || saved.SubjectID != internbotCustomerGroup || saved.CustomerCode != "S062" {
			t.Fatalf("complaint must belong to the source CRM group, got %s %s %s", saved.SubjectType, saved.SubjectID, saved.CustomerCode)
		}
		router := gin.New()
		router.Use(func(c *gin.Context) {
			c.Set("tenant_id", tenant)
			c.Set("tenant_role", "owner")
		})
		router.GET("/cases", ListCustomerCases)
		router.PATCH("/cases/:caseId", UpdateCustomerCase)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/cases?q=%23"+saved.DisplayRef(), nil))
		var list struct{ Data []models.CustomerCase }
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &list) != nil ||
			len(list.Data) != 1 || list.Data[0].ID != saved.ID {
			t.Fatalf("search by the reference in the staff notice must return its saved complaint: %d %s", res.Code, res.Body)
		}
		res = httptest.NewRecorder()
		patch := httptest.NewRequest(http.MethodPatch, "/cases/"+saved.ID, strings.NewReader(`{"assignee_name":"","assignee_id":""}`))
		patch.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(res, patch)
		if res.Code != http.StatusOK {
			t.Fatalf("staff could not clear the tagged assignee: %d %s", res.Code, res.Body)
		}
		cleared := assertOnlyComplaint(t, internbot.ID)
		if cleared.AssigneeName != "" || cleared.AssigneeZaloID != "" || cleared.AssigneeWhitelistID != "" {
			t.Fatalf("clearing the assignee left stale Zalo identity data: %+v", cleared)
		}
	})
	groupTurn := personalZaloChatbotRequest{TenantID: tenant, ChannelID: internbot.ID, AccountExternalID: internbot.ExternalID,
		ThreadType: personalZaloThreadGroup, ThreadID: internbotCustomerGroup, SenderID: "603", Text: report, SentAt: now}
	// A group defect with no customer group to file under (none bound to the
	// turn, or the bound one gone) stops before any photo is chosen, for the
	// Chatbot and Internbot alike: the caller answers 204.
	t.Run("group defect without a customer group", func(t *testing.T) {
		gone := &engine.ZaloGroupAccess{Allowed: true, CRMGroupID: "gone-crm-group", CustomerCodes: []string{"S062"}}
		for _, source := range []string{"personal_zalo", "internbot"} {
			for _, bound := range []*engine.ZaloGroupAccess{nil, gone} {
				req := groupTurn
				req.groupAccess = bound
				_, photos, err := personalZaloProductDefectReport(t.Context(), req, internbot, personalZaloERPIdentity{CRMGroupID: "gone-crm-group"}, source, mode.Version, report)
				if !errors.Is(err, customercases.ErrGroupScopeChanged) || photos != nil {
					t.Fatalf("%s, access bound=%t: err=%v photos=%d", source, bound != nil, err, len(photos))
				}
			}
		}
	})
	// The tenant's master switch stops every bot at the write, as on arrival.
	t.Run("Internbot write boundary follows the master switch", func(t *testing.T) {
		if _, ok, err := personalZaloInternalWorkChannel(t.Context(), internbot, groupTurn, "internbot"); err != nil || !ok {
			t.Fatalf("Internbot serving the group: ok=%t err=%v", ok, err)
		}
		if err := agentswitch.Set(database, tenant, false); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := personalZaloInternalWorkChannel(t.Context(), internbot, groupTurn, "internbot"); err != nil || ok {
			t.Fatalf("Internbot wrote with the tenant's bots switched off: ok=%t err=%v", ok, err)
		}
	})
}
