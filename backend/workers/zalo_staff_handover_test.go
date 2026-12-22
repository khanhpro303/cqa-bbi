package workers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestZaloOAWhitelistStaffDurableHandover(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
	}
	dryRunDSN := mysqlDriver.NewConfig()
	dryRunDSN.User, dryRunDSN.Net, dryRunDSN.Addr, dryRunDSN.DBName = "fixture", "tcp", "127.0.0.1:3306", "fixture"
	database, err := gorm.Open(mysql.New(mysql.Config{
		DSN: dryRunDSN.FormatDSN(), SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	oldDB, oldRedis, oldTrack, oldNotify := db.DB, db.RedisClient, trackZaloOAWork, notifyZaloOAInternalWork
	db.DB, db.RedisClient = database, client
	t.Cleanup(func() {
		db.DB, db.RedisClient, trackZaloOAWork, notifyZaloOAInternalWork = oldDB, oldRedis, oldTrack, oldNotify
		_ = client.Close()
		_ = pool.Close()
	})

	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(keyBytes[:])
	const question = "Kính âm MX702 giá bán lẻ bao nhiêu ạ?"
	credentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"oa","app_id":"app"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	suffix := uuid.NewString()
	channel := models.Channel{ID: suffix, TenantID: "fixture-tenant", ChannelType: "zalo_oa",
		AutoReplyEnabled: true, IsActive: true, CredentialsEncrypted: credentials,
		Metadata: `{"session_keyword":"Chào Bull","unanswered_handover_enabled":true,"handover_alert_group_id":"management","internal_work_alerts":{"enabled":true,"default_group_id":"management"}}`}
	source := models.CRMGroup{ID: "customer-chat", TenantID: channel.TenantID, ChannelID: channel.ID,
		ZaloGroupID: "customer-chat-" + suffix, CustomerCode: "S079"}
	wrongGroup := source
	wrongGroup.ChannelID, wrongGroup.CustomerCode = "other-channel", "WRONG"
	fallbackOA := channel
	fallbackOA.ID, fallbackOA.ExternalID = "fallback-oa", "fallback-account"
	fallbackOA.CredentialsEncrypted, err = pkg.Encrypt([]byte(`{"access_token":"fallback-fixture","oa_id":"fallback-account","app_id":"app"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	manager := models.CRMGroup{ID: "management", TenantID: channel.TenantID, ChannelID: channel.ID,
		ZaloGroupID: "staff-chat-" + suffix}
	support := models.CRMGroup{ID: "selected-support", TenantID: channel.TenantID, ChannelID: channel.ID,
		ZaloGroupID: "support-chat-" + suffix}
	var silentAgent, duplicateOA, customerTurn, verifyTaggedStaff bool
	err = database.Callback().Query().After("gorm:query").Register("test:oa-erp-handoff", func(tx *gorm.DB) {
		if _, team := tx.Statement.Dest.(*models.AITeam); team && silentAgent {
			_ = tx.AddError(gorm.ErrRecordNotFound)
			return
		}
		if agentstest.Serve(tx, channel.TenantID, "") {
			return
		}
		switch row := tx.Statement.Dest.(type) {
		case *models.Channel:
			*row = channel
			if slices.Contains(tx.Statement.Vars, any(fallbackOA.ID)) {
				*row = fallbackOA
			}
		case *[]models.Channel:
			*row = []models.Channel{channel}
			if duplicateOA {
				other := channel
				other.ID, other.TenantID = "duplicate-account", "other-tenant"
				*row = append(*row, other)
			}
		case *models.AppSetting:
			_ = tx.AddError(gorm.ErrRecordNotFound)
		case *models.CRMGroup:
			*row = wrongGroup
			if slices.Contains(tx.Statement.Vars, any(manager.ID)) {
				*row = manager
			}
			if slices.Contains(tx.Statement.Vars, any(support.ID)) {
				*row = support
			}
		case *[]models.CRMGroup:
			if slices.Contains(tx.Statement.Vars, any(channel.ID)) {
				*row = []models.CRMGroup{source}
			} else {
				*row = []models.CRMGroup{wrongGroup, source}
			}
		case *[]models.ERPEndpoint:
			*row = []models.ERPEndpoint{{Resource: "inventory", IsEnabled: true, ScopeType: "own"}}
		case *models.ZaloWhitelist:
			if customerTurn {
				_ = tx.AddError(gorm.ErrRecordNotFound)
				return
			}
			*row = models.ZaloWhitelist{ID: "whitelist-staff", TenantID: channel.TenantID, ChannelID: channel.ID, ZaloUserID: "sender", Status: "active", Name: "Nhân viên thử"}
		case *models.ZaloCustomer:
			if customerTurn {
				*row = models.ZaloCustomer{ID: "customer", TenantID: channel.TenantID,
					ZaloUserID: "sender", CustomerCode: source.CustomerCode, Name: "Khách thử", Status: "approved"}
			} else {
				_ = tx.AddError(gorm.ErrRecordNotFound)
			}
		case *int64:
			if tx.Statement.Table == "crm_group_employees" || (customerTurn && tx.Statement.Table == "crm_group_customers") {
				*row = 1
				tx.RowsAffected = 1
			}
		case *[]string:
			switch tx.Statement.Table {
			case "zalo_whitelist":
				if !customerTurn {
					*row = []string{"whitelist-staff"}
				} else if verifyTaggedStaff && !slices.Contains(tx.Statement.Vars, any("sender")) {
					*row = []string{"20003"}
				}
			case "zalo_customers":
				if customerTurn {
					*row = []string{"customer"}
				}
			case "crm_group_customer_codes", "zalo_customer_codes":
				*row = []string{source.CustomerCode}
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	usageDone := make(chan struct{}, 1)
	err = database.Callback().Create().After("gorm:create").Register("test:oa-erp-handoff-usage", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*models.AIUsageLog); ok {
			usageDone <- struct{}{}
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	const modelReply = "Dạ, em chưa có thông tin ạ."
	const recentArrivalReply = "Dạ, em đã kiểm tra phiếu nhập và thấy các mẫu túi mới về ạ."
	const workRef = "saved-work"
	var outgoing = map[string]string{}
	var supportSender string
	var missingFallbackReceipt bool
	var denied, escalate, outsideScope, saveWork, failInternalDelivery, failTaggedDelivery, taggedTimeout, classifyWork, recentArrivalEvidence, modelTaggedHandover bool
	var tracked []engine.InternalWorkTurn
	var notified []models.CustomerCase
	saveWork = true
	trackZaloOAWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
		if customerTurn {
			if !turn.Handover || !turn.SuppressAlert {
				t.Errorf("explicit customer request should suppress default work alerts: %+v", turn)
			}
			work := models.CustomerCase{ID: "existing-work", WorkRef: workRef}
			return casework.Result{Work: work, Event: models.CustomerCaseEvent{ID: "follow-up-event", CaseID: work.ID, Kind: "followup"}}, nil
		}
		if !turn.RequireWork && !classifyWork {
			return casework.Result{}, nil
		}
		tracked = append(tracked, turn)
		if !saveWork {
			return casework.Result{}, engine.ErrInternalWorkPersistence
		}
		return casework.Result{Work: models.CustomerCase{ID: "work", WorkRef: workRef}, Event: models.CustomerCaseEvent{ID: "saved-event", CaseID: "work", Kind: "opened"}}, nil
	}
	notifyZaloOAInternalWork = func(_ context.Context, _ models.Channel, _ engine.InternalWorkAlertSettings, work models.CustomerCase) bool {
		notified = append(notified, work)
		return true
	}
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host + req.URL.Path {
		case "langflow.test/api/v1/run/public":
			permissions, verifyErr := engine.VerifyPermissionToken(req.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"), key)
			if verifyErr != nil || permissions.ERPReadAttemptID == "" || permissions.UnansweredLookupID == "" || permissions.AgentType != "public" || permissions.ChannelID != channel.ID || permissions.ZaloGroupID != source.ZaloGroupID || permissions.CustomerCode != source.CustomerCode {
				t.Fatalf("expected an opted-in signed and addressed OA staff group attempt, got %+v, %v", permissions, verifyErr)
			}
			if recentArrivalEvidence && !engine.RecordRecentArrivalSKUs(req.Context(), permissions, []string{"BAG-FIXTURE"}) {
				t.Fatal("expected signed recent-arrival evidence")
			}
			if modelTaggedHandover {
				engine.RecordUnansweredLookup(req.Context(), permissions)
			}
			if denied {
				engine.RecordZaloERPReadOutcome(req.Context(), permissions, "search_products", question, true)
			}
			reply := modelReply
			if recentArrivalEvidence {
				reply = recentArrivalReply
			} else if escalate {
				reply = unansweredHandoverAction
			} else if outsideScope {
				reply = engine.ZaloScopeWaitMarker
			}
			body = fmt.Sprintf(`{"provider":"Anthropic","outputs":[{"outputs":[{"results":{"message":{"text":%q,"properties":{"usage":{"input_tokens":11,"output_tokens":7,"model_name":"claude-haiku-4-5"}}}}}]}]}`, reply)
		case "openapi.zalo.me/v3.0/oa/group/message":
			var outbound struct {
				Recipient struct {
					GroupID string `json:"group_id"`
				}
				Message struct{ Text string }
			}
			if err := json.NewDecoder(req.Body).Decode(&outbound); err != nil {
				return nil, err
			}
			if outbound.Recipient.GroupID == manager.ZaloGroupID && (!saveWork || !strings.Contains(outbound.Message.Text, "Việc #"+workRef)) {
				t.Errorf("staff delivery attempted without saved work: %q", outbound.Message.Text)
			}
			outgoing[outbound.Recipient.GroupID] += outbound.Message.Text
			if outbound.Recipient.GroupID == support.ZaloGroupID {
				supportSender = strings.Join(req.Header["access_token"], "")
				if missingFallbackReceipt {
					body = `{"error":0,"data":{}}`
					break
				}
			}
			if failInternalDelivery && outbound.Recipient.GroupID == manager.ZaloGroupID {
				body = `{"error":-1,"message":"fixture delivery failed"}`
				break
			}
			body = fmt.Sprintf(`{"error":0,"data":{"group_id":%q,"message_id":"outbound-fixture"}}`, outbound.Recipient.GroupID)
		case "openapi.zalo.me/v3.0/oa/message/cs":
			var outbound struct {
				Recipient struct {
					UserID string `json:"user_id"`
				}
				Message struct{ Text string }
			}
			if err := json.NewDecoder(req.Body).Decode(&outbound); err != nil {
				return nil, err
			}
			outgoing[outbound.Recipient.UserID] += outbound.Message.Text
			if taggedTimeout {
				return nil, context.DeadlineExceeded
			}
			if failTaggedDelivery {
				body = `{"error":-1,"message":"fixture tagged delivery failed"}`
				break
			}
			body = fmt.Sprintf(`{"error":0,"data":{"message_id":"tagged-outbound-fixture","user_id":%q}}`, outbound.Recipient.UserID)
		default:
			return nil, fmt.Errorf("unexpected fixture request: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	cfg := &config.Config{EncryptionKey: key, RedisURL: "redis://" + addr, LangflowAPIURL: "https://langflow.test", LangflowPublicFlowID: "public", ChatbotSessionTimeout: 15}
	handler := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	run := func(messageID string, text ...string) error {
		clear(outgoing)
		message := question
		if len(text) > 0 {
			message = text[0]
		}
		payload := zaloTurnTestPayload("user_send_group_text", "sender", messageID, "[@oa] "+message, true)
		payload.AppID, payload.OAID, payload.Recipient.ID, payload.Timestamp = "app", "oa", source.ZaloGroupID, stamp
		task, err := NewZaloWebhookTask(payload)
		if err != nil {
			t.Fatal(err)
		}
		err = handler(t.Context(), task)
		if silentAgent || customerTurn {
			return err
		}
		select {
		case <-usageDone:
		case <-time.After(3 * time.Second):
			t.Fatal("the OA turn did not complete its model call")
		}
		return err
	}
	if err := run("ordinary"); err != nil || len(tracked) != 0 || outgoing[source.ZaloGroupID] != modelReply || outgoing[manager.ZaloGroupID] != "" {
		t.Fatalf("ordinary turn must not create permission work: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	denied = true
	if err := run("blocked"); err != nil || len(tracked) != 1 || !tracked[0].RequireWork || !tracked[0].SuppressAlert ||
		!strings.Contains(outgoing[manager.ZaloGroupID], "Việc #"+workRef) || !strings.Contains(outgoing[source.ZaloGroupID], "đã chuyển") {
		t.Fatalf("confirmed staff ERP refusal should save durable work before handover: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	denied, escalate = false, true
	if err := run("unanswered"); err != nil || len(tracked) != 2 || !tracked[1].RequireWork || !tracked[1].SuppressAlert ||
		!strings.Contains(outgoing[manager.ZaloGroupID], question) || !strings.Contains(outgoing[manager.ZaloGroupID], "Việc #"+workRef) ||
		!strings.Contains(outgoing[source.ZaloGroupID], "đã chuyển") {
		t.Fatalf("staff-specific explicit marker without a lookup receipt should save referenced internal work before alerting: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	saveWork = false
	if err := run("save-failure"); err == nil || len(tracked) != 3 || len(outgoing) != 0 {
		t.Fatalf("failed durable save must abort before any staff or source message: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	saveWork = true
	failInternalDelivery = true
	if err := run("delivery-failure"); err != nil || len(tracked) != 4 || strings.Contains(outgoing[source.ZaloGroupID], "đã chuyển") {
		t.Fatalf("failed internal delivery must not claim a successful handover: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	failInternalDelivery, denied, escalate, classifyWork = false, false, false, true
	recentArrivalEvidence = true
	if err := run("recent-arrival-answered", "Cho c xin ảnh mấy sản phẩm túi mới về nhé"); err != nil || len(tracked) != 4 ||
		len(notified) != 0 || outgoing[manager.ZaloGroupID] != "" || outgoing[source.ZaloGroupID] != recentArrivalReply {
		t.Fatalf("answered recent-arrival lookup must not create staff work or replace the answer: tracked=%+v notified=%+v outgoing=%v err=%v", tracked, notified, outgoing, err)
	}
	recentArrivalEvidence = false
	if err := run("classified-actionable"); err != nil || len(tracked) != 5 || tracked[4].RequireWork || !tracked[4].EvaluateNew || !tracked[4].SuppressAlert ||
		len(notified) != 1 || notified[0].WorkRef != workRef || outgoing[manager.ZaloGroupID] != "" ||
		!strings.Contains(outgoing[source.ZaloGroupID], "đã lưu") {
		t.Fatalf("positively classified staff work should use the same durable referenced handover: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	saveWork = false
	if err := run("classified-save-failure"); !errors.Is(err, engine.ErrInternalWorkPersistence) || len(tracked) != 6 ||
		len(notified) != 1 || len(outgoing) != 0 {
		t.Fatalf("classified work storage failure was not retried: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}

	saveWork, classifyWork, outsideScope = true, false, true
	if err := run("scope-marker"); err != nil || len(tracked) != 7 || !tracked[6].RequireWork ||
		!strings.Contains(outgoing[manager.ZaloGroupID], "Việc #"+workRef) {
		t.Fatalf("model scope refusal must persist work before alert: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	saveWork = false
	if err := run("scope-marker-save-failure"); err == nil || len(tracked) != 8 || len(outgoing) != 0 {
		t.Fatalf("scope refusal must not alert if work cannot be saved: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	silentAgent, saveWork = true, true
	if err := run("no-agent-explicit", "Nhờ chuyển cho nhân viên xử lý"); err != nil || len(tracked) != 9 ||
		!tracked[8].RequireWork || !strings.Contains(outgoing[manager.ZaloGroupID], "Việc #"+workRef) {
		t.Fatalf("explicit request with no agent must save and alert: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	saveWork = false
	if err := run("no-agent-save-failure", "Nhờ chuyển cho nhân viên xử lý"); err == nil || len(tracked) != 10 || len(outgoing) != 0 {
		t.Fatalf("failed persistence with no agent must suppress all alerts: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}

	duplicateOA, saveWork = true, true
	if err := run("duplicate-oa", "Nhờ chuyển cho nhân viên xử lý"); err != nil || len(tracked) != 10 || len(outgoing) != 0 {
		t.Fatalf("ambiguous OA account must not write or alert in either tenant: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}

	t.Run("tagged customer request uses the explicit route even on existing work", func(t *testing.T) {
		customerTurn, silentAgent, duplicateOA = true, false, false
		t.Setenv("ENCRYPTION_KEY", key)
		t.Setenv("JWT_SECRET", key)
		t.Setenv("DB_PASSWORD", "test")
		channel.Metadata = `{"handover_alert_group_id":"management","complaint_cases":true,
			"staff_request_zalo_recipient":{"kind":"group","id":"selected-support"}}`
		if err := run("customer-tagged", "nhân viên"); err != nil ||
			!strings.Contains(outgoing[support.ZaloGroupID], "nhân viên") ||
			outgoing[source.ZaloGroupID] != handoverStaffNotifiedMessage || outgoing[manager.ZaloGroupID] != "" {
			t.Fatalf("customer request used the wrong delivery path: outgoing=%v err=%v", outgoing, err)
		}
		channel.Metadata = `{"handover_alert_group_id":"management","complaint_cases":true,
			"staff_request_zalo_recipient":{"kind":"none"}}`
		if err := run("customer-tagged-disabled", "nhân viên"); err != nil || len(outgoing) != 1 ||
			outgoing[source.ZaloGroupID] != handoverNoStaffMessage {
			t.Fatalf("disabled Zalo route sent a staff notice or promised a handoff: outgoing=%v err=%v", outgoing, err)
		}

		channel.Metadata = `{"handover_alert_group_id":"management","complaint_cases":true,
			"staff_request_zalo_recipient":{"kind":"group","id":"selected-support"}}`
		verifyTaggedStaff = true
		if err := run("customer-native-tag", "cho em gặp [@20003]"); err != nil ||
			!strings.Contains(outgoing["20003"], "cho em gặp") || outgoing[support.ZaloGroupID] != "" ||
			outgoing[source.ZaloGroupID] != handoverStaffNotifiedMessage {
			t.Fatalf("verified native tag did not receive the first direct OA handover: outgoing=%v err=%v", outgoing, err)
		}

		verifyTaggedStaff = false
		if err := run("customer-unverified-tag", "cho em gặp [@20003]"); err != nil || outgoing["20003"] != "" ||
			!strings.Contains(outgoing[support.ZaloGroupID], "cho em gặp") ||
			outgoing[source.ZaloGroupID] != handoverStaffNotifiedMessage {
			t.Fatalf("unverified native tag did not use the configured fallback: outgoing=%v err=%v", outgoing, err)
		}

		verifyTaggedStaff, failTaggedDelivery = true, true
		if err := run("customer-tag-send-failure", "cho em gặp [@20003]"); err != nil ||
			!strings.Contains(outgoing["20003"], "cho em gặp") ||
			!strings.Contains(outgoing[support.ZaloGroupID], "cho em gặp") ||
			outgoing[source.ZaloGroupID] != handoverStaffNotifiedMessage {
			t.Fatalf("definite tagged delivery failure did not use the configured fallback: outgoing=%v err=%v", outgoing, err)
		}
		failTaggedDelivery, taggedTimeout = false, true
		if err := run("customer-tag-send-timeout", "cho em gặp [@20003]"); err != nil ||
			outgoing["20003"] == "" || outgoing[support.ZaloGroupID] != "" ||
			outgoing[source.ZaloGroupID] == handoverStaffNotifiedMessage {
			t.Fatalf("unconfirmed tagged delivery should not fall back or promise success: outgoing=%v err=%v", outgoing, err)
		}
		taggedTimeout = false
		channel.Metadata = `{"staff_request_zalo_recipient":{"kind":"group","id":"selected-support"}}`
		if err := run("customer-tag-send-timeout", "cho em gặp nhân viên"); err != nil ||
			len(outgoing) != 0 {
			t.Fatalf("retry sent another handover after an unconfirmed delivery: outgoing=%v err=%v", outgoing, err)
		}

		channel.Metadata = `{"unanswered_handover_enabled":true,"staff_request_zalo_recipient":{"kind":"group","id":"selected-support"}}`
		outsideScope, escalate, modelTaggedHandover = false, true, true
		if err := run("customer-model-handover", "Kiểm tra mẫu kính này giúp em [@20003]"); err != nil ||
			outgoing["20003"] == "" || outgoing[support.ZaloGroupID] != "" {
			t.Fatalf("business model handover bypassed the first tagged employee: outgoing=%v err=%v", outgoing, err)
		}
		select {
		case <-usageDone:
		case <-time.After(3 * time.Second):
			t.Fatal("business handover did not call the model")
		}

		verifyTaggedStaff, modelTaggedHandover, escalate = false, false, false
		support.ChannelID = fallbackOA.ID
		if err := run("cross-channel-fallback", "cho em gặp [@20003]"); err != nil ||
			outgoing[support.ZaloGroupID] == "" || supportSender != "fallback-fixture" {
			t.Fatalf("fallback did not use the configured group's OA: outgoing=%v sender=%q err=%v", outgoing, supportSender, err)
		}
		missingFallbackReceipt = true
		if err := run("fallback-missing-receipt", "cho em gặp [@20003]"); err != nil ||
			outgoing[support.ZaloGroupID] == "" || outgoing[source.ZaloGroupID] == handoverStaffNotifiedMessage {
			t.Fatalf("fallback without a receipt promised successful delivery: outgoing=%v err=%v", outgoing, err)
		}
		missingFallbackReceipt = false
		if err := run("fallback-missing-receipt", "cho em gặp [@20003]"); err != nil || len(outgoing) != 0 {
			t.Fatalf("retry after uncertain fallback sent another notice: outgoing=%v err=%v", outgoing, err)
		}

		support.ChannelID = ""
		channel.Metadata = `{"handover_alert_group_id":"selected-support"}`
		if err := run("legacy-unbound-fallback", "cho em gặp [@20003]"); err != nil ||
			outgoing[support.ZaloGroupID] == "" || supportSender != "fixture" {
			t.Fatalf("unbound legacy fallback did not use the originating OA: outgoing=%v sender=%q err=%v", outgoing, supportSender, err)
		}
	})

	t.Log("confirmed ERP refusal, explicit marker, and positive work classification saved durable work before delivery; save and delivery failures did not claim completion")
}
