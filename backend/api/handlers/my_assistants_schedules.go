package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// A person has their assistants do work at set times. A due time gives a task
// through giveAgentTask, as their own click would: with their rights, limits
// and budget of that moment.

const (
	schedulePoll  = 15 * time.Second
	scheduleBatch = 50
	// scheduleLate is how long a due time may wait for a free place before it
	// is passed by.
	scheduleLate = 3 * time.Hour
	// scheduledAtOnce bounds the works of schedules being done at a time, of
	// everyone: schedules like round hours, and the workers of personal
	// assistants also serve who gives work by hand.
	scheduledAtOnce = 1
)

// RunAssistantSchedules gives assistants the work of the schedules that are
// due. It returns when ctx ends.
func RunAssistantSchedules(ctx context.Context) {
	ticker := time.NewTicker(schedulePoll)
	defer ticker.Stop()
	for {
		if err := runDueSchedules(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("[my-assistants] schedules unavailable: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runDueSchedules(ctx context.Context, now time.Time) error {
	store := AgentTaskStore()
	due, err := store.DueSchedules(ctx, now, nil, scheduleBatch)
	if err != nil || len(due) == 0 {
		return err
	}
	working, err := store.ScheduledAtWork(ctx)
	if err != nil {
		return err
	}
	for len(due) > 0 {
		for _, sch := range due {
			gave, err := runSchedule(ctx, store, sch, working < scheduledAtOnce, now)
			if err != nil {
				log.Printf("[my-assistants] schedule %s: %v", sch.ID, err)
			}
			if gave {
				working++
			}
		}
		if due, err = store.DueSchedules(ctx, now, &due[len(due)-1], scheduleBatch); err != nil {
			return err
		}
	}
	return nil
}

// runSchedule gives the work sch is due for, leaves it to a later look while
// something is in the way (room: there is a place for one more), or passes it
// by. It reports whether it gave work.
func runSchedule(ctx context.Context, store agenttask.Store, sch models.AssistantSchedule, room bool, now time.Time) (bool, error) {
	id, at := agenttask.ScheduledTaskID(sch), sch.NextRunAt.In(agenttask.ScheduleZone(sch.TenantID)).Format("15:04 02/01/2006")
	given := func() error {
		return errors.Join(store.ScheduleGave(ctx, sch, id, now), store.PassSchedule(ctx, sch, "", now))
	}
	if _, err := store.Get(ctx, sch.TenantID, id); err == nil {
		return false, given() // before the server stopped
	} else if !errors.Is(err, agenttask.ErrNotFound) {
		return false, err
	}
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, sch.TenantID)
	if err != nil {
		return false, err
	}
	person := workspacePerson{tenantID: sch.TenantID, userID: sch.UserID, from: "schedule"}
	if person.agentTaskGrant, err = agentTaskPerson(ctx, sch.TenantID, sch.UserID); err != nil {
		return false, err
	}
	if person.email, err = userEmail(ctx, sch.UserID); err != nil {
		return false, err
	}
	pass := func(why string) error { return store.PassSchedule(ctx, sch, "Bỏ qua lần "+at+": "+why+".", now) }
	if limits.PersonalSchedulesOff {
		return false, pass("quản trị viên đang tắt lịch của trợ lý riêng")
	}
	why, err := store.ScheduleBlocked(ctx, sch, limits.PersonalOpen)
	if err != nil {
		return false, err
	}
	if why == "" && !room {
		why = "các trợ lý đang bận việc theo lịch khác"
	}
	if now.Sub(*sch.NextRunAt) > scheduleLate {
		if why == "" {
			why = "đã quá giờ hẹn lâu mà hệ thống chưa chạy được"
		}
		return false, pass(why)
	}
	if why != "" {
		return false, store.HoldSchedule(ctx, sch, "Lần "+at+" đang chờ: "+why+".")
	}
	err = giveScheduled(ctx, store, person, sch, id, at)
	var budget errBudgetRange
	switch {
	case err == nil, errors.Is(err, agenttask.ErrGiven):
		return err == nil, given()
	case errors.Is(err, agenttask.ErrTooManyOpen), errors.Is(err, agentswitch.ErrOff):
		return false, nil // changed just now: the next look sees it
	case errors.Is(err, agenttask.ErrAgentRefused):
		return false, pass("trợ lý đang tắt")
	case errors.Is(err, errPermissionDenied):
		return false, pass("tài khoản không còn quyền dùng trợ lý riêng")
	case errors.As(err, &budget):
		return false, pass("chi phí đặt cho lịch vượt mức quản trị viên cho phép")
	}
	return false, err
}

// giveScheduled gives the work of the time at as the task id, and has the bot
// report it in the chat the person picked.
func giveScheduled(ctx context.Context, store agenttask.Store, person workspacePerson, sch models.AssistantSchedule, id, at string) error {
	if sch.ChatID != "" {
		chat, ok, err := agents.ConfirmedChat(ctx, sch.TenantID, sch.ChatID)
		if err == nil && ok && chat.UserID == sch.UserID {
			err = store.ReportTo(ctx, sch.TenantID, id, sch.ChatID)
		}
		if err != nil {
			return err
		}
	}
	expected := strings.TrimSpace(sch.Expected + "\n\n" +
		engine.FillMessageTemplate(engine.TaskPromptText(sch.TenantID, engine.PromptMyAssistantScheduled), map[string]string{"gio_hen": at}, nil))
	// The person's own links stay theirs for as long as the schedule runs. The
	// chatbot may have written the others.
	work := sch.Goal + "\n" + sch.Expected
	agents.NoteOwnLinks(ctx, sch.TenantID, sch.UserID, work, work)
	_, err := giveAgentTask(ctx, person, agentTaskInput{AgentID: sch.AgentID, Title: sch.Title, Goal: sch.Goal, Expected: expected, BudgetUSD: sch.BudgetUSD, once: id})
	if err != nil && !errors.Is(err, agenttask.ErrGiven) {
		// Nothing to report, unless the work was made after all. Left over, the
		// report would be pruned: under a later try.
		if _, gone := store.Get(context.WithoutCancel(ctx), sch.TenantID, id); errors.Is(gone, agenttask.ErrNotFound) {
			err = errors.Join(err, store.EndReport(ctx, id))
		}
	}
	return err
}

func userEmail(ctx context.Context, userID string) (string, error) {
	var user models.User
	err := db.DB.WithContext(ctx).Select("email").Where("id = ?", userID).Limit(1).Find(&user).Error
	return user.Email, err
}

// assistantSchedule is a schedule as its owner sets and sees it.
type assistantSchedule struct {
	ID          string                 `json:"id"`
	AssistantID string                 `json:"assistant_id"`
	Title       string                 `json:"title"`
	Goal        string                 `json:"goal"`
	Expected    string                 `json:"expected"`
	BudgetUSD   float64                `json:"budget_usd"`
	When        agenttask.ScheduleRule `json:"when"`
	ChatID      string                 `json:"chat_id"`
	On          bool                   `json:"on"`
	// Over: it was for a single time, which is behind it.
	Over bool `json:"over,omitempty"`
	// UpdatedAt goes back with a change, which is refused when made on an older
	// copy: a person changes schedules on the page and by chat.
	UpdatedAt time.Time `json:"updated_at"`

	NextRunAt  *time.Time `json:"next_run_at"`
	LastRunAt  *time.Time `json:"last_run_at"`
	LastTaskID string     `json:"last_task_id,omitempty"`
	// LastStatus is the state of the work it gave last; "" once deleted.
	LastStatus string `json:"last_status,omitempty"`
	Note       string `json:"note,omitempty"`
}

func assistantScheduleOf(sch models.AssistantSchedule) assistantSchedule {
	return assistantSchedule{ID: sch.ID, AssistantID: sch.AgentID, Title: sch.Title, Goal: sch.Goal, Expected: sch.Expected, BudgetUSD: sch.BudgetUSD,
		When: agenttask.ReadScheduleRule(sch), ChatID: sch.ChatID, On: sch.NextRunAt != nil, Over: agenttask.ScheduleOver(sch, time.Now()), UpdatedAt: sch.UpdatedAt,
		NextRunAt: sch.NextRunAt, LastRunAt: sch.LastRunAt, LastTaskID: sch.LastTaskID, Note: sch.Note}
}

// schedulesOf returns a person's schedules with what became of their last work.
func schedulesOf(ctx context.Context, person workspacePerson) ([]assistantSchedule, error) {
	rows, err := AgentTaskStore().SchedulesOf(ctx, person.tenantID, person.userID)
	if err != nil {
		return nil, err
	}
	out, last := make([]assistantSchedule, len(rows)), []string{}
	for i, row := range rows {
		out[i] = assistantScheduleOf(row)
		last = append(last, row.LastTaskID)
	}
	var tasks []models.AgentTask
	if err := db.DB.WithContext(ctx).Select("id", "status").Where("tenant_id = ? AND id IN ?", person.tenantID, last).Find(&tasks).Error; err != nil {
		return nil, err
	}
	for i := range out {
		at := slices.IndexFunc(tasks, func(t models.AgentTask) bool { return t.ID == out[i].LastTaskID })
		if at < 0 {
			out[i].LastTaskID = "" // the person deleted that work
			continue
		}
		out[i].LastStatus = tasks[at].Status
	}
	return out, nil
}

// reportChat is a chat of the person the bot could report work in.
type reportChat struct {
	ID      string `json:"id"`
	Channel string `json:"channel"`
	// Kind is the channel's type: an OA may write first only for 7 days after
	// the person's last message.
	Kind string `json:"kind"`
	// CanWrite is false where the bot does not write first (Internbot).
	CanWrite bool `json:"can_write"`
}

func reportChatsOf(ctx context.Context, person workspacePerson) ([]reportChat, error) {
	var rows []struct {
		models.AssistantChat
		Name, ChannelType string
	}
	if err := db.DB.WithContext(ctx).Table("assistant_chats AS a").Select("a.*, c.name, c.channel_type").
		Joins("JOIN channels c ON c.id = a.channel_id AND c.tenant_id = a.tenant_id").
		Where("a.tenant_id = ? AND a.user_id = ? AND a.confirmed_at IS NOT NULL", person.tenantID, person.userID).
		Order("a.created_at").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]reportChat, len(rows))
	for i, row := range rows {
		_, ok, err := agenttask.WriteTo(ctx, agents.PersonalChat{TenantID: person.tenantID, ChannelID: row.ChannelID, SenderID: row.SenderID, UserID: person.userID})
		if err != nil {
			return nil, err
		}
		out[i] = reportChat{ID: row.ID, Channel: row.Name, Kind: row.ChannelType, CanWrite: ok}
	}
	return out, nil
}

// setSchedule makes a schedule (create) or changes one of the person's.
func setSchedule(ctx context.Context, person workspacePerson, in assistantSchedule, create bool) (assistantSchedule, error) {
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, person.tenantID)
	if err != nil {
		return in, err
	}
	if limits.PersonalSchedulesOff && (create || in.On) {
		return in, errSchedulesOff
	}
	if in.BudgetUSD < 0 || (in.On && in.BudgetUSD > limits.PersonalBudgetUSD) {
		return in, &agents.ValidationError{Field: "budget_usd", Message: "vượt hạn mức quản trị cho phép"}
	}
	if in.ChatID != "" {
		chat, ok, err := agents.ConfirmedChat(ctx, person.tenantID, in.ChatID)
		if err != nil {
			return in, err
		}
		if !ok || chat.UserID != person.userID {
			return in, &agents.ValidationError{Field: "chat_id", Message: "đoạn chat này chưa được xác nhận là của bạn"}
		}
	}
	saved, err := AgentTaskStore().SetSchedule(ctx, models.AssistantSchedule{ID: in.ID, TenantID: person.tenantID, UserID: person.userID, AgentID: in.AssistantID,
		Title: in.Title, Goal: in.Goal, Expected: in.Expected, BudgetUSD: in.BudgetUSD, ChatID: in.ChatID, UpdatedAt: in.UpdatedAt}, in.When, in.On, create, limits.PersonalSchedules, time.Now())
	if err != nil {
		return in, err
	}
	// Without its title: the activity log is open to colleagues.
	person.log("personal_assistant.schedule_saved", "assistant_schedule", saved.ID, "")
	return assistantScheduleOf(saved), nil
}

// errSchedulesOff: the company lets no schedule run.
var errSchedulesOff = errors.New("quản trị viên đang tắt lịch của trợ lý riêng")

func scheduleError(c *gin.Context, op string, err error) {
	switch {
	case errors.Is(err, errSchedulesOff):
		c.JSON(http.StatusConflict, gin.H{"error": "schedules_off", "message": err.Error()})
	case errors.Is(err, agenttask.ErrTooManySchedules):
		c.JSON(http.StatusConflict, gin.H{"error": "too_many_schedules", "message": err.Error()})
	case errors.Is(err, agenttask.ErrScheduleChanged):
		c.JSON(http.StatusConflict, gin.H{"error": "schedule_changed", "message": err.Error()})
	case errors.Is(err, agenttask.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	default:
		agentError(c, op, err)
	}
}

func (a personalAssistantsAPI) schedules(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	list, err := schedulesOf(ctx, person)
	if err != nil {
		scheduleError(c, "list schedules", err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"schedules": list, "time_zone": agenttask.ScheduleZone(person.tenantID).String()})
}

func (a personalAssistantsAPI) chats(c *gin.Context) {
	chats, err := reportChatsOf(c.Request.Context(), requestPerson(c))
	if err != nil {
		scheduleError(c, "list the chats of a person", err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"chats": chats})
}

func (a personalAssistantsAPI) saveSchedule(c *gin.Context) {
	var in assistantSchedule
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	in.ID = c.Param("scheduleId")
	create := in.ID == ""
	if create {
		in.ID = uuid.NewString()
	}
	person, shown := requestPerson(c), ""
	if !create {
		var old models.AssistantSchedule // the form opened with its words
		if err := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ? AND user_id = ? AND id = ?", person.tenantID, person.userID, in.ID).Limit(1).Find(&old).Error; err != nil {
			scheduleError(c, "read a schedule", err)
			return
		}
		shown = old.Goal + "\n" + old.Expected
	}
	saved, err := setSchedule(c.Request.Context(), person, in, create)
	if err != nil {
		scheduleError(c, "save a schedule", err)
		return
	}
	agents.NoteOwnLinks(c.Request.Context(), person.tenantID, person.userID, in.Goal+"\n"+in.Expected, shown)
	c.JSON(http.StatusOK, saved)
}

func (a personalAssistantsAPI) removeSchedule(c *gin.Context) {
	person := requestPerson(c)
	if err := AgentTaskStore().DeleteSchedule(c.Request.Context(), person.tenantID, person.userID, c.Param("scheduleId")); err != nil {
		scheduleError(c, "delete a schedule", err)
		return
	}
	person.log("personal_assistant.schedule_deleted", "assistant_schedule", c.Param("scheduleId"), "")
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// scheduleLine is a schedule as the agent reads it.
func (a assistantChat) scheduleLine(team assistantTeam, sch assistantSchedule) gin.H {
	line := gin.H{"schedule_id": sch.ID, "assistant": team.name(sch.AssistantID), "title": sch.Title, "goal": truncateRunes(sch.Goal, assistantChatScheduleRunes),
		"when": sch.When, "on": sch.On, "reports_in_this_chat": sch.ChatID == a.id}
	if sch.Over {
		line["over"] = true
	}
	if sch.NextRunAt != nil {
		line["next_run"] = a.clock(*sch.NextRunAt)
	}
	if sch.LastRunAt != nil {
		line["last_run"] = a.clock(*sch.LastRunAt)
	}
	if sch.LastTaskID != "" {
		line["last_task_id"], line["last_status"] = sch.LastTaskID, sch.LastStatus
	}
	if sch.Note != "" {
		line["note"] = sch.Note
	}
	return line
}

const assistantChatScheduleRunes = 500

// clock is t by the company's clock, for the agent to read.
func (a assistantChat) clock(t time.Time) string {
	at, _ := engine.DongNghiepNow(a.person.tenantID, t)
	return at
}

// schedule makes or changes a schedule by chat. One message makes one schedule
// per assistant and time, however often it is processed. Removing one stays on
// the page.
func (a assistantChat) schedule(ctx context.Context, args map[string]json.RawMessage) (gin.H, error) {
	var in struct {
		ScheduleID string   `json:"schedule_id"`
		Assistant  *string  `json:"assistant"`
		Title      *string  `json:"title"`
		Goal       *string  `json:"goal"`
		Expected   *string  `json:"expected"`
		Repeat     *string  `json:"repeat"`
		Date       *string  `json:"date"`
		Weekdays   []int    `json:"weekdays"`
		MonthDay   *int     `json:"month_day"`
		Time       *string  `json:"time"`
		BudgetUSD  *float64 `json:"budget_usd"`
		On         *bool    `json:"on"`
		ReportHere *bool    `json:"report_here"`
	}
	if !decodeToolArgs(args, &in) {
		return nil, errAssistantArguments
	}
	list, err := assistantsOf(ctx, a.person)
	if err != nil {
		return nil, err
	}
	team, create := assistantTeam(list), strings.TrimSpace(in.ScheduleID) == ""
	draft := assistantSchedule{On: true}
	if !create {
		own, err := schedulesOf(ctx, a.person)
		if err != nil {
			return nil, err
		}
		at := slices.IndexFunc(own, func(s assistantSchedule) bool { return s.ID == strings.TrimSpace(in.ScheduleID) })
		if at < 0 {
			return nil, assistantRefusal{"schedule_not_found", "Người đang chat không có lịch này: xem danh sách bằng my_assistants."}
		}
		draft = own[at]
	}
	if in.Assistant != nil || create {
		name := ""
		if in.Assistant != nil {
			name = *in.Assistant
		}
		mate, err := team.find(name)
		if err != nil {
			return nil, err
		}
		draft.AssistantID = mate.ID
	}
	set := func(field *string, value *string) {
		if value != nil && strings.TrimSpace(*value) != "" {
			*field = strings.TrimSpace(*value)
		}
	}
	set(&draft.Title, in.Title)
	set(&draft.Goal, in.Goal)
	set(&draft.Expected, in.Expected)
	if in.Repeat != nil && *in.Repeat == agenttask.RepeatMonthly && draft.When.Repeat != agenttask.RepeatMonthly && in.MonthDay == nil {
		return nil, &agents.ValidationError{Field: "month_day", Message: "chưa rõ ngày nào trong tháng: 1 đến 28, hoặc 0 là ngày cuối tháng"}
	}
	// One that is over runs again when it gets a new time.
	draft.On = draft.On || (draft.Over && (in.Repeat != nil || in.Date != nil || in.Time != nil))
	set(&draft.When.Repeat, in.Repeat)
	set(&draft.When.Date, in.Date)
	set(&draft.When.Time, in.Time)
	if in.Weekdays != nil {
		draft.When.Weekdays = in.Weekdays
	}
	if in.MonthDay != nil {
		draft.When.MonthDay = *in.MonthDay
	}
	if in.BudgetUSD != nil {
		draft.BudgetUSD = *in.BudgetUSD
	}
	if in.On != nil {
		draft.On = *in.On
	}
	here := create
	if in.ReportHere != nil {
		if here = *in.ReportHere; !here && draft.ChatID == a.id {
			draft.ChatID = ""
		}
	}
	notice := ""
	if here {
		var hears bool
		if hears, notice, err = a.scheduleNotice(ctx); err != nil {
			return nil, err
		}
		if hears {
			draft.ChatID = a.id
		}
	}
	if create {
		if draft.When, err = draft.When.Check(); err != nil {
			return nil, err
		}
		when, _ := json.Marshal(draft.When)
		draft.ID = uuid.NewSHA1(assistantTaskNamespace, []byte(strings.Join([]string{a.person.tenantID, a.person.userID, a.turnID, draft.AssistantID, "schedule", string(when)}, "\x00"))).String()
	}
	saved, err := setSchedule(ctx, a.person, draft, create)
	if err != nil {
		return nil, err
	}
	out := gin.H{"saved": a.scheduleLine(team, saved), "created": create, "page": a.page(""), "now": a.clock(time.Now())}
	if create && saved.Goal != draft.Goal {
		out["created"], out["note"] = false, "Tin nhắn này đã đặt lịch cho trợ lý này vào đúng giờ đó rồi (saved). Còn việc khác cùng giờ thì gộp vào goal của lịch này bằng schedule_id."
	}
	if notice != "" {
		out["notice"] = notice
	}
	if at := slices.IndexFunc(list, func(p personalAssistant) bool { return p.ID == saved.AssistantID }); at >= 0 && slices.Contains(list[at].Tools, agents.ToolSearchWeb) {
		for _, link := range knowledge.LinksIn(saved.Goal + "\n" + saved.Expected) {
			if own, err := agents.IsOwnLink(ctx, a.person.tenantID, a.person.userID, link); err == nil && !own {
				out["link_notice"] = "Trợ lý không mở được " + link + ", vì chưa thấy người dùng gửi link này: nhờ họ nhắn lại đúng link, hoặc bỏ nó khỏi lịch."
				break
			}
		}
	}
	return out, nil
}

// scheduleNotice reports whether the bot can tell the results here, and what
// the person should know of it.
func (a assistantChat) scheduleNotice(ctx context.Context) (bool, string, error) {
	hears, err := a.hearsBack(ctx)
	if err != nil {
		return false, "", err
	}
	if !hears {
		return false, "Ở đoạn chat này bot không tự nhắn trước: kết quả mỗi lần chạy xem trên trang Trợ lý của tôi, hoặc hỏi bot.", nil
	}
	var kind string
	if err := db.DB.WithContext(ctx).Model(&models.Channel{}).Where("id = ?", a.chat.ChannelID).Pluck("channel_type", &kind).Error; err != nil {
		return false, "", err
	}
	if kind == "zalo_oa" {
		return true, "Bot nhắn kết quả vào đoạn chat này. Zalo chỉ cho OA nhắn trước trong 7 ngày kể từ tin cuối của người dùng: lâu hơn thì họ xem kết quả trên trang Trợ lý của tôi.", nil
	}
	return true, "Bot nhắn kết quả vào đoạn chat này sau mỗi lần chạy.", nil
}
