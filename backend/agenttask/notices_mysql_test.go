package agenttask

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// chatID is the person's chat with the bot: one of this test's own.
func (f fixture) chatID() string { return "chat-" + f.tenant[:8] }

// chatTask gives an assistant work in the person's chat ("" on the page).
func (f fixture) chatTask(t *testing.T, a agents.Agent, chat, goal string) models.AgentTask {
	t.Helper()
	id := pkg.NewUUID()
	if chat != "" {
		if err := f.store.ReportTo(t.Context(), f.tenant, id, chat); err != nil {
			t.Fatal(err)
		}
	}
	task, err := f.store.CreateRoot(t.Context(), NewTask{ID: id, TenantID: f.tenant, AgentID: a.ID, OwnerUserID: f.user, Title: goal, Goal: goal}, f.user, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// chatWork gives an assistant work from the person's chat, and a part of it to
// helper.
func (f fixture) chatWork(t *testing.T, lead, helper agents.Agent, chat string) (root, part models.AgentTask) {
	t.Helper()
	root = f.chatTask(t, lead, chat, "Báo cáo tồn")
	f.claim(t, root.ID)
	part, err := f.store.Delegate(t.Context(), root.ID, NewTask{TenantID: f.tenant, AgentID: helper.ID, Title: "Đếm kho", Goal: "Đếm kho"}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	f.claim(t, part.ID)
	return root, part
}

// owed lists the news of the fixture's work due at at.
func (f fixture) owed(t *testing.T, at time.Time) []Notice {
	t.Helper()
	due, err := f.store.DueNotices(t.Context(), at, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var own []Notice
	for _, d := range due {
		if d.TenantID == f.tenant {
			own = append(own, d)
		}
	}
	return own
}

func (f fixture) take(t *testing.T, id string) Notice {
	t.Helper()
	due := f.owed(t, time.Now())
	if len(due) != 1 || due[0].TaskID != id {
		t.Fatalf("owed = %+v, want task %s", due, id)
	}
	taken, ok, err := f.store.TakeNotice(t.Context(), due[0], time.Now())
	if err != nil || !ok {
		t.Fatalf("take: %v %v", ok, err)
	}
	if _, again, _ := f.store.TakeNotice(t.Context(), due[0], time.Now()); again {
		t.Error("two processes took one message")
	}
	return taken
}

// text is the message n sends.
func (f fixture) text(t *testing.T, n Notice) string {
	t.Helper()
	task, err := f.store.Get(t.Context(), f.tenant, n.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	text, err := f.store.NoticeText(t.Context(), task)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// Work given in a chat owes that chat a message when any of its assistants
// asks and when the whole of it ends, until the person answers or stops it.
func TestChatWorkOwesNoticesMySQL(t *testing.T) {
	f := mysqlFixture(t)
	helper := f.assistant(t, "Kho")
	lead := f.assistant(t, "Điều phối", helper.ID)
	root, part := f.chatWork(t, lead, helper, f.chatID())
	if due := f.owed(t, time.Now()); len(due) != 0 {
		t.Fatalf("running work owes %+v", due)
	}
	ask := func(id string) {
		t.Helper()
		if _, err := f.store.Ask(t.Context(), f.tenant, id, AgentActor(helper.ID), Question{Kind: AskQuestion, Text: "Lấy **kho nào**?", Options: []string{"**Quận 7**", "Thủ Đức"}}, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	answer := func(id string) {
		t.Helper()
		if _, err := f.store.Answer(t.Context(), f.tenant, id, f.user, func(Store, models.AgentTask, Question) (string, any, error) { return "Quận 7", nil, nil }); err != nil {
			t.Fatal(err)
		}
	}

	// Answered on the page before it goes out: no longer owed.
	ask(part.ID)
	answer(part.ID)
	if due := f.owed(t, time.Now()); len(due) != 0 {
		t.Fatalf("answered question owes %+v", due)
	}

	f.claim(t, part.ID)
	ask(part.ID)
	taken := f.take(t, part.ID)
	text := f.text(t, taken)
	for _, want := range []string{"Kho cần bạn", "Báo cáo tồn", "Lấy kho nào?", "Chọn: Quận 7 / Thủ Đức", "trả lời ngay tại đây", "chờ đến"} {
		if !strings.Contains(text, want) {
			t.Errorf("notice lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "{") || strings.Contains(text, "duyệt") {
		t.Errorf("notice = %s", text)
	}
	// The chat is busy, then the send fails: tried again, a while later.
	if err := f.store.HoldNotice(t.Context(), taken, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if due := f.owed(t, time.Now()); len(due) != 0 {
		t.Fatalf("held message is due: %+v", due)
	}
	if held := f.owed(t, time.Now().Add(2*time.Minute)); len(held) != 1 || held[0].Tries != 0 {
		t.Fatalf("held = %+v", held)
	}
	at := time.Now()
	for try := 1; try <= noticeTries; try++ {
		at = at.Add(noticeRetry + time.Second)
		due := f.owed(t, at)
		if len(due) != 1 {
			t.Fatalf("try %d: owed %+v", try, due)
		}
		var ok bool
		var err error
		if taken, ok, err = f.store.TakeNotice(t.Context(), due[0], at); err != nil || !ok || LastNoticeTry(taken) != (try == noticeTries) {
			t.Fatalf("try %d: %v %v %+v", try, ok, err, taken)
		}
	}

	// The person answers while it is on its way; what they are asked next is
	// a message of its own.
	answer(part.ID)
	f.claim(t, part.ID)
	ask(part.ID)
	if err := f.store.CloseNotice(t.Context(), taken, true, "Đã nhắn"); err != nil {
		t.Fatal(err)
	}
	taken = f.take(t, part.ID)
	if taken.Tries != 1 {
		t.Errorf("new question starts at try %d", taken.Tries)
	}
	if err := f.store.CloseNotice(t.Context(), taken, true, "Đã nhắn"); err != nil {
		t.Fatal(err)
	}
	if due := f.owed(t, time.Now().Add(time.Hour)); len(due) != 0 {
		t.Fatalf("sent message is still owed: %+v", due)
	}

	// The sender may answer without the opening keyword while it is asked.
	grant := &engine.AssistantsGrant{UserID: f.user, TurnID: "m1", ChatID: f.chatID()}
	elsewhere, unconfirmed := &engine.AssistantsGrant{UserID: f.user, ChatID: "another"}, &engine.AssistantsGrant{UserID: f.user}
	wrote := func(g *engine.AssistantsGrant, while time.Duration) bool { return WroteHere(t.Context(), g, while) }
	asks := func(user string) bool {
		t.Helper()
		asked, err := AsksByChat(t.Context(), f.tenant, user)
		if err != nil {
			t.Fatal(err)
		}
		return asked
	}
	if !wrote(grant, 0) || wrote(elsewhere, time.Hour) || wrote(nil, time.Hour) || wrote(unconfirmed, time.Hour) {
		t.Error("the chat opens to the wrong message")
	}
	if !asks(f.user) || asks("colleague") {
		t.Error("the open question is not known, or is another's")
	}

	// A part's end is its parent's; the end of the whole goes to the person.
	answer(part.ID)
	if wrote(grant, 0) || asks(f.user) {
		t.Error("an answered question still waits")
	}
	if _, err := f.store.Finish(t.Context(), f.tenant, part.ID, Succeeded, "40 cái", AgentActor(helper.ID)); err != nil {
		t.Fatal(err)
	}
	if due := f.owed(t, time.Now()); len(due) != 0 {
		t.Fatalf("a part's end owes %+v", due)
	}
	long := strings.Repeat("dòng kết quả 🙂 ", 400)
	if _, err := f.store.Finish(t.Context(), f.tenant, root.ID, Succeeded, long, AgentActor(lead.ID)); err != nil {
		t.Fatal(err)
	}
	if block := AssistantsIntentRule(t.Context(), f.tenant, grant); strings.Contains(block, "\n<viec_vua_bao>") {
		t.Errorf("told of before the message went out: %s", block)
	}
	t.Setenv("APP_URL", "https://cqa.example")
	taken = f.take(t, root.ID)
	if text = f.text(t, taken); !strings.HasPrefix(text, "✅ Điều phối đã làm xong: Báo cáo tồn") ||
		!strings.Contains(text, "Xem đầy đủ: https://cqa.example/") || !strings.HasSuffix(text, "/my-assistants?task="+root.ID) || len([]rune(text)) > noticeMaxUnits {
		t.Errorf("notice = %s", text)
	}
	// However long the rest is, the result gives way and the link stays whole.
	wide, err := f.store.Get(t.Context(), f.tenant, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	wide.Title, wide.Result = strings.Repeat("việc 🙂 ", 28), strings.Repeat("🙂", 3000)
	for range noticeMaxFiles {
		if err := f.store.DB.Create(&models.AgentTaskFile{ID: pkg.NewUUID(), TenantID: f.tenant, TaskID: root.ID,
			Name: strings.Repeat("ten-file-dai-", 8) + ".xlsx", CreatedAt: time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if text, err = f.store.NoticeText(t.Context(), wide); err != nil || !strings.HasSuffix(text, "/my-assistants?task="+root.ID) || zaloUnits(text) > noticeMaxUnits || zaloUnits(text) < noticeMaxUnits-10 {
		t.Errorf("wide notice (%v, %d units) = %s", err, zaloUnits(text), text)
	}
	if err := f.store.CloseNotice(t.Context(), taken, true, "Đã nhắn"); err != nil {
		t.Fatal(err)
	}
	if !wrote(grant, time.Minute) || wrote(grant, 0) {
		t.Error("the news of an end opens the chat for a while only")
	}
	if block := AssistantsIntentRule(t.Context(), f.tenant, grant); !strings.Contains(block, "\n<viec_vua_bao>\n- task_id "+root.ID+", trợ lý Điều phối, việc \"Báo cáo tồn\": đã xong\n</viec_vua_bao>") {
		t.Errorf("classifier rule = %s", block)
	}
	if block := AssistantsIntentRule(t.Context(), f.tenant, elsewhere); strings.Contains(block, "\n<viec_vua_bao>") {
		t.Errorf("another chat was told of it: %s", block)
	}
	EndChat(t.Context(), elsewhere)
	EndChat(t.Context(), unconfirmed)
	if !wrote(grant, time.Minute) {
		t.Error("a goodbye elsewhere closed this chat")
	}
	EndChat(t.Context(), grant)
	if wrote(grant, time.Hour) {
		t.Error("the chat opens again after the goodbye")
	}
	// The page says what became of the messages; the history the assistants
	// read when they run does not.
	notes, err := f.store.NoticeNotes(t.Context(), f.tenant, []string{root.ID})
	if err != nil || len(notes) == 0 || notes[len(notes)-1].Note != "Đã nhắn" || notes[len(notes)-1].ClosedAt == nil {
		t.Errorf("notes = %+v, %v", notes, err)
	}
	events, err := f.store.Events(t.Context(), f.tenant, []string{root.ID}, 0)
	if err != nil || slices.ContainsFunc(events, func(e models.AgentTaskEvent) bool { return strings.Contains(e.Text, "Đã nhắn") }) {
		t.Errorf("history = %+v, %v", events, err)
	}

	// The work is gone, and so is what was kept of its messages.
	if err := f.store.DeleteTree(t.Context(), f.tenant, root.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ReportTo(t.Context(), f.tenant, root.ID, f.chatID()); err != nil {
		t.Fatal(err)
	}
	left := func() (notices, chats int64) {
		f.store.DB.Model(&models.AgentTaskNotice{}).Where("tenant_id = ?", f.tenant).Count(&notices)
		f.store.DB.Model(&models.AgentTaskChat{}).Where("tenant_id = ?", f.tenant).Count(&chats)
		return
	}
	if err := f.store.PruneNotices(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if notices, chats := left(); notices != 0 || chats != 1 {
		t.Errorf("%d notices, %d chats kept; a chat waits a while for its work", notices, chats)
	}
	if err := f.store.PruneNotices(t.Context(), time.Now().Add(2*noticeOrphan)); err != nil {
		t.Fatal(err)
	}
	if _, chats := left(); chats != 0 {
		t.Errorf("%d chats without work kept", chats)
	}
}

// Nothing is owed for work given on the page, stopped work, or while the
// company's agents are off; a question nobody answers ends the work, which is
// news again.
func TestNoticesOnlyWhereOwedMySQL(t *testing.T) {
	f := mysqlFixture(t)
	helper := f.assistant(t, "Kho")
	lead := f.assistant(t, "Điều phối", helper.ID)
	q := Question{Kind: AskApproval, Text: "Gửi email?", Action: &Action{Tool: agents.ToolSendEmail}}

	page, _ := f.chatWork(t, lead, helper, "")
	if _, err := f.store.Ask(t.Context(), f.tenant, page.ID, AgentActor(lead.ID), q, time.Hour); err != nil {
		t.Fatal(err)
	}
	stopped, _ := f.chatWork(t, lead, helper, f.chatID())
	if _, err := f.store.Ask(t.Context(), f.tenant, stopped.ID, AgentActor(lead.ID), q, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Cancel(t.Context(), f.tenant, stopped.ID, UserActor(f.user)); err != nil {
		t.Fatal(err)
	}
	// The stop itself is all there is to hear of; the sender ends the reports.
	if due := f.owed(t, time.Now().Add(time.Hour)); len(due) != 1 || due[0].RootID != stopped.ID || due[0].Status != Cancelled {
		t.Fatalf("owed = %+v", due)
	}
	if err := f.store.EndReport(t.Context(), stopped.ID); err != nil {
		t.Fatal(err)
	}

	asked := f.chatTask(t, lead, f.chatID(), "Gửi báo cáo")
	f.claim(t, asked.ID)
	if _, err := f.store.Ask(t.Context(), f.tenant, asked.ID, AgentActor(lead.ID), q, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := agents.SetEnabled(t.Context(), f.tenant, f.user, false); err != nil {
		t.Fatal(err)
	}
	if due := f.owed(t, time.Now()); len(due) != 0 {
		t.Fatalf("agents are off, owed = %+v", due)
	}
	if err := agents.SetEnabled(t.Context(), f.tenant, f.user, true); err != nil {
		t.Fatal(err)
	}
	taken := f.take(t, asked.ID)
	if text := f.text(t, taken); !strings.Contains(text, "mở trang Trợ lý của tôi để xem và duyệt") || strings.Contains(text, "trả lời ngay tại đây") {
		t.Errorf("approval notice = %s", text)
	}
	if err := f.store.CloseNotice(t.Context(), taken, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ExpireWaits(t.Context(), time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	due := f.owed(t, time.Now().Add(3*time.Hour))
	if len(due) != 1 || due[0].TaskID != asked.ID {
		t.Fatalf("expired question: owed = %+v", due)
	}
	if text := f.text(t, due[0]); !strings.HasPrefix(text, "⚠️ Điều phối chưa làm được: Gửi báo cáo") || !strings.Contains(text, "Hết thời gian chờ") {
		t.Errorf("failure notice = %s", text)
	}
}

func TestClipUnits(t *testing.T) {
	short := strings.Repeat("🙂", 10)
	if clipUnits(short, 20) != short {
		t.Error("cut a text that fits")
	}
	if cut := clipUnits(short, 19); cut != strings.Repeat("🙂", 9)+"…" {
		t.Errorf("cut to %s", cut)
	}
	if cut := clipUnits(short, -5); cut != "…" {
		t.Errorf("no room: %s", cut)
	}
}

// The bot tells a turn only of ends it wrote about: not of work it asked about
// and the person then stopped, or whose end is still to go out.
func TestReportedWorkIsWhatThePersonWasToldMySQL(t *testing.T) {
	f := mysqlFixture(t)
	assistant := f.assistant(t, "Kho")
	asked := func(goal string) models.AgentTask {
		t.Helper()
		task := f.chatTask(t, assistant, f.chatID(), goal)
		f.claim(t, task.ID)
		if _, err := f.store.Ask(t.Context(), f.tenant, task.ID, AgentActor(assistant.ID), Question{Kind: AskQuestion, Text: "Kho nào?"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := f.store.CloseNotice(t.Context(), f.take(t, task.ID), true, ""); err != nil {
			t.Fatal(err)
		}
		return task
	}
	told := func() []models.AgentTask {
		t.Helper()
		tasks, err := f.store.reported(t.Context(), f.chatID(), time.Hour, 10)
		if err != nil {
			t.Fatal(err)
		}
		return tasks
	}
	stopped := asked("Việc dừng")
	if err := f.store.Cancel(t.Context(), f.tenant, stopped.ID, f.user); err != nil {
		t.Fatal(err)
	}
	if got := told(); len(got) != 0 {
		t.Errorf("stopped work told of: %+v", got)
	}
	if err := f.store.EndReport(t.Context(), stopped.ID); err != nil {
		t.Fatal(err)
	}
	done := asked("Việc xong")
	if _, err := f.store.Answer(t.Context(), f.tenant, done.ID, f.user, func(Store, models.AgentTask, Question) (string, any, error) { return "Quận 7", nil, nil }); err != nil {
		t.Fatal(err)
	}
	f.claim(t, done.ID)
	if _, err := f.store.Finish(t.Context(), f.tenant, done.ID, Succeeded, "40 cái", AgentActor(assistant.ID)); err != nil {
		t.Fatal(err)
	}
	if got := told(); len(got) != 0 {
		t.Errorf("told of before the message went out: %+v", got)
	}
	if err := f.store.CloseNotice(t.Context(), f.take(t, done.ID), true, ""); err != nil {
		t.Fatal(err)
	}
	if got := told(); len(got) != 1 || got[0].ID != done.ID {
		t.Errorf("told of = %+v", got)
	}
}
