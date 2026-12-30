package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/mcp"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// replyRoute delivers what the queue hands it, and refuses a customer.
type replyRoute struct {
	openRoute
	mu     sync.Mutex
	sent   []string
	refuse string // a conversation
}

func (r *replyRoute) Ability(context.Context, *gorm.DB, models.Channel, models.Conversation) (inbox.Ability, error) {
	return inbox.Ability{MaxText: 40, MaxFiles: 2, MaxFileMB: 1, MaxTotalMB: 2, Accept: []string{".csv", ".png"}}, nil
}

func (r *replyRoute) Send(_ context.Context, _ models.Channel, c models.Conversation, out inbox.Outgoing) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.ID == r.refuse {
		return "", inbox.Refused{Code: inbox.CodeWindowClosed}
	}
	r.sent = append(r.sent, c.CustomerName+": "+out.Text+out.FileName)
	return pkg.NewUUID(), nil
}

func (r *replyRoute) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	got := slices.Clone(r.sent)
	slices.Sort(got)
	return got
}

type replyFixture struct {
	*inboxPageFixture
	route         *replyRoute
	lan           *appChatMember
	fanpage, page string // the channel, and a conversation there
	files         string
}

const replyGrant = `{"messages":"rw","company_zalo":"rw","ai_agent_management":"rw"}`

// newReplyFixture has Lan, who gives a company agent work, and a queue that
// sends.
func newReplyFixture(t *testing.T, tools ...string) *replyFixture {
	t.Helper()
	f := &replyFixture{inboxPageFixture: newInboxPage(t), route: &replyRoute{}, fanpage: pkg.NewUUID(), page: pkg.NewUUID(), files: t.TempDir()}
	f.lan = f.member(t, "Lan", "member", replyGrant)
	root := inboxSender.FilesRoot
	SetInbox(inbox.New(db.DB, map[string]inbox.Route{"zalo_oa": f.route, "facebook": f.route}))
	inboxSender.FilesRoot = root
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); inboxSender.Run(ctx) }()
	SetAgentTasks(agenttask.Toolbox{Proposer: AssistantProposals(f.cfg), Conversations: taskConversations{f.files}}, nil)
	t.Cleanup(func() {
		stop()
		<-done
		SetAgentTasks(agenttask.Toolbox{}, nil)
	})
	for _, row := range []any{
		&models.Channel{ID: f.fanpage, TenantID: f.tenant, Name: "Fanpage Nón", ChannelType: "facebook", CredentialsEncrypted: []byte("x"), Metadata: "{}", IsActive: true},
		&models.Conversation{ID: f.page, TenantID: f.tenant, ChannelID: f.fanpage, ExternalConversationID: "p1", CustomerName: "Bình Fanpage", Metadata: "{}", LastMessageAt: &f.at},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	agent, err := agents.GetAnyAgent(t.Context(), f.tenant, f.agentID)
	if err != nil {
		t.Fatal(err)
	}
	agent.Tools = tools
	if _, err := agents.SaveAgent(t.Context(), f.tenant, "admin", agent); err != nil {
		t.Fatal(err)
	}
	return f
}

// give has Lan give the agent work, about a conversation or none.
func (f *replyFixture) give(t *testing.T, conversation string) string {
	t.Helper()
	code, raw := f.as(f.lan.id, "member", replyGrant, http.MethodPost, "/agent-tasks", map[string]any{"agent_id": f.agentID, "goal": "Trả lời khách " + pkg.NewUUID(), "conversation_id": conversation})
	var out struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(raw), &out); code != http.StatusCreated || err != nil {
		t.Fatalf("give = %d %s", code, raw)
	}
	return out.Task.ID
}

// last is the latest message of a conversation, which a draft must have read.
func (f *replyFixture) last(t *testing.T, conversation string) string {
	t.Helper()
	rows, err := newestMessages(t.Context(), f.tenant, conversation, "", 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("last message = %v, %v", rows, err)
	}
	return rows[0].ID
}

// one makes one call of a tool in a run of the task.
func (f *replyFixture) one(t *testing.T, id, tool string, args map[string]any) (string, bool) {
	t.Helper()
	var text string
	var failed bool
	f.runOnce(t, id, func(call taskToolCall, _ []string) { text, failed = call(tool, args) })
	return text, failed
}

type replyPage struct {
	Title        string                 `json:"title"`
	Goal         string                 `json:"goal"`
	Status       string                 `json:"status"`
	Restricted   bool                   `json:"restricted"`
	CanDecide    bool                   `json:"can_decide"`
	Question     *agenttask.Question    `json:"question"`
	Conversation *agentTaskConversation `json:"conversation"`
}

func (f *replyFixture) sees(t *testing.T, user, role, permissions, id string) (replyPage, string) {
	t.Helper()
	code, raw := f.as(user, role, permissions, http.MethodGet, "/agent-tasks/"+id, nil)
	var out struct{ Tasks []replyPage }
	if err := json.Unmarshal([]byte(raw), &out); code != http.StatusOK || err != nil || len(out.Tasks) != 1 {
		t.Fatalf("page = %d %s", code, raw)
	}
	return out.Tasks[0], raw
}

func (f *replyFixture) approve(user, role, id string, q *agenttask.Question, items any) (int, string) {
	body := map[string]any{"decision": "approve", "approval_id": q.Action.ID}
	if items != nil {
		body["items"] = items
	}
	return f.as(user, role, replyGrant, http.MethodPost, "/agent-tasks/"+id+"/answer", body)
}

func (f *replyFixture) result(t *testing.T, id string) string {
	t.Helper()
	var event models.AgentTaskEvent
	if err := db.DB.Where("task_id = ? AND kind = ?", id, agenttask.EventActionResult).Order("id DESC").First(&event).Error; err != nil {
		t.Fatal(err)
	}
	return event.Text
}

// Work about a conversation: the agent, which has no tool for conversations,
// reads that one and drafts the answer; the giver alone approves, after they
// read what the customer wrote meanwhile.
func TestAgentAnswersItsConversationMySQL(t *testing.T) {
	f := newReplyFixture(t)
	asked := f.says(t, f.huy, "customer", 0, "Còn mũ FF901 không em?")
	for name, c := range map[string]struct{ user, permissions, conversation string }{
		"no such conversation": {f.lan.id, replyGrant, pkg.NewUUID()},
		"no right to messages": {f.member(t, "Khách", "member", `{"ai_agent_management":"rw"}`).id, `{"ai_agent_management":"rw"}`, f.huy},
	} {
		if code, raw := f.as(c.user, "member", c.permissions, http.MethodPost, "/agent-tasks", map[string]any{"agent_id": f.agentID, "goal": "x", "conversation_id": c.conversation}); code != http.StatusBadRequest || !strings.Contains(raw, "agent_task_conversation_refused") {
			t.Errorf("%s: %d %s", name, code, raw)
		}
	}
	id := f.give(t, f.huy)
	f.runOnce(t, id, func(call taskToolCall, listed []string) {
		if !slices.Contains(listed, agents.ToolReadConversations) || !slices.Contains(listed, agents.ToolProposeReply) {
			t.Errorf("listed %v", listed)
		}
		if strings.Contains(f.input, "Huy Nón") || !strings.Contains(f.input, f.huy) {
			t.Errorf("brief = %s", f.input)
		}
		if got, failed := call(agents.ToolReadConversations, map[string]any{"action": "read"}); failed || !strings.Contains(got, "Còn mũ FF901") || !strings.Contains(got, `"reply":{"allowed":true,"account":"company"`) {
			t.Errorf("read = %s", got)
		}
		if got, failed := call(agents.ToolReadConversations, map[string]any{"action": "read", "conversation_id": f.nhom}); !failed {
			t.Errorf("read another = %s", got)
		}
		if got, failed := call(agents.ToolProposeReply, map[string]any{"replies": []any{map[string]any{"conversation_id": f.nhom, "text": "Dạ"}}}); !failed {
			t.Errorf("wrote to another = %s", got)
		}
		if got, failed := call(agents.ToolProposeReply, map[string]any{"replies": []any{map[string]any{"text": strings.Repeat("a", 41)}}}); !failed || !strings.Contains(got, "tối đa 40") {
			t.Errorf("a long one = %s", got)
		}
		if got, failed := call(agents.ToolSearchWeb, map[string]any{"query": "Huy"}); !failed {
			t.Errorf("searched the web about a customer = %s", got)
		}
		// The customer writes while the agent works: it reads that first.
		later := f.says(t, f.huy, "customer", 1, "Màu đen nhé")
		for name, read := range map[string]string{"what it had read": asked, "nothing": "", "a message of nobody": pkg.NewUUID()} {
			if got, failed := call(agents.ToolProposeReply, map[string]any{"replies": []any{map[string]any{"text": "Dạ còn ạ", "last_message_id": read}}}); !failed || !strings.Contains(got, "chưa đọc") {
				t.Errorf("drafted after %s = %s", name, got)
			}
		}
		if got, failed := call(agents.ToolProposeReply, map[string]any{"replies": []any{map[string]any{"text": "Dạ còn ạ", "last_message_id": later}}}); failed {
			t.Errorf("draft = %s", got)
		}
	})

	page, raw := f.sees(t, f.lan.id, "member", replyGrant, id)
	if page.Status != agenttask.WaitingHuman || !page.CanDecide || page.Question == nil || len(page.Question.Action.Items) != 1 || strings.Contains(raw, `"args":{`) {
		t.Fatalf("page = %s", raw)
	}
	if c := page.Conversation; c == nil || c.ID != f.huy || c.Name != "Anh Huy Nón" || c.ChannelName != "OA Sỉ" || c.ChannelType != "zalo_oa" {
		t.Errorf("conversation = %+v", c)
	}
	item := page.Question.Action.Items[0]
	if item.Name != "Anh Huy Nón" || item.Channel != "OA Sỉ" || item.Text != "Dạ còn ạ" || item.Account != inbox.AccountCompany || item.MaxText != 40 || len(item.Newer) != 0 || len(item.Warnings) != 0 || item.Asked == nil || item.Asked.Text != "Màu đen nhé" {
		t.Errorf("item = %+v", item)
	}
	boss := f.member(t, "Tú", "owner", `{}`)
	if page, raw := f.sees(t, boss.id, "owner", "", id); page.CanDecide || page.Question == nil {
		t.Errorf("an owner decides on Lan's message: %s", raw)
	}
	if code, raw := f.approve(boss.id, "owner", id, page.Question, nil); code != http.StatusForbidden || !strings.Contains(raw, "dưới tên họ") {
		t.Errorf("an owner approved: %d %s", code, raw)
	}
	if page, raw := f.sees(t, "ai-khac", "member", `{"ai_agent_management":"rw"}`, id); !page.Restricted || page.Title != "" || page.Goal != "" || strings.Contains(raw, "Huy") || strings.Contains(raw, "Trả lời khách") {
		t.Errorf("someone without the right to messages reads %s", raw)
	}

	f.says(t, f.huy, "customer", 2, "À thôi lấy FF818 nhé")
	if code, raw := f.approve(f.lan.id, "member", id, page.Question, nil); code != http.StatusConflict || !strings.Contains(raw, "agent_task_conversation_moved") {
		t.Fatalf("approved past a new message: %d %s", code, raw)
	}
	page, _ = f.sees(t, f.lan.id, "member", replyGrant, id)
	item = page.Question.Action.Items[0]
	if len(item.Newer) != 1 || item.MoreNewer || item.Asked == nil || item.Asked.Text != "Màu đen nhé" || item.Newer[0].Text != "À thôi lấy FF818 nhé" {
		t.Fatalf("newer = %+v", item.Newer)
	}
	choice := func(text string) any {
		return []any{map[string]any{"key": item.Key, "text": text, "last_id": item.LastID}}
	}
	for name, items := range map[string]any{"nothing": []any{}, "too long": choice(strings.Repeat("a", 41)), "empty": choice(" ")} {
		if code, raw := f.approve(f.lan.id, "member", id, page.Question, items); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, raw)
		}
	}
	if code, raw := f.approve(f.lan.id, "member", id, page.Question, choice("Dạ còn FF818 ạ")); code != http.StatusOK {
		t.Fatalf("approve = %d %s", code, raw)
	}
	if code, _ := f.approve(f.lan.id, "member", id, page.Question, choice("Dạ còn FF818 ạ")); code != http.StatusConflict {
		t.Errorf("approved twice: %d", code)
	}
	if got := f.route.all(); !slices.Equal(got, []string{"Anh Huy Nón: Dạ còn FF818 ạ"}) {
		t.Errorf("sent %v", got)
	}
	if got := f.result(t, id); got != "Anh Huy Nón: đã gửi.\nNgười duyệt đã sửa lời cho Anh Huy Nón thành: Dạ còn FF818 ạ" {
		t.Errorf("result = %s", got)
	}
	var row models.InboxOutgoing
	if err := db.DB.Where("tenant_id = ?", f.tenant).Take(&row).Error; err != nil || row.UserID != f.lan.id || row.SenderName != "Lan" {
		t.Errorf("sent as %+v, %v", row, err)
	}
	var log models.ActivityLog
	if err := db.DB.Where("tenant_id = ? AND action = ?", f.tenant, "conversation.reply").Take(&log).Error; err != nil || log.UserID != f.lan.id || strings.Contains(fmt.Sprint(log), "FF818") {
		t.Errorf("log = %+v, %v", log, err)
	}
	var given models.ActivityLog
	if err := db.DB.Where("tenant_id = ? AND action = ?", f.tenant, "agent_tasks.create").Take(&given).Error; err != nil || strings.Contains(fmt.Sprint(given), "Trả lời khách") {
		t.Errorf("log = %+v, %v", given, err)
	}

	// The same words again are not drafted: the customer has written nothing.
	again := f.give(t, f.huy)
	if got, failed := f.one(t, again, agents.ToolProposeReply, map[string]any{"replies": []any{map[string]any{"text": "Dạ còn FF818 ạ", "last_message_id": f.last(t, f.huy)}}}); !failed || !strings.Contains(got, "đã gửi rồi") {
		t.Errorf("the same again = %s", got)
	}
}

// An agent with the tools ticked answers customers of several channels at one
// go: the giver takes some, and learns what became of each.
func TestAgentAnswersManyConversationsMySQL(t *testing.T) {
	f := newReplyFixture(t, agents.ToolReadConversations, agents.ToolProposeReply)
	f.says(t, f.huy, "customer", 1, "Còn mũ không?")
	f.says(t, f.page, "customer", 2, "Giá bao nhiêu shop?")
	f.says(t, f.nhom, "customer", 3, "Giao chưa?")
	id := f.give(t, "")
	reply := func(conversation, text string) map[string]any {
		return map[string]any{"conversation_id": conversation, "text": text, "last_message_id": f.last(t, conversation)}
	}
	f.runOnce(t, id, func(call taskToolCall, _ []string) {
		got, failed := call(agents.ToolReadConversations, map[string]any{"action": "list", "waiting": true, "latest": 1})
		if failed || !strings.Contains(got, "Bình Fanpage") || !strings.Contains(got, "Anh Huy Nón") || !strings.Contains(got, "Giá bao nhiêu shop?") || strings.Count(got, `"allowed":true`) != 3 {
			t.Errorf("waiting = %s", got)
		}
		if got, failed := call(agents.ToolReadConversations, map[string]any{"action": "search", "query": "bao nhiêu"}); failed || !strings.Contains(got, f.page) {
			t.Errorf("search = %s", got)
		}
		// One that cannot go out holds back all: the agent mends it.
		db.DB.Model(&models.Channel{}).Where("id = ?", f.fanpage).Update("is_active", false)
		if got, failed := call(agents.ToolProposeReply, map[string]any{"replies": []any{reply(f.huy, "Dạ còn"), reply(f.page, "Dạ 900k")}}); !failed || !strings.Contains(got, "Tin 2 (Bình Fanpage): kênh đang tắt") || strings.Contains(got, "Tin 1") {
			t.Errorf("a channel that is off = %s", got)
		}
		db.DB.Model(&models.Channel{}).Where("id = ?", f.fanpage).Update("is_active", true)
		if got, failed := call(agents.ToolProposeReply, map[string]any{"replies": []any{reply(f.huy, "Dạ còn"), reply(f.page, "Dạ 900k"), reply(f.nhom, "Dạ rồi")}}); failed {
			t.Errorf("draft = %s", got)
		}
	})
	page, raw := f.sees(t, f.lan.id, "member", replyGrant, id)
	if page.Question == nil || len(page.Question.Action.Items) != 3 || page.Question.Action.Items[1].ChannelType != "facebook" {
		t.Fatalf("page = %s", raw)
	}
	items := page.Question.Action.Items

	// Meanwhile nobody drafts for the same customers beside it.
	other := f.give(t, "")
	if got, failed := f.one(t, other, agents.ToolProposeReply, map[string]any{"replies": []any{reply(f.huy, "Dạ hết")}}); !failed || !strings.Contains(got, "đang chờ người giao duyệt") {
		t.Errorf("a second draft = %s", got)
	}

	f.route.refuse = f.page
	if code, raw := f.approve(f.lan.id, "member", id, page.Question, []any{
		map[string]any{"key": items[0].Key, "text": items[0].Text, "last_id": items[0].LastID}, map[string]any{"key": items[1].Key, "text": items[1].Text, "last_id": items[1].LastID},
	}); code != http.StatusOK {
		t.Fatalf("approve = %d %s", code, raw)
	}
	if got := f.route.all(); !slices.Equal(got, []string{"Anh Huy Nón: Dạ còn"}) {
		t.Errorf("sent %v", got)
	}
	want := "Anh Huy Nón: đã gửi.\nBình Fanpage: tin không gửi được: đã quá thời hạn được nhắn cho khách này.\nNhóm sỉ Hà Nội: người duyệt bỏ tin này, không gửi."
	if got := f.result(t, id); got != want {
		t.Errorf("result = %s", got)
	}
}

// A file of a message is read and sent on; one of another conversation says
// where it comes from.
func TestAgentSendsFilesOfMessagesMySQL(t *testing.T) {
	f := newReplyFixture(t, agents.ToolReadConversations, agents.ToolProposeReply)
	with := func(conversation, stored, name, data string) string {
		t.Helper()
		id, dir := f.says(t, conversation, "customer", 1, ""), filepath.Join(f.files, f.tenant, conversation)
		if err := errors.Join(os.MkdirAll(dir, 0o755), os.WriteFile(filepath.Join(dir, stored), []byte(data), 0o600)); err != nil {
			t.Fatal(err)
		}
		local := strings.Join([]string{f.tenant, conversation, stored}, "/")
		attachments, _ := json.Marshal([]map[string]any{{"type": "file", "name": name, "local_path": local}})
		db.DB.Model(&models.Message{}).Where("id = ?", id).Updates(map[string]any{"attachments": string(attachments), "content_type": "file"})
		return mcp.MessageFileID(id, 0)
	}
	mine, theirs := with(f.huy, "a1.csv", "don-hang.csv", "Mã,SL\nFF901,7\n"), with(f.page, "b1.csv", "bang-gia.csv", "Mã,Giá\nFF901,900\n")
	id := f.give(t, "")
	f.runOnce(t, id, func(call taskToolCall, _ []string) {
		if got, failed := call(agents.ToolReadConversations, map[string]any{"action": "read", "conversation_id": f.huy}); failed || !strings.Contains(got, mine) || !strings.Contains(got, "don-hang.csv") {
			t.Errorf("read = %s", got)
		}
		if got, failed := call(agents.ToolReadConversations, map[string]any{"action": "file", "file_id": mine}); failed || !strings.Contains(got, "FF901") {
			t.Errorf("file = %s", got)
		}
		if got, failed := call(agents.ToolReadConversations, map[string]any{"action": "file", "file_id": mcp.MessageFileID(pkg.NewUUID(), 0)}); !failed {
			t.Errorf("a file of no message = %s", got)
		}
		if got, failed := call(agents.ToolProposeReply, map[string]any{"replies": []any{map[string]any{"conversation_id": f.huy, "text": "Dạ em gửi bảng giá", "last_message_id": f.last(t, f.huy), "file_ids": []string{theirs}}}}); failed {
			t.Errorf("draft = %s", got)
		}
	})
	page, raw := f.sees(t, f.lan.id, "member", replyGrant, id)
	if page.Question == nil {
		t.Fatalf("page = %s", raw)
	}
	item := page.Question.Action.Items[0]
	if !slices.Equal(item.Files, []string{"bang-gia.csv (từ hội thoại Bình Fanpage)"}) || !slices.Equal(item.Warnings, []string{agenttask.ItemFileElsewhere}) {
		t.Errorf("item = %+v", item)
	}
	if code, raw := f.approve(f.lan.id, "member", id, page.Question, nil); code != http.StatusOK {
		t.Fatalf("approve = %d %s", code, raw)
	}
	if got := f.route.all(); !slices.Equal(got, []string{"Anh Huy Nón: Dạ em gửi bảng giá", "Anh Huy Nón: bang-gia.csv"}) {
		t.Errorf("sent %v", got)
	}

	// Bound to one conversation, an agent opens no file of another.
	agent, _ := agents.GetAnyAgent(t.Context(), f.tenant, f.agentID)
	agent.Tools = nil
	if _, err := agents.SaveAgent(t.Context(), f.tenant, "admin", agent); err != nil {
		t.Fatal(err)
	}
	if got, failed := f.one(t, f.give(t, f.huy), agents.ToolReadConversations, map[string]any{"action": "file", "file_id": theirs}); !failed || strings.Contains(got, "900") {
		t.Errorf("a file of another conversation = %s", got)
	}
	if got, failed := f.one(t, f.give(t, f.huy), agents.ToolProposeReply, map[string]any{"replies": []any{map[string]any{"file_ids": []string{theirs}}}}); !failed || !strings.Contains(got, "không được mở") {
		t.Errorf("sent on a file of another conversation = %s", got)
	}
}

// The approver reads what came after the draft, or is told that there is more.
func TestApproverReadsWhatCameAfterADraftMySQL(t *testing.T) {
	f := newReplyFixture(t)
	first := f.says(t, f.huy, "customer", 0, "Còn mũ không?")
	question := func() agenttask.ActionItem {
		q := &agenttask.Question{Action: &agenttask.Action{Items: []agenttask.ActionItem{{ConversationID: f.huy, LastID: first}}}}
		showNewer(t.Context(), f.tenant, q)
		return q.Action.Items[0]
	}
	link := f.says(t, f.huy, "customer", 1, `{"title":"Mẫu này còn không","description":"Royal","href":"https://shop.example/ff901"}`)
	card := f.says(t, f.huy, "customer", 2, `{"title":"Chị Hoa","description":"{\"phone\":\"0900\"}","href":""}`)
	for id, kind := range map[string]string{link: "link", card: "contact_card", f.says(t, f.huy, "customer", 3, ""): "sticker"} {
		if err := db.DB.Model(&models.Message{}).Where("id = ?", id).Update("content_type", kind).Error; err != nil {
			t.Fatal(err)
		}
	}
	item := question()
	var said []string
	for _, m := range item.Newer {
		said = append(said, m.Text)
	}
	if want := []string{"Mẫu này còn không Royal https://shop.example/ff901", "Chị Hoa", "[sticker]"}; !slices.Equal(said, want) || item.MoreNewer {
		t.Errorf("newer = %q, more %v", said, item.MoreNewer)
	}
	var last string
	for i := range maxNewer {
		last = f.says(t, f.huy, "customer", 4+i, fmt.Sprintf("tin %d", i))
	}
	if item = question(); len(item.Newer) != maxNewer || !item.MoreNewer || item.Newer[0].Text != "tin 0" || item.LastID != last || item.Asked == nil || item.Asked.Text != "Còn mũ không?" {
		t.Errorf("item = %+v", item)
	}
}

// What cannot be delivered in time is told as it is, and not sent twice.
func TestReplyOutcome(t *testing.T) {
	rows := []models.InboxOutgoing{{Kind: inbox.Text, Status: inbox.Sent}, {Kind: "file", FileName: "a.pdf", Status: inbox.Unknown}}
	for want, rows := range map[string][]models.InboxOutgoing{
		"đã gửi.":                              rows[:1],
		"đã gửi một phần, file a.":             rows,
		"file a.pdf chưa rõ":                   rows[1:],
		"tin đang chờ gửi":                     {{Kind: inbox.Text, Status: inbox.Queued}},
		"tin không gửi được: đã hết lượt nhắn": {{Kind: inbox.Text, Status: inbox.Failed, Error: inbox.CodeQuota}},
		"chưa rõ tin đã tới":                   nil,
	} {
		if got := replyOutcome(rows); !strings.HasPrefix(got, want) {
			t.Errorf("outcome = %s, want %s", got, want)
		}
	}
}

// Work given in a chat beside a conversation is about that one, unless the
// model says otherwise; the card shows which.
func TestAppChatGivesWorkAboutAConversationMySQL(t *testing.T) {
	f := newReplyFixture(t)
	lan := f.lan
	if err := db.DB.Exec("UPDATE user_tenants SET permissions = ? WHERE tenant_id = ? AND user_id = ?", `{"messages":"rw","company_zalo":"rw","ai_agent_management":"rw","personal_assistants":"rw"}`, f.tenant, lan.id).Error; err != nil {
		t.Fatal(err)
	}
	lan.assistant("Trợ lý Lan")
	web := lan.assistant("Trợ lý Web", agents.ToolSearchWeb)
	f.staff(t, lan.id, http.MethodPost, "/my-assistants", assistantDraft("Trưởng nhóm", map[string]any{"delegates": []string{web}}), http.StatusOK)
	var got string
	give := func(tool string, body, args gin.H) (task models.AgentTask, card string) {
		t.Helper()
		args["goal"] = "Báo giá FF901 " + pkg.NewUUID()
		_, _, cards := lan.ask(body, toolOnce(&got, tool, args))
		if len(cards) != 1 {
			t.Fatalf("cards = %v, the tool said %s", cards, got)
		}
		if out := lan.must(http.MethodPost, "/actions/"+cards[0]["id"].(string)+"/confirm", nil, http.StatusOK)["action"].(map[string]any); out["status"] != "done" {
			t.Fatalf("confirmed = %v", out)
		}
		if err := db.DB.Where("tenant_id = ? AND goal = ?", f.tenant, args["goal"]).Take(&task).Error; err != nil {
			t.Fatal(err)
		}
		return task, fmt.Sprint(cards[0])
	}
	beside := gin.H{"text": "Giao báo giá", "conversation_id": f.huy}
	company, mine := gin.H{"agent": "Tra cứu"}, gin.H{"action": "give", "assistant": "Trợ lý Lan"}
	with := func(args gin.H, conversation string) gin.H {
		out := gin.H{"conversation_id": conversation}
		for key, value := range args {
			out[key] = value
		}
		return out
	}
	for name, c := range map[string]struct {
		tool       string
		body, args gin.H
		want       string
		says       string
	}{
		"beside it":             {agents.ToolGiveAgentWork, beside, company, f.huy, "Anh Huy Nón (OA Sỉ)"},
		"an assistant":          {agents.ToolMyAssistantWork, beside, mine, f.huy, "Anh Huy Nón (OA Sỉ)"},
		"another one":           {agents.ToolGiveAgentWork, beside, with(company, f.page), f.page, "Bình Fanpage (Fanpage Nón)"},
		"none, beside one":      {agents.ToolGiveAgentWork, beside, with(company, noConversation), "", ""},
		"from any other chat":   {agents.ToolMyAssistantWork, gin.H{"text": "Giao"}, with(mine, f.page), f.page, "Bình Fanpage (Fanpage Nón)"},
		"one who reads the web": {agents.ToolMyAssistantWork, beside, gin.H{"action": "give", "assistant": "Trợ lý Web", "conversation_id": f.huy}, f.huy, "Anh Huy Nón (OA Sỉ)"},
		"about none":            {agents.ToolGiveAgentWork, gin.H{"text": "Giao"}, company, "", ""},
	} {
		task, card := give(c.tool, c.body, c.args)
		if task.ConversationID != c.want || strings.Contains(card, "conversation") != (c.want != "") || !strings.Contains(card, c.says) {
			t.Errorf("%s: about %q, card %s", name, task.ConversationID, card)
		}
		db.DB.Model(&models.AgentTask{}).Where("tenant_id = ?", f.tenant).Update("status", agenttask.Cancelled)
	}
	// Work about a customer may not go to the web: the model says which it is.
	if err := db.DB.Model(&models.AIAgent{}).Where("tenant_id = ? AND name = ?", f.tenant, "Tra cứu").Update("tools", `["`+agents.ToolSearchWeb+`"]`).Error; err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		tool string
		args gin.H
	}{
		"an assistant":             {agents.ToolMyAssistantWork, gin.H{"action": "give", "assistant": "Trợ lý Web", "goal": "x"}},
		"one with such a teammate": {agents.ToolMyAssistantWork, gin.H{"action": "give", "assistant": "Trưởng nhóm", "goal": "x"}},
		"an agent of the company":  {agents.ToolGiveAgentWork, gin.H{"agent": "Tra cứu", "goal": "x"}},
	} {
		if _, _, cards := lan.ask(beside, toolOnce(&got, c.tool, c.args)); len(cards) != 0 || !strings.Contains(got, "which_conversation") || !strings.Contains(got, f.huy) {
			t.Errorf("%s = %v, %s", name, cards, got)
		}
	}
	unknown := with(company, pkg.NewUUID())
	unknown["goal"] = "x"
	if _, _, cards := lan.ask(gin.H{"text": "Giao"}, toolOnce(&got, agents.ToolGiveAgentWork, unknown)); len(cards) != 0 || !strings.Contains(got, "conversation_not_found") {
		t.Errorf("an unknown conversation = %v, %s", cards, got)
	}

	// A file of a message is read there too, by who may read messages, and
	// closes the chat to the web.
	file := mcp.MessageFileID(f.says(t, f.huy, "customer", 1, "ảnh"), 0)
	chat, _, _ := lan.ask(gin.H{"text": "Đọc file"}, toolOnce(&got, agents.ToolReadFile, gin.H{"file_id": file}))
	var row models.AppChat
	if db.DB.Where("id = ?", chat).Take(&row); !row.Private || !strings.Contains(got, "không có file này") {
		t.Errorf("private = %v, the tool said %s", row.Private, got)
	}
	f.member(t, "Khách", "member", `{}`).ask(gin.H{"text": "Đọc file"}, toolOnce(&got, agents.ToolReadFile, gin.H{"file_id": file}))
	if !strings.Contains(got, "chưa có quyền xem tin nhắn") {
		t.Errorf("without the right to messages = %s", got)
	}
}
