package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type confirmationDebtAdapter struct {
	messages []string
	groupID  string
	sendErr  error
}

func (*confirmationDebtAdapter) GroupMessageFollows(context.Context, string, string, string) (bool, error) {
	return false, errors.New("quoted replies should not require history")
}

func (a *confirmationDebtAdapter) SendGroupMessage(_ context.Context, groupID, text string) error {
	a.groupID = groupID
	a.messages = append(a.messages, text)
	return a.sendErr
}

func TestMySQLCloudifyReceiptConfirmationDebtReminder(t *testing.T) {
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	database, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal("connect to test MySQL")
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	previous := db.DB
	db.DB = database
	defer func() { db.DB = previous }()
	const key = "0123456789abcdef0123456789abcdef"
	t.Setenv("ENCRYPTION_KEY", key)
	t.Setenv("JWT_SECRET", key)
	t.Setenv("DB_PASSWORD", "fixture")
	if err := database.AutoMigrate(
		&models.Tenant{}, &models.Channel{}, &models.AppSetting{}, &models.Job{}, &models.CRMGroup{},
		&models.CRMGroupCustomer{}, &models.CRMGroupCustomerCode{}, &models.ZaloCustomer{}, &models.ZaloCustomerCode{},
		&models.ZaloWhitelist{}, &models.CRMGroupEmployee{}, &models.CloudifyOrderConfirmation{}, &models.CloudifyOrderSnapshot{}, &models.CachedCustomer{}, &models.NotificationLog{},
	); err != nil {
		t.Fatal(err)
	}

	// The tenant's AI reads the customer's "OK" (no keyword shortcut).
	approvalAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "openai/approval",
			"choices": []any{map[string]any{"message": map[string]any{"content": "CONFIRMED"}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 1},
		})
	}))
	defer approvalAI.Close()

	const modeOn, staffOnly = customerdebt.HoldModeOn, customerdebt.HoldModeStaffOnly
	for _, tc := range []struct {
		name, mode, approval, fallBack     string
		balance                            int
		foreignOrder, ledgerDown, sendDown bool
		unsafeStaffDestination             bool
		// unlinkedMember: a group member with no CRM link confirms for the
		// group's customer; staffSender: staff never confirm for the customer.
		unlinkedMember, staffSender              bool
		wantOrder, wantDebt, wantSend, wantStaff int32
	}{
		{name: "pending with overdue balance", mode: modeOn, approval: "1", balance: 1250000, wantOrder: 1, wantDebt: 1, wantSend: 1},
		{name: "missing approval uses live ERP field", mode: modeOn, fallBack: "1", balance: 1250000, wantOrder: 1, wantDebt: 1, wantSend: 1},
		{name: "fresh approved state wins over pending snapshot", mode: modeOn, approval: "2", balance: 1250000, wantOrder: 1},
		{name: "wrong ERP order identity", mode: modeOn, approval: "1", foreignOrder: true, balance: 1250000, wantOrder: 1},
		{name: "paid", mode: modeOn, approval: "1", wantOrder: 1, wantDebt: 1},
		{name: "ERP debt unavailable", mode: modeOn, approval: "1", ledgerDown: true, wantOrder: 1, wantDebt: 1},
		{name: "Zalo send fails", mode: modeOn, approval: "1", balance: 1250000, sendDown: true, wantOrder: 1, wantDebt: 1, wantSend: 1},
		{name: "staff only sends internally", mode: staffOnly, approval: "1", balance: 1250000, wantOrder: 1, wantDebt: 1, wantStaff: 1},
		{name: "staff only paid", mode: staffOnly, approval: "1", wantOrder: 1, wantDebt: 1},
		{name: "staff only already approved", mode: staffOnly, approval: "2", balance: 1250000, wantOrder: 1},
		{name: "staff only rejects customer group as alert destination", mode: staffOnly, approval: "1", balance: 1250000, unsafeStaffDestination: true, wantOrder: 1, wantDebt: 1},
		{name: "off", mode: customerdebt.HoldModeOff, approval: "1", balance: 1250000},
		{name: "unlinked group member confirms for the group's customer", mode: modeOn, approval: "1", balance: 1250000, unlinkedMember: true, wantOrder: 1, wantDebt: 1, wantSend: 1},
		{name: "staff reply is not the customer's confirmation", mode: modeOn, approval: "1", balance: 1250000, staffSender: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			tenant, at := pkg.NewUUID(), time.Now().UTC().Truncate(time.Millisecond)
			const staffGroupZaloID, staffToken = "staff-only-group", "staff-only-fixture-token"
			const orderCode, ma = "DH900042", "S084 - Fixture Shop"
			const orderID, customerERPID = 42, 84
			var orderCalls, debtCalls, fallbackCalls atomic.Int32
			erp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/web/session/authenticate":
					fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
				case "/rest_api/private/saorders/search":
					orderCalls.Add(1)
					var request map[string]string
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["SO_DON_HANG"] != orderCode {
						t.Errorf("order request = %v, %v", request, err)
					}
					id := orderID
					if tc.foreignOrder {
						id++
					}
					fmt.Fprintf(w, `{"code":200,"data":[{"id":%d,"SO_DON_HANG":%q,"TRANG_THAI":"0","TRANG_THAI_DUYET":%q,"MA_KHACH_HANG":[%d,"S084"]}]}`,
						id, orderCode, tc.approval, customerERPID)
				case "/web/dataset/call_kw/account.ex.don.dat.hang/read":
					fallbackCalls.Add(1)
					var request struct {
						Params struct {
							Args []json.RawMessage `json:"args"`
						} `json:"params"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Params.Args) != 2 ||
						string(request.Params.Args[0]) != "[42]" || string(request.Params.Args[1]) != `["TRANG_THAI_DUYET"]` {
						t.Errorf("invalid approval read: %+v, %v", request, err)
					}
					fmt.Fprintf(w, `{"result":[{"id":42,"TRANG_THAI_DUYET":%q}]}`, tc.fallBack)
				case "/rest_api/private/th_cong_no_phai_thu/search":
					debtCalls.Add(1)
					var request pkg.CloudifyCustomerDebtRequest
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.CustomerCodes != ma {
						t.Errorf("debt request = %+v, %v", request, err)
					}
					if tc.ledgerDown {
						http.Error(w, "fixture ERP unavailable", http.StatusServiceUnavailable)
						return
					}
					fmt.Fprintf(w, `{"code":200,"success":true,"count":1,"data":[{"MA_KHACH_HANG":%q,"NGAY_CHUNG_TU":"2020-01-01","HAN_TT":"2020-01-02","SO_DU":%d}]}`,
						ma, tc.balance)
				default:
					t.Errorf("unexpected ERP request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer erp.Close()

			var staffCalls atomic.Int32
			transport := http.DefaultTransport
			http.DefaultTransport = stockTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == strings.TrimPrefix(erp.URL, "http://") || req.URL.Host == strings.TrimPrefix(approvalAI.URL, "http://") {
					return transport.RoundTrip(req)
				}
				accessToken := req.Header["access_token"]
				if req.URL.Host != "openapi.zalo.me" || req.URL.Path != "/v3.0/oa/group/message" || len(accessToken) != 1 || accessToken[0] != staffToken {
					return nil, fmt.Errorf("unexpected HTTP endpoint or OA token: %s %s", req.Method, req.URL)
				}
				staffCalls.Add(1)
				var body struct {
					Recipient struct {
						GroupID string `json:"group_id"`
					} `json:"recipient"`
					Message struct {
						Text string `json:"text"`
					} `json:"message"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Recipient.GroupID != staffGroupZaloID ||
					!strings.Contains(body.Message.Text, orderCode) || !strings.Contains(body.Message.Text, "công nợ quá hạn") ||
					strings.Contains(body.Message.Text, "1.250.000") {
					t.Errorf("invalid staff warning: %+v, %v", body, err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"error":0,"data":{"message_id":"staff-notice"}}`))}, nil
			})
			defer func() { http.DefaultTransport = transport }()

			staffCredentials, err := pkg.Encrypt([]byte(`{"access_token":"`+staffToken+`"}`), key)
			if err != nil {
				t.Fatal(err)
			}
			staffOA := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "staff-oa",
				Name: "Staff OA", Metadata: "{}", CredentialsEncrypted: staffCredentials, IsActive: true}
			staffGroup := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: staffOA.ID,
				ZaloGroupID: staffGroupZaloID, Name: "Staff"}
			channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", ExternalID: "oa", Name: "Test OA", Metadata: "{}", CredentialsEncrypted: []byte("fixture")}
			group := models.CRMGroup{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloGroupID: "group", CustomerCode: ma}
			staffRecipient := staffGroup.ID
			if tc.unsafeStaffDestination {
				staffRecipient = group.ID
			}
			channel.Metadata = fmt.Sprintf(`{"handover_alert_group_id":%q}`, staffRecipient)
			customer := models.ZaloCustomer{ID: pkg.NewUUID(), TenantID: tenant, ZaloUserID: "customer", Name: "Fixture", CustomerCode: ma, Status: "approved"}
			deliveredAt := at.Add(-time.Minute)
			notice := models.CloudifyOrderConfirmation{ID: pkg.NewUUID(), TenantID: tenant, EventID: pkg.NewUUID(), GroupID: group.ID,
				ChannelID: channel.ID, ZaloGroupID: group.ZaloGroupID, OrderID: orderID, OrderCode: orderCode, CustomerCode: "S084",
				CustomerMA: ma, CustomerERPID: customerERPID, OutboundMessageID: "receipt", DeliveredAt: &deliveredAt}
			for _, row := range []any{
				&models.Tenant{ID: tenant, Name: "Test", Slug: tenant, Settings: "{}"}, &channel, &staffOA, &staffGroup, &group, &customer,
				&models.CRMGroupCustomer{GroupID: group.ID, ZaloCustomerID: customer.ID}, &notice,
				&models.CloudifyOrderSnapshot{TenantID: tenant, OrderID: orderID, OrderCode: orderCode, CustomerCode: "S084", CustomerERPID: customerERPID, Status: "0", ApprovalStatus: "1", FirstSeenAt: deliveredAt},
				&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: tenant, ERP_ID: customerERPID, MA: ma},
				&models.Job{ID: pkg.NewUUID(), TenantID: tenant, Name: "Debt", JobType: customerdebt.JobType, RulesConfig: `{"start_date":"2019-01-01","branch":"Fixture"}`, InputChannelIDs: "[]", Outputs: "[]"},
			} {
				if err := database.Create(row).Error; err != nil {
					t.Fatalf("seed %T: %v", row, err)
				}
			}
			for key, value := range map[string]string{
				"erp_api_url": erp.URL, "erp_api_username": "fixture", "erp_api_password": "fixture",
				"ai_prompt_order_debt_hold_closing":                          "Đơn hàng chưa được duyệt để soạn. Vui lòng thanh toán.\nSố tiền: {so_tien_qua_han}",
				ai.ProviderAPIKeySettingKey("openrouter"):                    "key",
				ai.ProviderBaseURLSettingKey("openrouter"):                   approvalAI.URL + "/v1",
				engine.AITaskModelSettingPrefix + engine.PromptOrderApproval: `{"provider":"openrouter","model":"openai/approval"}`,
			} {
				if err := database.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
					t.Fatal(err)
				}
			}
			settings := customerdebt.HoldSettings{Mode: tc.mode, MinOverdueDays: 99999, ExemptCustomerCodes: []string{ma}}
			if err := customerdebt.SaveHoldSettings(ctx, database, tenant, settings); err != nil {
				t.Fatal(err)
			}

			cfg, creds := &config.Config{EncryptionKey: key}, channels.ZaloOACredentials{OAId: "oa", AppID: "app"}
			payload := ZaloWebhookPayload{EventName: "user_send_group_text", AppID: "app", OAID: "oa",
				SignatureVerified: true, Timestamp: strconv.FormatInt(at.UnixMilli(), 10)}
			payload.Sender.ID, payload.Recipient.ID = customer.ZaloUserID, group.ZaloGroupID
			if tc.unlinkedMember {
				payload.Sender.ID = "unlinked-member"
			}
			if tc.staffSender {
				payload.Sender.ID = "staff-member"
				staff := models.ZaloWhitelist{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ZaloUserID: "staff-member", Name: "Staff", Status: "active"}
				if err := database.Create(&staff).Error; err != nil {
					t.Fatal(err)
				}
			}
			payload.Message.Text, payload.Message.MsgID, payload.Message.QuoteMsgID = "OK", "reply", "receipt"
			adapter := &confirmationDebtAdapter{}
			if tc.sendDown {
				adapter.sendErr = errors.New("fixture Zalo unavailable")
			}
			for range 2 {
				if handled, err := captureOrderConfirmation(ctx, cfg, payload, &channel, &group, creds, adapter); err != nil || handled == tc.staffSender {
					t.Fatalf("handled = %v, err = %v", handled, err)
				}
			}
			var stored models.CloudifyOrderConfirmation
			if tc.staffSender {
				if err := database.First(&stored, "id = ?", notice.ID).Error; err != nil || stored.ConfirmedAt != nil || len(adapter.messages) != 0 {
					t.Fatalf("staff reply confirmed the order: %+v, %v", stored, err)
				}
				return
			}
			if err := database.First(&stored, "id = ?", notice.ID).Error; err != nil || stored.ConfirmedAt == nil || stored.MessageID != "reply" {
				t.Fatalf("confirmation was not saved: %+v, %v", stored, err)
			}
			if got := int32(len(adapter.messages)); orderCalls.Load() != tc.wantOrder || debtCalls.Load() != tc.wantDebt ||
				got != tc.wantSend || staffCalls.Load() != tc.wantStaff {
				t.Fatalf("order reads=%d, debt reads=%d, customer sends=%d, staff sends=%d", orderCalls.Load(), debtCalls.Load(), got, staffCalls.Load())
			}
			if tc.wantStaff > 0 {
				var log models.NotificationLog
				if err := database.Where("tenant_id = ? AND job_id = ? AND source = ?", tenant, notice.ID, "order_confirm_debt").Take(&log).Error; err != nil ||
					log.Status != "sent" || log.Recipient != staffGroup.ID {
					t.Fatalf("receipt staff notification status=%q recipient=%q err=%v", log.Status, log.Recipient, err)
				}
			}
			if tc.fallBack != "" && fallbackCalls.Load() != 1 {
				t.Fatalf("approval fallback calls = %d", fallbackCalls.Load())
			}
			for _, message := range adapter.messages {
				if adapter.groupID != group.ZaloGroupID || !strings.Contains(message, orderCode) ||
					!strings.Contains(message, "chưa được duyệt để soạn. Vui lòng thanh toán.") || strings.Contains(message, "1.250.000") {
					t.Fatalf("invalid customer reminder %q for group %s", message, adapter.groupID)
				}
			}
		})
	}
}
