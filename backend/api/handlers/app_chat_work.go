package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// Internal work from the in-app chat goes through casework like the "Việc nội
// bộ" page. The Zalo tools cannot do it: they check, send to and report in a
// Zalo chat. Names, groups, times and channels are read with their helpers.

type appChatWork struct {
	Title        string     `json:"title"`
	Detail       string     `json:"detail"`
	Assignees    []string   `json:"assignees"`
	DueAt        *time.Time `json:"due_at,omitempty"`
	RemindAt     *time.Time `json:"remind_at,omitempty"`
	EveryMinutes int        `json:"every_minutes,omitempty"`
	// Due says where DueAt comes from.
	Due        workDueOrigin `json:"due_origin,omitzero"`
	GroupID    string        `json:"group_id,omitempty"`
	ReminderID string        `json:"reminder_channel_id,omitempty"`
}

func prepareAppChatWork(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (appChatDraft, gin.H, error) {
	var in struct {
		Title    string `json:"title"`
		Detail   string `json:"detail"`
		DueAt    string `json:"due_at"`
		Level    string `json:"due_level"`
		Reason   string `json:"due_reason"`
		RemindAt string `json:"remind_at"`
		Group    string `json:"group"`
		Channel  string `json:"reminder_channel"`
	}
	assignees, err := mcpOptionalStrings(args, "assignees")
	if err != nil {
		return appChatDraft{}, nil, err
	}
	every, err := mcpInt(args, "remind_every_minutes")
	if err != nil || !decodeToolArgs(args, &in) {
		return appChatDraft{}, nil, casework.ErrManagedInvalid
	}
	now, tenantID := dongNghiepClock(), person.tenantID
	answer := gin.H{"now": dongNghiepToolTime(&now, tenantID)}
	var problems []gin.H
	problem := func(code string, fields ...any) { problems = append(problems, dongNghiepProblem(code, fields...)) }

	work := appChatWork{Title: strings.Join(strings.Fields(in.Title), " "), Detail: strings.TrimSpace(in.Detail), EveryMinutes: every}
	if work.Title == "" {
		problem("missing_title")
	} else if utf8.RuneCountInString(work.Title) > 200 {
		problem("title_too_long", "max_characters", 200)
	}
	if utf8.RuneCountInString(work.Detail) > 4000 {
		problem("detail_too_long", "max_characters", 4000)
	}
	if work.Detail == "" {
		work.Detail = work.Title
	}

	eligible, err := casework.ListAssignableManagedStaff(ctx, tenantID, person.userID)
	if err != nil {
		return appChatDraft{}, nil, err
	}
	allNames, err := activeDongNghiepStaffNames(ctx, tenantID)
	if err != nil {
		return appChatDraft{}, nil, err
	}
	chosen := map[string]casework.ManagedEmployee{}
	switch {
	case len(eligible) == 0:
		problem("no_assignment_permission")
	case len(assignees) == 0:
		problem("missing_assignees")
	case len(assignees) > 20:
		problem("too_many_assignees", "max", 20)
	default:
		for _, name := range assignees {
			employee, wrong := resolveDongNghiepAssignee(name, eligible, nil, allNames)
			if wrong != nil {
				problems = append(problems, wrong)
				continue
			}
			chosen[employee.UserID] = employee
		}
	}
	if len(chosen) == 0 || len(problems) > 0 {
		answer["assignable_staff"] = dongNghiepStaffBrief(eligible)
	}
	people := make([]casework.ManagedEmployee, 0, len(chosen))
	for _, employee := range chosen {
		people = append(people, employee)
	}
	sort.Slice(people, func(i, j int) bool { return people[i].Name < people[j].Name })
	// chooseDongNghiepGroup reads the people from a plan.
	plan := dongNghiepPlan{ExpectedWhitelistUsers: map[string]string{}}
	for _, employee := range people {
		work.Assignees = append(work.Assignees, employee.UserID)
		plan.AssigneeNames = append(plan.AssigneeNames, employee.Name)
		plan.AssigneeWhitelistIDs = append(plan.AssigneeWhitelistIDs, employee.WhitelistID)
		plan.ExpectedWhitelistUsers[employee.WhitelistID] = employee.UserID
	}

	if work.DueAt, err = parseDongNghiepToolTime(in.DueAt, tenantID); err != nil {
		problem("invalid_due_at", "format", "YYYY-MM-DD HH:MM")
	} else if work.DueAt != nil && !work.DueAt.After(now) {
		problem("due_at_passed")
	}
	proposeDue := engine.AutoDeadlineOn(ctx, tenantID, "")
	noReminder := proposeDue && declinesReminder(in.RemindAt)
	if noReminder {
		in.RemindAt = ""
	}
	if work.RemindAt, err = parseDongNghiepToolTime(in.RemindAt, tenantID); err != nil {
		problem("invalid_remind_at", "format", "YYYY-MM-DD HH:MM")
	} else if code := reminderProblem(work, now); code != "" {
		problem(code)
	}
	if group := strings.TrimSpace(in.Group); group != "" && len(people) > 0 {
		wrong, groups, err := chooseDongNghiepGroup(ctx, tenantID, person.userID, group, &plan)
		if err != nil {
			return appChatDraft{}, nil, err
		}
		if wrong != nil {
			problems = append(problems, wrong)
			answer["groups"] = groups
		}
		work.GroupID = plan.DeliveryGroupID
	}
	channel, options, wrong, err := resolveDongNghiepReminderChannel(ctx, tenantID, in.Channel)
	if err != nil {
		return appChatDraft{}, nil, err
	}
	if wrong != nil {
		problems = append(problems, wrong)
		answer["reminder_channels"] = options
	}
	work.ReminderID = channel.ID
	if len(problems) > 0 {
		answer["problems"] = problems
		return appChatDraft{}, answer, nil
	}

	work.DueAt, work.RemindAt, work.Due = proposeWorkDue(ctx, tenantID, workDueRequest{on: proposeDue, due: work.DueAt, remind: work.RemindAt,
		every: work.EveryMinutes, noReminder: noReminder, level: in.Level, reason: in.Reason, now: now})

	card := appChatCard{Subject: work.Title}
	card.add("title", work.Title)
	if work.Detail != work.Title {
		card.add("detail", work.Detail)
	}
	card.add("assignees", strings.Join(plan.AssigneeNames, ", "))
	if work.Due.Source == workdeadline.SourceAI && work.DueAt != nil {
		card.add("due_suggested", dongNghiepToolTime(work.DueAt, tenantID))
		card.add("due_reason", work.Due.Reason)
	} else {
		card.add("due", dongNghiepToolTime(work.DueAt, tenantID))
	}
	card.add("remind", dongNghiepToolTime(work.RemindAt, tenantID))
	if work.EveryMinutes > 0 {
		card.add("repeat", dongNghiepEveryLabel(work.EveryMinutes))
	}
	card.add("group", plan.GroupName)
	card.add("reminder_channel", channel.Name)
	stored, err := json.Marshal(work)
	return appChatDraft{Arguments: stored, Card: card}, nil, err
}

// reminderProblem checks a reminder as planDongNghiepWork does.
func reminderProblem(work appChatWork, now time.Time) string {
	switch {
	case work.EveryMinutes != 0 && (work.EveryMinutes < 60 || work.EveryMinutes > 7*24*60):
		return "invalid_remind_every_minutes"
	case work.RemindAt == nil && work.EveryMinutes != 0:
		return "repeat_needs_remind_at"
	case work.RemindAt == nil:
		return ""
	case !work.RemindAt.After(now):
		return "remind_at_passed"
	case work.RemindAt.After(now.AddDate(1, 0, 0)):
		return "remind_at_too_far"
	case work.DueAt != nil && work.RemindAt.After(*work.DueAt) && work.EveryMinutes == 0:
		return "remind_at_after_due"
	}
	return ""
}

func runAppChatWork(ctx context.Context, person workspacePerson, action models.AppChatAction) appChatOutcome {
	var work appChatWork
	if json.Unmarshal(action.Arguments, &work) != nil {
		return appChatRefused(errAppChatStored.Error())
	}
	for _, assignee := range work.Assignees {
		if err := casework.CanAssignManagedWork(ctx, person.tenantID, person.userID, assignee); err != nil {
			return appChatWorkFailed(err)
		}
	}
	if now := dongNghiepClock(); work.RemindAt != nil && work.EveryMinutes > 0 {
		// A repeating reminder continues from its next occurrence, as in the
		// Zalo plan (commitDongNghiepWork).
		for !work.RemindAt.After(now) {
			*work.RemindAt = work.RemindAt.Add(time.Duration(work.EveryMinutes) * time.Minute)
		}
	}
	moved := work.Due.refresh(ctx, person.tenantID, dongNghiepClock(), &work.DueAt, &work.RemindAt)
	// The page's own way in (parseManagedWorkForm); the key makes a second
	// run return the first one's work.
	created, err := casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{
		TenantID: person.tenantID, CreatorUserID: person.userID, IdempotencyKey: "web:app-chat:" + action.ID,
		Title: work.Title, Detail: work.Detail, AssigneeUserIDs: work.Assignees, DeliveryGroupID: work.GroupID,
		DueAt: work.DueAt, DueSource: work.Due.Source, DueLevel: work.Due.Level, DueReason: work.Due.Reason,
		RemindAt: work.RemindAt, ReminderEveryMinutes: work.EveryMinutes, ReminderChannelID: work.ReminderID,
	})
	if err != nil {
		return appChatWorkFailed(err)
	}
	refs := make([]string, 0, len(created.Work))
	for _, item := range created.Work {
		refs = append(refs, item.DisplayRef()+" ("+item.AssigneeName+")")
	}
	done := "Đã giao " + strconv.Itoa(len(refs)) + " việc: " + strings.Join(refs, ", ") + "."
	if moved && !created.Repeated {
		done += " Hạn đề xuất trên thẻ đã qua nên được tính lại: " + dongNghiepToolTime(work.DueAt, person.tenantID) + "."
	}
	return appChatDone(done)
}

type appChatProgress struct {
	Ref string `json:"ref"`
	// Version is the work's Revision when the card was made: like the page's
	// form, the card does not go over a later change.
	Version uint64     `json:"version"`
	Status  string     `json:"status,omitempty"`
	ETA     *time.Time `json:"eta,omitempty"`
	Note    string     `json:"note,omitempty"`
}

func prepareAppChatProgress(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (appChatDraft, error) {
	var in struct {
		Ref    string `json:"ref"`
		Status string `json:"status"`
		ETA    string `json:"eta"`
		Note   string `json:"note"`
	}
	if !decodeToolArgs(args, &in) {
		return appChatDraft{}, casework.ErrManagedInvalid
	}
	progress := appChatProgress{Status: in.Status, Note: strings.TrimSpace(in.Note)}
	switch in.Status {
	case "", "open", "in_progress", "resolved", "cancelled":
	default:
		return appChatDraft{}, dongNghiepToolError{code: "invalid_status"}
	}
	var err error
	if progress.ETA, err = parseDongNghiepToolTime(in.ETA, person.tenantID); err != nil {
		return appChatDraft{}, dongNghiepToolError{code: "invalid_eta"}
	}
	if in.Status == "resolved" || in.Status == "cancelled" {
		progress.ETA = nil
	} else if progress.ETA != nil && !progress.ETA.After(dongNghiepClock()) {
		return appChatDraft{}, dongNghiepToolError{code: "eta_passed"}
	}
	if progress.Status == "" && progress.ETA == nil && progress.Note == "" {
		return appChatDraft{}, dongNghiepToolError{code: "nothing_to_update"}
	}
	item, err := findDongNghiepRef(ctx, appChatStaff(person), in.Ref)
	if err != nil {
		return appChatDraft{}, err
	}
	if err := recordedWorkTakes(item, progress.ETA != nil, false); err != nil {
		return appChatDraft{}, err
	}
	progress.Ref, progress.Version = item.DisplayRef(), item.Revision()
	card := appChatCard{Subject: progress.Ref}
	card.add("work", item.Title+" · "+progress.Ref)
	card.add("assignees", item.AssigneeName)
	card.add("status", dongNghiepStatusLabels[progress.Status])
	card.add("eta", dongNghiepToolTime(progress.ETA, person.tenantID))
	card.add("note", progress.Note)
	stored, err := json.Marshal(progress)
	return appChatDraft{Arguments: stored, Card: card}, err
}

func runAppChatProgress(ctx context.Context, person workspacePerson, action models.AppChatAction) appChatOutcome {
	var progress appChatProgress
	if json.Unmarshal(action.Arguments, &progress) != nil {
		return appChatRefused(errAppChatStored.Error())
	}
	item, err := findDongNghiepRef(ctx, appChatStaff(person), progress.Ref)
	if err == nil {
		item, err = updateWorkProgress(ctx, item, casework.ManagedProgressInput{TenantID: person.tenantID, UserID: person.userID,
			CaseID: item.ID, Status: progress.Status, Note: progress.Note, Version: progress.Version, ETA: progress.ETA, At: dongNghiepClock()})
	}
	if err != nil {
		return appChatWorkFailed(err)
	}
	next := progress.Version + 1
	if item.Recorded() {
		next = item.Revision()
	}
	appChatCarryVersion(ctx, person, progress.Ref, progress.Version, next)
	return appChatDone("Đã cập nhật việc " + progress.Ref + ".")
}

type appChatReminder struct {
	Ref          string     `json:"ref"`
	Version      uint64     `json:"version"` // as in appChatProgress
	RemindAt     *time.Time `json:"remind_at,omitempty"`
	EveryMinutes int        `json:"every_minutes,omitempty"`
	Now          bool       `json:"now,omitempty"`
	ChannelID    *string    `json:"channel_id,omitempty"`
	// ChangeDue sets the due time instead (nil DueAt: removes it).
	ChangeDue bool       `json:"change_due,omitempty"`
	DueAt     *time.Time `json:"due_at,omitempty"`
}

func prepareAppChatReminder(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (appChatDraft, gin.H, error) {
	var in struct {
		Ref      string `json:"ref"`
		RemindAt string `json:"remind_at"`
		Channel  string `json:"reminder_channel"`
		DueAt    string `json:"due_at"`
	}
	every, wrongEvery := mcpInt(args, "every_minutes")
	now, wrongNow := mcpBool(args, "now")
	stop, wrongStop := mcpBool(args, "stop")
	if errors.Join(wrongEvery, wrongNow, wrongStop) != nil || !decodeToolArgs(args, &in) {
		return appChatDraft{}, nil, casework.ErrManagedInvalid
	}
	at, err := parseDongNghiepToolTime(in.RemindAt, person.tenantID)
	in.Channel = strings.TrimSpace(in.Channel)
	refuse := func(code string) (appChatDraft, gin.H, error) {
		return appChatDraft{}, nil, dongNghiepToolError{code: code}
	}
	if strings.TrimSpace(in.DueAt) != "" {
		if strings.TrimSpace(in.RemindAt) != "" || every != 0 || now || stop || in.Channel != "" {
			return appChatDraft{}, nil, errDueAlone
		}
		draft, err := prepareAppChatDue(ctx, person, in.Ref, in.DueAt)
		return draft, nil, err
	}
	switch {
	case err != nil:
		return refuse("invalid_remind_at")
	case stop && (at != nil || now):
		return refuse("choose_one_of_stop_now_or_remind_at")
	case stop && in.Channel != "":
		return refuse("choose_stop_or_change_reminder_channel")
	case !stop && !now && at == nil && in.Channel == "":
		return refuse("nothing_to_update")
	case at != nil && !at.After(dongNghiepClock()):
		return refuse("remind_at_passed")
	case every != 0 && (at == nil || every < 60 || every > 7*24*60):
		return refuse("invalid_remind_every_minutes")
	}
	item, err := findDongNghiepRef(ctx, appChatStaff(person), in.Ref)
	if err != nil {
		return appChatDraft{}, nil, err
	}
	if err := recordedWorkTakes(item, false, true); err != nil {
		return appChatDraft{}, nil, err
	}
	reminder := appChatReminder{Ref: item.DisplayRef(), Version: item.Version, RemindAt: at, EveryMinutes: every, Now: now}
	card := appChatCard{Subject: reminder.Ref}
	card.add("work", item.Title+" · "+reminder.Ref)
	card.add("assignees", item.AssigneeName)
	switch {
	case stop:
		card.add("reminder_change", "stop")
	case now:
		card.add("reminder_change", "now")
	}
	card.add("remind", dongNghiepToolTime(at, person.tenantID))
	if every > 0 {
		card.add("repeat", dongNghiepEveryLabel(every))
	}
	if in.Channel != "" {
		channel, options, wrong, err := resolveDongNghiepReminderChannel(ctx, person.tenantID, in.Channel)
		if err != nil {
			return appChatDraft{}, nil, err
		}
		if wrong != nil {
			return appChatDraft{}, gin.H{"problems": []gin.H{wrong}, "reminder_channels": options}, nil
		}
		reminder.ChannelID = &channel.ID
		if channel.Name == "" {
			channel.Name = "default"
		}
		card.add("reminder_channel", channel.Name)
	}
	stored, err := json.Marshal(reminder)
	return appChatDraft{Arguments: stored, Card: card}, nil, err
}

// prepareAppChatDue is the card of a new due time, or of none.
func prepareAppChatDue(ctx context.Context, person workspacePerson, ref, dueAt string) (appChatDraft, error) {
	due, err := parseWorkDueChange(dueAt, person.tenantID, dongNghiepClock())
	if err != nil {
		return appChatDraft{}, err
	}
	item, err := findDongNghiepRef(ctx, appChatStaff(person), ref)
	if err == nil {
		err = mayChangeWorkDue(item)
	}
	if err != nil {
		return appChatDraft{}, err
	}
	change := appChatReminder{Ref: item.DisplayRef(), Version: item.Revision(), ChangeDue: true, DueAt: due}
	card := appChatCard{Subject: change.Ref}
	card.add("work", item.Title+" · "+change.Ref)
	card.add("assignees", item.AssigneeName)
	if due == nil {
		card.add("due_change", "no_due")
	}
	card.add("due", dongNghiepToolTime(due, person.tenantID))
	stored, err := json.Marshal(change)
	return appChatDraft{Arguments: stored, Card: card}, err
}

func runAppChatReminder(ctx context.Context, person workspacePerson, action models.AppChatAction) appChatOutcome {
	var reminder appChatReminder
	if json.Unmarshal(action.Arguments, &reminder) != nil {
		return appChatRefused(errAppChatStored.Error())
	}
	item, err := findDongNghiepRef(ctx, appChatStaff(person), reminder.Ref)
	if err == nil && !customercases.IsOpen(item.Status) {
		return appChatRefused("Việc này đã đóng nên không còn nhắc nữa.")
	}
	if err == nil && reminder.ChangeDue {
		return runAppChatDue(ctx, person, item, reminder)
	}
	if err == nil {
		_, err = casework.UpdateManagedReminder(ctx, casework.ManagedReminderInput{TenantID: person.tenantID, UserID: person.userID,
			CaseID: item.ID, Version: reminder.Version, At: dongNghiepClock(), RemindAt: reminder.RemindAt,
			EveryMinutes: reminder.EveryMinutes, Now: reminder.Now, ReminderChannelID: reminder.ChannelID})
	}
	if err != nil {
		return appChatWorkFailed(err)
	}
	appChatCarryVersion(ctx, person, reminder.Ref, reminder.Version, reminder.Version+1)
	return appChatDone("Đã đổi lịch nhắc của việc " + reminder.Ref + ".")
}

func runAppChatDue(ctx context.Context, person workspacePerson, item casework.ManagedWorkView, change appChatReminder) appChatOutcome {
	updated, err := engine.ChangeWorkDeadline(ctx, casework.DeadlineChange{TenantID: person.tenantID, UserID: person.userID,
		CaseID: item.ID, Version: change.Version, DueAt: change.DueAt, At: dongNghiepClock()})
	if err != nil {
		return appChatWorkFailed(err)
	}
	next := change.Version + 1
	if updated.Recorded() {
		next = updated.Revision()
	}
	appChatCarryVersion(ctx, person, change.Ref, change.Version, next)
	if change.DueAt == nil {
		return appChatDone("Đã bỏ hạn của việc " + change.Ref + ".")
	}
	return appChatDone("Đã đổi hạn của việc " + change.Ref + " sang " + dongNghiepToolTime(change.DueAt, person.tenantID) + ".")
}

// appChatCarryVersion: one request can make two cards about the same work, its
// progress and its reminder. Confirming one, which moves the version on to next,
// does not make the other out of date.
func appChatCarryVersion(ctx context.Context, person workspacePerson, ref string, version, next uint64) {
	if err := (appchat.Store{DB: db.DB}).CarryVersion(ctx, appChatOwner(person), ref, version, next); err != nil {
		log.Printf("[app-chat] cards of %s: %v", ref, err) // refused then, and made again
	}
}

// appChatWorkFailed says a refusal of casework to the member. After any other
// error the card can be pressed again: the key of new work and the version of
// a change keep what was written after all from being written twice.
func appChatWorkFailed(err error) appChatOutcome {
	switch appChatWorkError(err) {
	case "not_found":
		return appChatRefused("Không tìm thấy việc này trong các việc bạn được xem.")
	case "permission_denied":
		return appChatRefused("Bạn không có quyền làm thao tác này.")
	case "recipient_unverified_on_channel":
		return appChatRefused("Người nhận chưa xác thực trên kênh Zalo đã chọn. Nhờ trợ lý soạn lại.")
	case "group_changed_plan_again":
		return appChatRefused("Nhóm nhận tin hoặc người trong nhóm đã thay đổi sau khi soạn thẻ. Nhờ trợ lý soạn lại.")
	case "changed_by_someone_else_retry":
		return appChatRefused("Việc này đã được cập nhật sau khi soạn thẻ. Xem lại việc rồi nhờ trợ lý soạn thẻ mới nếu còn cần.")
	case "invalid_request":
		return appChatRefused("Nội dung thẻ không còn hợp lệ, ví dụ hạn hoặc giờ nhắc đã qua. Nhờ trợ lý soạn lại.")
	}
	var refusal dongNghiepToolError
	if errors.As(err, &refusal) {
		return appChatRefused("Không thực hiện được thao tác này. Nhờ trợ lý soạn lại.")
	}
	return appChatAgain()
}
