package agenttask

import (
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const noticeChannel = "channel-notices"

// chatWork gives an assistant work from the person's chat, and a part of it to
// helper.
func (f fixture) chatWork(t *testing.T, lead, helper agents.Agent, channel string) (root, part models.AgentTask) {
	t.Helper()
	limits := DefaultLimits()
	root, err := f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: lead.ID, OwnerUserID: f.user, NoticeChannelID: channel,
		Title: "Báo cáo tồn", Goal: "Báo cáo tồn kho " + channel}, f.user, limits)
	if err != nil {
		t.Fatal(err)
	}
	f.claim(t, root.ID)
	if part, err = f.store.Delegate(t.Context(), root.ID, NewTask{TenantID: f.tenant, AgentID: helper.ID, Title: "Đếm kho", Goal: "Đếm kho"}, limits); err != nil {
		t.Fatal(err)
	}
	f.claim(t, part.ID)
	return root, part
}

// owed lists the fixture's tasks whose message is due at at.
func (f fixture) owed(t *testing.T, at time.Time) []models.AgentTask {
	t.Helper()
	due, err := f.store.DueNotices(t.Context(), at, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var own []models.AgentTask
	for _, d := range due {
		if d.TenantID == f.tenant {
			own = append(own, d)
		}
	}
	return own
}

func (f fixture) take(t *testing.T, id string) models.AgentTask {
	t.Helper()
	due := f.owed(t, time.Now())
	if len(due) != 1 || due[0].ID != id {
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

// Work given in a chat owes that chat a message when any of its assistants
// asks and when the whole of it ends, until the person answers or stops it.
func TestChatWorkOwesNoticesMySQL(t *testing.T) {
	f := mysqlFixture(t)
	helper := f.assistant(t, "Kho")
	lead := f.assistant(t, "Điều phối", helper.ID)
	root, part := f.chatWork(t, lead, helper, noticeChannel)
	if part.NoticeChannelID != noticeChannel {
		t.Fatalf("part = %+v", part)
	}
	if due := f.owed(t, time.Now()); len(due) != 0 {
		t.Fatalf("running work owes %+v", due)
	}
	ask := func(id string) {
		t.Helper()
		if _, err := f.store.Ask(t.Context(), f.tenant, id, AgentActor(helper.ID), Question{Kind: AskQuestion, Text: "Lấy kho nào?", Options: []string{"Quận 7", "Thủ Đức"}}, time.Hour); err != nil {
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
	text, err := f.store.NoticeText(t.Context(), taken)
	if err != nil {
		t.Fatal(err)
	}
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
	if held, err := f.store.Get(t.Context(), f.tenant, part.ID); err != nil || held.NoticeTries != 0 {
		t.Fatalf("held: tries %d, %v", held.NoticeTries, err)
	}
	at := time.Now()
	for try := 1; try <= noticeTries; try++ {
		at = at.Add(noticeRetry + time.Second)
		due := f.owed(t, at)
		if len(due) != 1 {
			t.Fatalf("try %d: owed %+v", try, due)
		}
		var ok bool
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
	if taken.NoticeTries != 1 {
		t.Errorf("new question starts at try %d", taken.NoticeTries)
	}
	if err := f.store.CloseNotice(t.Context(), taken, true, "Đã nhắn"); err != nil {
		t.Fatal(err)
	}
	if due := f.owed(t, time.Now().Add(time.Hour)); len(due) != 0 {
		t.Fatalf("sent message is still owed: %+v", due)
	}

	// The sender may answer without the opening keyword while it is asked.
	grant := &engine.AssistantsGrant{UserID: f.user, TurnID: "m1"}
	wrote := func(channel string, g *engine.AssistantsGrant, while time.Duration) bool {
		return WroteHere(t.Context(), f.tenant, channel, g, while)
	}
	if !wrote(noticeChannel, grant, 0) || wrote("another", grant, time.Hour) || wrote(noticeChannel, nil, time.Hour) ||
		wrote(noticeChannel, &engine.AssistantsGrant{UserID: "colleague"}, time.Hour) {
		t.Error("the chat opens to the wrong message")
	}

	// A part's end is its parent's; the end of the whole goes to the person.
	answer(part.ID)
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
	if text, err = f.store.NoticeText(t.Context(), taken); err != nil || !strings.HasPrefix(text, "✅ Điều phối đã làm xong: Báo cáo tồn") ||
		!strings.Contains(text, "Xem đầy đủ: https://cqa.example/") || !strings.HasSuffix(text, "/my-assistants?task="+root.ID) || len([]rune(text)) > noticeMaxUnits {
		t.Errorf("notice (%v) = %s", err, text)
	}
	// However long the rest is, the result gives way and the link stays whole.
	wide := taken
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
	if !wrote(noticeChannel, grant, time.Minute) || wrote(noticeChannel, grant, 0) {
		t.Error("the news of an end opens the chat for a while only")
	}
	if block := AssistantsIntentRule(t.Context(), f.tenant, grant); !strings.Contains(block, "\n<viec_vua_bao>\n- task_id "+root.ID+", trợ lý Điều phối, việc \"Báo cáo tồn\": đã xong\n</viec_vua_bao>") {
		t.Errorf("classifier rule = %s", block)
	}
	EndChat(t.Context(), f.tenant, "another", grant)
	EndChat(t.Context(), f.tenant, noticeChannel, &engine.AssistantsGrant{UserID: "colleague"})
	if !wrote(noticeChannel, grant, time.Minute) {
		t.Error("a goodbye elsewhere closed this chat")
	}
	EndChat(t.Context(), f.tenant, noticeChannel, grant)
	if wrote(noticeChannel, grant, time.Hour) {
		t.Error("the chat opens again after the goodbye")
	}
	events, err := f.store.Events(t.Context(), f.tenant, []string{root.ID}, 0)
	if err != nil || events[len(events)-1].Kind != EventNotified {
		t.Errorf("history = %+v, %v", events, err)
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
	stopped, _ := f.chatWork(t, lead, helper, noticeChannel)
	if _, err := f.store.Ask(t.Context(), f.tenant, stopped.ID, AgentActor(lead.ID), q, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Cancel(t.Context(), f.tenant, stopped.ID, UserActor(f.user)); err != nil {
		t.Fatal(err)
	}
	if due := f.owed(t, time.Now().Add(time.Hour)); len(due) != 0 {
		t.Fatalf("owed = %+v", due)
	}

	limits := DefaultLimits()
	asked, err := f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: lead.ID, OwnerUserID: f.user, NoticeChannelID: noticeChannel, Goal: "Gửi báo cáo"}, f.user, limits)
	if err != nil {
		t.Fatal(err)
	}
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
	if text, err := f.store.NoticeText(t.Context(), taken); err != nil || !strings.Contains(text, "mở trang Trợ lý của tôi để xem và duyệt") || strings.Contains(text, "trả lời ngay tại đây") {
		t.Errorf("approval notice (%v) = %s", err, text)
	}
	if err := f.store.CloseNotice(t.Context(), taken, true, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.store.ExpireWaits(t.Context(), time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	due := f.owed(t, time.Now().Add(3*time.Hour))
	if len(due) != 1 || due[0].ID != asked.ID {
		t.Fatalf("expired question: owed = %+v", due)
	}
	ended, err := f.store.Get(t.Context(), f.tenant, asked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := f.store.NoticeText(t.Context(), ended); err != nil || !strings.HasPrefix(text, "⚠️ Điều phối chưa làm được: Gửi báo cáo") || !strings.Contains(text, "Hết thời gian chờ") {
		t.Errorf("failure notice (%v) = %s", err, text)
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
		task, err := f.store.CreateRoot(t.Context(), NewTask{TenantID: f.tenant, AgentID: assistant.ID, OwnerUserID: f.user, NoticeChannelID: noticeChannel,
			Title: goal, Goal: goal}, f.user, DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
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
		tasks, err := f.store.reported(t.Context(), f.tenant, f.user, time.Hour, 10)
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
