package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workdeadline"
	"gorm.io/gorm"
)

// The internal_work_* tools behind Đồng nghiệp. The agent decides what a
// message means and passes structured arguments; these functions only check
// them against the data (staff the sender may assign, files they sent, groups,
// times in the future) and answer with codes the agent turns into words.

// dongNghiepClock is the tools' clock (tests move it).
var dongNghiepClock = time.Now

// dongNghiepCaller is the verified staff member a tool call acts for, taken
// from the signed turn and checked again against the live channel.
type dongNghiepCaller struct {
	scope  dongNghiepScope
	userID string
	sender string // the sender's Zalo user ID on this channel
	turnID string // stable ID of the message being answered
	retry  bool   // the same message is processed again after a failure
	// group is the internal group the caller writes in, nil in their own chat
	// with the bot. There they only find and update the group's work
	// (group_work_mcp.go).
	group *casework.WorkGroup
	// groupRefs are the codes of the works their message there is about, the
	// only ones they update with it.
	groupRefs []string
}

// req is the chat the caller writes from, for the checks shared with the
// channel's own Zalo handling (thread approval, staff link).
func (c dongNghiepCaller) req(now time.Time) personalZaloChatbotRequest {
	req := personalZaloChatbotRequest{
		TenantID: c.scope.channel.TenantID, ChannelID: c.scope.channel.ID, AccountExternalID: c.scope.channel.ExternalID,
		SenderID: c.sender, ThreadType: personalZaloThreadUser, ThreadID: c.sender, SentAt: now,
	}
	if c.group != nil {
		req.ThreadType, req.ThreadID = personalZaloThreadGroup, c.group.ZaloGroupID
	}
	return req
}

func (c dongNghiepCaller) workScope() casework.ManagedWorkScope {
	return casework.ManagedWorkScope{TenantID: c.scope.channel.TenantID, UserID: c.userID, Group: c.group}
}

// confirm checks the caller once more inside the write.
func (c dongNghiepCaller) confirm(tx *gorm.DB, now time.Time) error {
	if c.group != nil {
		return confirmGroupWorkStaff(tx, c, now)
	}
	return confirmDongNghiepStaff(tx, c.req(now), c.scope, c.userID)
}

// briefs is what a tool tells the agent about items: in a group, only what
// everyone there may read.
func (c dongNghiepCaller) briefs(ctx context.Context, items []casework.ManagedWorkView, now time.Time) (gin.H, error) {
	if c.group != nil {
		return groupWorkBriefs(c.scope.channel.TenantID, items, now), nil
	}
	return dongNghiepWorkBriefs(ctx, c.scope.channel.TenantID, items, now)
}

func (c dongNghiepCaller) session(ctx context.Context) (models.DongNghiepSession, error) {
	var row models.DongNghiepSession
	key := dongNghiepSessionKey(c.scope.channel.TenantID, c.scope.channel.ID, c.scope.channel.ExternalID, c.sender)
	err := db.DB.WithContext(ctx).Where("id = ?", key).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (row.Binding != c.scope.binding || row.UserID != c.userID)) {
		return models.DongNghiepSession{}, nil
	}
	return row, err
}

// dongNghiepPlan is a checked assignment waiting for the assigner's yes
// (DongNghiepSession.Draft).
type dongNghiepPlan struct {
	ID                        string                                      `json:"id"`
	TurnID                    string                                      `json:"turn_id"`
	CreatedAt                 time.Time                                   `json:"created_at"`
	Title                     string                                      `json:"title"`
	Detail                    string                                      `json:"detail"`
	AssigneeWhitelistIDs      []string                                    `json:"assignee_whitelist_ids"`
	ExpectedWhitelistUsers    map[string]string                           `json:"expected_whitelist_users"`
	AssigneeNames             []string                                    `json:"assignee_names"`
	Attachments               []models.WorkAttachmentSource               `json:"attachments"`
	DueAt                     *time.Time                                  `json:"due_at,omitempty"`
	RemindAt                  *time.Time                                  `json:"remind_at,omitempty"`
	EveryMinutes              int                                         `json:"every_minutes,omitempty"`
	Due                       workDueOrigin                               `json:"due_origin,omitzero"`
	GroupName                 string                                      `json:"group_name,omitempty"`
	DeliveryGroupID           string                                      `json:"delivery_group_id,omitempty"`
	DeliveryGroupZaloID       string                                      `json:"delivery_group_zalo_id,omitempty"`
	DeliveryGroupOAID         string                                      `json:"delivery_group_oa_id,omitempty"`
	DeliveryGroupAssignees    map[string]casework.ManagedGroupAssignee    `json:"delivery_group_assignees,omitempty"`
	AssignmentChannelName     string                                      `json:"assignment_channel_name,omitempty"`
	ReminderChannel           managedReminderChannel                      `json:"reminder_channel,omitempty"`
	ReportChannelName         string                                      `json:"report_channel_name,omitempty"`
	ExpectedAssignmentTargets map[string]models.ManagedWorkDeliveryTarget `json:"expected_assignment_targets,omitempty"`
	ExpectedReminderTargets   map[string]models.ManagedWorkDeliveryTarget `json:"expected_reminder_targets,omitempty"`
	ExpectedReportTarget      *models.ManagedWorkDeliveryTarget           `json:"expected_report_target,omitempty"`
	// Superseded: the assigner asked for a change that is not complete yet.
	// The plan can still be committed by its ID, but is no longer offered.
	Superseded bool `json:"superseded,omitempty"`
}

type dongNghiepPlanInput struct {
	Assignees       []string
	Title           string
	Detail          string
	DueAt           string
	DueLevel        string // without DueAt: how urgent the agent finds the work
	DueReason       string
	RemindAt        string
	EveryMinutes    int
	Files           []string
	Group           string
	ReminderChannel string
}

func dongNghiepProblem(code string, fields ...any) gin.H {
	problem := gin.H{"code": code}
	for i := 0; i+1 < len(fields); i += 2 {
		problem[fields[i].(string)] = fields[i+1]
	}
	return problem
}

func dongNghiepToolTime(at *time.Time, tenantID string) string {
	if at == nil {
		return ""
	}
	return dongNghiepLocal(*at, tenantID).Format("15:04 02/01/2006")
}

// parseDongNghiepToolTime reads a tool time: local "YYYY-MM-DD HH:MM" (the
// format the tools document) or an RFC 3339 time with its offset.
func parseDongNghiepToolTime(value, tenantID string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		at = at.UTC()
		return &at, nil
	}
	location := dongNghiepLocation(tenantID)
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if at, err := time.ParseInLocation(layout, value, location); err == nil {
			at = at.UTC()
			return &at, nil
		}
	}
	return nil, casework.ErrManagedInvalid
}

// foldDongNghiepName compares names the way people type them: no case, no
// diacritics, punctuation as spaces ("Bbi - Châu Châu" ~ "bbi chau chau").
func foldDongNghiepName(value string) string {
	return strings.Join(strings.FieldsFunc(foldDebtSearch(value), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// matchDongNghiepNames are the items called name, or else those whose name
// contains its words.
func matchDongNghiepNames[T any](items []T, name string, nameOf func(T) string) []T {
	want := foldDongNghiepName(name)
	var exact, partial []T
	for _, item := range items {
		if folded := foldDongNghiepName(nameOf(item)); folded == want {
			exact = append(exact, item)
		} else if dongNghiepNameContains(folded, want) {
			partial = append(partial, item)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return partial
}

func dongNghiepNameContains(name, query string) bool {
	words, want := strings.Fields(name), strings.Fields(query)
	if len(want) == 0 {
		return false
	}
	for i := 0; i+len(want) <= len(words); i++ {
		match := true
		for j := range want {
			if words[i+j] != want[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func dongNghiepStaffBrief(employees []casework.ManagedEmployee) []gin.H {
	out := make([]gin.H, 0, len(employees))
	for i, employee := range employees {
		if i == 50 {
			break
		}
		item := gin.H{"id": employee.UserID, "name": employee.Name}
		if employee.JobTitle != "" {
			item["job_title"] = employee.JobTitle
		}
		if employee.Department != "" {
			item["department"] = employee.Department
		}
		out = append(out, item)
	}
	return out
}

// resolveDongNghiepAssignee finds the one staff member the agent named: by
// ID, by a Zalo tag of a recent message, by full name, or by a run of words
// of one name ("Mia", "Châu Châu"). Anything else is a problem for the agent.
func resolveDongNghiepAssignee(query string, eligible []casework.ManagedEmployee, mentions []dongNghiepInboxMention,
	allNames map[string]bool) (casework.ManagedEmployee, gin.H) {
	query = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(query), "@"))
	folded := foldDongNghiepName(query)
	byUser := make(map[string]casework.ManagedEmployee, len(eligible))
	for _, employee := range eligible {
		byUser[employee.UserID] = employee
		if query == employee.UserID || query == employee.WhitelistID {
			return employee, nil
		}
	}
	for _, mention := range mentions {
		if mention.ZaloUserID != query && "[@"+mention.ZaloUserID+"]" != query &&
			(folded == "" || foldDongNghiepName(mention.DisplayName) != folded) {
			continue
		}
		if mention.UserID == "" {
			return casework.ManagedEmployee{}, dongNghiepProblem("tag_not_linked", "assignee", query)
		}
		if employee, ok := byUser[mention.UserID]; ok {
			return employee, nil
		}
		return casework.ManagedEmployee{}, dongNghiepProblem("not_allowed_to_assign", "assignee", query)
	}
	if folded == "" {
		return casework.ManagedEmployee{}, dongNghiepProblem("assignee_not_found", "assignee", query)
	}
	var exact, partial []casework.ManagedEmployee
	for _, employee := range eligible {
		name := foldDongNghiepName(employee.Name)
		if name == folded {
			exact = append(exact, employee)
		} else if dongNghiepNameContains(name, folded) {
			partial = append(partial, employee)
		}
	}
	for _, matches := range [][]casework.ManagedEmployee{exact, partial} {
		switch {
		case len(matches) == 1:
			return matches[0], nil
		case len(matches) > 1:
			return casework.ManagedEmployee{}, dongNghiepProblem("assignee_ambiguous", "assignee", query,
				"candidates", dongNghiepStaffBrief(matches))
		}
	}
	if allNames[folded] {
		return casework.ManagedEmployee{}, dongNghiepProblem("not_allowed_to_assign", "assignee", query)
	}
	return casework.ManagedEmployee{}, dongNghiepProblem("assignee_not_found", "assignee", query)
}

// activeDongNghiepStaffNames are the folded names of all active OA staff,
// to tell "not found" from "you may not assign them".
func activeDongNghiepStaffNames(ctx context.Context, tenantID string) (map[string]bool, error) {
	var names []string
	err := db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).
		Joins("JOIN channels ON channels.id = zalo_whitelist.channel_id AND channels.tenant_id = zalo_whitelist.tenant_id").
		Where("zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ? AND zalo_whitelist.user_id <> ''", tenantID, "active").
		Where("channels.channel_type IN ? AND channels.is_active = ?", []string{"zalo_oa", "personal_zalo_import"}, true).
		Pluck("zalo_whitelist.name", &names).Error
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[foldDongNghiepName(name)] = true
	}
	return out, err
}

func dongNghiepAvailableFiles(inbox dongNghiepInbox, tenantID string) []gin.H {
	out := make([]gin.H, 0, len(inbox.Files))
	for _, file := range inbox.Files {
		out = append(out, gin.H{"id": file.ID, "name": dongNghiepFileName(file.Source), "type": file.Source.Type,
			"sent_at": dongNghiepToolTime(&file.SentAt, tenantID)})
	}
	return out
}

func dongNghiepFileName(source models.WorkAttachmentSource) string {
	if name := strings.TrimSpace(source.Name); name != "" {
		return name
	}
	if source.Type == "image" {
		return "Ảnh"
	}
	return "Tệp đính kèm"
}

// planDongNghiepWork checks an assignment and keeps it as the sender's plan
// when it is complete. Nothing is created or sent.
func planDongNghiepWork(ctx context.Context, caller dongNghiepCaller, input dongNghiepPlanInput) (gin.H, error) {
	now := dongNghiepClock()
	tenantID := caller.scope.channel.TenantID
	if err := ensureDongNghiepCaller(ctx, caller, now); err != nil {
		return nil, err
	}
	row, err := caller.session(ctx)
	if err != nil {
		return nil, err
	}
	inbox := decodeDongNghiepInbox(row.Inbox, now)
	result := gin.H{"available_files": dongNghiepAvailableFiles(inbox, tenantID)}
	result["now"] = dongNghiepToolTime(&now, tenantID)
	var problems []gin.H
	plan := dongNghiepPlan{Title: strings.Join(strings.Fields(input.Title), " "), Detail: strings.TrimSpace(input.Detail),
		ExpectedWhitelistUsers: map[string]string{}, EveryMinutes: input.EveryMinutes}
	switch {
	case plan.Title == "":
		problems = append(problems, dongNghiepProblem("missing_title"))
	case utf8.RuneCountInString(plan.Title) > 200:
		problems = append(problems, dongNghiepProblem("title_too_long", "max_characters", 200))
	}
	if utf8.RuneCountInString(plan.Detail) > 4000 {
		problems = append(problems, dongNghiepProblem("detail_too_long", "max_characters", 4000))
	}
	if plan.Detail == "" {
		plan.Detail = plan.Title
	}

	sourceChannel := caller.scope.channel
	plan.AssignmentChannelName, plan.ReportChannelName = sourceChannel.Name, sourceChannel.Name
	// An explicit group uses the group's OA roster as before.
	rosterChannelID := sourceChannel.ID
	if strings.TrimSpace(input.Group) != "" {
		rosterChannelID = ""
	}
	eligible, err := casework.ListAssignableManagedStaffForChannel(ctx, tenantID, caller.userID, rosterChannelID)
	if err != nil {
		return nil, err
	}
	staffProblem := false
	switch {
	case len(eligible) == 0:
		problems = append(problems, dongNghiepProblem("no_assignment_permission"))
	case len(input.Assignees) == 0:
		problems, staffProblem = append(problems, dongNghiepProblem("missing_assignees")), true
	case len(input.Assignees) > 20:
		problems = append(problems, dongNghiepProblem("too_many_assignees", "max", 20))
	default:
		allNames, err := activeDongNghiepStaffNames(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		chosen := map[string]bool{}
		var resolved []casework.ManagedEmployee
		for _, query := range input.Assignees {
			employee, problem := resolveDongNghiepAssignee(query, eligible, inbox.Mentions, allNames)
			if problem != nil {
				problems, staffProblem = append(problems, problem), true
				continue
			}
			if !chosen[employee.UserID] {
				chosen[employee.UserID] = true
				resolved = append(resolved, employee)
			}
		}
		sort.Slice(resolved, func(i, j int) bool { return resolved[i].Name < resolved[j].Name })
		assignees := make([]gin.H, 0, len(resolved))
		for _, employee := range resolved {
			plan.AssigneeWhitelistIDs = append(plan.AssigneeWhitelistIDs, employee.WhitelistID)
			plan.ExpectedWhitelistUsers[employee.WhitelistID] = employee.UserID
			plan.AssigneeNames = append(plan.AssigneeNames, employee.Name)
			assignees = append(assignees, gin.H{"id": employee.UserID, "name": employee.Name})
		}
		result["assignees"] = assignees
	}
	if staffProblem {
		result["assignable_staff"] = dongNghiepStaffBrief(eligible)
	}

	if plan.DueAt, err = parseDongNghiepToolTime(input.DueAt, tenantID); err != nil {
		problems = append(problems, dongNghiepProblem("invalid_due_at", "format", "YYYY-MM-DD HH:MM"))
	} else if plan.DueAt != nil && !plan.DueAt.After(now) {
		problems = append(problems, dongNghiepProblem("due_at_passed"))
	}
	proposeDue := engine.AutoDeadlineOn(ctx, tenantID, sourceChannel.ID)
	noReminder := proposeDue && declinesReminder(input.RemindAt)
	if noReminder {
		input.RemindAt = ""
	}
	if plan.RemindAt, err = parseDongNghiepToolTime(input.RemindAt, tenantID); err != nil {
		problems = append(problems, dongNghiepProblem("invalid_remind_at", "format", "YYYY-MM-DD HH:MM"))
	} else {
		switch {
		case plan.RemindAt != nil && !plan.RemindAt.After(now):
			problems = append(problems, dongNghiepProblem("remind_at_passed"))
		case plan.RemindAt != nil && plan.RemindAt.After(now.AddDate(1, 0, 0)):
			problems = append(problems, dongNghiepProblem("remind_at_too_far"))
		case plan.RemindAt != nil && plan.DueAt != nil && plan.RemindAt.After(*plan.DueAt) && plan.EveryMinutes == 0:
			problems = append(problems, dongNghiepProblem("remind_at_after_due"))
		case plan.EveryMinutes != 0 && plan.RemindAt == nil:
			problems = append(problems, dongNghiepProblem("repeat_needs_remind_at"))
		}
	}
	if plan.EveryMinutes != 0 && (plan.EveryMinutes < 60 || plan.EveryMinutes > 7*24*60) {
		problems = append(problems, dongNghiepProblem("invalid_remind_every_minutes", "min", 60, "max", 7*24*60))
	}
	if len(problems) == 0 {
		plan.DueAt, plan.RemindAt, plan.Due = proposeWorkDue(ctx, tenantID, workDueRequest{on: proposeDue, due: plan.DueAt, remind: plan.RemindAt,
			every: plan.EveryMinutes, noReminder: noReminder, level: input.DueLevel, reason: input.DueReason, now: now})
	}

	files := map[string]dongNghiepInboxFile{}
	for _, file := range inbox.Files {
		files[file.ID] = file
	}
	for _, id := range input.Files {
		id = strings.TrimSpace(id)
		switch {
		case strings.EqualFold(id, "all"):
			for _, file := range inbox.Files {
				plan.Attachments = append(plan.Attachments, file.Source)
			}
		case files[id].ID != "":
			plan.Attachments = append(plan.Attachments, files[id].Source)
		case id != "":
			problems = append(problems, dongNghiepProblem("file_not_found", "file", id))
		}
	}
	plan.Attachments = casework.NormalizeAttachments(plan.Attachments)
	if len(plan.Attachments) > casework.ManagedMaxAttachments {
		problems = append(problems, dongNghiepProblem("too_many_files", "max", casework.ManagedMaxAttachments))
	}

	if group := strings.TrimSpace(input.Group); group != "" && len(plan.AssigneeWhitelistIDs) > 0 {
		problem, groups, err := chooseDongNghiepGroup(ctx, tenantID, caller.userID, group, &plan)
		if err != nil {
			return nil, err
		}
		if problem != nil {
			problems = append(problems, problem)
			result["groups"] = groups
		}
	}

	channel, options, problem, err := resolveDongNghiepReminderChannel(ctx, tenantID, input.ReminderChannel)
	if err != nil {
		return nil, err
	}
	if problem != nil {
		problems = append(problems, problem)
		result["reminder_channels"] = options
	} else {
		plan.ReminderChannel = channel
	}
	if len(problems) == 0 {
		problems, err = validateDongNghiepPlanDelivery(ctx, caller, &plan)
		if err != nil {
			return nil, err
		}
	}
	if caller.retry {
		// An earlier run of this message may have created the work already.
		created, err := caller.created(ctx)
		if err != nil {
			return nil, err
		}
		if len(problems) == 0 && plan.sameWork(created) {
			return dongNghiepCommitResult(created, plan, nil, tenantID), nil
		}
		if created.Repeated {
			result["already_created_by_this_message"] = dongNghiepCommitResult(created, plan, nil, tenantID)
		}
	}
	if len(problems) > 0 {
		if row.Draft != "" {
			if err := supersedeDongNghiepPlan(ctx, caller, row.Draft, now); err != nil {
				return nil, err
			}
		}
		result["ready"], result["problems"] = false, problems
		return result, nil
	}
	plan.ID, plan.TurnID, plan.CreatedAt = uuid.NewString(), caller.turnID, now.UTC()
	encoded, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	err = updateDongNghiepSession(ctx, caller.scope, caller.sender, caller.userID, now, func(row *models.DongNghiepSession) error {
		row.Draft, row.ExpiresAt = string(encoded), now.Add(dongNghiepDraftMinutes*time.Minute).UTC()
		return nil
	})
	if err != nil {
		return nil, err
	}
	expires := now.Add(dongNghiepDraftMinutes * time.Minute)
	result["ready"], result["plan_id"], result["summary"] = true, plan.ID, dongNghiepPlanSummary(plan, tenantID)
	result["expires_at"], result["confirmation"] = dongNghiepToolTime(&expires, tenantID), "required_in_a_later_message"
	return result, nil
}

func dongNghiepPlanSummary(plan dongNghiepPlan, tenantID string) gin.H {
	files := make([]string, 0, len(plan.Attachments))
	for _, file := range plan.Attachments {
		files = append(files, dongNghiepFileName(file))
	}
	summary := gin.H{"title": plan.Title, "assignees": plan.AssigneeNames, "files": files, "delivery": "private_message"}
	if plan.Detail != plan.Title {
		summary["detail"] = dongNghiepShort(plan.Detail, 600)
	}
	if plan.DueAt != nil {
		summary["due"] = dongNghiepToolTime(plan.DueAt, tenantID)
	}
	plan.Due.describe(summary)
	if plan.RemindAt != nil {
		summary["remind_at"] = dongNghiepToolTime(plan.RemindAt, tenantID)
	}
	if plan.EveryMinutes > 0 {
		summary["remind_repeat"] = dongNghiepEveryLabel(plan.EveryMinutes)
	}
	if plan.DeliveryGroupID != "" {
		summary["delivery"] = "group"
		summary["group"] = plan.GroupName
	}
	if plan.AssignmentChannelName != "" {
		summary["assignment_channel"] = plan.AssignmentChannelName
	}
	if plan.ReportChannelName != "" {
		summary["report_channel"] = plan.ReportChannelName
	}
	if plan.ReminderChannel.ID != "" {
		summary["reminder_channel"] = plan.ReminderChannel.Name
		summary["reminder_delivery"] = "private_message"
	} else if plan.DeliveryGroupID != "" {
		summary["reminder_group"] = plan.GroupName
	} else if plan.AssignmentChannelName != "" {
		summary["reminder_channel"] = plan.AssignmentChannelName
	}
	return summary
}

func resolveDongNghiepReminderChannel(ctx context.Context, tenantID, channel string) (managedReminderChannel, []managedReminderChannel, gin.H, error) {
	channel = strings.TrimSpace(channel)
	if channel == "" || strings.EqualFold(channel, "default") {
		return managedReminderChannel{}, nil, nil, nil
	}
	options, err := listManagedReminderChannels(ctx, tenantID)
	if err != nil {
		return managedReminderChannel{}, nil, nil, err
	}
	selected, code := matchDongNghiepReminderChannel(options, channel)
	if code != "" {
		return managedReminderChannel{}, options, dongNghiepProblem(code, "reminder_channel", channel), nil
	}
	return selected, nil, nil, nil
}

func matchDongNghiepReminderChannel(options []managedReminderChannel, channel string) (managedReminderChannel, string) {
	name := foldDongNghiepName(channel)
	var matches []managedReminderChannel
	for _, option := range options {
		if option.ID == channel {
			return option, ""
		}
		optionName := foldDongNghiepName(option.Name)
		if name == "" || optionName == "" {
			continue
		}
		if name == optionName ||
			(option.ChannelType == "zalo_oa" && (name == "oa "+optionName || name == "zalo oa "+optionName)) ||
			(option.ChannelType == "personal_zalo_import" && name == "zalo ca nhan "+optionName) {
			matches = append(matches, option)
		}
	}
	switch len(matches) {
	case 0:
		return managedReminderChannel{}, "reminder_channel_not_found"
	case 1:
		return matches[0], ""
	default:
		return managedReminderChannel{}, "reminder_channel_ambiguous"
	}
}

func validateDongNghiepPlanDelivery(ctx context.Context, caller dongNghiepCaller, plan *dongNghiepPlan) ([]gin.H, error) {
	source := caller.scope.channel
	report, err := casework.ResolveManagedWorkDeliveryTarget(ctx, source.TenantID, source.ID, caller.userID)
	switch {
	case errors.Is(err, casework.ErrManagedRecipient), err == nil && report.RecipientID != caller.sender:
		return []gin.H{dongNghiepProblem("report_recipient_unverified", "channel", source.Name)}, nil
	case err != nil:
		return nil, err
	}
	plan.ExpectedReportTarget = &report
	var problems []gin.H
	for _, route := range []struct {
		role, channelID, name string
		targets               *map[string]models.ManagedWorkDeliveryTarget
	}{
		{"assignment", source.ID, source.Name, &plan.ExpectedAssignmentTargets},
		{"reminder", plan.ReminderChannel.ID, plan.ReminderChannel.Name, &plan.ExpectedReminderTargets},
	} {
		if route.channelID == "" || (route.role == "assignment" && plan.DeliveryGroupID != "") {
			continue
		}
		*route.targets = make(map[string]models.ManagedWorkDeliveryTarget, len(plan.ExpectedWhitelistUsers))
		for i, whitelistID := range plan.AssigneeWhitelistIDs {
			userID := plan.ExpectedWhitelistUsers[whitelistID]
			target, err := casework.ResolveManagedWorkDeliveryTarget(ctx, source.TenantID, route.channelID, userID)
			if errors.Is(err, casework.ErrManagedRecipient) {
				problems = append(problems, dongNghiepProblem("recipient_unverified_on_channel", "assignee", plan.AssigneeNames[i], "channel", route.name, "delivery", route.role))
				continue
			}
			if err != nil {
				return nil, err
			}
			(*route.targets)[userID] = target
		}
	}
	return problems, nil
}

// chooseDongNghiepGroup puts the work in an internal Zalo group the sender
// may use, when every assignee is a verified member of it.
func chooseDongNghiepGroup(ctx context.Context, tenantID, actorID, name string, plan *dongNghiepPlan) (gin.H, []gin.H, error) {
	groups, err := casework.ListManagedWorkDeliveryGroups(ctx, tenantID, actorID)
	if err != nil {
		return nil, nil, err
	}
	list := make([]gin.H, 0, len(groups))
	for _, group := range groups {
		list = append(list, gin.H{"name": group.Name})
	}
	matches := matchDongNghiepNames(groups, name, func(group casework.ManagedWorkDeliveryGroup) string { return group.Name })
	switch {
	case len(matches) == 0:
		return dongNghiepProblem("group_not_found", "group", name), list, nil
	case len(matches) > 1:
		return dongNghiepProblem("group_ambiguous", "group", name), list, nil
	}
	chosen := matches[0]
	var selected casework.ManagedWorkGroupDeliveryDestination
	assignees := make(map[string]casework.ManagedGroupAssignee, len(plan.ExpectedWhitelistUsers))
	for index, whitelistID := range plan.AssigneeWhitelistIDs {
		userID := plan.ExpectedWhitelistUsers[whitelistID]
		fresh, err := casework.ManagedWorkGroupDestination(ctx, tenantID, chosen.ID, actorID, userID, "")
		if err != nil || (selected.CRMGroupID != "" && (selected.ZaloGroupID != fresh.ZaloGroupID || selected.Channel.ID != fresh.Channel.ID)) {
			return dongNghiepProblem("assignee_not_in_group", "group", chosen.Name, "assignee", plan.AssigneeNames[index]), list, nil
		}
		assignees[userID] = casework.ManagedGroupAssignee{WhitelistID: fresh.WhitelistID, ZaloUserID: fresh.MentionUserID}
		selected = fresh
	}
	plan.GroupName, plan.DeliveryGroupID = chosen.Name, selected.CRMGroupID
	plan.DeliveryGroupZaloID, plan.DeliveryGroupOAID = selected.ZaloGroupID, selected.Channel.ID
	plan.DeliveryGroupAssignees = assignees
	plan.AssignmentChannelName = selected.Channel.Name
	return nil, nil, nil
}

// supersedeDongNghiepPlan notes that the assigner moved on from draft, unless
// a newer one took its place meanwhile.
func supersedeDongNghiepPlan(ctx context.Context, caller dongNghiepCaller, draft string, now time.Time) error {
	return updateDongNghiepSession(ctx, caller.scope, caller.sender, caller.userID, now, func(row *models.DongNghiepSession) error {
		var plan dongNghiepPlan
		if row.Draft != draft || json.Unmarshal([]byte(row.Draft), &plan) != nil {
			return nil
		}
		plan.Superseded = true
		encoded, err := json.Marshal(plan)
		row.Draft = string(encoded)
		return err
	})
}

// dongNghiepToolError is a refusal the agent explains to the person. The
// details, if any, are answered next to the code.
type dongNghiepToolError struct {
	code    string
	details gin.H
}

func (e dongNghiepToolError) Error() string { return e.code }

// commitDongNghiepWork creates and sends the plan the assigner agreed to in a
// later message than the one it was drafted on.
func commitDongNghiepWork(ctx context.Context, caller dongNghiepCaller, planID string) (gin.H, error) {
	now := dongNghiepClock()
	tenantID := caller.scope.channel.TenantID
	if err := ensureDongNghiepCaller(ctx, caller, now); err != nil {
		return nil, err
	}
	row, err := caller.session(ctx)
	if err != nil {
		return nil, err
	}
	planID = strings.TrimSpace(planID)
	key := dongNghiepSessionKey(tenantID, caller.scope.channel.ID, caller.scope.channel.ExternalID, caller.sender) + ":" + planID
	var plan dongNghiepPlan
	if row.Draft == "" || json.Unmarshal([]byte(row.Draft), &plan) != nil || planID == "" || plan.ID != planID {
		// The same commit again (a retried tool call) answers what it created.
		if planID != "" {
			repeated, err := casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{
				TenantID: tenantID, CreatorUserID: caller.userID, IdempotencyKey: key, At: now,
			})
			if err == nil && repeated.Repeated {
				return dongNghiepCommitResult(repeated, plan, nil, tenantID), nil
			}
		}
		// So does a commit of the same message that lost the ID.
		created, err := caller.created(ctx)
		if err != nil {
			return nil, err
		}
		if created.Repeated {
			return dongNghiepCommitResult(created, plan, nil, tenantID), nil
		}
		return nil, openDongNghiepPlan(plan, row.ExpiresAt, caller, now)
	}
	switch {
	case !now.Before(row.ExpiresAt):
		return nil, dongNghiepToolError{code: "plan_expired"}
	case caller.turnID == "":
		return nil, dongNghiepToolError{code: "confirmation_unavailable"}
	case caller.turnID == plan.TurnID:
		return nil, dongNghiepToolError{code: "confirm_in_a_later_message"}
	}
	moved := plan.Due.refresh(ctx, tenantID, now, &plan.DueAt, &plan.RemindAt)
	if plan.DueAt != nil && !plan.DueAt.After(now) {
		return nil, dongNghiepToolError{code: "due_at_passed"}
	}
	remindAt, every := plan.RemindAt, plan.EveryMinutes
	if remindAt != nil && !remindAt.After(now) {
		if every == 0 {
			return nil, dongNghiepToolError{code: "remind_at_passed"}
		}
		// A repeating reminder continues from its next occurrence.
		next := *remindAt
		for !next.After(now) {
			next = next.Add(time.Duration(every) * time.Minute)
		}
		remindAt = &next
	}
	req := caller.req(now)
	created, err := casework.CreateManagedBatch(ctx, casework.ManagedCreateInput{
		TenantID: tenantID, CreatorUserID: caller.userID, SourceChannelID: caller.scope.channel.ID,
		SourceThreadType: personalZaloThreadUser, SourceThreadID: caller.sender, SourceMessageID: caller.turnID,
		IdempotencyKey: key, Title: plan.Title, Detail: plan.Detail, Evidence: plan.Detail,
		DueAt: plan.DueAt, DueSource: plan.Due.Source, DueLevel: plan.Due.Level, DueReason: plan.Due.Reason,
		RemindAt: remindAt, ReminderEveryMinutes: every,
		AssigneeWhitelistIDs: plan.AssigneeWhitelistIDs, ExpectedWhitelistUsers: plan.ExpectedWhitelistUsers,
		Attachments: plan.Attachments, At: now, DeliveryGroupID: plan.DeliveryGroupID,
		ExpectedDeliveryGroupZaloID: plan.DeliveryGroupZaloID, ExpectedDeliveryGroupOAID: plan.DeliveryGroupOAID,
		ExpectedDeliveryGroupAssignees: plan.DeliveryGroupAssignees,
		ReminderChannelID:              plan.ReminderChannel.ID, ExpectedAssignmentTargets: plan.ExpectedAssignmentTargets,
		ExpectedReminderTargets: plan.ExpectedReminderTargets, ExpectedReportTarget: plan.ExpectedReportTarget,
		Confirm: func(tx *gorm.DB, _ casework.ManagedBatchResult) error {
			if err := confirmDongNghiepStaff(tx, req, caller.scope, caller.userID); err != nil {
				return err
			}
			consumed := tx.Model(&models.DongNghiepSession{}).Where("id = ? AND revision = ?", row.ID, row.Revision).
				Updates(map[string]any{"draft": "", "expires_at": now.UTC(), "revision": gorm.Expr("revision + 1")})
			if consumed.Error != nil {
				return consumed.Error
			}
			if consumed.RowsAffected != 1 {
				return errDongNghiepStale
			}
			return nil
		},
	})
	switch {
	case errors.Is(err, errDongNghiepStale):
		return nil, dongNghiepToolError{code: "plan_changed_retry"}
	case errors.Is(err, casework.ErrManagedRecipient):
		return nil, dongNghiepToolError{code: "assignee_zalo_changed_plan_again"}
	case errors.Is(err, casework.ErrManagedGroupDestination):
		return nil, dongNghiepToolError{code: "group_changed_plan_again"}
	case err != nil:
		return nil, err
	}
	result := dongNghiepCommitResult(created, plan, remindAt, tenantID)
	if moved {
		result["due_moved_since_plan"] = true // the proposed time had passed
	}
	return result, nil
}

// openDongNghiepPlan answers a commit that does not name the waiting plan. The
// chat history keeps no tool results, so by the assigner's yes the agent may
// have lost the ID: it gets the plan back with its summary, to compare with
// what the assigner agreed to.
func openDongNghiepPlan(plan dongNghiepPlan, expires time.Time, caller dongNghiepCaller, now time.Time) error {
	switch {
	case plan.ID == "" || plan.Superseded:
		return dongNghiepToolError{code: "plan_not_found"}
	case !now.Before(expires):
		return dongNghiepToolError{code: "plan_expired"}
	case caller.turnID == "" || caller.turnID == plan.TurnID:
		return dongNghiepToolError{code: "confirm_in_a_later_message"}
	}
	return dongNghiepToolError{code: "plan_replaced_use_latest_plan_id", details: gin.H{
		"plan_id": plan.ID, "summary": dongNghiepPlanSummary(plan, caller.scope.channel.TenantID),
		"next": "Nếu summary đúng là điều người giao vừa đồng ý thì gọi lại internal_work_commit với plan_id này. Không đúng thì hỏi lại.",
	}}
}

// created is the work the message being answered already created, if any.
func (c dongNghiepCaller) created(ctx context.Context) (casework.ManagedBatchResult, error) {
	return casework.ManagedBatchOfMessage(ctx, c.scope.channel.TenantID, c.userID, c.scope.channel.ID, c.turnID)
}

// sameWork reports whether created is this plan's work: the same title and
// deadline for the same people. A time AI proposed moves with the clock between
// two runs: its level says whether it is the same.
func (p dongNghiepPlan) sameWork(created casework.ManagedBatchResult) bool {
	if len(created.Work) == 0 || len(created.Work) != len(p.ExpectedWhitelistUsers) {
		return false
	}
	assigned := map[string]bool{}
	for _, userID := range p.ExpectedWhitelistUsers {
		assigned[userID] = true
	}
	for _, item := range created.Work {
		sameLevel := p.Due.Source == workdeadline.SourceAI && item.DueSource == p.Due.Source && item.DueLevel == p.Due.Level
		if !assigned[item.AssigneeID] || !strings.EqualFold(item.Title, p.Title) || (item.DueAt == nil) != (p.DueAt == nil) ||
			(p.DueAt != nil && !sameLevel && !item.DueAt.Equal(*p.DueAt)) {
			return false
		}
	}
	return true
}

func dongNghiepCommitResult(created casework.ManagedBatchResult, plan dongNghiepPlan, remindAt *time.Time, tenantID string) gin.H {
	items := make([]gin.H, 0, len(created.Work))
	for _, item := range created.Work {
		items = append(items, gin.H{"ref": item.DisplayRef(), "title": item.Title, "assignee": item.AssigneeName})
	}
	result := gin.H{"created": items, "count": len(items), "batch_id": created.BatchID,
		"assignees_notified_now": true, "assigner_reports": "progress_updates_and_due_time"}
	if created.Repeated {
		result["already_created"] = true
	} else {
		result["summary"] = dongNghiepPlanSummary(plan, tenantID)
	}
	if remindAt != nil {
		result["remind_at"] = dongNghiepToolTime(remindAt, tenantID)
	}
	return result
}

// workCode is a work code without the # the bot's messages write before it.
func workCode(text string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "#"))
}

// findDongNghiepRef returns the one card with this ref the caller may see.
func findDongNghiepRef(ctx context.Context, caller dongNghiepCaller, ref string) (casework.ManagedWorkView, error) {
	ref = workCode(ref)
	if ref == "" {
		return casework.ManagedWorkView{}, casework.ErrManagedInvalid
	}
	items, err := casework.SearchManagedWork(ctx, caller.workScope(), casework.ManagedWorkQuery{Text: ref, Limit: 50})
	if err != nil {
		return casework.ManagedWorkView{}, err
	}
	for _, item := range items {
		if strings.EqualFold(item.DisplayRef(), ref) || item.ID == ref {
			return item, nil
		}
	}
	return casework.ManagedWorkView{}, gorm.ErrRecordNotFound
}

// updateWorkProgress writes the progress of work the way its kind keeps it:
// change names the Revision of item.
func updateWorkProgress(ctx context.Context, item casework.ManagedWorkView, change casework.ManagedProgressInput) (casework.ManagedWorkView, error) {
	if !item.Recorded() {
		return casework.UpdateManagedProgress(ctx, change)
	}
	if err := recordedWorkTakes(item, change.ETA != nil, false); err != nil {
		return casework.ManagedWorkView{}, err
	}
	return customercases.UpdateRecordedWork(ctx, change)
}

// recordedWorkTakes refuses what work recorded by a bot cannot hold, and tells
// the agent what to do instead.
func recordedWorkTakes(item casework.ManagedWorkView, eta, reminder bool) error {
	switch {
	case !item.Recorded():
		return nil
	case eta:
		return dongNghiepToolError{code: "recorded_work_has_no_eta", details: gin.H{
			"message": "Việc bot tự ghi từ chat không có giờ dự kiến xong. Chưa ghi gì. Gọi lại không kèm eta và ghi giờ hẹn vào note."}}
	case reminder:
		return dongNghiepToolError{code: "recorded_work_has_no_reminder", details: gin.H{
			"message": "Việc bot tự ghi từ chat chỉ được nhắc theo hạn, không đặt giờ nhắc hay kênh nhắc riêng được. Chưa đổi gì. Muốn đổi lúc nhắc thì đổi hạn: gọi lại chỉ với due_at; bỏ hạn thì due_at là none."}}
	}
	return nil
}

// progressDongNghiepWork records a status, an expected time or a note. The
// assigner hears about it from the report dispatcher.
func progressDongNghiepWork(ctx context.Context, caller dongNghiepCaller, ref, status, eta, note string) (gin.H, error) {
	now := dongNghiepClock()
	tenantID := caller.scope.channel.TenantID
	if err := ensureDongNghiepCaller(ctx, caller, now); err != nil {
		return nil, err
	}
	switch status {
	case "", "open", "in_progress", "resolved", "cancelled":
	default:
		return nil, dongNghiepToolError{code: "invalid_status"}
	}
	at, err := parseDongNghiepToolTime(eta, tenantID)
	if err != nil {
		return nil, dongNghiepToolError{code: "invalid_eta"}
	}
	if status == "resolved" || status == "cancelled" {
		at = nil
	} else if at != nil && !at.After(now) {
		return nil, dongNghiepToolError{code: "eta_passed"}
	}
	if status == "" && at == nil && strings.TrimSpace(note) == "" {
		return nil, dongNghiepToolError{code: "nothing_to_update"}
	}
	var updated casework.ManagedWorkView
	var receipt string
	var already bool
	var seen string
	for attempt := 0; attempt < 2; attempt++ {
		item, err := findDongNghiepRef(ctx, caller, ref)
		if err != nil {
			return nil, err
		}
		if attempt > 0 && item.Recorded() && item.Status != seen {
			// Someone just moved it; assigned work refuses by who did.
			return nil, casework.ErrManagedConflict
		}
		seen = item.Status
		receipt = caller.writeReceipt(agents.ToolInternalWorkProgress, item.ID, status, at, strings.TrimSpace(note))
		if already, err = caller.wrote(ctx, receipt); err != nil {
			return nil, err
		}
		if already {
			updated = item
			break
		}
		if err := caller.refusesInGroup(item, status); err != nil {
			return nil, err
		}
		updated, err = updateWorkProgress(ctx, item, casework.ManagedProgressInput{
			TenantID: tenantID, UserID: caller.userID, CaseID: item.ID, Status: status, Note: note,
			Version: item.Revision(), ETA: at, At: now,
			Confirm: func(tx *gorm.DB, _ string, _ *time.Time) error {
				return caller.confirm(tx, now)
			},
		})
		if errors.Is(err, casework.ErrManagedConflict) && attempt == 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	caller.noteWrite(ctx, receipt)
	brief, err := caller.briefs(ctx, []casework.ManagedWorkView{updated}, now)
	if err != nil {
		return nil, err
	}
	result := gin.H{"updated": brief["items"], "assigner_notified": !updated.Recorded() && updated.CreatorUserID != caller.userID}
	if already {
		result["already_updated"] = true
	}
	return result, nil
}

// changeDongNghiepDue sets or removes the due time of a card, assigned (the
// assigner or a manager) or recorded (the person in charge or a manager). Its
// reminders move with it.
func changeDongNghiepDue(ctx context.Context, caller dongNghiepCaller, ref, dueAt string) (gin.H, error) {
	now := dongNghiepClock()
	tenantID := caller.scope.channel.TenantID
	if err := ensureDongNghiepCaller(ctx, caller, now); err != nil {
		return nil, err
	}
	due, err := parseWorkDueChange(dueAt, tenantID, now)
	if err != nil {
		return nil, err
	}
	var updated casework.ManagedWorkView
	var receipt string
	var already bool
	for attempt := 0; attempt < 2; attempt++ {
		item, err := findDongNghiepRef(ctx, caller, ref)
		if err != nil {
			return nil, err
		}
		receipt = caller.writeReceipt(agents.ToolInternalWorkReminder, item.ID, "due_at", due)
		if already, err = caller.wrote(ctx, receipt); err != nil {
			return nil, err
		}
		if already {
			updated = item
			break
		}
		if err := mayChangeWorkDue(item); err != nil {
			return nil, err
		}
		updated, err = engine.ChangeWorkDeadline(ctx, casework.DeadlineChange{TenantID: tenantID, UserID: caller.userID, CaseID: item.ID,
			Version: item.Revision(), DueAt: due, At: now, Confirm: func(tx *gorm.DB) error { return caller.confirm(tx, now) }})
		if errors.Is(err, casework.ErrManagedConflict) && attempt == 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	caller.noteWrite(ctx, receipt)
	brief, err := dongNghiepWorkBriefs(ctx, tenantID, []casework.ManagedWorkView{updated}, now)
	if err != nil {
		return nil, err
	}
	result := gin.H{"updated": brief["items"], "due_removed": due == nil}
	if already {
		result["already_updated"] = true
	}
	return result, nil
}

// remindDongNghiepWork changes a card's reminders (the assigner or a
// manager): a new time, a repeat, a reminder now, or no more reminders.
func remindDongNghiepWork(ctx context.Context, caller dongNghiepCaller, ref, remindAt string, every int, remindNow, stop bool, requestedChannel string) (gin.H, error) {
	now := dongNghiepClock()
	tenantID := caller.scope.channel.TenantID
	if err := ensureDongNghiepCaller(ctx, caller, now); err != nil {
		return nil, err
	}
	at, err := parseDongNghiepToolTime(remindAt, tenantID)
	if err != nil {
		return nil, dongNghiepToolError{code: "invalid_remind_at"}
	}
	switch {
	case stop && (at != nil || remindNow):
		return nil, dongNghiepToolError{code: "choose_one_of_stop_now_or_remind_at"}
	case stop && requestedChannel != "":
		return nil, dongNghiepToolError{code: "choose_stop_or_change_reminder_channel"}
	case !stop && !remindNow && at == nil && requestedChannel == "":
		return nil, dongNghiepToolError{code: "nothing_to_update"}
	case at != nil && !at.After(now):
		return nil, dongNghiepToolError{code: "remind_at_passed"}
	case every != 0 && (at == nil || every < 60 || every > 7*24*60):
		return nil, dongNghiepToolError{code: "invalid_remind_every_minutes"}
	}
	var channelID *string
	var channel managedReminderChannel
	if requestedChannel != "" {
		var options []managedReminderChannel
		var problem gin.H
		channel, options, problem, err = resolveDongNghiepReminderChannel(ctx, tenantID, requestedChannel)
		if err != nil {
			return nil, err
		}
		if problem != nil {
			return gin.H{"updated": false, "problems": []gin.H{problem}, "reminder_channels": options}, nil
		}
		channelID = &channel.ID
	}
	var updated casework.ManagedWorkView
	var receipt string
	var already bool
	for attempt := 0; attempt < 2; attempt++ {
		item, err := findDongNghiepRef(ctx, caller, ref)
		if err != nil {
			return nil, err
		}
		receipt = caller.writeReceipt(agents.ToolInternalWorkReminder, item.ID, at, every, remindNow, stop, channelID)
		if already, err = caller.wrote(ctx, receipt); err != nil {
			return nil, err
		}
		if already {
			updated = item
			break
		}
		if err := recordedWorkTakes(item, false, true); err != nil {
			return nil, err
		}
		updated, err = casework.UpdateManagedReminder(ctx, casework.ManagedReminderInput{
			TenantID: tenantID, UserID: caller.userID, CaseID: item.ID, Version: item.Version,
			At: now, RemindAt: at, EveryMinutes: every, Now: remindNow, ReminderChannelID: channelID,
		})
		if errors.Is(err, casework.ErrManagedConflict) && attempt == 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	caller.noteWrite(ctx, receipt)
	brief, err := dongNghiepWorkBriefs(ctx, tenantID, []casework.ManagedWorkView{updated}, now)
	if err != nil {
		return nil, err
	}
	result := gin.H{"updated": brief["items"]}
	if already {
		result["already_updated"] = true
	}
	if channelID != nil {
		if channel.ID != "" {
			result["reminder_channel"] = channel.Name
		} else {
			result["reminder_channel"] = "default"
		}
	}
	return result, nil
}

// writeReceipt names one change to a card made for the message being
// answered. When the reply cannot be sent the queue runs the whole message
// again, and the same change must not be recorded or sent a second time. A
// different one, even a note the agent words anew, is written.
func (c dongNghiepCaller) writeReceipt(tool, caseID string, change ...any) string {
	encoded, _ := json.Marshal(append([]any{c.scope.channel.TenantID, c.userID, c.turnID, tool, caseID}, change...))
	sum := sha256.Sum256(encoded)
	return "dong-nghiep:wrote:" + hex.EncodeToString(sum[:])
}

// wrote reports whether an earlier run of the same message made the change.
func (c dongNghiepCaller) wrote(ctx context.Context, receipt string) (bool, error) {
	if !c.retry || c.turnID == "" || db.RedisClient == nil {
		return false, nil
	}
	n, err := db.RedisClient.Exists(ctx, receipt).Result()
	return n > 0, err
}

// noteWrite keeps the receipt for as long as the queue may run the message
// again.
func (c dongNghiepCaller) noteWrite(ctx context.Context, receipt string) {
	if c.turnID == "" || db.RedisClient == nil {
		return
	}
	if err := db.RedisClient.Set(context.WithoutCancel(ctx), receipt, 1, 24*time.Hour).Err(); err != nil {
		log.Printf("[dong-nghiep] keep write receipt: %v", err)
	}
}

// ensureDongNghiepCaller checks again, at the time of the call, that the
// personal Zalo chat is approved (the OA inbox is verified per message, and an
// Internbot answers its staff in any chat).
func ensureDongNghiepCaller(ctx context.Context, caller dongNghiepCaller, now time.Time) error {
	if caller.scope.channel.ChannelType != "personal_zalo_import" || caller.scope.internbot {
		return nil
	}
	approved, err := personalZaloThreadApproved(ctx, caller.req(now))
	if err != nil {
		return err
	}
	if !approved {
		return casework.ErrManagedForbidden
	}
	return nil
}
