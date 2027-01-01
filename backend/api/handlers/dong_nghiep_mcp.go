package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

func dongNghiepMCPTool(name string, words engine.ToolWords, required []string, properties map[string]any) erpMCPTool {
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return worded(words, erpMCPTool{Name: name, resource: "internal_work", InputSchema: schema})
}

func dongNghiepField(typ, description string) map[string]any {
	return map[string]any{"type": typ, "description": description}
}

const dongNghiepTimeFormat = "Giờ địa phương dạng YYYY-MM-DD HH:MM."
const dongNghiepReminderChannelHelp = "Tên hoặc ID của kênh Zalo OA hay Zalo cá nhân đã cấu hình. Dùng \"default\" để nhắc theo nơi gửi việc. Có thể đổi riêng kênh mà không đổi lịch."

// dongNghiepMCPTools are the Đồng nghiệp tools. How and when to use them is
// the editable guide in AI Engine (engine.PromptInternalWorkGuide).
func dongNghiepMCPTools() []erpMCPTool {
	stringList := func(description string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": description}
	}
	return []erpMCPTool{
		dongNghiepMCPTool(agents.ToolInternalWorkFind,
			toolWords(engine.PromptToolWorkFind, nil),
			nil, map[string]any{
				"query":    dongNghiepField("string", "Mã việc (T + 12 số), mã chương trình hoặc từ khóa trong nội dung việc. Để trống để xem các việc gần nhất."),
				"assignee": dongNghiepField("string", "Tên người phụ trách, một phần tên cũng được."),
				"scope":    map[string]any{"type": "string", "enum": []string{"open", "all"}, "description": "open: chỉ việc chưa xong (mặc định); all: cả việc đã xong hoặc đã hủy."},
				"mine":     map[string]any{"type": "string", "enum": []string{"assigned_by_me", "assigned_to_me"}, "description": "Chỉ việc người nhắn giao, hoặc chỉ việc người nhắn phải làm."},
				"source":   map[string]any{"type": "string", "enum": []string{casework.WorkAssigned, casework.WorkRecorded}, "description": "assigned: chỉ việc có người giao; recorded: chỉ việc bot tự ghi từ chat. Để trống để xem cả hai."},
				"limit":    dongNghiepField("integer", "Số việc tối đa, mặc định 20, tối đa 50."),
			}),
		dongNghiepMCPTool(agents.ToolInternalWorkPlan,
			toolWords(engine.PromptToolWorkPlan, nil),
			[]string{"title", "assignees"}, map[string]any{
				"assignees":            stringList("Người nhận: tên như người giao viết (có thể kèm @), tên trong tag Zalo, hoặc id trong assignable_staff."),
				"title":                dongNghiepField("string", "Tên việc ngắn, tối đa 200 ký tự."),
				"detail":               dongNghiepField("string", "Lời dặn của người giao gửi kèm việc."),
				"due_at":               dongNghiepField("string", "Hạn hoàn thành. "+dongNghiepTimeFormat+" Để trống khi không có hạn."),
				"remind_at":            dongNghiepField("string", "Lần nhắc người chưa xong. "+dongNghiepTimeFormat+" Để trống khi không nhắc."),
				"remind_every_minutes": dongNghiepField("integer", "Nhắc lặp lại mỗi bấy nhiêu phút tới khi xong (60 tới 10080), cần remind_at. 0 là nhắc một lần."),
				"files":                stringList("File gửi kèm: id trong available_files, hoặc [\"all\"] cho tất cả. Để trống khi không gửi file."),
				"group":                dongNghiepField("string", "Tên nhóm Zalo nội bộ để gửi việc vào nhóm và tag người nhận. Để trống để nhắn riêng từng người."),
				"reminder_channel":     dongNghiepField("string", dongNghiepReminderChannelHelp),
			}),
		dongNghiepMCPTool(agents.ToolInternalWorkCommit,
			toolWords(engine.PromptToolWorkCommit, nil),
			nil, map[string]any{
				"plan_id": dongNghiepField("string", "plan_id của lần internal_work_plan gần nhất. Không còn thấy trong hội thoại thì để trống: kết quả trả lại bản nháp đang chờ để đối chiếu."),
			}),
		dongNghiepMCPTool(agents.ToolInternalWorkProgress,
			toolWords(engine.PromptToolWorkProgress, nil),
			[]string{"ref"}, map[string]any{
				"ref":    dongNghiepField("string", "Mã việc (T + 12 số) lấy từ internal_work_find, hoặc từ <viec_dang_tra_loi> khi có."),
				"status": map[string]any{"type": "string", "enum": []string{"open", "in_progress", "resolved", "cancelled"}, "description": "resolved: đã xong; in_progress: đang làm; cancelled: hủy (việc có người giao thì chỉ người giao hoặc quản lý)."},
				"eta":    dongNghiepField("string", "Dự kiến xong. "+dongNghiepTimeFormat+" Việc recorded_from_chat không có trường này, ghi giờ hẹn vào note."),
				"note":   dongNghiepField("string", "Ghi chú: lý do, vướng mắc, kết quả."),
			}),
		dongNghiepMCPTool(agents.ToolInternalWorkReminder,
			toolWords(engine.PromptToolWorkReminder, nil),
			[]string{"ref"}, map[string]any{
				"ref":              dongNghiepField("string", "Mã việc (T + 12 số)."),
				"due_at":           dongNghiepField("string", "Hạn mới của việc. "+dongNghiepTimeFormat+" \"none\" là bỏ hạn. Truyền riêng với ref, không kèm tham số khác."),
				"remind_at":        dongNghiepField("string", "Giờ nhắc mới. "+dongNghiepTimeFormat),
				"every_minutes":    dongNghiepField("integer", "Nhắc lặp lại mỗi bấy nhiêu phút (60 tới 10080), cần remind_at."),
				"now":              dongNghiepField("boolean", "true: nhắc ngay một lần."),
				"stop":             dongNghiepField("boolean", "true: dừng nhắc."),
				"reminder_channel": dongNghiepField("string", dongNghiepReminderChannelHelp),
			}),
	}
}

func isDongNghiepMCPTool(name string) bool {
	for _, tool := range dongNghiepMCPTools() {
		if tool.Name == name {
			return true
		}
	}
	return false
}

// staffInboxMCPScope derives the staff member from a turn signed for their own
// chat with the bot, and checks them again against the current channel and
// whitelist. Discovery without a signed token and test-console turns have none.
func staffInboxMCPScope(ctx context.Context, tenantID, agentType string, permission *engine.GroupPermissionContext) (models.Channel, string, bool) {
	if permission == nil || permission.Simulate {
		return models.Channel{}, "", false
	}
	return staffChatMCPScope(ctx, tenantID, agentType, permission, dongNghiepChannelEnabled)
}

// staffChatMCPScope is the channel and the staff member of a signed turn in
// their own chat, on a channel that open accepts. Simulate is left to its
// callers: it is about the orders and complaints of an Internbot draft.
func staffChatMCPScope(ctx context.Context, tenantID, agentType string, permission *engine.GroupPermissionContext,
	open func(models.Channel) bool) (models.Channel, string, bool) {
	var channel models.Channel
	if permission == nil || permission.DryRun ||
		agentType != agents.TierPrivate || permission.AgentType != agents.TierPrivate ||
		permission.TenantID != tenantID || permission.GroupChat || permission.ZaloGroupID != "" ||
		permission.PersonalZalo == permission.VerifiedZaloOAInbox ||
		permission.ChannelID == "" || permission.ZaloUserID == "" || permission.AgentKey == "" {
		return channel, "", false
	}
	channelType := "personal_zalo_import"
	if permission.VerifiedZaloOAInbox {
		channelType = "zalo_oa"
	}
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?",
		permission.ChannelID, tenantID, channelType, true).Take(&channel).Error
	if err != nil || !open(channel) {
		return channel, "", false
	}
	userID, err := dongNghiepStaffUser(db.DB.WithContext(ctx), channel, permission.ZaloUserID, false)
	return channel, userID, err == nil && userID != ""
}

// dongNghiepMCPScope is staffInboxMCPScope for the agent that serves the
// channel as Đồng nghiệp. Other turns receive no task tools.
func dongNghiepMCPScope(ctx context.Context, tenantID, agentType string, permission *engine.GroupPermissionContext) (dongNghiepCaller, bool) {
	channel, userID, ok := staffInboxMCPScope(ctx, tenantID, agentType, permission)
	if !ok {
		return dongNghiepCaller{}, false
	}
	scope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	if err != nil || !enabled || scope.agent.Key != permission.AgentKey {
		return dongNghiepCaller{}, false
	}
	return dongNghiepCaller{scope: scope, userID: userID, sender: permission.ZaloUserID, turnID: permission.InternalWorkTurnID,
		retry: permission.Retry}, true
}

// personalZaloInternalWorkServed reports whether a staff member's own chat has
// the internal work tools with the agent of plan, by the checks that list them
// (dongNghiepMCPScope, or internbotWorkMCPScope for an Internbot), and whether
// their Zalo names a CQA account.
func personalZaloInternalWorkServed(ctx context.Context, channel models.Channel, req personalZaloChatbotRequest, plan agents.Plan, internbot bool) (served, linked bool) {
	if !(dongNghiepScope{internbot: internbot}).serves(channel) {
		return false, true
	}
	userID, err := dongNghiepStaffUser(db.DB.WithContext(ctx), channel, req.SenderID, false)
	if err != nil {
		log.Printf("[dong-nghiep] channel %s: read the staff account: %v", channel.ID, err)
		return false, true
	}
	if userID == "" {
		return false, false
	}
	scope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	return err == nil && enabled && scope.agent.Key == plan.AgentKey(), true
}

// staffToolRefusal is why a tool of a staff member's own chat does not serve a
// turn. Unread records are not called a missing account.
func staffToolRefusal(ctx context.Context, tenantID, agentType string, permission *engine.GroupPermissionContext) gin.H {
	message := "Lượt chat này không dùng được công cụ này."
	if staffAccountUnlinked(ctx, tenantID, agentType, permission) {
		message = engine.StaffAccountUnlinked
	}
	body, _ := json.Marshal(gin.H{"error": "forbidden_token", "message": message})
	return erpMCPResult(body, true)
}

// staffAccountUnlinked reports whether a turn is of recognised staff in their
// own chat whose Zalo names no CQA account.
func staffAccountUnlinked(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext) bool {
	if p == nil || p.TenantID != tenantID || agentType != agents.TierPrivate || p.AgentType != agents.TierPrivate ||
		p.GroupChat || p.ZaloGroupID != "" || p.ChannelID == "" || p.ZaloUserID == "" || db.DB == nil {
		return false
	}
	var channel models.Channel
	if db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", p.ChannelID, tenantID).Take(&channel).Error != nil {
		return false
	}
	staff, err := engine.ResolveZaloStaff(ctx, channel, p.ZaloUserID)
	return err == nil && staff.Known() && staff.UserID == ""
}

func visibleDongNghiepMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if turn.permissions != nil && turn.permissions.GroupWorkID != "" {
		return visibleGroupWorkMCPTools(ctx, tenantID, agentType, turn)
	}
	if turn.permissions != nil && turn.permissions.StaffMessage != nil {
		return visibleInternbotWorkMCPTools(ctx, tenantID, agentType, turn)
	}
	if _, ok := dongNghiepMCPScope(ctx, tenantID, agentType, turn.permissions); !ok {
		return nil
	}
	return turn.filter(withProposedDue(dongNghiepMCPTools(), engine.AutoDeadlineOn(ctx, tenantID, turn.permissions.ChannelID)))
}

func handleDongNghiepMCPTool(ctx context.Context, tenantID, agentType string,
	permission *engine.GroupPermissionContext, name string, raw map[string]json.RawMessage) gin.H {
	if permission != nil && permission.GroupWorkID != "" {
		return handleGroupWorkMCPTool(ctx, tenantID, agentType, permission, name, raw)
	}
	if permission != nil && permission.StaffMessage != nil {
		return handleInternbotWorkMCPTool(ctx, tenantID, agentType, permission, name, raw)
	}
	caller, ok := dongNghiepMCPScope(ctx, tenantID, agentType, permission)
	if !ok || !permission.ToolAllowed(name) || (permission.DryRun && agents.ToolWrites(name)) {
		return staffToolRefusal(ctx, tenantID, agentType, permission)
	}
	return dongNghiepMCPResult(runDongNghiepMCPTool(ctx, caller, name, raw))
}

// dongNghiepMCPResult is a tool's answer, or its refusal as a stable code.
func dongNghiepMCPResult(result any, err error) gin.H {
	if err != nil {
		code := "internal_work_unavailable"
		answer := gin.H{}
		var refusal dongNghiepToolError
		switch {
		case errors.As(err, &refusal):
			code = refusal.code
			maps.Copy(answer, refusal.details)
		case errors.Is(err, gorm.ErrRecordNotFound):
			code = "not_found"
		case errors.Is(err, casework.ErrManagedForbidden):
			code = "permission_denied"
		case errors.Is(err, casework.ErrWorkGroupClosed):
			code = "group_takes_no_updates"
		case errors.Is(err, casework.ErrManagedRecipient):
			code = "recipient_unverified_on_channel"
		case errors.Is(err, casework.ErrManagedConflict):
			code = "changed_by_someone_else_retry"
		case errors.Is(err, casework.ErrManagedInvalid):
			code = "invalid_request"
		}
		answer["error"] = code
		body, _ := json.Marshal(answer)
		return erpMCPResult(body, true)
	}
	body, _ := json.Marshal(result)
	return erpMCPResult(body, false)
}

func runDongNghiepMCPTool(ctx context.Context, caller dongNghiepCaller, name string, raw map[string]json.RawMessage) (any, error) {
	userID := caller.userID
	text := func(key string) (string, error) { return mcpString(raw, key, false) }
	switch name {
	case agents.ToolInternalWorkFind:
		query, err := text("query")
		if err != nil {
			return nil, err
		}
		scope, err := text("scope")
		if err != nil || (scope != "" && scope != "open" && scope != "all") {
			return nil, casework.ErrManagedInvalid
		}
		mine, err := text("mine")
		if err != nil || (mine != "" && mine != "assigned_by_me" && mine != "assigned_to_me") {
			return nil, casework.ErrManagedInvalid
		}
		limit, err := mcpInt(raw, "limit")
		if err != nil {
			return nil, err
		}
		if limit <= 0 || limit > 50 {
			limit = 20
		}
		assignee, err := text("assignee")
		if err != nil {
			return nil, err
		}
		source, err := text("source")
		if err != nil {
			return nil, err
		}
		filter := casework.ManagedWorkQuery{Text: workCode(query), AssigneeName: assignee, Source: source, ActiveOnly: scope != "all", Limit: limit}
		switch mine {
		case "assigned_by_me":
			filter.CreatedBy = userID
		case "assigned_to_me":
			filter.AssigneeID = userID
		}
		items, err := casework.SearchManagedWork(ctx, caller.workScope(), filter)
		if err != nil {
			return nil, err
		}
		found, err := caller.briefs(ctx, items, dongNghiepClock())
		if err == nil && len(items) == limit {
			found["maybe_more"] = true
		}
		return found, err
	case agents.ToolInternalWorkPlan:
		var input dongNghiepPlanInput
		var err error
		if input.Assignees, err = mcpOptionalStrings(raw, "assignees"); err != nil {
			return nil, err
		}
		if input.Files, err = mcpOptionalStrings(raw, "files"); err != nil {
			return nil, err
		}
		for key, target := range map[string]*string{"title": &input.Title, "detail": &input.Detail, "due_at": &input.DueAt,
			"due_level": &input.DueLevel, "due_reason": &input.DueReason,
			"remind_at": &input.RemindAt, "group": &input.Group, "reminder_channel": &input.ReminderChannel} {
			if *target, err = text(key); err != nil {
				return nil, err
			}
		}
		if input.EveryMinutes, err = mcpInt(raw, "remind_every_minutes"); err != nil {
			return nil, err
		}
		return planDongNghiepWork(ctx, caller, input)
	case agents.ToolInternalWorkCommit:
		planID, err := text("plan_id")
		if err != nil {
			return nil, err
		}
		return commitDongNghiepWork(ctx, caller, planID)
	case agents.ToolInternalWorkProgress:
		values := map[string]string{}
		for _, key := range []string{"ref", "status", "eta", "note"} {
			value, err := text(key)
			if err != nil {
				return nil, err
			}
			values[key] = value
		}
		return progressDongNghiepWork(ctx, caller, values["ref"], values["status"], values["eta"], values["note"])
	case agents.ToolInternalWorkReminder:
		ref, err := mcpString(raw, "ref", true)
		if err != nil {
			return nil, err
		}
		remindAt, err := text("remind_at")
		if err != nil {
			return nil, err
		}
		every, err := mcpInt(raw, "every_minutes")
		if err != nil {
			return nil, err
		}
		remindNow, err := mcpBool(raw, "now")
		if err != nil {
			return nil, err
		}
		stop, err := mcpBool(raw, "stop")
		if err != nil {
			return nil, err
		}
		reminderChannel, err := text("reminder_channel")
		if err != nil {
			return nil, err
		}
		dueAt, err := text("due_at")
		if err != nil {
			return nil, err
		}
		if dueAt != "" {
			if remindAt != "" || every != 0 || remindNow || stop || reminderChannel != "" {
				return nil, errDueAlone
			}
			return changeDongNghiepDue(ctx, caller, ref, dueAt)
		}
		return remindDongNghiepWork(ctx, caller, ref, remindAt, every, remindNow, stop, reminderChannel)
	}
	return nil, casework.ErrManagedInvalid
}

// dongNghiepWorkBrief is the model's view of one card: local times and
// plain labels, without evidence or internal identifiers it cannot use.
type dongNghiepWorkBrief struct {
	Ref         string `json:"ref"`
	Title       string `json:"title"`
	Detail      string `json:"detail,omitempty"`
	Assignee    string `json:"assignee"`
	AssignedBy  string `json:"assigned_by,omitempty"`
	Recorded    bool   `json:"recorded_from_chat,omitempty"`
	ReportedBy  string `json:"reported_by,omitempty"`
	Status      string `json:"status"`
	Due         string `json:"due,omitempty"`
	DueByAI     bool   `json:"due_suggested_by_ai,omitempty"`
	ETA         string `json:"eta,omitempty"`
	Overdue     bool   `json:"overdue,omitempty"`
	NextRemind  string `json:"next_reminder,omitempty"`
	Delivery    string `json:"delivery_problem,omitempty"`
	BatchID     string `json:"batch_id,omitempty"`
	LastUpdated string `json:"last_updated"`
}

func dongNghiepWorkBriefs(ctx context.Context, tenantID string, items []casework.ManagedWorkView, now time.Time) (gin.H, error) {
	problems, err := casework.LatestManagedDeliveryProblems(ctx, tenantID, managedWorkIDs(items))
	if err != nil {
		return nil, err
	}
	format := func(at *time.Time) string {
		if at == nil {
			return ""
		}
		return dongNghiepLocal(*at, tenantID).Format("15:04 02/01/2006")
	}
	briefs := make([]dongNghiepWorkBrief, 0, len(items))
	done := 0
	for _, item := range items {
		active := item.Status == "open" || item.Status == "in_progress"
		if item.Status == "resolved" {
			done++
		}
		brief := dongNghiepWorkBrief{
			Ref: item.DisplayRef(), Title: item.Title, Detail: dongNghiepShort(item.Detail, 300), Assignee: item.AssigneeName,
			AssignedBy: item.ReporterName, Status: dongNghiepStatusLabels[item.Status], Due: format(item.DueAt),
			DueByAI: dueSuggestedByAI(item), Overdue: active && item.DueAt != nil && item.DueAt.Before(now), BatchID: item.BatchID,
			LastUpdated: format(&item.UpdatedAt),
		}
		if item.Detail == item.Title {
			brief.Detail = ""
		}
		if item.Recorded() {
			// Nobody assigned it: the name is of whoever wrote in the chat.
			brief.Recorded, brief.ReportedBy, brief.AssignedBy = true, item.ReporterName, ""
		}
		if active {
			brief.ETA, brief.NextRemind, brief.Delivery = format(item.ETA), format(item.NextReminderAt), problems[item.ID]
		}
		briefs = append(briefs, brief)
	}
	return gin.H{"count": len(briefs), "done": done, "now": dongNghiepLocal(now, tenantID).Format("15:04 02/01/2006"), "items": briefs}, nil
}

func mcpString(raw map[string]json.RawMessage, key string, required bool) (string, error) {
	value := ""
	if data := raw[key]; len(data) > 0 && json.Unmarshal(data, &value) != nil {
		return "", casework.ErrManagedInvalid
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		return "", casework.ErrManagedInvalid
	}
	return value, nil
}

// mcpOptionalStrings reads a string list; a missing key is an empty list.
func mcpOptionalStrings(raw map[string]json.RawMessage, key string) ([]string, error) {
	data := raw[key]
	if len(data) == 0 || string(data) == "null" {
		return nil, nil
	}
	var values []string
	if json.Unmarshal(data, &values) != nil {
		// A single string is accepted as a one-item list.
		var one string
		if json.Unmarshal(data, &one) != nil {
			return nil, casework.ErrManagedInvalid
		}
		values = []string{one}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out, nil
}

func mcpInt(raw map[string]json.RawMessage, key string) (int, error) {
	data := raw[key]
	if len(data) == 0 || string(data) == "null" {
		return 0, nil
	}
	var value int
	if json.Unmarshal(data, &value) == nil {
		return value, nil
	}
	var text string
	if json.Unmarshal(data, &text) == nil {
		if parsed, err := strconv.Atoi(strings.TrimSpace(text)); err == nil || strings.TrimSpace(text) == "" {
			return parsed, nil
		}
	}
	return 0, casework.ErrManagedInvalid
}

func mcpBool(raw map[string]json.RawMessage, key string) (bool, error) {
	data := raw[key]
	if len(data) == 0 || string(data) == "null" {
		return false, nil
	}
	var value bool
	if json.Unmarshal(data, &value) != nil {
		return false, casework.ErrManagedInvalid
	}
	return value, nil
}
