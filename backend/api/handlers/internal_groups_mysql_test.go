package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const holidayNotice = "Nhớ nhắc khách đặt hàng Lễ 1/1/2027 trước 16:00 hôm nay"

// chat is the token the live bot signs for a new message from sender, sent now.
func (f dongNghiepFixture) chat(sender string) *engine.GroupPermissionContext {
	p := f.message(sender)
	p.StaffUserID = map[string]string{dongNghiepFixtureManager: f.manager, dongNghiepFixtureMia: f.mia}[sender]
	p.InternalWorkTurnAt = dongNghiepClock().UnixMilli()
	p.AgentTools = nil
	agents.Selection{Agent: f.agent}.ApplyTo(p)
	return p
}

// group adds an internal CRM group with these employees' Zalo IDs.
func (f dongNghiepFixture) group(t *testing.T, name, zaloGroupID string, members ...string) models.CRMGroup {
	t.Helper()
	group := models.CRMGroup{ID: uuid.NewString(), TenantID: f.tenant, ChannelID: f.channel.ID, ZaloGroupID: zaloGroupID, Name: name, BotInternal: true}
	if err := db.DB.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("group_id = ?", group.ID).Delete(&models.CRMGroupEmployee{})
		db.DB.Unscoped().Where("id = ?", group.ID).Delete(&models.CRMGroup{})
	})
	for _, zaloID := range members {
		var staff models.ZaloWhitelist
		if err := db.DB.Take(&staff, "tenant_id = ? AND zalo_user_id = ?", f.tenant, zaloID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.DB.Create(&models.CRMGroupEmployee{GroupID: group.ID, ZaloWhitelistID: staff.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return group
}

// internalGroupCalls serves tool calls over the MCP endpoint, as the agent
// makes them.
func (f dongNghiepFixture) internalGroupCalls(t *testing.T) func(p *engine.GroupPermissionContext, tool string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	t.Cleanup(func() {
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.InternalWorkNotice{})
		db.DB.Where("tenant_id = ?", f.tenant).Delete(&models.ActivityLog{})
	})
	preview, err := engine.SignKnowledgePreviewToken(dongNghiepFixtureKey, f.tenant, agents.TierPrivate)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/mcp/erp/:tenantId", ERPMCP)
	return func(p *engine.GroupPermissionContext, tool string, args map[string]any) (map[string]any, bool) {
		t.Helper()
		token, err := engine.SignPermissionToken(*p, dongNghiepFixtureKey)
		if err != nil {
			t.Fatal(err)
		}
		method, params := "tools/call", map[string]any{"name": tool, "arguments": args}
		if tool == "" {
			method, params = "tools/list", map[string]any{}
		}
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req := httptest.NewRequest(http.MethodPost, "/mcp/erp/"+f.tenant, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Agent-Token", preview)
		req.Header.Set("X-Permission-Token", token)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		var answer struct {
			Result struct {
				IsError bool                    `json:"isError"`
				Content []struct{ Text string } `json:"content"`
				Tools   []struct{ Name string } `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &answer); err != nil {
			t.Fatalf("%s: %v", res.Body, err)
		}
		if tool == "" {
			names := map[string]any{}
			for _, item := range answer.Result.Tools {
				names[item.Name] = true
			}
			return names, false
		}
		if len(answer.Result.Content) != 1 {
			t.Fatalf("%s = %s", tool, res.Body)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(answer.Result.Content[0].Text), &result); err != nil {
			t.Fatalf("%s = %s", tool, res.Body)
		}
		return result, answer.Result.IsError
	}
}

// moveDongNghiepClock starts the tools' clock now and returns how to move it.
func moveDongNghiepClock(t *testing.T) func(time.Duration) {
	t.Helper()
	now, previous := time.Now(), dongNghiepClock
	dongNghiepClock = func() time.Time { return now }
	t.Cleanup(func() { dongNghiepClock = previous })
	return func(d time.Duration) { now = now.Add(d) }
}

// The owner tells the bot 1:1 to notify a whole group: the bot knows the
// groups in CRM, reads the message back and posts it once after their yes.
func TestInternalGroupNoticeOAMySQL(t *testing.T) {
	setDongNghiepFixtureEnv(t)
	f := newDongNghiepFixture(t, "zalo_oa")
	call := f.internalGroupCalls(t)
	later := moveDongNghiepClock(t)
	sales := f.group(t, "BBI Sales", "gmf-sales", dongNghiepFixtureManager, dongNghiepFixtureMia)
	f.group(t, "BBI Sales Hà Nội", "gmf-hanoi", dongNghiepFixtureManager)
	f.group(t, "Kho", "gmf-kho")
	customers := f.group(t, "Đại lý Minh Phát", "gmf-customer", dongNghiepFixtureMia)
	if err := db.DB.Model(&customers).Updates(map[string]any{"bot_internal": false, "customer_code": "KH001"}).Error; err != nil {
		t.Fatal(err)
	}

	type post struct {
		Recipient struct {
			GroupID string `json:"group_id"`
		} `json:"recipient"`
		Message struct{ Text string } `json:"message"`
	}
	var posts []post
	live := []string{dongNghiepFixtureManager, dongNghiepFixtureMia}
	var beforePost func()
	var lost error
	original := http.DefaultTransport
	http.DefaultTransport = chatbotFixtureTransport(func(r *http.Request) (*http.Response, error) {
		answer := ""
		switch {
		case r.URL.Host == "openapi.zalo.me" && strings.HasSuffix(r.URL.Path, "/group/listmember"):
			members := []map[string]string{{"oa_id": dongNghiepFixtureOA}}
			for _, id := range live {
				members = append(members, map[string]string{"user_id": id})
			}
			raw, _ := json.Marshal(map[string]any{"error": 0, "data": map[string]any{"offset": 0, "count": 50, "total": len(members),
				"member_count": len(members), "members": members}})
			answer = string(raw)
			if beforePost != nil {
				beforePost()
			}
		case r.URL.Host == "openapi.zalo.me" && strings.HasSuffix(r.URL.Path, "/group/message"):
			var sent post
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				return nil, err
			}
			posts = append(posts, sent)
			if lost != nil {
				return nil, lost
			}
			answer = fmt.Sprintf(`{"error":0,"data":{"message_id":"zalo-%d","group_id":%q}}`, len(posts), sent.Recipient.GroupID)
		default:
			return nil, fmt.Errorf("unexpected request to %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })

	// Who has which tool.
	owner, _ := call(f.chat(dongNghiepFixtureManager), "", nil)
	mia, _ := call(f.chat(dongNghiepFixtureMia), "", nil)
	for name, want := range map[string][2]bool{agents.ToolInternalGroups: {true, true}, agents.ToolInternalNoticeDraft: {true, false},
		agents.ToolInternalNoticeSend: {true, false}, agents.ToolInternalWorkCommit: {true, true}} {
		if (owner[name] == true) != want[0] || (mia[name] == true) != want[1] {
			t.Errorf("%s listed to the owner: %v, to Mia: %v", name, owner[name], mia[name])
		}
	}
	for name, change := range map[string]func(*engine.GroupPermissionContext){
		"dry run":        func(p *engine.GroupPermissionContext) { p.DryRun = true },
		"simulation":     func(p *engine.GroupPermissionContext) { p.Simulate = true },
		"group chat":     func(p *engine.GroupPermissionContext) { p.GroupChat = true },
		"stranger":       func(p *engine.GroupPermissionContext) { p.ZaloUserID = "99888" },
		"another member": func(p *engine.GroupPermissionContext) { p.StaffUserID = f.mia },
		"not signed for": func(p *engine.GroupPermissionContext) { p.AgentTools = []string{agents.ToolInternalWorkFind} },
	} {
		p := f.chat(dongNghiepFixtureManager)
		change(p)
		for _, tool := range append([]string{agents.ToolInternalGroups}, agents.InternalNoticeTools...) {
			if body, refused := call(p, tool, map[string]any{"group": "Kho", "text": "x"}); !refused {
				t.Errorf("%s: %s = %v", name, tool, body)
			}
		}
		if names, _ := call(p, "", nil); names[agents.ToolInternalGroups] == true {
			t.Errorf("%s: groups tool is listed", name)
		}
	}
	if body, refused := call(f.chat(dongNghiepFixtureMia), agents.ToolInternalNoticeDraft, map[string]any{"group": "BBI Sales", "text": "x"}); !refused || body["error"] != "owner_or_admin_only" {
		t.Fatalf("draft by a member = %v", body)
	}

	// What the bot knows.
	groups := func(sender, query string) (map[string]map[string]any, map[string]any) {
		t.Helper()
		body, refused := call(f.chat(sender), agents.ToolInternalGroups, map[string]any{"query": query})
		if refused {
			t.Fatalf("groups = %v", body)
		}
		byName := map[string]map[string]any{}
		for _, item := range body["groups"].([]any) {
			group := item.(map[string]any)
			byName[group["name"].(string)] = group
		}
		return byName, body
	}
	all, _ := groups(dongNghiepFixtureManager, "")
	if len(all) != 3 || all["BBI Sales"]["can_notice"] != true || all["BBI Sales"]["employees"] != nil ||
		all["Kho"]["can_receive_work"] != false || all["Kho"]["problem"] == nil {
		t.Fatalf("groups of the owner = %v", all)
	}
	named, _ := groups(dongNghiepFixtureManager, "bbi sales")
	if len(named) != 1 || len(named["BBI Sales"]["employees"].([]any)) != 2 || named["BBI Sales"]["employee_count"] != float64(2) {
		t.Fatalf("Sales = %v", named)
	}
	if _, body := groups(dongNghiepFixtureManager, "Kế toán"); body["not_found"] != "Kế toán" || len(body["groups"].([]any)) != 3 {
		t.Fatalf("unknown group = %v", body)
	}
	// An agent that cannot assign work or post says nothing of either.
	reader := f.chat(dongNghiepFixtureManager)
	reader.AgentTools = []string{agents.ToolInternalGroups}
	if body, _ := call(reader, agents.ToolInternalGroups, map[string]any{"query": "BBI Sales"}); strings.Contains(fmt.Sprint(body), "can_") ||
		!strings.Contains(fmt.Sprint(body), "BBI Sales") {
		t.Fatalf("groups for an agent that only reads = %v", body)
	}
	// Mia may assign work to nobody but herself, so no group is hers to use.
	if _, body := groups(dongNghiepFixtureMia, "Kho"); body["not_found"] != "Kho" || body["note"] == nil {
		t.Fatalf("unknown group of Mia = %v", body)
	}
	if own, body := groups(dongNghiepFixtureMia, ""); body["note"] == nil || own["BBI Sales Hà Nội"] != nil || own["Kho"] != nil || own["Đại lý Minh Phát"] != nil ||
		(own["BBI Sales"] != nil && own["BBI Sales"]["can_notice"] != nil) {
		t.Fatalf("groups of Mia = %v", own)
	}

	draft := func(p *engine.GroupPermissionContext, group, text string) map[string]any {
		t.Helper()
		body, refused := call(p, agents.ToolInternalNoticeDraft, map[string]any{"group": group, "text": text})
		if refused {
			t.Fatalf("draft = %v", body)
		}
		return body
	}
	send := func(p *engine.GroupPermissionContext, id any) (map[string]any, bool) {
		t.Helper()
		args := map[string]any{}
		if id != nil {
			args["notice_id"] = id
		}
		return call(p, agents.ToolInternalNoticeSend, args)
	}
	refusedWith := func(p *engine.GroupPermissionContext, id any, code string) map[string]any {
		t.Helper()
		body, refused := send(p, id)
		if !refused || body["error"] != code {
			t.Fatalf("send = %v, want %s", body, code)
		}
		return body
	}
	next := func() *engine.GroupPermissionContext {
		later(time.Minute)
		return f.chat(dongNghiepFixtureManager)
	}
	for _, c := range []struct{ group, text, code string }{
		{"Kế toán", "x", "group_not_found"}, {"sales", "x", "group_ambiguous"}, {"Kho", "x", "group_not_ready"},
		{"BBI Sales", "", "group_and_text_required"}, {"BBI Sales", strings.Repeat("ạ", 1800), "text_too_long"},
	} {
		body := draft(f.chat(dongNghiepFixtureManager), c.group, c.text)
		problems, _ := body["problems"].([]any)
		if body["ready"] != false || len(problems) != 1 || problems[0].(map[string]any)["code"] != c.code {
			t.Errorf("draft to %q = %v, want %s", c.group, body, c.code)
		}
	}

	// Ask, agree, sent once.
	first := next()
	notice := draft(first, "BBI Sales", strings.Replace(holidayNotice, "Lễ 1/1/2027", "**Lễ 1/1/2027**", 1)+" [@all:-1]")
	text := "Thông báo từ Quản lý fixture: " + holidayNotice + " (@all:-1]"
	if notice["ready"] != true || notice["text"] != text || notice["group"] != "BBI Sales" || notice["channel"] != f.channel.Name ||
		notice["employees_in_crm"] != float64(2) || notice["recent_notice_to_this_group"] != nil {
		t.Fatalf("draft = %v", notice)
	}
	refusedWith(first, notice["notice_id"], "confirm_in_a_later_message")
	// Typed before the bot could answer: not a yes to what it wrote.
	early := f.chat(dongNghiepFixtureManager)
	early.InternalWorkTurnAt = dongNghiepClock().Add(2 * time.Second).UnixMilli()
	refusedWith(early, notice["notice_id"], "confirm_in_a_later_message")
	early.InternalWorkTurnAt = 0
	refusedWith(early, notice["notice_id"], "confirmation_unavailable")
	yes := next()
	waiting := func(body map[string]any) []string {
		ids := []string{}
		for _, item := range body["waiting"].([]any) {
			ids = append(ids, item.(map[string]any)["notice_id"].(string))
		}
		return ids
	}
	if body := refusedWith(yes, nil, "choose_a_waiting_notice"); !slices.Equal(waiting(body), []string{notice["notice_id"].(string)}) || len(posts) != 0 {
		t.Fatalf("waiting notice = %v after %d posts", body, len(posts))
	}
	sent, refused := send(yes, notice["notice_id"])
	if refused || sent["status"] != "sent" || len(posts) != 1 || posts[0].Recipient.GroupID != "gmf-sales" || posts[0].Message.Text != text {
		t.Fatalf("send = %v, posts = %+v", sent, posts)
	}
	yes.Retry = true
	for name, again := range map[string]map[string]any{
		"same call":             func() map[string]any { body, _ := send(yes, notice["notice_id"]); return body }(),
		"drafted again instead": draft(yes, "BBI Sales", holidayNotice+" [@all:-1]"),
		"in a later message":    func() map[string]any { body, _ := send(next(), notice["notice_id"]); return body }(),
	} {
		if again["status"] != "sent" || len(posts) != 1 {
			t.Errorf("%s = %v after %d posts", name, again, len(posts))
		}
	}
	if f.count(t, &models.InternalWorkNotice{}, "status = 'sent' AND provider_message_id = 'zalo-1'") != 1 ||
		f.count(t, &models.ActivityLog{}, "action = 'internal_work.group_notice' AND resource_id = ? AND error_message = ''", sales.ID) != 1 {
		t.Fatal("the sent notice is not on record")
	}
	// The person never saw the bot's answer and asks again, or the agent names
	// a notice that does not exist: nothing goes out, and it is told what did.
	list := func(body map[string]any, key string) []any { items, _ := body[key].([]any); return items }
	for _, id := range []any{nil, "no-such-notice"} {
		if body := refusedWith(next(), id, "notice_not_found"); len(list(body, "already_confirmed")) != 1 || len(posts) != 1 {
			t.Fatalf("asked after sending = %v after %d posts", body, len(posts))
		}
	}
	repeat := draft(next(), "BBI Sales", holidayNotice)
	if last, _ := repeat["recent_notice_to_this_group"].(map[string]any); repeat["ready"] != true || last["status"] != "sent" || last["text"] != text {
		t.Fatalf("draft after a sent notice = %v", repeat)
	}

	// A later message's draft takes the older one's place, also when it is
	// refused, and says so. A draft expires.
	old := draft(next(), "BBI Sales", "Bản cũ")
	latest := draft(next(), "BBI Sales", "Bản mới")
	if dropped := list(latest, "dropped_not_sent"); len(dropped) != 1 || dropped[0].(map[string]any)["text"] != old["text"] {
		t.Fatalf("draft over a waiting one = %v", latest)
	}
	if body := refusedWith(next(), old["notice_id"], "choose_a_waiting_notice"); !slices.Equal(waiting(body), []string{latest["notice_id"].(string)}) {
		t.Fatalf("replaced draft = %v", body)
	}
	if body := draft(next(), "Kế toán", "Bản mới"); body["ready"] != false || len(list(body, "dropped_not_sent")) != 1 {
		t.Fatalf("refused draft over a waiting one = %v", body)
	}
	later(internalNoticeRecentFor)
	refusedWith(next(), latest["notice_id"], "notice_not_found")
	latest = draft(next(), "BBI Sales", "Bản mới")
	later(internalNoticeOpenFor)
	refusedWith(next(), latest["notice_id"], "notice_expired")

	// One message for two groups: a draft each, both sent by one yes.
	both := next()
	hanoi := draft(both, "BBI Sales Hà Nội", "Mai nghỉ lễ")
	if hanoi["dropped_not_sent"] != nil {
		t.Fatalf("draft after an expired one = %v", hanoi)
	}
	later(time.Second)
	draft(both, "BBI Sales", "Mai nghỉ")
	toSales := draft(both, "BBI Sales", "Mai nghỉ lễ")
	both = next()
	if body := refusedWith(both, nil, "choose_a_waiting_notice"); !slices.Equal(waiting(body), []string{hanoi["notice_id"].(string), toSales["notice_id"].(string)}) {
		t.Fatalf("two groups waiting = %v", body)
	}
	live = live[:1]
	if body, _ := send(both, hanoi["notice_id"]); body["status"] != "sent" {
		t.Fatalf("first group = %v", body)
	}
	live = live[:2]
	if body, _ := send(both, toSales["notice_id"]); body["status"] != "sent" || len(posts) != 3 ||
		posts[1].Recipient.GroupID != "gmf-hanoi" || posts[2].Recipient.GroupID != "gmf-sales" || posts[2].Message.Text != "Thông báo từ Quản lý fixture: Mai nghỉ lễ" {
		t.Fatalf("second group = %v, posts = %+v", body, posts)
	}
	posts = posts[:1]

	// Not sent: a stranger is in the live group, the group changed in CRM,
	// or the sender lost the right while the group was being checked.
	confirm := func() (map[string]any, bool) {
		t.Helper()
		id := draft(next(), "BBI Sales", holidayNotice)["notice_id"]
		return send(next(), id)
	}
	live = append(live, "99777")
	if body, refused := confirm(); refused || body["status"] != "failed" || !strings.Contains(fmt.Sprint(body["reason"]), "thành viên") || len(posts) != 1 {
		t.Fatalf("stranger in the group: %v after %d posts", body, len(posts))
	}
	live = live[:2]
	later(internalNoticeRecentFor - 90*time.Second)
	afterFailure := draft(next(), "BBI Sales", holidayNotice)
	if afterFailure["ready"] != true || afterFailure["recent_notice_to_this_group"] != nil {
		t.Fatalf("draft after a failed notice = %v", afterFailure)
	}
	id := afterFailure["notice_id"]
	if err := db.DB.Model(&sales).Update("zalo_group_id", "gmf-other").Error; err != nil {
		t.Fatal(err)
	}
	refusedWith(next(), id, "group_changed_draft_again")
	if err := db.DB.Model(&sales).Update("zalo_group_id", "gmf-sales").Error; err != nil {
		t.Fatal(err)
	}
	role := func(role string) {
		if err := db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", f.tenant, f.manager).Update("role", role).Error; err != nil {
			t.Fatal(err)
		}
	}
	beforePost = func() { role("member") }
	if body, refused := confirm(); refused || body["status"] != "failed" || len(posts) != 1 {
		t.Fatalf("right lost while sending: %v after %d posts", body, len(posts))
	}
	beforePost = nil
	role("owner")

	// Zalo may have it: say so, never post again.
	lost = errors.New("connection reset")
	id = draft(next(), "BBI Sales", holidayNotice)["notice_id"]
	if body, refused := send(next(), id); refused || body["status"] != "unconfirmed" || len(posts) != 2 {
		t.Fatalf("lost answer: %v after %d posts", body, len(posts))
	}
	lost = nil
	if body, _ := send(next(), id); body["status"] != "unconfirmed" || len(posts) != 2 {
		t.Fatalf("send again: %v after %d posts", body, len(posts))
	}

	// The process died while sending.
	turn := next()
	id = draft(turn, "BBI Sales", holidayNotice)["notice_id"]
	if err := db.DB.Model(&models.InternalWorkNotice{}).Where("id = ?", id).
		Updates(map[string]any{"status": models.WorkNoticeSending, "attempted_at": dongNghiepClock().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	if body, _ := send(turn, id); body["status"] != "sending" {
		t.Fatalf("still sending = %v", body)
	}
	later(internalNoticeSendingFor)
	if body, _ := send(next(), id); body["status"] != "unconfirmed" || len(posts) != 2 {
		t.Fatalf("abandoned = %v after %d posts", body, len(posts))
	}
}

// On personal Zalo the gateway checks the live group: it is told to expect
// the CRM group's own employees, not everyone linked as staff.
func TestInternalGroupNoticePersonalZaloMySQL(t *testing.T) {
	setDongNghiepFixtureEnv(t)
	f := newDongNghiepFixture(t, "personal_zalo_import")
	call := f.internalGroupCalls(t)
	later := moveDongNghiepClock(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const zaloGroup = "99500"
	f.group(t, "BBI Sales", zaloGroup, dongNghiepFixtureManager)
	must(db.DB.Create(&models.PersonalZaloThreadApproval{ChannelID: f.channel.ID, AccountExternalID: dongNghiepFixtureOA, ThreadType: "group",
		ThreadID: zaloGroup, DisplayName: "BBI Sales", Present: true, Status: personalZaloApproved, FirstSeenAt: time.Now()}).Error)

	type post struct {
		GroupID, DeliveryID, Text string
		StaffMemberIDs            []string
	}
	var posts []post
	refusal, broken := "", false
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/accounts":
			fmt.Fprintf(w, `{"accounts":[{"id":"bound","tenantId":%q,"channelId":%q,"accountExternalId":%q,"zaloUid":%q,"status":"connected"}]}`,
				f.tenant, f.channel.ID, dongNghiepFixtureOA, dongNghiepFixtureOA)
		case "POST /api/v1/accounts/bound/staff/notice":
			var body post
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			posts = append(posts, body)
			switch {
			case broken:
				panic(http.ErrAbortHandler)
			case refusal != "":
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, refusal)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer gateway.Close()
	t.Setenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET", strings.Repeat("x", 32))
	t.Setenv("PERSONAL_ZALO_GATEWAY_BASE_URL", gateway.URL)

	owner := func() *engine.GroupPermissionContext {
		later(time.Minute)
		return f.chat(dongNghiepFixtureManager)
	}
	// An owner or admin has to confirm the group as staff only first.
	body, _ := call(owner(), agents.ToolInternalNoticeDraft, map[string]any{"group": "Sales", "text": holidayNotice})
	if problems, _ := body["problems"].([]any); len(problems) != 1 || !strings.Contains(fmt.Sprint(problems[0]), "chỉ có nhân viên") {
		t.Fatalf("unconfirmed group = %v", body)
	}
	must(db.DB.Model(&f.channel).Update("metadata", `{"sync_scope":"direct","personal_zalo_alert_confirmed_groups":["`+zaloGroup+`"]}`).Error)
	notify := func() map[string]any {
		t.Helper()
		drafted, refused := call(owner(), agents.ToolInternalNoticeDraft, map[string]any{"group": "Sales", "text": holidayNotice})
		if refused || drafted["ready"] != true {
			t.Fatalf("draft = %v", drafted)
		}
		sent, refused := call(owner(), agents.ToolInternalNoticeSend, map[string]any{"notice_id": drafted["notice_id"]})
		if refused {
			t.Fatalf("send = %v", sent)
		}
		return sent
	}
	if sent := notify(); sent["status"] != "sent" || len(posts) != 1 || posts[0].GroupID != zaloGroup ||
		posts[0].Text != "Thông báo từ Quản lý fixture: "+holidayNotice || !slices.Equal(posts[0].StaffMemberIDs, []string{dongNghiepFixtureManager}) {
		t.Fatalf("send = %v, posts = %+v", sent, posts)
	}
	if sent := notify(); sent["status"] != "sent" || len(posts) != 2 || posts[0].DeliveryID == posts[1].DeliveryID {
		t.Fatalf("the same words agreed to again = %v, posts = %+v", sent, posts)
	}
	refusal = `{"error":"group_members_unverified","total":1,"members":[{"id":"99777","name":"Anh Tư"}]}`
	if sent := notify(); sent["status"] != "failed" || !strings.Contains(fmt.Sprint(sent["reason"]), "nhóm trong CRM (Anh Tư)") {
		t.Fatalf("stranger in the group = %v", sent)
	}
	refusal, broken = "", true
	if sent := notify(); sent["status"] != "unconfirmed" {
		t.Fatalf("lost answer = %v", sent)
	}
	broken = false

	// The chat with the bot is no longer approved.
	must(db.DB.Model(&models.PersonalZaloThreadApproval{}).Where("channel_id = ? AND thread_id = ?", f.channel.ID, dongNghiepFixtureManager).
		Update("status", "blocked").Error)
	if body, refused := call(owner(), agents.ToolInternalGroups, nil); !refused {
		t.Fatalf("groups in a blocked chat = %v", body)
	}
}
