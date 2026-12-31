package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/vietbui/chat-quality-agent/agents/agentstest"
	"github.com/vietbui/chat-quality-agent/casework"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestZaloOAHandsOffConfirmedERPRefusalWithSavedWork(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatal(err)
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
	oldDB, oldRedis, oldTrack := db.DB, db.RedisClient, trackZaloOAWork
	db.DB, db.RedisClient = database, client
	t.Cleanup(func() {
		db.DB, db.RedisClient, trackZaloOAWork = oldDB, oldRedis, oldTrack
		_ = client.Close()
		_ = pool.Close()
	})

	const key = "0123456789abcdef0123456789abcdef"
	const question = "Kính âm MX702 giá bán lẻ bao nhiêu ạ?"
	credentials, err := pkg.Encrypt([]byte(`{"access_token":"fixture","oa_id":"oa","app_id":"app"}`), key)
	if err != nil {
		t.Fatal(err)
	}
	suffix := uuid.NewString()
	channel := models.Channel{ID: suffix, TenantID: "fixture-tenant", ChannelType: "zalo_oa",
		IsActive: true, AutoReplyEnabled: true, CredentialsEncrypted: credentials,
		Metadata: `{"session_keyword":"Chào Bull","unanswered_handover_enabled":true,"handover_alert_group_id":"management"}`}
	source := models.CRMGroup{ID: "customer-chat", TenantID: channel.TenantID, ChannelID: channel.ID,
		ZaloGroupID: "customer-chat-" + suffix, CustomerCode: "S084"}
	manager := models.CRMGroup{ID: "management", TenantID: channel.TenantID, ChannelID: channel.ID,
		ZaloGroupID: "staff-chat-" + suffix}
	err = database.Callback().Query().After("gorm:query").Register("test:oa-erp-handoff", func(tx *gorm.DB) {
		if agentstest.Serve(tx, channel.TenantID, "") {
			return
		}
		switch row := tx.Statement.Dest.(type) {
		case *[]models.Channel:
			*row = []models.Channel{channel}
		case *models.Channel:
			*row = channel
		case *[]string:
			switch tx.Statement.Table {
			case "zalo_customers":
				*row = []string{"customer"}
			case "crm_group_customer_codes", "zalo_customer_codes":
				*row = []string{source.CustomerCode}
			}
		case *models.CRMGroup:
			*row = source
			if slices.Contains(tx.Statement.Vars, any(manager.ID)) {
				*row = manager
			}
		case *[]models.CRMGroup:
			*row = []models.CRMGroup{source}
		case *models.ZaloWhitelist:
			_ = tx.AddError(gorm.ErrRecordNotFound)
		case *models.ZaloCustomer:
			*row = models.ZaloCustomer{ID: "customer", Status: "approved", CustomerCode: source.CustomerCode}
		case *int64:
			if tx.Statement.Table == "crm_group_customers" {
				*row = 1
				tx.RowsAffected = 1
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
	const workRef = "saved-work"
	var outgoing = map[string]string{}
	activeQuestion := question
	var denied, catalogImageMiss, productHandover, saveFailed bool
	var catalogImageMissReceipts int
	var tracked []engine.InternalWorkTurn
	const supplyAction = "Kiểm tra mũ nhỏ đúng cỡ cho mèo hoặc nhờ thu mua tìm mẫu phù hợp."
	productReceipt := "T123456789012"
	trackZaloOAWork = func(_ context.Context, turn engine.InternalWorkTurn) (casework.Result, error) {
		tracked = append(tracked, turn)
		if saveFailed {
			return casework.Result{}, errors.New("fixture database unavailable")
		}
		work := models.CustomerCase{ID: "work", WorkRef: workRef}
		if productHandover {
			work.ReceiptCode = &productReceipt
		}
		return casework.Result{Work: work, Event: models.CustomerCaseEvent{ID: "saved-event", CaseID: "work", Kind: "opened"}}, nil
	}
	transport := http.DefaultTransport
	http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host + req.URL.Path {
		case "langflow.test/api/v1/run/public":
			permissions, verifyErr := engine.VerifyPermissionToken(req.Header.Get("X-Langflow-Global-Var-ERP_PERMISSION_TOKEN"), key)
			if verifyErr != nil || permissions.ERPReadAttemptID == "" || permissions.ZaloGroupID != source.ZaloGroupID {
				t.Fatalf("expected an opted-in signed OA customer attempt, got %+v, %v", permissions, verifyErr)
			}
			if denied {
				engine.RecordZaloERPReadOutcome(req.Context(), permissions, "search_products", activeQuestion, true)
			}
			reply := modelReply
			if catalogImageMiss {
				engine.RecordUnansweredLookup(req.Context(), permissions)
				engine.RecordZaloProductLookupMiss(req.Context(), permissions)
				catalogImageMissReceipts++
				reply = engine.HumanReviewMarker
			}
			if productHandover {
				reply = engine.HumanReviewMarker + "\n" + engine.ZaloProductRequestPrefix + " " + supplyAction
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
			outgoing[outbound.Recipient.GroupID] += outbound.Message.Text
			body = fmt.Sprintf(`{"error":0,"data":{"group_id":%q,"message_id":"outbound-fixture"}}`, outbound.Recipient.GroupID)
		default:
			return nil, fmt.Errorf("unexpected fixture request: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })
	cfg := &config.Config{EncryptionKey: key, RedisURL: "redis://" + addr, LangflowAPIURL: "https://langflow.test", LangflowPublicFlowID: "public", ChatbotSessionTimeout: 15}
	handler := HandleZaloWebhookTask(cfg, engine.NewLangflowClient(cfg), nil)
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr})
	t.Cleanup(func() { _ = inspector.Close() })
	stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	runPayload := func(payload ZaloWebhookPayload) error {
		clear(outgoing)
		payload.AppID, payload.OAID, payload.Recipient.ID, payload.Timestamp = "app", "oa", source.ZaloGroupID, stamp
		var task *asynq.Task
		var err error
		if payload.CollectedTurn {
			task, err = newCollectedZaloWebhookTask(payload)
		} else {
			task, err = NewZaloWebhookTask(payload)
		}
		if err != nil {
			t.Fatal(err)
		}
		err = handler(t.Context(), task)
		select {
		case <-usageDone:
		case <-time.After(3 * time.Second):
			t.Fatal("the OA turn did not complete its model call")
		}
		return err
	}
	run := func(messageID string) error {
		return runPayload(zaloTurnTestPayload("user_send_group_text", "sender", messageID, "[@oa] "+question, true))
	}
	if err := run("ordinary"); err != nil || len(tracked) != 0 || outgoing[source.ZaloGroupID] != modelReply || outgoing[manager.ZaloGroupID] != "" {
		t.Fatalf("ordinary turn must not create permission work: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	denied, saveFailed = true, true
	if err := run("blocked"); err == nil || len(tracked) != 1 || len(outgoing) != 0 {
		t.Fatalf("failed write must retry without announcing a handover: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	saveFailed = false
	if err := run("blocked"); err != nil || len(tracked) != 2 || !strings.Contains(outgoing[manager.ZaloGroupID], "Việc #"+workRef) ||
		!strings.Contains(outgoing[manager.ZaloGroupID], engine.ZaloERPPermissionHandoverAction) ||
		outgoing[source.ZaloGroupID] != "" {
		t.Fatalf("blocked lookup must notify staff immediately and delay the customer message: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	first, replay := tracked[0], tracked[1]
	if !first.PermissionFollowUp || !first.Handover || first.Text != question || !slices.Contains(first.MessageIDs, "blocked") ||
		first.TurnID != replay.TurnID || first.Ref != replay.Ref {
		t.Fatalf("the retry must keep the stable source turn identity and permission flag: %+v then %+v", first, replay)
	}
	if task, err := inspector.GetTaskInfo("default", "zalo-scope-wait:"+first.TurnID); err != nil || task.Type != typeZaloScopeWait {
		t.Fatalf("permission wait was not scheduled after work was saved: task=%v err=%v", task, err)
	}

	const imageQuestion = "bên mình còn cái nón bảo hiểm nhỏ cho mèo nào như dzị ko?"
	previousDownload, previousDescribe := downloadImage, describeImage
	downloadImage = func(_ context.Context, url string) (ai.ImageInput, error) {
		return ai.ImageInput{MediaType: "image/jpeg", Data: []byte(url)}, nil
	}
	describeImage = func(context.Context, string, string, ai.ImageInput, string, bool) (string, error) {
		return "nón bảo hiểm trẻ em màu xanh đỏ vàng", nil
	}
	t.Cleanup(func() { downloadImage, describeImage = previousDownload, previousDescribe })
	denied, catalogImageMiss, activeQuestion = false, true, imageQuestion
	imagePayload := zaloTurnTestPayload("user_send_group_image", "sender", "s084-image", "[@oa] "+imageQuestion, true)
	imagePayload.CollectedTurn = true
	imagePayload.CollectedSessionID = engine.ResolveActiveSessionID(t.Context(), channel.ID, "sender", source.ZaloGroupID)
	imagePayload.Message.Attachments = []ZaloWebhookAttachment{{Type: "image"}}
	imagePayload.Message.Attachments[0].Payload.URL = "https://photo.zdn.vn/s084-helmet.jpg"
	if err := runPayload(imagePayload); err != nil || catalogImageMissReceipts != 1 || len(tracked) != 3 ||
		!tracked[2].Handover || tracked[2].PermissionFollowUp || !strings.Contains(tracked[2].Text, imageQuestion) ||
		!strings.Contains(outgoing[source.ZaloGroupID], "đã chuyển câu hỏi") ||
		!strings.Contains(outgoing[manager.ZaloGroupID], "Khách cần nhân viên hỗ trợ") ||
		!strings.Contains(outgoing[manager.ZaloGroupID], "Việc #"+workRef) ||
		!strings.Contains(outgoing[manager.ZaloGroupID], imageQuestion) || !strings.Contains(outgoing[manager.ZaloGroupID], "Mã KH: S084") {
		t.Fatalf("S084 image miss must acknowledge the customer and alert staff with the right action: receipts=%d tracked=%+v outgoing=%v err=%v",
			catalogImageMissReceipts, tracked, outgoing, err)
	}

	productHandover, catalogImageMiss = true, false
	if err := run("unverified-product-request"); err != nil || len(tracked) != 3 || outgoing[manager.ZaloGroupID] != "" ||
		strings.Contains(outgoing[source.ZaloGroupID], supplyAction) {
		t.Fatalf("model output alone must not open or expose work: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
	catalogImageMiss = true
	imagePayload.Message.MsgID = "s084-product-request"
	if err := runPayload(imagePayload); err != nil || catalogImageMissReceipts != 2 || len(tracked) != 4 ||
		!tracked[3].RequireWork || tracked[3].StaffAction != supplyAction ||
		!strings.Contains(outgoing[manager.ZaloGroupID], "Việc #"+productReceipt) ||
		!strings.Contains(outgoing[manager.ZaloGroupID], supplyAction) || strings.Contains(outgoing[source.ZaloGroupID], supplyAction) {
		t.Fatalf("verified product miss must save the request and send the real receipt to staff: tracked=%+v outgoing=%v err=%v", tracked, outgoing, err)
	}
}
