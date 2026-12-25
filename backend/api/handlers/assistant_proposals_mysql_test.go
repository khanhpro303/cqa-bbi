package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// proposalERP is an ERP with one open order (ĐH000016 of S001, 2 of SKU
// MU-DEN) and stock, which takes writes.
type proposalERP struct {
	mu sync.Mutex
	// note and status are the open order's; stock is what each SKU has left.
	note, status string
	stock        map[string]int
	// answer replies to a write ("" accepts it; "drop" cuts the line; "gateway"
	// is a gateway that gave up on it).
	answer string
	// family is what the ERP lists under the code of a new order.
	family string
	writes []string
}

func (e *proposalERP) set(change func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	change()
}

func (e *proposalERP) written() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.writes...)
}

func (e *proposalERP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	switch path := strings.TrimPrefix(r.URL.Path, "/rest_api/private/"); {
	case strings.HasSuffix(path, "/session/authenticate"):
		fmt.Fprint(w, `{"result":{"uid":1,"session_id":"fixture"}}`)
	case strings.HasPrefix(path, "/web/dataset/call_kw/"):
		if !strings.Contains(string(body), "KHACH_HANG_ID") || e.family == "" {
			fmt.Fprint(w, `{"jsonrpc":"2.0","result":[]}`)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","result":%s}`, e.family)
	case path == "saorders/search":
		if !strings.Contains(string(body), "ĐH000016") {
			fmt.Fprint(w, `{"code":200,"success":true,"data":[]}`)
			return
		}
		fmt.Fprintf(w, `{"code":200,"success":true,"data":[{"id":16,"MA_HOA_DON":"ĐH000016","MA_KHACH_HANG":[7,"S001 - Huy"],"TEN_KHACH_HANG":"Huy","TRANG_THAI":%q,
			"DON_DAT_HANG_CHI_TIET":[{"MA_HANG":[1,"MU-DEN"],"TEN_HANG":"Mũ đen","DVT":[1,"Cái"],"SO_LUONG":2,"DON_GIA":100000,"GHI_CHU":%q,"CHIET_KHAU":0}]}]}`, e.status, e.note)
	case path == pkg.InventoryTotalStockEndpoint:
		var rows []string
		for _, sku := range strings.Split(r.URL.Query().Get("LIST_MA_HANG"), ",") {
			rows = append(rows, fmt.Sprintf(`{"MA_HANG":%q,"SO_LUONG_TON_TONG":%d,"SO_LUONG_TON_KHA_DUNG":%d,"TON_KHO_CHI_TIET":[{"CHI_NHANH_ID":3,"TEN_KHO":"KHO-TONG","SO_LUONG_TON":%d,"SO_LUONG_TON_KHA_DUNG":%d}]}`,
				sku, e.stock[sku], e.stock[sku], e.stock[sku], e.stock[sku]))
		}
		fmt.Fprintf(w, `{"code":200,"message":"Success","data":[%s],"MA_KHONG_TIM_THAY":[]}`, strings.Join(rows, ","))
	case path == "saorders/create", path == "saorders/16/update":
		e.writes = append(e.writes, path+" "+string(body))
		var order struct {
			Code string `json:"MA_HOA_DON"`
		}
		_ = json.Unmarshal(body, &order)
		switch e.answer {
		case "":
			fmt.Fprintf(w, `{"code":200,"success":true,"data":{"id":16,"MA_HOA_DON":%q}}`, order.Code)
		case "drop":
			panic(http.ErrAbortHandler)
		case "gateway":
			w.WriteHeader(http.StatusGatewayTimeout)
			fmt.Fprint(w, "<html>504</html>")
		default:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, e.answer)
		}
	default:
		fmt.Fprint(w, `{"code":200,"success":true,"count":0,"data":[]}`)
	}
}

// proposalFixture is a workspace where user-1's assistant may propose.
type proposalFixture struct {
	*taskERPFixture
	erp   *proposalERP
	agent string
}

func newProposalFixture(t *testing.T) proposalFixture {
	t.Helper()
	f := proposalFixture{taskERPFixture: personalFixture(t), erp: &proposalERP{status: "0", note: "giao sáng", stock: map[string]int{"MU-DEN": 10, "MU-DO": 3}}}
	testRedis(t)
	SetAgentTasks(agenttask.Toolbox{Proposer: AssistantProposals(f.cfg)}, nil)
	server := httptest.NewServer(f.erp)
	t.Cleanup(func() {
		server.Close()
		SetAgentTasks(agenttask.Toolbox{}, nil)
		for _, m := range []any{&models.OrderAction{}, &models.ChatOrderFamily{}, &models.ChatOrderNumber{}, &models.CRMGroup{}, &models.CustomerCase{}, &models.CustomerCaseEvent{}} {
			db.DB.Where("tenant_id = ?", f.tenant).Delete(m)
		}
	})
	if err := db.DB.Model(&models.AppSetting{}).Where("tenant_id = ? AND setting_key = ?", f.tenant, "erp_api_url").Update("value_plain", server.URL).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ERP_ID: 7, MA: "S001 - Huy", HO_VA_TEN: "Huy"},
		&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ERP_ID: 8, MA: "S002 - An", HO_VA_TEN: "An"},
		&models.CachedCustomer{ID: pkg.NewUUID(), TenantID: f.tenant, ERP_ID: 9, MA: "S002 - Bình", HO_VA_TEN: "Bình"},
		&models.CachedProduct{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "MU-DEN", TEN: "Mũ đen", DVT: "Cái", DON_GIA_BAN: 100000, LIST_TEN_NHOM_VTHH: "Mũ", NHAN_HIEU_NAME: "LS2"},
		&models.CachedProduct{ID: pkg.NewUUID(), TenantID: f.tenant, MA: "MU-DO", TEN: "Mũ đỏ", DVT: "Cái", DON_GIA_BAN: 120000, LIST_TEN_NHOM_VTHH: "Mũ", NHAN_HIEU_NAME: "LS2"},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, resource := range []string{resourceOrderCreate, resourceOrderUpdate, resourceOrderCancel} {
		f.scope(t, resource, "all")
	}
	f.agent = f.staff(t, "user-1", http.MethodPost, "/my-assistants", assistantDraft("Đơn hàng", map[string]any{
		"tools": []string{agents.ToolProposeOrder, agents.ToolProposeComplaint, agents.ToolProposeCustomerMessage}}), http.StatusOK)["id"].(string)
	return f
}

// give makes a new piece of work, in place of the ones before it.
func (f proposalFixture) give(t *testing.T) string {
	t.Helper()
	if err := db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).UpdateColumn("status", agenttask.Cancelled).Error; err != nil {
		t.Fatal(err)
	}
	return f.staff(t, "user-1", http.MethodPost, "/agent-tasks", map[string]any{"agent_id": f.agent, "goal": "Đặt hàng"}, http.StatusCreated)["task"].(map[string]any)["id"].(string)
}

// propose runs the task: its assistant calls a proposing tool, which holds
// what it asks for.
func (f proposalFixture) propose(t *testing.T, id, tool string, args map[string]any) {
	t.Helper()
	if text, failed := f.try(t, id, tool, args); failed {
		t.Fatalf("%s %v refused: %s", tool, args, text)
	}
}

func (f proposalFixture) try(t *testing.T, id, tool string, args map[string]any) (string, bool) {
	t.Helper()
	var text string
	var failed bool
	task := f.runOnce(t, id, func(call taskToolCall, listed []string) { text, failed = call(tool, args) })
	if want := map[bool]string{true: agenttask.Succeeded, false: agenttask.WaitingHuman}[failed]; task.Status != want {
		t.Fatalf("%s %v = %s: task is %s, want %s", tool, args, text, task.Status, want)
	}
	return text, failed
}

// refused is propose for a call that must change and hold nothing.
func (f proposalFixture) refused(t *testing.T, tool string, args map[string]any, reason string) {
	t.Helper()
	if text, failed := f.try(t, f.give(t), tool, args); !failed || !strings.Contains(text, reason) {
		t.Errorf("%s %v = %s, want a refusal with %q", tool, args, text, reason)
	}
}

// held reads the question of a task as the page does.
func (f proposalFixture) held(t *testing.T, id string) agenttask.Question {
	t.Helper()
	_, raw := f.as("user-1", "owner", "", http.MethodGet, "/agent-tasks/"+id, nil)
	var page struct {
		Tasks []struct {
			Question *agenttask.Question `json:"question"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Tasks) != 1 || page.Tasks[0].Question == nil || page.Tasks[0].Question.Action == nil {
		t.Fatalf("page = %s", raw)
	}
	if strings.Contains(raw, `"args":{`) || strings.Contains(raw, "DON_DAT_HANG_CHI_TIET") {
		t.Errorf("the page got what the draft writes: %s", raw)
	}
	return *page.Tasks[0].Question
}

// approve has the person approve what the task waits for, and returns what
// became of it.
func (f proposalFixture) approve(t *testing.T, id string) string {
	t.Helper()
	q := f.held(t, id)
	if code, body := f.as("user-1", "owner", "", http.MethodPost, "/agent-tasks/"+id+"/answer", map[string]any{"decision": "approve", "approval_id": q.Action.ID}); code != http.StatusOK {
		t.Fatalf("approve = %d %s", code, body)
	}
	if code, _ := f.as("user-1", "owner", "", http.MethodPost, "/agent-tasks/"+id+"/answer", map[string]any{"decision": "approve", "approval_id": q.Action.ID}); code != http.StatusConflict {
		t.Errorf("approved twice: %d", code)
	}
	var event models.AgentTaskEvent
	if err := db.DB.Where("task_id = ? AND kind = ?", id, agenttask.EventActionResult).Order("id DESC").First(&event).Error; err != nil {
		t.Fatal(err)
	}
	return event.Text
}

// An order goes to the ERP only when its giver approves it, as they read it.
func TestAssistantOrdersMySQL(t *testing.T) {
	f := newProposalFixture(t)
	create := map[string]any{"action": "create", "customer_code": "S001", "items": []map[string]any{{"sku": "MU-DO", "quantity": 2}}, "note": "giao chiều"}

	id := f.give(t)
	f.propose(t, id, agents.ToolProposeOrder, create)
	q := f.held(t, id)
	if q.Action.Summary != "Tạo đơn cho S001 - Huy" || !strings.HasPrefix(q.Text, q.Action.Summary+"\n\n") {
		t.Errorf("question = %q", q.Text)
	}
	for _, want := range []string{"MU-DO", "120.000", "240.000", "giao chiều"} {
		if !strings.Contains(q.Text, want) {
			t.Errorf("the approver does not read %q: %s", want, q.Text)
		}
	}
	if strings.Contains(strings.ToLower(q.Text), "xác nhận") || strings.Contains(strings.ToLower(q.Text), "nhắn") {
		t.Errorf("the page tells its reader to confirm by chat: %s", q.Text)
	}
	if n := len(f.erp.written()); n != 0 {
		t.Fatalf("%d writes before the approval", n)
	}
	if got := f.approve(t, id); got != "Đã tạo đơn DH0001 cho S001 - Huy trên ERP. App không tự nhắn khách về đơn mới này." {
		t.Errorf("outcome = %q", got)
	}
	if writes := f.erp.written(); len(writes) != 1 || !strings.HasPrefix(writes[0], "saorders/create ") || !strings.Contains(writes[0], `"MU-DO"`) || !strings.Contains(writes[0], "giao chiều") {
		t.Fatalf("writes = %q", writes)
	}
	var row models.OrderAction
	if err := db.DB.Where("tenant_id = ?", f.tenant).Take(&row).Error; err != nil || row.Status != orderactions.StatusDone || row.WorkKey != assistantOrderWork(id)+row.ID ||
		row.OrderCode != "DH0001" || row.ZaloUserID != "" || row.ChannelID != "" {
		t.Errorf("the order kept = %+v, %v", row, err)
	}

	// The next run reads what became of it.
	f.runTask(t, id, func(taskToolCall, []string) {})
	if !strings.Contains(f.input, "Đã tạo đơn DH0001") {
		t.Errorf("the assistant is not told: %s", f.input)
	}

	id = f.give(t)
	f.propose(t, id, agents.ToolProposeOrder, map[string]any{"action": "update", "order_code": "ĐH000016", "items": []map[string]any{{"sku": "MU-DEN", "quantity": 5}}})
	if q := f.held(t, id); q.Action.Summary != "Sửa đơn ĐH000016 của S001 - Huy" {
		t.Errorf("question = %q", q.Text)
	}
	if got := f.approve(t, id); got != "Đã sửa đơn ĐH000016 trên ERP." {
		t.Errorf("outcome = %q", got)
	}
	id = f.give(t)
	f.propose(t, id, agents.ToolProposeOrder, map[string]any{"action": "cancel", "order_code": "ĐH000016", "reason": "khách đổi ý"})
	if q := f.held(t, id); !strings.Contains(q.Text, "khách đổi ý") {
		t.Errorf("question = %q", q.Text)
	}
	if got := f.approve(t, id); got != "Đã huỷ đơn ĐH000016 trên ERP." {
		t.Errorf("outcome = %q", got)
	}
	if writes := f.erp.written(); len(writes) != 3 || !strings.HasPrefix(writes[1], "saorders/16/update ") || !strings.Contains(writes[1], `"SO_LUONG":5`) || !strings.Contains(writes[2], `"TRANG_THAI":"3"`) {
		t.Errorf("writes = %q", writes)
	}

	// A person who says no: nothing is written.
	id = f.give(t)
	f.propose(t, id, agents.ToolProposeOrder, create)
	q = f.held(t, id)
	if code, body := f.as("user-1", "owner", "", http.MethodPost, "/agent-tasks/"+id+"/answer", map[string]any{"decision": "reject", "approval_id": q.Action.ID, "text": "Sai màu"}); code != http.StatusOK {
		t.Fatalf("reject = %d %s", code, body)
	}

	for reason, args := range map[string]map[string]any{
		"kho tổng không đủ":  {"action": "create", "customer_code": "S001", "items": []map[string]any{{"sku": "MU-DO", "quantity": 4}}},
		"khớp nhiều khách":   {"action": "create", "customer_code": "S002", "items": []map[string]any{{"sku": "MU-DO", "quantity": 1}}},
		"dùng chung":         {"action": "create", "customer_code": "S002 - An", "items": []map[string]any{{"sku": "MU-DO", "quantity": 1}}},
		"không tìm thấy":     {"action": "create", "customer_code": "S404", "items": []map[string]any{{"sku": "MU-DO", "quantity": 1}}},
		"action phải là":     {"action": "approve", "order_code": "ĐH000016"},
		"ĐH000099":           {"action": "cancel", "order_code": "ĐH000099"},
		"tham số không hợp ": {"action": "create", "customer_code": "S001", "items": "MU-DO x 2"},
	} {
		f.refused(t, agents.ToolProposeOrder, args, reason)
	}
	if n := len(f.erp.written()); n != 3 {
		t.Errorf("%d writes, want the three approved", n)
	}
}

// What changed between the draft and the approval stops it; what the ERP says
// is what the page and the assistant read.
func TestAssistantOrdersThatNoLongerHoldMySQL(t *testing.T) {
	f := newProposalFixture(t)
	create := map[string]any{"action": "create", "customer_code": "S001", "items": []map[string]any{{"sku": "MU-DO", "quantity": 2}}}
	edit := map[string]any{"action": "update", "order_code": "ĐH000016", "items": []map[string]any{{"sku": "MU-DO", "quantity": 1}}}
	rights := func(permissions string) {
		t.Helper()
		if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, "user-1").Updates(map[string]any{"role": "member", "permissions": permissions}).Error; err != nil {
			t.Fatal(err)
		}
	}
	price := func(vnd float64) {
		t.Helper()
		if err := db.DB.Model(&models.CachedProduct{}).Where("tenant_id = ? AND ma = ?", f.tenant, "MU-DO").Update("don_gia_ban", vnd).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name    string
		args    map[string]any
		change  func()
		restore func()
		reason  string
	}{
		{"the order was edited on the ERP", edit, func() { f.erp.set(func() { f.erp.note = "giao tối" }) }, func() { f.erp.set(func() { f.erp.note = "giao sáng" }) }, "đã thay đổi trên ERP"},
		{"the price moved", create, func() { price(130000) }, func() { price(120000) }, "đã đổi từ"},
		{"stock ran out", create, func() { f.erp.set(func() { f.erp.stock["MU-DO"] = 1 }) }, func() { f.erp.set(func() { f.erp.stock["MU-DO"] = 3 }) }, "kho tổng không đủ"},
		{"the giver lost the right", create, func() { rights(`{"personal_assistants":"rw","orders":"r","crm":"r"}`) }, func() { rights(`{"personal_assistants":"rw","orders":"rw","crm":"r"}`) }, "không có quyền"},
		{"the company took the bot's right", create, func() { f.scope(t, resourceOrderCreate, "assigned") }, func() { f.scope(t, resourceOrderCreate, "all") }, "chưa được bật quyền"},
		{"the customer's order of today waits for approval", create, func() {
			f.erp.set(func() {
				f.erp.family = `[{"SO_DON_HANG":"DH0001","KHACH_HANG_ID":[7,"S001 - Huy"],"TRANG_THAI":"0","TRANG_THAI_DUYET":"Chưa duyệt"}]`
			})
		},
			func() { f.erp.set(func() { f.erp.family = "" }) }, "chờ duyệt trên ERP"},
		{"the ERP refused it with a page", create, func() { f.erp.set(func() { f.erp.answer = `<html>Bad request</html>` }) }, func() { f.erp.set(func() { f.erp.answer, f.erp.writes = "", nil }) }, "ERP từ chối, đơn chưa được ghi."},
		{"the ERP refused it", create, func() { f.erp.set(func() { f.erp.answer = `{"message":"Mã hàng ngừng bán"}` }) }, func() { f.erp.set(func() { f.erp.answer, f.erp.writes = "", nil }) }, "Mã hàng ngừng bán"},
	} {
		id := f.give(t)
		f.propose(t, id, agents.ToolProposeOrder, c.args)
		c.change()
		if got := f.approve(t, id); !strings.HasPrefix(got, "Chưa thực hiện: ") || !strings.Contains(got, c.reason) || strings.Contains(got, "http") || strings.Contains(got, "html") {
			t.Errorf("%s: %q", c.name, got)
		}
		c.restore()
		if n := len(f.erp.written()); n != 0 {
			t.Errorf("%s: %d writes", c.name, n)
		}
	}

	// A gateway that gave up says nothing of the order behind it.
	gave := f.give(t)
	f.propose(t, gave, agents.ToolProposeOrder, create)
	f.erp.set(func() { f.erp.answer = "gateway" })
	if got := f.approve(t, gave); !strings.HasPrefix(got, "Không xác nhận được thao tác: ") {
		t.Errorf("a gateway error = %q", got)
	}
	f.erp.set(func() { f.erp.writes = nil })

	// The line drops after the order left: nobody says it was not written, and
	// the same work does not write another one for that customer.
	id := f.give(t)
	f.propose(t, id, agents.ToolProposeOrder, create)
	f.erp.set(func() { f.erp.answer = "drop" })
	if got := f.approve(t, id); !strings.HasPrefix(got, "Không xác nhận được thao tác: ") || !strings.Contains(got, "Kiểm tra trên ERP") {
		t.Errorf("an unknown write = %q", got)
	}
	f.erp.set(func() { f.erp.answer = "" })
	if text, failed := f.try(t, id, agents.ToolProposeOrder, create); !failed || !strings.Contains(text, "chưa rõ kết quả") {
		t.Errorf("another order after an unknown one = %s", text)
	}
	if n := len(f.erp.written()); n != 1 {
		t.Errorf("%d writes, want the one that dropped", n)
	}

	// Someone who only sees orders has no tool to write them.
	rights(`{"personal_assistants":"rw","orders":"r","crm":"r"}`)
	f.runOnce(t, f.give(t), func(call taskToolCall, listed []string) {
		if strings.Contains(strings.Join(listed, ","), agents.ToolProposeOrder) {
			t.Errorf("tools = %v", listed)
		}
		if text, failed := call(agents.ToolProposeOrder, create); !failed {
			t.Errorf("the tool answered %s", text)
		}
	})
}

// The approver reads that a debt is overdue or could not be checked, first and
// without the amount: what a customer owes takes a right of its own.
func TestAssistantOrderDebtMySQL(t *testing.T) {
	hold := func(kind string, h customerdebt.Hold) models.OrderAction {
		action := models.OrderAction{Kind: kind}
		if err := storeOrderDebtHold(&action, h); err != nil {
			t.Fatal(err)
		}
		return action
	}
	overdue := customerdebt.Hold{Mode: customerdebt.HoldModeOn, Reason: customerdebt.HoldReasonOverdueDebt, Blocked: true, OverdueAmount: 125000000}
	for want, action := range map[string]models.OrderAction{
		"quá hạn":       hold(orderactions.KindCreate, overdue),
		"Chưa kiểm tra": hold(orderactions.KindCreate, customerdebt.Hold{Mode: customerdebt.HoldModeStaffOnly, Reason: customerdebt.HoldReasonERPError}),
	} {
		if got := orderDebtLine(action); !strings.Contains(got, want) {
			t.Errorf("line = %q, want %q", got, want)
		}
	}
	for _, action := range []models.OrderAction{{Kind: orderactions.KindCreate}, hold(orderactions.KindCancel, overdue),
		hold(orderactions.KindCreate, customerdebt.Hold{Mode: customerdebt.HoldModeOff, Reason: customerdebt.HoldReasonOff})} {
		if got := orderDebtLine(action); got != "" {
			t.Errorf("line = %q for %+v", got, action)
		}
	}

	f := newProposalFixture(t)
	f.scope(t, "debt", "all")
	scope, err := assistantOrderScope(t.Context(), models.AgentTask{ID: "t", TenantID: f.tenant}, resourceOrderCreate)
	if err != nil {
		t.Fatal(err)
	}
	due := hold(orderactions.KindCreate, overdue)
	if orderDebtAmountVisible(scope, &due) {
		t.Error("the draft shows what the customer owes")
	}
	// The debt the write found, when the draft had none.
	due.ID, due.TenantID, due.AgentType, due.Payload, due.ExpiresAt = pkg.NewUUID(), f.tenant, agents.TierPrivate, "{}", time.Now()
	if err := db.DB.Create(&due).Error; err != nil {
		t.Fatal(err)
	}
	draft := due
	draft.DebtHold = nil
	if got := newOrderDebt(t.Context(), draft); !strings.Contains(got, "vừa có công nợ quá hạn") {
		t.Errorf("note = %q", got)
	}
	if got := newOrderDebt(t.Context(), due); got != "" {
		t.Errorf("the approver knew: %q", got)
	}
}

// group files a customer's Zalo group under a channel of the workspace.
func (f proposalFixture) group(t *testing.T, channel, zaloID, name, code string) string {
	t.Helper()
	id := pkg.NewUUID()
	if err := db.DB.Create(&models.CRMGroup{ID: id, TenantID: f.tenant, ChannelID: channel, ZaloGroupID: zaloID, Name: name, CustomerCode: code}).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

func (f proposalFixture) oa(t *testing.T, metadata string) models.Channel {
	t.Helper()
	var ch models.Channel
	if err := db.DB.Where("tenant_id = ? AND channel_type = ?", f.tenant, "zalo_oa").Take(&ch).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&ch).Update("metadata", metadata).Error; err != nil {
		t.Fatal(err)
	}
	return ch
}

// An approved complaint is filed like one the bot records in the customer's
// group, once.
func TestAssistantComplaintsMySQL(t *testing.T) {
	f := newProposalFixture(t)
	args := map[string]any{"customer_code": "S001", "title": "Kính nứt", "detail": "Đơn ĐH000016 có 1 kính nứt.", "type": "product_defect", "severity": "high", "evidence": "kính bể rồi em"}
	ch := f.oa(t, `{}`)
	f.group(t, ch.ID, "555", "Shop Huy", "S001 - Huy")
	f.refused(t, agents.ToolProposeComplaint, args, "chưa có nhóm Zalo")
	f.oa(t, `{"complaint_cases":true}`)

	old := recordComplaint
	t.Cleanup(func() { recordComplaint = old })
	var reports []customercases.Report
	var alerted bool
	recordComplaint = func(_ context.Context, r customercases.Report) (customercases.Outcome, error) {
		reports = append(reports, r)
		return customercases.Outcome{Action: customercases.ActionCreated, Case: models.CustomerCase{ID: pkg.NewUUID()}, StaffNotified: alerted}, nil
	}
	id := f.give(t)
	f.propose(t, id, agents.ToolProposeComplaint, args)
	q := f.held(t, id)
	for _, want := range []string{"Ghi nhận khiếu nại của S001 - Huy: Kính nứt", "Nhóm: Shop Huy (kênh OA)", "Mức độ: cao", "Đơn ĐH000016 có 1 kính nứt.", "Lời khách: kính bể rồi em"} {
		if !strings.Contains(q.Text, want) {
			t.Errorf("the approver does not read %q: %s", want, q.Text)
		}
	}
	if len(reports) != 0 {
		t.Fatal("recorded before the approval")
	}
	if got := f.approve(t, id); !strings.HasPrefix(got, "Đã ghi nhận khiếu nại mới ") || !strings.Contains(got, "Chưa báo được nhân viên phụ trách") {
		t.Errorf("outcome = %q", got)
	}
	if len(reports) != 1 {
		t.Fatalf("%d reports", len(reports))
	}
	if r := reports[0]; r.SubjectType != "group" || r.SubjectID != "555" || r.ZaloGroupID != "555" || r.ChannelID != ch.ID || r.CustomerCode != "S001 - Huy" || !r.MatchCustomerOnly ||
		r.ReporterName != "Người giao" || r.TurnID == "" || r.Type != "product_defect" || r.Severity != "high" || r.Evidence != "kính bể rồi em" {
		t.Errorf("report = %+v", r)
	}

	// Two groups: the assistant is told to choose; a group taken away since is
	// not written to.
	other := f.group(t, ch.ID, "556", "Shop Huy 2", "S001 - Huy")
	f.refused(t, agents.ToolProposeComplaint, args, "group="+other)
	args["group"], alerted = other, true
	id = f.give(t)
	f.propose(t, id, agents.ToolProposeComplaint, args)
	if got := f.approve(t, id); !strings.HasSuffix(got, "Nhân viên phụ trách đã được báo.") || reports[1].SubjectID != "556" {
		t.Errorf("outcome = %q, group %s", got, reports[1].SubjectID)
	}
	id = f.give(t)
	f.propose(t, id, agents.ToolProposeComplaint, args)
	if err := db.DB.Model(&models.CRMGroup{}).Where("id = ?", other).Update("customer_code", "S009 - Khác").Error; err != nil {
		t.Fatal(err)
	}
	if got := f.approve(t, id); !strings.HasPrefix(got, "Chưa thực hiện: ") || len(reports) != 2 {
		t.Errorf("a group that is no longer theirs: %q, %d reports", got, len(reports))
	}
}

// An approved message goes to the customer's group through the OA, exactly as
// it was read.
func TestAssistantMessagesThroughTheOAMySQL(t *testing.T) {
	f := newProposalFixture(t)
	args := map[string]any{"customer_code": "S001", "text": "  Dạ đơn ĐH000016 giao sáng mai ạ.  "}
	f.refused(t, agents.ToolProposeCustomerMessage, args, "chưa có nhóm Zalo")
	ch := f.oa(t, `{}`)
	f.group(t, ch.ID, "555", "Shop Huy", "S001 - Huy")
	f.refused(t, agents.ToolProposeCustomerMessage, map[string]any{"customer_code": "S001", "text": strings.Repeat("a", 1801)}, "1800")
	f.refused(t, agents.ToolProposeCustomerMessage, map[string]any{"customer_code": "S001", "text": `{"message":{"text":"x"}}`}, "JSON")

	reply := `{"error":0,"data":{"message_id":"m1","group_id":"555"}}`
	var sent []string
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() != "openapi.zalo.me" {
			return transport.RoundTrip(r)
		}
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, string(body))
		if reply == "" {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = transport })

	id := f.give(t)
	f.propose(t, id, agents.ToolProposeCustomerMessage, args)
	if q := f.held(t, id); q.Text != "Gửi tin cho S001 - Huy vào Shop Huy (kênh OA)\n\nDạ đơn ĐH000016 giao sáng mai ạ." {
		t.Errorf("question = %q", q.Text)
	}
	if len(sent) != 0 {
		t.Fatal("sent before the approval")
	}
	if got := f.approve(t, id); got != "Đã gửi tin vào Shop Huy (kênh OA)." {
		t.Errorf("outcome = %q", got)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], `"555"`) || !strings.Contains(sent[0], `"Dạ đơn ĐH000016 giao sáng mai ạ."`) {
		t.Errorf("sent = %q", sent)
	}

	for want, answer := range map[string]string{"Chưa thực hiện: Zalo từ chối": `{"error":-230,"message":"User has not interacted"}`, "Không xác nhận được thao tác: chưa rõ tin": ""} {
		reply = answer
		id = f.give(t)
		f.propose(t, id, agents.ToolProposeCustomerMessage, args)
		if got := f.approve(t, id); !strings.HasPrefix(got, want) {
			t.Errorf("%q: outcome = %q", answer, got)
		}
	}
	sent = nil
	id = f.give(t)
	f.propose(t, id, agents.ToolProposeCustomerMessage, args)
	if err := db.DB.Model(&models.Channel{}).Where("id = ?", ch.ID).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if got := f.approve(t, id); !strings.HasPrefix(got, "Chưa thực hiện: ") || len(sent) != 0 {
		t.Errorf("a channel turned off: %q, sent %q", got, sent)
	}
}

// Through a personal Zalo account the message goes to the customer's group
// when it runs the Chatbot, and as a draft to the supervisors when it runs
// Internbot: the customer has not got it then, and nobody says so.
func TestAssistantMessagesThroughPersonalZaloMySQL(t *testing.T) {
	f := newProposalFixture(t)
	f.oa(t, `{}`)
	account := fmt.Sprint(time.Now().UnixNano())
	ch := models.Channel{ID: pkg.NewUUID(), TenantID: f.tenant, ChannelType: "personal_zalo_import", Name: "Zalo Lan", ExternalID: account, IsActive: true,
		PersonalZaloAutoReplyEnabled: true, Metadata: `{"chatbot_mode":"chatbot","personal_zalo_group_reply_enabled":true}`, CredentialsEncrypted: []byte("x")}
	if err := db.DB.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("channel_id = ?", ch.ID).Delete(&models.PersonalZaloThreadApproval{})
		db.DB.Where("channel_id = ?", ch.ID).Delete(&models.PersonalZaloInternbotRoster{})
	})
	f.group(t, ch.ID, "777", "Shop Huy", "S001 - Huy")
	for _, thread := range []string{"777", "888"} {
		if err := db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: ch.ID, AccountExternalID: account, ThreadType: personalZaloThreadGroup, ThreadID: thread,
			Status: personalZaloApproved, Present: true, FirstSeenAt: time.Now().Add(-time.Hour)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var sent []map[string]string
	status := http.StatusNoContent
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/accounts" {
			_ = json.NewEncoder(w).Encode(personalZaloGatewayListResponse{Accounts: []personalZaloGatewayAccountRecord{{
				ID: "account", TenantID: f.tenant, ChannelID: ch.ID, AccountExternalID: account, ZaloUID: account, Status: "connected"}}})
			return
		}
		var payload map[string]string
		_ = json.NewDecoder(r.Body).Decode(&payload)
		payload["path"] = r.URL.Path
		sent = append(sent, payload)
		w.WriteHeader(status)
	}))
	t.Cleanup(gateway.Close)
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("s", 32))
	f.cfg.PersonalZaloGatewayBaseURL = gateway.URL

	args := map[string]any{"customer_code": "S001", "text": "Dạ mai em giao ạ."}
	id := f.give(t)
	f.propose(t, id, agents.ToolProposeCustomerMessage, args)
	if q := f.held(t, id); q.Text != "Gửi tin cho S001 - Huy vào Shop Huy (kênh Zalo Lan)\n\nDạ mai em giao ạ." {
		t.Errorf("question = %q", q.Text)
	}
	if got := f.approve(t, id); got != "Đã gửi tin vào Shop Huy (kênh Zalo Lan)." {
		t.Errorf("outcome = %q", got)
	}
	if len(sent) != 1 || sent[0]["groupId"] != "777" || sent[0]["text"] != "Dạ mai em giao ạ." {
		t.Fatalf("sent = %v", sent)
	}

	internbot := fmt.Sprintf(`{"chatbot_mode":"internbot","internbot_enabled":true,"supervisor_group_id":"888","internbot_config_version":"v1","internbot_activated_at":%q,"internbot_supervisor_account_id":%q}`,
		time.Now().Add(-time.Hour).Format(time.RFC3339), account)
	if err := db.DB.Model(&ch).Updates(map[string]any{"metadata": internbot, "personal_zalo_auto_reply_enabled": false}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&models.PersonalZaloInternbotRoster{ChannelID: ch.ID, AccountExternalID: account, CapturedAt: time.Now().UTC(),
		Groups: `[{"id":"777","name":"Shop Huy"},{"id":"888","name":"Giám thị"}]`}).Error; err != nil {
		t.Fatal(err)
	}
	id = f.give(t)
	f.propose(t, id, agents.ToolProposeCustomerMessage, args)
	if q := f.held(t, id); !strings.HasPrefix(q.Text, "Đưa bản nháp tin cho S001 - Huy vào nhóm giám thị (kênh Zalo Lan)") || !strings.Contains(q.Text, "Internbot") {
		t.Errorf("question = %q", q.Text)
	}
	if got := f.approve(t, id); !strings.Contains(got, "Khách chưa nhận được tin") || strings.Contains(got, "Đã gửi") {
		t.Errorf("outcome = %q", got)
	}
	if len(sent) != 2 || sent[1]["groupId"] != "888" || !strings.HasPrefix(sent[1]["text"], "[Internbot] BẢN NHÁP TIN GỬI KHÁCH · S001 - Huy\nNgười giao đã duyệt") || !strings.HasSuffix(sent[1]["text"], "\n\nDạ mai em giao ạ.") {
		t.Errorf("sent = %v", sent)
	}
}
