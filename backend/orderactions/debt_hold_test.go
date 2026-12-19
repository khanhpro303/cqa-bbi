package orderactions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestCreateClosingUsesSavedDebtHold(t *testing.T) {
	encoded, err := json.Marshal(customerdebt.Hold{
		Mode: customerdebt.HoldModeOn, Blocked: true, OverdueAmount: 125000000,
	})
	if err != nil {
		t.Fatal(err)
	}
	savedDecision := string(encoded)
	const warning = "Anh/chị đang có công nợ quá hạn, đơn hàng chưa được duyệt để soạn. Vui lòng thanh toán."
	for _, cartID := range []string{"", "cart"} {
		action := models.OrderAction{
			Kind: KindCreate, Status: StatusDone, AgentType: "public", CustomerCode: "S001",
			DebtHold: &savedDecision, CartID: cartID, DebtAmountVisible: true,
		}
		for _, row := range []struct {
			hidden        bool
			visibleAmount bool
		}{{true, false}, {false, true}} {
			got := doneText(action, "CQA-001", row.hidden)
			if !strings.Contains(got, warning) || !strings.Contains(got, "CQA-001") ||
				strings.Contains(got, "1.250.000") != row.visibleAmount || strings.Contains(got, "bên em sẽ xử lý") {
				t.Fatalf("cart=%q hidden=%v closing=%q", cartID, row.hidden, got)
			}
		}
		action.AgentType = "private"
		if got := doneText(action, "CQA-001", false); strings.Contains(got, warning) {
			t.Fatalf("private draft sent a customer payment request: %q", got)
		}
		action.AgentType = "public"
		action.DebtAmountVisible = false
		if got := doneText(action, "CQA-001", false); strings.Contains(got, "1.250.000") {
			t.Fatalf("without debt permission exposed the amount: %q", got)
		}
	}
}

func TestOrderDebtHoldTemplateRedactsUnguardedFinancialPlaceholders(t *testing.T) {
	tpl := "Có công nợ quá hạn.\nSố dư {so_tien_qua_han}.\n{so_ngay_qua_han} ngày, hạn {han_cu_nhat}.\nTài khoản {tai_khoan_ck}."
	got := engine.FillOrderDebtHoldTemplate(tpl, "CQA-001", "S001", customerdebt.Hold{}, false, "")
	if got != "Có công nợ quá hạn." {
		t.Errorf("got %q", got)
	}
}

func TestCommitApprovalChecksCurrentDebt(t *testing.T) {
	testDatabase(t)
	if err := db.DB.AutoMigrate(&models.Job{}); err != nil {
		t.Fatal(err)
	}
	const customerMA = "KH125 - Exact Shop"
	var ledgerMode atomic.Int32
	var reportCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/th_cong_no_phai_thu/search":
			reportCalls.Add(1)
			var request pkg.CloudifyCustomerDebtRequest
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil || request.CustomerCodes != customerMA {
				t.Errorf("bad report request %#v, %v", request, err)
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			date, balance := `"2020-01-01"`, 1500
			switch ledgerMode.Load() {
			case 1:
				date = "false"
			case 2:
				balance = 0
			case 3:
				http.Error(w, "fixture offline", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, `{"code":200,"success":true,"count":1,"data":[{"MA_KHACH_HANG":%q,"HAN_TT":%s,"SO_DU":%d}]}`, customerMA, date, balance)
		default:
			t.Errorf("unexpected Cloudify endpoint %s", req.URL.Path)
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	if err := db.DB.Create(&models.Tenant{ID: "tenant", Name: "Fixture", Slug: "fixture", Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Job{
		ID: "job", TenantID: "tenant", JobType: customerdebt.JobType, Name: "Debt", InputChannelIDs: "[]", Outputs: "[]",
		RulesConfig: `{"start_date":"2019-01-01","branch":"Fixture"}`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"erp_api_url": server.URL, "erp_api_username": "user", "erp_api_password": "fixture"} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: "tenant", SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	settings := customerdebt.HoldSettings{
		Mode: customerdebt.HoldModeOn, MinOverdueDays: 9999, MinOverdueAmount: 900000000,
		ExemptCustomerCodes: []string{customerMA},
	}
	if err := customerdebt.SaveHoldSettings(ctx, db.DB, "tenant", settings); err != nil {
		t.Fatal(err)
	}
	const success = `{"code":200,"data":{"id":25458,"MA_HOA_DON":"CQA-260101-ABCDEF","TRANG_THAI_DUYET":"2"}}`
	for _, tc := range []struct {
		name       string
		mode       int32
		customerMA string
		status     string
		writes     int
	}{
		{"overdue despite notice exemption and thresholds", 0, customerMA, StatusDebtHold, 0},
		{"due date unavailable", 1, customerMA, StatusDebtUnverified, 0},
		{"paid since prior attempt", 2, customerMA, StatusDone, 1},
		{"cloudify offline", 3, customerMA, StatusDebtUnverified, 0},
		{"legacy draft missing exact MA", 2, "", StatusDebtUnverified, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ledgerMode.Store(tc.mode)
			action := draft(t, KindApprove)
			if tc.customerMA != "" {
				if err := db.DB.Model(action).Update("customer_erp_ma", tc.customerMA).Error; err != nil {
					t.Fatal(err)
				}
			}
			writer := &fakeWriter{response: success}
			outcome, err := Commit(ctx, action.ID, action.ZaloUserID, writer, allowCommit)
			if err != nil || outcome.Status != tc.status || writer.calls != tc.writes {
				t.Fatalf("outcome=%+v error=%v writes=%d", outcome, err, writer.calls)
			}
			var persisted models.OrderAction
			if err := db.DB.First(&persisted, "id = ?", action.ID).Error; err != nil {
				t.Fatal(err)
			}
			if persisted.Status != tc.status || ConfirmedDraftReply(persisted) != outcome.Message {
				t.Fatalf("stored status=%s replay=%q outcome=%+v", persisted.Status, ConfirmedDraftReply(persisted), outcome)
			}
		})
	}
	if got := reportCalls.Load(); got != 4 {
		t.Errorf("expected four fresh Cloudify debt checks, got %d", got)
	}
}

func TestConfirmCreateRefreshesDebt(t *testing.T) {
	testDatabase(t)
	ctx := t.Context()
	if err := db.DB.AutoMigrate(&models.Job{}); err != nil {
		t.Fatal(err)
	}
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		client := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
		if err := client.Ping(ctx).Err(); err != nil {
			t.Fatal(err)
		}
		old := db.RedisClient
		db.RedisClient = client
		t.Cleanup(func() {
			db.RedisClient = old
			_ = client.Close()
		})
	}
	var balance atomic.Int32
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/th_cong_no_phai_thu/search":
			calls.Add(1)
			var request pkg.CloudifyCustomerDebtRequest
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil || !strings.HasSuffix(request.CustomerCodes, " - Exact Shop") {
				t.Errorf("bad report request %#v, %v", request, err)
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			current := balance.Load()
			if current < 0 {
				http.Error(w, "fixture offline", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, `{"code":200,"success":true,"count":1,"data":[{"MA_KHACH_HANG":%q,"HAN_TT":"2020-01-01","SO_DU":%d}]}`, request.CustomerCodes, current)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	const tenant = "create-refresh-test"
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "Fixture", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Job{
		ID: "job", TenantID: tenant, JobType: customerdebt.JobType, Name: "Debt", InputChannelIDs: "[]", Outputs: "[]",
		RulesConfig: `{"start_date":"2019-01-01","branch":"Fixture"}`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"erp_api_url": server.URL, "erp_api_username": "user", "erp_api_password": "fixture"} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := customerdebt.SaveHoldSettings(ctx, db.DB, tenant, customerdebt.HoldSettings{Mode: customerdebt.HoldModeOn}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name           string
		draft, current int32
		held           bool
		reason         string
	}{
		{"paid before confirmation", 1500, 0, false, customerdebt.HoldReasonUnderThreshold},
		{"still overdue", 1500, 1200, true, customerdebt.HoldReasonOverdueDebt},
		{"new overdue", 0, 1500, true, customerdebt.HoldReasonOverdueDebt},
		{"could not recheck", 1500, -1, false, customerdebt.HoldReasonERPError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			customerCode := pkg.NewUUID()[:8]
			ma := customerCode + " - Exact Shop"
			balance.Store(tc.draft)
			preview, err := customerdebt.CheckHold(ctx, db.DB, tenant, "", ma)
			if err != nil || preview.Blocked != (tc.draft > 0) {
				t.Fatalf("draft-time hold = %+v, err = %v", preview, err)
			}
			balance.Store(tc.current)
			before := calls.Load()
			if db.RedisClient != nil {
				cached, err := customerdebt.CheckHold(ctx, db.DB, tenant, "", ma)
				if err != nil || cached.Blocked != preview.Blocked || calls.Load() != before {
					t.Fatalf("expected old result in Redis before confirmation, got %+v, err = %v", cached, err)
				}
			}
			const customerNote = "Giao buổi sáng"
			draftNote, wantNote := customerNote, customerNote
			if preview.Blocked {
				draftNote += " " + DebtHoldOrderNote
			}
			if tc.held {
				wantNote += " " + DebtHoldOrderNote
			}
			snapshot, err := json.Marshal(preview)
			if err != nil {
				t.Fatal(err)
			}
			saved := string(snapshot)
			action := &models.OrderAction{
				TenantID: tenant, Kind: KindCreate, WorkKey: "zalo_session:c:u", ZaloUserID: "u",
				AgentType: "public", CustomerCode: customerCode, CustomerERPMA: ma, DebtHold: &saved,
				Payload: fmt.Sprintf(`{"DON_DAT_HANG_CHI_TIET":[{"MA_HANG":"SKU1","GHI_CHU":%q},{"MA_HANG":"SKU2","GHI_CHU":"Giao chung"}]}`, draftNote),
			}
			if err := Save(ctx, action); err != nil {
				t.Fatal(err)
			}
			writer := &fakeWriter{response: `{"code":200,"data":{"id":1,"MA_HOA_DON":"CQA-TEST","TRANG_THAI_DUYET":"1"}}`}
			outcome, err := Commit(ctx, action.ID, "u", writer, allowCommit)
			if err != nil || outcome.Status != StatusDone || writer.calls != 1 || writer.endpoint != "saorders/create" || calls.Load() != before+1 {
				t.Fatalf("outcome = %+v, err = %v, writes = %d, Cloudify debt reads = %d", outcome, err, writer.calls, calls.Load()-before)
			}
			if strings.Contains(outcome.Message, "Vui lòng thanh toán") != tc.held {
				t.Errorf("unexpected closing message: %q", outcome.Message)
			}
			lines := writer.body.(map[string]any)["DON_DAT_HANG_CHI_TIET"].([]any)
			if lines[0].(map[string]any)["GHI_CHU"] != wantNote || lines[1].(map[string]any)["GHI_CHU"] != "Giao chung" {
				t.Errorf("unexpected order line notes: %#v", lines)
			}
			var persisted models.OrderAction
			if err := db.DB.First(&persisted, "id = ?", action.ID).Error; err != nil {
				t.Fatal(err)
			}
			if hold := debtHold(&persisted); hold.Blocked != tc.held || hold.Reason != tc.reason {
				t.Errorf("unexpected stored result: %+v", hold)
			}
			if replay := ConfirmedDraftReply(persisted); replay != outcome.Message {
				t.Errorf("reply was %q, replay was %q", outcome.Message, replay)
			}
		})
	}
}
