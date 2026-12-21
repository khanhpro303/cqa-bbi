package orderactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestParsePaymentReport(t *testing.T) {
	for _, tc := range []struct {
		text, code string
		ok         bool
	}{
		{"Đã thanh toán", "", true},
		{"Dạ em đã chuyển khoản rồi ạ!", "", true},
		{"da thanh toan CQA-261208-AB1234", "CQA-261208-AB1234", true},
		{"chị đã thanh toán đơn ĐH003 ạ", "ĐH003", true},
		{"đã thanh toán chưa", "", false},
		{"đã thanh toán?", "", false},
		{"chưa thanh toán", "", false},
		{"đã thanh toán một phần", "", false},
		{"đã thanh toán 100000", "", false},
		{"trưa nay sẽ thanh toán", "", false},
		{"ok", "", false},
	} {
		code, ok := ParsePaymentReport(tc.text)
		if code != tc.code || ok != tc.ok {
			t.Errorf("ParsePaymentReport(%q) = %q, %v", tc.text, code, ok)
		}
	}
}

func TestParsePaymentApprovalConfirmation(t *testing.T) {
	const code = "CQA-261208-AB1234"
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"XÁC NHẬN DUYỆT " + code, true},
		{"xac nhan duyet " + code, true},
		{"XÁC NHẬN DUYỆT", false},
		{"XÁC NHẬN " + code, false},
		{"XÁC NHẬN DUYỆT " + code + "?", false},
		{"XÁC NHẬN DUYỆT " + code + " CQA-261208-AB5678", false},
		{"chưa xác nhận duyệt " + code, false},
		{"đã thanh toán " + code, false},
	} {
		got, ok := ParsePaymentApprovalConfirmation(tc.text)
		if ok != tc.ok || ok && !strings.EqualFold(got, code) {
			t.Errorf("ParsePaymentApprovalConfirmation(%q) = %q, %v", tc.text, got, ok)
		}
	}
}

func TestCheckReportedPaymentForHeldOrder(t *testing.T) {
	testDatabase(t)
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("payment integration requires TEST_REDIS_ADDR")
	}
	ctx := t.Context()
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	oldRedis := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = oldRedis
		_ = client.Close()
	})
	if err := db.DB.AutoMigrate(&models.Job{}, &models.NotificationLog{}, &models.CRMGroupOwner{}, &models.ZaloCustomer{}); err != nil {
		t.Fatal(err)
	}

	const customerMA = "S001 - Exact Shop"
	var balance, approval, secondApproval, reportReads atomic.Int32
	var customerMismatch, orderReassigned atomic.Bool
	approval.Store(1)
	secondApproval.Store(1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/web/session/authenticate":
			fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/saorders/search":
			var query map[string]string
			if err := json.NewDecoder(req.Body).Decode(&query); err != nil || query["SO_DON_HANG"] == "" {
				t.Errorf("bad order search %v, %v", query, err)
				http.Error(w, "bad order", http.StatusBadRequest)
				return
			}
			id := 12
			if strings.HasSuffix(query["SO_DON_HANG"], "5678") {
				id = 13
			} else if orderReassigned.Load() {
				id = 14
			}
			customer := "S001"
			if customerMismatch.Load() {
				customer = "S001 - Different Shop"
			}
			fmt.Fprintf(w, `{"code":200,"count":2,"data":[{"id":11,"MA_HOA_DON":"OTHER","MA_KHACH_HANG":"OTHER"},{"id":%d,"MA_HOA_DON":%q,"MA_KHACH_HANG":[22,%q],"TRANG_THAI":"0"}]}`, id, query["SO_DON_HANG"], customer)
		case "/web/dataset/call_kw/account.ex.don.dat.hang/read":
			fmt.Fprintf(w, `{"result":[{"id":12,"TRANG_THAI_DUYET":"%d"},{"id":13,"TRANG_THAI_DUYET":"%d"},{"id":14,"TRANG_THAI_DUYET":"1"}]}`, approval.Load(), secondApproval.Load())
		case "/rest_api/private/th_cong_no_phai_thu/search":
			reportReads.Add(1)
			var query pkg.CloudifyCustomerDebtRequest
			if err := json.NewDecoder(req.Body).Decode(&query); err != nil || query.CustomerCodes != customerMA {
				t.Errorf("bad debt search %#v, %v", query, err)
				http.Error(w, "bad debt query", http.StatusBadRequest)
				return
			}
			if balance.Load() < 0 {
				http.Error(w, "offline", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, `{"code":200,"success":true,"count":1,"data":[{"MA_KHACH_HANG":%q,"HAN_TT":"2020-01-01","SO_DU":%d}]}`, customerMA, balance.Load())
		default:
			t.Errorf("unexpected Cloudify operation %q", req.URL.Path)
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	tenant := pkg.NewUUID()
	if err := db.DB.Create(&models.Tenant{ID: tenant, Name: "Fixture", Slug: tenant, Settings: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.Job{ID: pkg.NewUUID(), TenantID: tenant, JobType: customerdebt.JobType,
		Name: "Debt", InputChannelIDs: "[]", Outputs: "[]", RulesConfig: `{"start_date":"2019-01-01","branch":"Fixture"}`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{"erp_api_url": server.URL, "erp_api_username": "fixture", "erp_api_password": "fixture"} {
		if err := db.DB.Create(&models.AppSetting{ID: pkg.NewUUID(), TenantID: tenant, SettingKey: key, ValuePlain: value}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := customerdebt.SaveHoldSettings(ctx, db.DB, tenant, customerdebt.HoldSettings{Mode: customerdebt.HoldModeOn}); err != nil {
		t.Fatal(err)
	}
	oldResolve := resolveDebtHoldAlertDestination
	t.Cleanup(func() { resolveDebtHoldAlertDestination = oldResolve })
	resolveDebtHoldAlertDestination = func(context.Context, models.OrderAction) (debtHoldAlertDestination, error) {
		t.Error("approval confirmation must not hand off to staff")
		return debtHoldAlertDestination{}, fmt.Errorf("unexpected staff handoff")
	}

	now := time.Now()
	confirmedAt := now.Add(-time.Minute)
	held := `{"mode":"on","blocked":true,"overdue_amount":1500}`
	action := models.OrderAction{
		ID: pkg.NewUUID(), TenantID: tenant, ChannelID: "channel", WorkKey: "customer-chat", ZaloUserID: "sender", ZaloGroupID: "group",
		Kind: KindCreate, Status: StatusDone, AgentType: "public", OrderCode: "CQA-261208-AB1234", CustomerCode: "S001",
		CustomerERPMA: customerMA, DebtHold: &held, ConfirmedAt: &confirmedAt, ExpiresAt: confirmedAt,
	}
	if err := db.DB.Create(&action).Error; err != nil {
		t.Fatal(err)
	}
	// The surface's ERP check (ERP on, order_create own), answered in turn.
	erpAnswers := []bool{true}
	erpAllowed := func(answers ...bool) { erpAnswers = answers }
	chat := PaymentReportChat{TenantID: tenant, ChannelID: action.ChannelID, WorkKey: action.WorkKey, SenderID: action.ZaloUserID,
		GroupID: action.ZaloGroupID, CustomerCodes: []string{customerMA}, SentAt: now,
		Allowed: func(context.Context) (bool, error) {
			answer := erpAnswers[0]
			if len(erpAnswers) > 1 {
				erpAnswers = erpAnswers[1:]
			}
			return answer, nil
		}}
	// The live group policy (engine.ZaloGroupCustomerNow has its own test).
	oldGroupCustomerNow := groupCustomerNow
	t.Cleanup(func() { groupCustomerNow = oldGroupCustomerNow })
	stillCustomer := func(answers ...bool) {
		groupCustomerNow = func(context.Context, string, string, string, string, string, []string) (bool, error) {
			answer := answers[0]
			if len(answers) > 1 {
				answers = answers[1:]
			}
			return answer, nil
		}
	}
	stillCustomer(true)
	expect := func(chat PaymentReportChat, code, want string, reads int32) string {
		t.Helper()
		before := reportReads.Load()
		reply, handled := CheckReportedPayment(ctx, chat, code, "")
		if !handled || !strings.Contains(reply, want) || reportReads.Load() != before+reads {
			t.Fatalf("reply = %q, handled = %v, debt reads = %d, want %q with %d reads", reply, handled, reportReads.Load()-before, want, reads)
		}
		return reply
	}
	freshMessage := func(chat PaymentReportChat) PaymentReportChat {
		chat.SentAt = time.Now().Add(time.Second)
		return chat
	}
	other := chat
	other.SenderID = "other"
	expect(other, action.OrderCode, "chưa tìm thấy đơn này", 0)
	other = chat
	other.CustomerCodes = []string{"S999"}
	expect(other, action.OrderCode, "chưa tìm thấy đơn này", 0)
	other = chat
	other.SentAt = confirmedAt.Add(-time.Second)
	expect(other, action.OrderCode, "chưa tìm thấy đơn này", 0)
	customerMismatch.Store(true)
	expect(chat, action.OrderCode, "chưa xác minh được công nợ", 0)
	customerMismatch.Store(false)

	balance.Store(1500)
	reply := expect(chat, "", "công nợ quá hạn", 1)
	if strings.Contains(reply, "XÁC NHẬN DUYỆT") {
		t.Fatalf("past-due account was prompted to confirm: %q", reply)
	}
	balance.Store(-1)
	expect(chat, "", "chưa xác minh được công nợ", 1)
	balance.Store(0)
	reply = expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)
	if !strings.Contains(reply, action.OrderCode) {
		t.Fatalf("single-order prompt omitted the order code: %q", reply)
	}
	if ttl, err := client.PTTL(ctx, paymentApprovalOfferKey(chat)).Result(); err != nil || ttl <= 0 || ttl > DraftTTL {
		t.Fatalf("approval offer TTL = %s, err = %v", ttl, err)
	}

	writer := &fakeWriter{response: fmt.Sprintf(`{"code":200,"data":{"id":12,"MA_HOA_DON":%q,"TRANG_THAI_DUYET":"2"}}`, action.OrderCode)}
	newWriter := func() (Writer, error) { return writer, nil }
	// A sender who no longer speaks for the group's customer (now staff, the
	// group or channel changed) is dropped before Cloudify is read or written.
	stillCustomer(false)
	before := reportReads.Load()
	if reply, handled := CheckReportedPayment(ctx, freshMessage(chat), "", ""); !handled || reply != "" || reportReads.Load() != before {
		t.Fatalf("report after the sender's group role changed: reply=%q handled=%v reads=%d", reply, handled, reportReads.Load()-before)
	}
	if reply, handled := ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter); !handled || reply != "" || writer.calls != 0 {
		t.Fatalf("approval after the sender's group role changed: reply=%q handled=%v writes=%d", reply, handled, writer.calls)
	}
	// The group policy could not be read (a database error): the requester
	// is asked to try again, before Cloudify is read or written.
	groupCustomerNow = func(context.Context, string, string, string, string, string, []string) (bool, error) {
		return false, errors.New("injected database error")
	}
	before = reportReads.Load()
	if reply, handled := CheckReportedPayment(ctx, freshMessage(chat), "", ""); !handled || reply != PaymentCheckUnavailable || reportReads.Load() != before {
		t.Fatalf("report with an unreadable group policy: reply=%q handled=%v reads=%d", reply, handled, reportReads.Load()-before)
	}
	if reply, handled := ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter); !handled || reply != PaymentCheckUnavailable || writer.calls != 0 {
		t.Fatalf("approval with an unreadable group policy: reply=%q handled=%v writes=%d", reply, handled, writer.calls)
	}
	// The role changes while Cloudify is read: nothing found is shown or
	// offered, and no approval is written.
	stillCustomer(true, false)
	if err := client.Del(ctx, paymentApprovalOfferKey(chat)).Err(); err != nil {
		t.Fatal(err)
	}
	before = reportReads.Load()
	if reply, handled := CheckReportedPayment(ctx, freshMessage(chat), "", ""); !handled || reply != "" || reportReads.Load() != before+1 {
		t.Fatalf("report shown after the role changed during the Cloudify read: reply=%q handled=%v reads=%d", reply, handled, reportReads.Load()-before)
	}
	if n, err := client.Exists(ctx, paymentApprovalOfferKey(chat)).Result(); err != nil || n != 0 {
		t.Fatalf("offer saved after the role changed: %d %v", n, err)
	}
	stillCustomer(true)
	expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)
	stillCustomer(true, false)
	if reply, handled := ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter); !handled || reply != "" || writer.calls != 0 {
		t.Fatalf("approval written after the role changed during the Cloudify read: reply=%q handled=%v writes=%d", reply, handled, writer.calls)
	}
	// The declined approval was never sent, so a fresh offer can approve.
	stillCustomer(true)
	expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)
	// ERP is switched off for the requester while Cloudify is read: nothing
	// read is offered, and no approval is written.
	erpAllowed(true, false)
	before = reportReads.Load()
	if reply, handled := CheckReportedPayment(ctx, freshMessage(chat), "", ""); !handled || reply != "" || reportReads.Load() != before+1 {
		t.Fatalf("report shown after ERP was switched off: reply=%q handled=%v reads=%d", reply, handled, reportReads.Load()-before)
	}
	erpAllowed(true)
	expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)
	erpAllowed(true, true, false)
	if reply, handled := ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter); !handled || reply != "" || writer.calls != 0 {
		t.Fatalf("approval written after ERP was switched off: reply=%q handled=%v writes=%d", reply, handled, writer.calls)
	}
	erpAllowed(true)
	expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)
	other = freshMessage(chat)
	other.SenderID = "other"
	ConfirmReportedPayment(ctx, other, action.OrderCode, "", newWriter)
	other = freshMessage(chat)
	other.GroupID = "other-group"
	ConfirmReportedPayment(ctx, other, action.OrderCode, "", newWriter)
	other = freshMessage(chat)
	other.CustomerCodes = []string{"S999"}
	ConfirmReportedPayment(ctx, other, action.OrderCode, "", newWriter)
	ConfirmReportedPayment(ctx, chat, action.OrderCode, "", newWriter)
	ConfirmReportedPayment(ctx, freshMessage(chat), "CQA-261208-UNRELATED", "", newWriter)
	if writer.calls != 0 {
		t.Fatalf("foreign, stale or unoffered approval sent %d writes", writer.calls)
	}
	orderReassigned.Store(true)
	reply, handled := ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter)
	orderReassigned.Store(false)
	if !handled || !strings.Contains(reply, "chưa xác minh được") || writer.calls != 0 {
		t.Fatalf("approval for a replacement Cloudify ID: reply=%q handled=%v writes=%d", reply, handled, writer.calls)
	}
	if err := customerdebt.SaveHoldSettings(ctx, db.DB, tenant, customerdebt.HoldSettings{Mode: customerdebt.HoldModeOff}); err != nil {
		t.Fatal(err)
	}
	reply, handled = ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter)
	if !handled || !strings.Contains(reply, "chưa xác minh được công nợ") || writer.calls != 0 {
		t.Fatalf("disabled customer approval: reply=%q handled=%v writes=%d", reply, handled, writer.calls)
	}
	if err := customerdebt.SaveHoldSettings(ctx, db.DB, tenant, customerdebt.HoldSettings{Mode: customerdebt.HoldModeOn}); err != nil {
		t.Fatal(err)
	}
	expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)

	balance.Store(1500)
	before = reportReads.Load()
	reply, handled = ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter)
	if !handled || !strings.Contains(reply, "công nợ quá hạn") || writer.calls != 0 || reportReads.Load() <= before {
		t.Fatalf("past-due balance reintroduced after prompt: reply=%q handled=%v writes=%d", reply, handled, writer.calls)
	}

	second := action
	second.ID, second.OrderCode = pkg.NewUUID(), "CQA-261208-AB5678"
	secondConfirmedAt := confirmedAt.Add(-time.Minute)
	second.ConfirmedAt = &secondConfirmedAt
	if err := db.DB.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	reply = expect(freshMessage(chat), "", "công nợ quá hạn", 1)
	if strings.Contains(reply, "XÁC NHẬN DUYỆT") || strings.Contains(reply, second.OrderCode) {
		t.Fatalf("customer with multiple pending orders was prompted before clearing debt: %q", reply)
	}
	balance.Store(-1)
	expect(freshMessage(chat), "", "chưa xác minh được công nợ", 1)
	balance.Store(0)
	reply = expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)
	if !strings.Contains(reply, action.OrderCode) || !strings.Contains(reply, second.OrderCode) || writer.calls != 0 {
		t.Fatalf("multi-order selection was not offered before writing: reply=%q writes=%d", reply, writer.calls)
	}

	// The group policy cannot be read right before the write (a database
	// error): nothing is written, and the approval and its offer are handed
	// back, so the customer's next confirmation approves.
	policyReads := 0
	groupCustomerNow = func(context.Context, string, string, string, string, string, []string) (bool, error) {
		policyReads++
		if policyReads == 3 {
			return false, errors.New("injected database error")
		}
		return true, nil
	}
	reply, handled = ConfirmReportedPayment(ctx, freshMessage(chat), second.OrderCode, "", newWriter)
	if !handled || reply != PaymentCheckUnavailable || writer.calls != 0 || policyReads != 3 {
		t.Fatalf("approval with an unreadable policy at the write: reply=%q handled=%v writes=%d policy reads=%d", reply, handled, writer.calls, policyReads)
	}
	stillCustomer(true)

	confirmChat := freshMessage(chat)
	before = reportReads.Load()
	writer.response = fmt.Sprintf(`{"code":200,"data":{"id":13,"MA_HOA_DON":%q,"TRANG_THAI_DUYET":"2"}}`, second.OrderCode)
	reply, handled = ConfirmReportedPayment(ctx, confirmChat, second.OrderCode, "", newWriter)
	if !handled || !strings.Contains(strings.ToLower(reply), "đã duyệt đơn") || !strings.Contains(reply, second.OrderCode) ||
		writer.calls != 1 || writer.method != "POST" || writer.endpoint != "saorders/13/duyet" || reportReads.Load() <= before {
		t.Fatalf("confirmed approval reply=%q handled=%v method=%s endpoint=%s writes=%d", reply, handled, writer.method, writer.endpoint, writer.calls)
	}
	ConfirmReportedPayment(ctx, confirmChat, second.OrderCode, "", newWriter)
	ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newWriter)
	if writer.calls != 1 {
		t.Fatalf("the original offer was reused for an additional write: %d writes", writer.calls)
	}
	secondApproval.Store(2)
	expect(freshMessage(chat), second.OrderCode, "đã được duyệt", 0)
	reply = expect(freshMessage(chat), "", "XÁC NHẬN DUYỆT", 1)
	if strings.Contains(reply, second.OrderCode) || !strings.Contains(reply, action.OrderCode) {
		t.Fatalf("selection did not exclude the approved order: %q", reply)
	}
	unverifiedWriter := &fakeWriter{response: fmt.Sprintf(`{"code":200,"data":{"id":12,"MA_HOA_DON":%q,"TRANG_THAI_DUYET":"1"}}`, action.OrderCode)}
	newUnverifiedWriter := func() (Writer, error) { return unverifiedWriter, nil }
	confirmChat = freshMessage(chat)
	reply, handled = ConfirmReportedPayment(ctx, confirmChat, action.OrderCode, "", newUnverifiedWriter)
	if !handled || !strings.Contains(reply, "chưa chắc") || unverifiedWriter.calls != 1 || unverifiedWriter.endpoint != "saorders/12/duyet" {
		t.Fatalf("unverified approval reply=%q handled=%v endpoint=%s writes=%d", reply, handled, unverifiedWriter.endpoint, unverifiedWriter.calls)
	}
	ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newUnverifiedWriter)
	if unverifiedWriter.calls != 1 {
		t.Fatalf("unverified approval was retried: writes=%d", unverifiedWriter.calls)
	}
	CheckReportedPayment(ctx, freshMessage(chat), action.OrderCode, "")
	ConfirmReportedPayment(ctx, freshMessage(chat), action.OrderCode, "", newUnverifiedWriter)
	if unverifiedWriter.calls != 1 {
		t.Fatalf("unverified approval was retried after a fresh payment report: writes=%d", unverifiedWriter.calls)
	}
}
