package handlers

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workdeadline"
)

// Due times in the chats that assign work: the Zalo plan (dong_nghiep_plan.go)
// and the card of Hỏi CQA and Telegram (app_chat_work.go) share these.

// workDueOrigin says where the due time of a draft comes from.
type workDueOrigin struct {
	Source string `json:"source,omitempty"`
	Level  string `json:"level,omitempty"`
	Reason string `json:"reason,omitempty"`
	// RemindDefault marks a reminder that follows from the due time.
	RemindDefault bool `json:"remind_default,omitempty"`
}

type workDueRequest struct {
	on            bool // the company has AI propose due times
	due, remind   *time.Time
	every         int
	noReminder    bool
	level, reason string
	now           time.Time
}

// declinesReminder reads a remind_at that says no reminder is wanted.
func declinesReminder(value string) bool { return strings.EqualFold(strings.TrimSpace(value), "none") }

// proposeWorkDue gives work without a stated due time the one its level means,
// and a reminder before it.
func proposeWorkDue(ctx context.Context, tenantID string, r workDueRequest) (due, remind *time.Time, origin workDueOrigin) {
	if r.due != nil {
		return r.due, r.remind, workDueOrigin{Source: workdeadline.SourceStated}
	}
	if !r.on {
		return nil, r.remind, workDueOrigin{}
	}
	calendar, settings := engine.LoadWorkDeadlineRules(ctx, tenantID, db.DB)
	proposed := workdeadline.Suggest(r.level, r.reason, r.now, calendar, settings)
	origin = workDueOrigin{Source: proposed.Source, Level: proposed.Level, Reason: proposed.Reason}
	due, remind = proposed.DueAt, r.remind
	switch {
	case due == nil:
	case remind != nil && r.every == 0 && remind.After(*due):
		// The person chose a later reminder: the work cannot be due before it.
		at := *remind
		due, origin.Reason = &at, "Theo giờ nhắc người giao chọn"
	case remind == nil && !r.noReminder:
		remind = defaultWorkReminder(*due, r.now, calendar)
		origin.RemindDefault = remind != nil
	}
	return due, remind, origin
}

// defaultWorkReminder is 30 minutes before the due time, in working hours.
func defaultWorkReminder(due, now time.Time, calendar workdeadline.Calendar) *time.Time {
	at := workdeadline.ReminderBefore(due, calendar)
	if !at.After(now) {
		return nil
	}
	return &at
}

// refresh moves a proposed due time that passed while the draft waited for the
// person's yes, and reports whether it did. A stated time is left: the person
// must name another.
func (o *workDueOrigin) refresh(ctx context.Context, tenantID string, now time.Time, due, remind **time.Time) bool {
	passed := o.Source == workdeadline.SourceAI && *due != nil && !(*due).After(now)
	late := o.RemindDefault && *due != nil && *remind != nil && !(*remind).After(now)
	if !passed && !late {
		return false
	}
	calendar, settings := engine.LoadWorkDeadlineRules(ctx, tenantID, db.DB)
	if passed {
		*due = workdeadline.Due(o.Level, now, calendar, settings)
	}
	if o.RemindDefault && *due != nil {
		*remind = defaultWorkReminder(**due, now, calendar)
	}
	return passed
}

// describe tells the agent, in the summary of a draft, that the time is a
// proposal.
func (o workDueOrigin) describe(summary gin.H) {
	if o.Source != workdeadline.SourceAI {
		return
	}
	summary["due_suggested_by_ai"] = true
	if _, ok := summary["due"]; !ok {
		summary["due"] = "không đặt hạn"
	}
	if o.Reason != "" {
		summary["due_reason"] = o.Reason
	}
}

func dueSuggestedByAI(item casework.ManagedWorkView) bool {
	return item.DueAt != nil && item.DueSource == workdeadline.SourceAI
}

// withProposedDue adds the level to the plan tool while the company has AI
// propose due times; the tools are unchanged otherwise.
func withProposedDue(tools []erpMCPTool, on bool) []erpMCPTool {
	if !on {
		return tools
	}
	for i, tool := range tools {
		if tool.Name == agents.ToolInternalWorkPlan {
			tool = tool.and(" " + engine.WorkDueProposalRules)
			tool.InputSchema = withDueLevel(tool.InputSchema)
			tools[i] = tool
		}
	}
	return tools
}

func withDueLevel(schema map[string]any) map[string]any {
	out := maps.Clone(schema)
	properties := maps.Clone(schemaObject(schema["properties"]))
	properties["due_at"] = dongNghiepField("string", "Hạn hoàn thành người giao nói rõ. "+dongNghiepTimeFormat+" Không nói thì để trống và truyền due_level.")
	properties["due_level"] = map[string]any{"type": "string", "enum": workdeadline.Levels, "description": "Mức gấp của việc khi người giao không nói hạn."}
	properties["due_reason"] = dongNghiepField("string", "Một câu ngắn vì sao chọn mức đó.")
	properties["remind_at"] = dongNghiepField("string", "Lần nhắc người chưa xong, khi người giao nói giờ nhắc. "+dongNghiepTimeFormat+
		" Hạn do hệ thống đề xuất mà để trống thì tự nhắc trước hạn 30 phút, trong giờ làm việc; \"none\" khi người giao không cần nhắc.")
	out["properties"] = properties
	return out
}

// errDueAlone refuses a due time next to a reminder: moving the due time moves
// the reminder, so the two would contradict each other.
var errDueAlone = dongNghiepToolError{code: "change_due_at_alone", details: gin.H{
	"message": "Chưa đổi gì. Đổi hạn thì gọi chỉ với ref và due_at; lịch nhắc tự dời theo hạn. Muốn lịch nhắc khác thì gọi thêm một lần sau đó."}}

// parseWorkDueChange reads the due_at of internal_work_reminder: a time to come, or
// "none" (nil) to remove the due time.
func parseWorkDueChange(value, tenantID string, now time.Time) (*time.Time, error) {
	if strings.EqualFold(strings.TrimSpace(value), "none") {
		return nil, nil
	}
	due, err := parseDongNghiepToolTime(value, tenantID)
	if err != nil || due == nil {
		return nil, dongNghiepToolError{code: "invalid_due_at"}
	}
	if !due.After(now) {
		return nil, dongNghiepToolError{code: "due_at_passed"}
	}
	return due, nil
}

// mayChangeWorkDue refuses early, with who may, what casework.ChangeDeadline
// would refuse.
func mayChangeWorkDue(item casework.ManagedWorkView) error {
	if item.Status != "open" && item.Status != "in_progress" {
		return dongNghiepToolError{code: "work_is_closed", details: gin.H{"message": "Việc đã đóng nên không đổi hạn được."}}
	}
	if item.Recorded() && !item.CanProgress || !item.Recorded() && !item.CanManage {
		who := "người giao, quản lý trực tiếp của người phụ trách hoặc quản trị viên"
		if item.Recorded() {
			who = "người phụ trách hoặc quản trị viên"
		}
		return dongNghiepToolError{code: "permission_denied", details: gin.H{"message": "Chưa đổi gì: chỉ " + who + " đổi được hạn của việc này."}}
	}
	return nil
}
