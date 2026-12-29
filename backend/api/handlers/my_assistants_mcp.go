package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// "Trợ lý của tôi" by chat: a staff member makes personal assistants, gives
// them work, answers what they ask and reads what they did from their own
// chat with the bot. The tools come with a turn signed for it
// (agents.OwnAssistants) and do what the page does, with its checks and its
// limits. Deleting an assistant and approving what it wants done (an email, an
// order, a message to a customer) are final, so they stay on the page.

func assistantMCPTools() []erpMCPTool {
	stringList := func(description string) map[string]any {
		return gin.H{"type": "array", "items": gin.H{"type": "string"}, "description": description}
	}
	text := func(description string) map[string]any {
		return gin.H{"type": "string", "description": description}
	}
	return []erpMCPTool{
		{
			Name: agents.ToolMyAssistants,
			Description: "Xem đội trợ lý AI riêng của người đang chat và việc của đội. Không truyền gì: danh sách trợ lý, việc đang làm và vừa xong, các lịch đã đặt. " +
				"assistant: chi tiết một trợ lý, gồm lời hướng dẫn đang dùng; previous là bản trước lần sửa cuối. task_id: tiến độ, câu đang hỏi và kết quả của một việc. " +
				"options=true: thêm các công cụ, nhà cung cấp AI và hạn mức để tạo hoặc sửa trợ lý.",
			InputSchema: gin.H{
				"type": "object",
				"properties": gin.H{
					"assistant": text("Tên trợ lý."),
					"task_id":   text("Mã việc."),
					"options":   gin.H{"type": "boolean"},
				},
				"additionalProperties": false,
			},
		},
		{
			Name: agents.ToolSaveMyAssistant,
			Description: "Tạo trợ lý riêng mới cho người đang chat, hoặc sửa một trợ lý họ đã có (truyền assistant). " +
				"Khi sửa chỉ truyền phần cần đổi, phần còn lại giữ nguyên; previous trong kết quả là bản trước khi sửa. Trợ lý nhận việc ngay sau khi lưu.",
			InputSchema: gin.H{
				"type": "object",
				"properties": gin.H{
					"assistant":    text("Tên trợ lý cần sửa. Không truyền khi tạo mới."),
					"name":         text("Tên trợ lý, không trùng tên trợ lý khác của họ. Bắt buộc khi tạo."),
					"description":  text("Một câu: trợ lý làm việc gì."),
					"instructions": text("Lời hướng dẫn đầy đủ cho trợ lý: vai trò, các bước làm, cách trình bày kết quả, khi nào hỏi lại. Bắt buộc khi tạo."),
					"tools":        stringList("Toàn bộ công cụ trợ lý được dùng, theo name trong options.tools."),
					"provider":     text("Nhà cung cấp AI trong options.providers. Không truyền khi tạo thì dùng nhà cung cấp đầu tiên."),
					"model":        text("Mã model AI. Không truyền khi tạo hoặc khi đổi nhà cung cấp thì dùng model mặc định của nhà cung cấp đó."),
					"budget_usd":   gin.H{"type": "number", "description": "Trần chi phí AI cho mỗi việc, USD. 0 là theo mặc định của công ty."},
					"teammates":    stringList("Tên các trợ lý khác của họ mà trợ lý này được giao việc cho (toàn bộ danh sách)."),
					"is_active":    gin.H{"type": "boolean", "description": "false: tắt, không nhận việc mới."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name: agents.ToolMyAssistantWork,
			Description: "Giao việc cho trợ lý riêng của người đang chat, hoặc trả lời và dừng việc đã giao. Việc chạy nền, kết quả xem bằng my_assistants. " +
				"give: giao việc mới (assistant, goal); mỗi tin nhắn giao cho một trợ lý tối đa một việc. answer: trả lời câu trợ lý hỏi (task_id, text). " +
				"raise_budget: nâng ngân sách việc đang chờ (task_id, budget_usd). reject: không cho làm việc đang chờ duyệt, như gửi email, ghi đơn, nhắn khách (task_id, text là lý do). stop: dừng việc (task_id).",
			InputSchema: gin.H{
				"type": "object",
				"properties": gin.H{
					"action":    gin.H{"type": "string", "enum": []string{"give", "answer", "raise_budget", "reject", "stop"}},
					"assistant": text("give: tên trợ lý nhận việc."),
					"title":     text("give: tên việc ngắn."),
					"goal":      text("give: việc cần làm, đủ dữ kiện để làm mà không đọc đoạn chat này."),
					"expected":  text("give: kết quả cần trả về (nội dung, dạng bảng hay file)."),
					"files": gin.H{"type": "array", "items": gin.H{"type": "string"}, "maxItems": agenttask.MaxGivenFiles,
						"description": "give: file_id trong <file_vua_gui> của các file người đang chat gửi mà việc này cần. Trợ lý chỉ thấy file được truyền ở đây."},
					"task_id":    text("Mã việc cần trả lời hoặc dừng."),
					"text":       text("Câu trả lời của người dùng cho trợ lý."),
					"budget_usd": gin.H{"type": "number", "description": "raise_budget: ngân sách mới của cả việc. give: trần chi phí riêng cho việc này, để trống thì theo trợ lý."},
				},
				"required": []string{"action"}, "additionalProperties": false,
			},
		},
		{
			Name: agents.ToolSaveMyAssistantSchedule,
			Description: "Đặt lịch để trợ lý riêng của người đang chat tự làm một việc vào giờ định sẵn (một lần, hằng ngày, hằng tuần, hằng tháng), hoặc sửa, bật, tắt một lịch họ đã có (truyền schedule_id trong my_assistants). " +
				"Khi sửa chỉ truyền phần cần đổi. Tới giờ thì lịch giao việc cho trợ lý và bot báo kết quả vào đoạn chat này. Nhiều việc cho một trợ lý vào cùng giờ thì gộp vào một lịch. Không dùng để nhắc người dùng hay nhắc nhân viên làm gì; việc cần làm ngay thì dùng my_assistant_work.",
			InputSchema: gin.H{
				"type": "object",
				"properties": gin.H{
					"schedule_id": text("Mã lịch cần sửa. Không truyền khi đặt lịch mới."),
					"assistant":   text("Tên trợ lý làm việc này. Bắt buộc khi đặt mới."),
					"title":       text("Tên việc ngắn."),
					"goal":        text("Việc cần làm mỗi lần, đủ dữ kiện để làm mà không đọc đoạn chat này. Bắt buộc khi đặt mới."),
					"expected":    text("Kết quả cần trả về (nội dung, dạng bảng hay file)."),
					"repeat": gin.H{"type": "string", "enum": []string{agenttask.RepeatOnce, agenttask.RepeatDaily, agenttask.RepeatWeekly, agenttask.RepeatMonthly},
						"description": "Một lần, hằng ngày, hằng tuần hay hằng tháng. Bắt buộc khi đặt mới."},
					"date":        text("once: ngày chạy, YYYY-MM-DD. Chưa chắc hôm nay là ngày nào hay mấy giờ thì xem now trong my_assistants."),
					"weekdays":    gin.H{"type": "array", "items": gin.H{"type": "integer", "minimum": 0, "maximum": 6}, "description": "weekly: các thứ, 1 = thứ Hai, 2 = thứ Ba, ... 6 = thứ Bảy, 0 = Chủ nhật."},
					"month_day":   gin.H{"type": "integer", "minimum": 0, "maximum": 28, "description": "monthly: ngày 1 đến 28, hoặc 0 là ngày cuối tháng."},
					"time":        text("Giờ chạy HH:MM, theo giờ của công ty. Bắt buộc khi đặt mới."),
					"budget_usd":  gin.H{"type": "number", "description": "Trần chi phí AI cho mỗi lần chạy, USD. 0 là theo trợ lý."},
					"on":          gin.H{"type": "boolean", "description": "false: tắt lịch, true: bật lại."},
					"report_here": gin.H{"type": "boolean", "description": "true: bot báo kết quả vào đoạn chat này (mặc định khi đặt mới). false: không báo ở đây, họ xem trên trang."},
				},
				"additionalProperties": false,
			},
		},
	}
}

// visibleAssistantMCPTools are the assistant tools a turn lists: only a turn
// signed to run the sender's assistants has them.
func visibleAssistantMCPTools(agentType string, turn mcpTurn) []erpMCPTool {
	if turn.invalid || !mayRunAssistants(agentType, turn.permissions) {
		return nil
	}
	return slices.DeleteFunc(assistantMCPTools(), func(tool erpMCPTool) bool { return !turn.permissions.ToolAllowed(tool.Name) })
}

// mayRunAssistants holds for an Internbot turn too: Simulate concerns the
// orders and complaints of customers, and the assistants are the sender's own.
func mayRunAssistants(agentType string, p *engine.GroupPermissionContext) bool {
	return p != nil && p.Assistants != nil && inOwnStaffChat(agentType, p)
}

// inOwnStaffChat: the turn answers a staff member in their own chat with the
// bot, not a group, a test or a task.
func inOwnStaffChat(agentType string, p *engine.GroupPermissionContext) bool {
	return agentType == agents.TierPrivate && p.AgentType == agents.TierPrivate &&
		!p.DryRun && !p.GroupChat && p.ZaloGroupID == "" && p.AgentTaskID == ""
}

// chatPerson is the member behind a turn signed to run their assistants, as
// things are now: the Zalo account is still theirs, they confirmed it, they
// have the right, and the company's agents work. The string is the ID of the
// confirmed chat.
func chatPerson(ctx context.Context, p *engine.GroupPermissionContext) (workspacePerson, string, error) {
	person := workspacePerson{tenantID: p.TenantID, userID: p.Assistants.UserID, from: "zalo"}
	chat := agents.PersonalChat{TenantID: p.TenantID, ChannelID: p.ChannelID, SenderID: p.ZaloUserID, UserID: person.userID}
	if userID, err := assistantChatUser(ctx, chat.TenantID, chat.ChannelID, chat.SenderID); err != nil {
		return person, "", err
	} else if userID != person.userID {
		return person, "", errPermissionDenied
	}
	if err := agentswitch.Require(db.DB.WithContext(ctx), p.TenantID); err != nil {
		return person, "", err
	}
	var err error
	if person.agentTaskGrant, err = agentTaskPerson(ctx, p.TenantID, person.userID); err != nil {
		return person, "", err
	}
	if !person.may(models.PermPersonalAssistants, "w") {
		return person, "", errPermissionDenied
	}
	chatID, err := chat.Confirmed(ctx)
	if err == nil && chatID == "" {
		if chatID, err = chat.AskToConfirm(ctx); err == nil {
			err = confirmZalo(p.TenantID, chatID)
		}
	}
	if err != nil {
		return person, "", err
	}
	person.email, err = userEmail(ctx, person.userID)
	return person, chatID, err
}

func handleAssistantTool(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext, name string, args map[string]json.RawMessage) gin.H {
	answer := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if !mayRunAssistants(agentType, p) || p.TenantID != tenantID || !p.ToolAllowed(name) || db.DB == nil {
		return answer(gin.H{"error": "forbidden_token"}, true)
	}
	person, chatID, err := chatPerson(ctx, p)
	var body any
	if err == nil {
		chat := assistantChat{person: person, turnID: p.Assistants.TurnID, id: chatID,
			chat: agents.PersonalChat{TenantID: tenantID, ChannelID: p.ChannelID, SenderID: p.ZaloUserID, UserID: person.userID}}
		switch name {
		case agents.ToolMyAssistants:
			body, err = chat.show(ctx, args)
		case agents.ToolSaveMyAssistant:
			body, err = chat.save(ctx, args)
		case agents.ToolMyAssistantWork:
			body, err = chat.work(ctx, args)
		case agents.ToolSaveMyAssistantSchedule:
			body, err = chat.schedule(ctx, args)
		default:
			err = errAssistantArguments
		}
	}
	if err != nil {
		return answer(assistantToolError(tenantID, err), true)
	}
	return answer(body, false)
}

// assistantRefusal is a refusal the agent explains to the person.
type assistantRefusal struct{ code, message string }

func (e assistantRefusal) Error() string { return e.message }

// confirmZalo sends the person to confirm their chat on the app.
func confirmZalo(tenantID, chatID string) error {
	link := agenttask.MyAssistantsLink(tenantID, "zalo", chatID)
	if link == "" {
		return assistantRefusal{"confirm_zalo", "Cần xác nhận Zalo này trên ứng dụng trước khi dùng trợ lý riêng, nhưng công ty chưa đặt địa chỉ ứng dụng trong Cài đặt. Nhờ quản trị viên đặt rồi nhắn lại."}
	}
	return assistantRefusal{"confirm_zalo", "Chưa làm được: người đang chat cần xác nhận một lần rằng Zalo này là của họ. " +
		"Gửi họ nguyên văn liên kết này để mở, đăng nhập bằng tài khoản của chính họ và bấm xác nhận, xong nhắn lại yêu cầu: " + link}
}

func assistantToolError(tenantID string, err error) gin.H {
	var refusal assistantRefusal
	var invalid *agents.ValidationError
	var tooMany errTooManyAssistants
	if file := givenFileRefusal(err); file != nil {
		err = *file
	}
	switch {
	case errors.As(err, &refusal):
		return gin.H{"error": refusal.code, "message": refusal.message}
	case errors.As(err, &invalid):
		return gin.H{"error": "invalid_assistant", "field": invalid.Field, "message": invalid.Message}
	case errors.As(err, &tooMany):
		return gin.H{"error": "too_many_assistants", "message": err.Error() + ": xóa bớt trên trang Trợ lý của tôi hoặc sửa một trợ lý đang có"}
	case errors.Is(err, errPermissionDenied):
		return gin.H{"error": "permission_denied", "message": err.Error()}
	case errors.Is(err, errAgentTaskRestricted):
		return gin.H{"error": "data_restricted", "message": err.Error()}
	case errors.Is(err, agentswitch.ErrOff):
		return gin.H{"error": "ai_agents_off", "message": "Công ty đang tắt Agents AI nên trợ lý chưa làm việc được."}
	case errors.Is(err, agenttask.ErrAgentRefused):
		return gin.H{"error": "assistant_off", "message": "Trợ lý này đang tắt. Bật lại bằng save_my_assistant với is_active=true nếu người dùng muốn."}
	case errors.Is(err, agents.ErrNotFound), errors.Is(err, agenttask.ErrNotFound):
		return gin.H{"error": "not_found", "message": "Không tìm thấy trợ lý hoặc việc này của người đang chat."}
	case errors.Is(err, agenttask.ErrTooManyOpen):
		return gin.H{"error": "too_many_open_tasks", "message": err.Error()}
	case errors.Is(err, agenttask.ErrTooManySchedules):
		return gin.H{"error": "too_many_schedules", "message": err.Error()}
	case errors.Is(err, agenttask.ErrScheduleChanged):
		return gin.H{"error": "schedule_changed", "message": err.Error()}
	case errors.Is(err, errSchedulesOff):
		return gin.H{"error": "schedules_off", "message": err.Error()}
	case errors.Is(err, errAlreadyAnswered):
		return gin.H{"error": "already_answered", "message": "Tin nhắn này đã trả lời việc đó rồi. Việc đang hỏi câu mới thì đưa câu đó cho người dùng và chờ họ nhắn."}
	case errors.Is(err, agenttask.ErrEnded), errors.Is(err, agenttask.ErrNotWaiting), errors.Is(err, agenttask.ErrNotRunning):
		return gin.H{"error": "task_changed", "message": err.Error() + ": xem lại bằng my_assistants"}
	case errors.Is(err, agenttask.ErrInvalid):
		return gin.H{"error": "invalid_request", "message": err.Error()}
	}
	log.Printf("[my-assistants] chat tool, tenant %s: %v", tenantID, err)
	return gin.H{"error": "assistants_unavailable", "message": "Chưa dùng được trợ lý riêng lúc này. Vui lòng thử lại sau."}
}

var errAssistantArguments = assistantRefusal{"invalid_arguments", "Tham số không hợp lệ."}

// assistantChat is one chat turn of a person who runs their assistants.
type assistantChat struct {
	person workspacePerson
	// turnID names the message being answered.
	turnID string
	// id names the chat, which the person confirmed (models.AssistantChat).
	id   string
	chat agents.PersonalChat
}

// hearsBack reports whether the bot can write to the person here first, to
// tell them what their assistants ask and did, and the company lets it.
func (a assistantChat) hearsBack(ctx context.Context) (bool, error) {
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, a.person.tenantID)
	if err != nil || limits.PersonalNoticesOff {
		return false, err
	}
	chat, ok, err := agents.ConfirmedChat(ctx, a.person.tenantID, a.id)
	if err != nil || !ok {
		return false, err
	}
	_, ok, err = agenttask.WriteTo(ctx, chat)
	return ok, err
}

// page links the person to their assistants on the app, or to one task.
func (a assistantChat) page(taskID string) string {
	return agenttask.MyAssistantsLink(a.person.tenantID, "task", taskID)
}

// team is the person's assistants, found by name.
type assistantTeam []personalAssistant

func (t assistantTeam) find(name string) (personalAssistant, error) {
	name = strings.TrimSpace(name)
	for _, mate := range t {
		if mate.ID == name || sameAssistantName(mate.Name, name) {
			return mate, nil
		}
	}
	return personalAssistant{}, assistantRefusal{"assistant_not_found", "Người đang chat không có trợ lý tên \"" + name + "\". Đang có: " + t.names() + "."}
}

func (t assistantTeam) names() string {
	if len(t) == 0 {
		return "chưa có trợ lý nào"
	}
	names := make([]string, len(t))
	for i, mate := range t {
		names[i] = mate.Name
	}
	return strings.Join(names, ", ")
}

func (t assistantTeam) name(id string) string {
	for _, mate := range t {
		if mate.ID == id {
			return mate.Name
		}
	}
	return ""
}

// brief is an assistant as the agent reads it; full adds its instructions.
func (t assistantTeam) brief(p personalAssistant, full bool) gin.H {
	mates := make([]string, len(p.Delegates))
	for i, id := range p.Delegates {
		mates[i] = t.name(id)
	}
	out := gin.H{"name": p.Name, "description": p.Description, "tools": p.Tools, "provider": p.Provider, "model": p.Model,
		"budget_usd": p.BudgetUSD, "teammates": mates, "is_active": p.IsActive}
	if full {
		out["instructions"] = p.SystemPrompt
	}
	return out
}

const (
	assistantChatTasks       = 10
	assistantChatResultRunes = 6000
)

func (a assistantChat) show(ctx context.Context, args map[string]json.RawMessage) (gin.H, error) {
	var in struct {
		Assistant string `json:"assistant"`
		TaskID    string `json:"task_id"`
		Options   bool   `json:"options"`
	}
	if !decodeToolArgs(args, &in) {
		return nil, errAssistantArguments
	}
	list, err := assistantsOf(ctx, a.person)
	if err != nil {
		return nil, err
	}
	team := assistantTeam(list)
	out := gin.H{}
	switch {
	case strings.TrimSpace(in.TaskID) != "":
		if out, err = a.task(ctx, team, strings.TrimSpace(in.TaskID)); err != nil {
			return nil, err
		}
	case strings.TrimSpace(in.Assistant) != "":
		mate, err := team.find(in.Assistant)
		if err != nil {
			return nil, err
		}
		out["assistant"] = team.brief(mate, true)
		if versions, err := agents.ListRevisions(ctx, a.person.tenantID, mate.ID); err != nil {
			return nil, err
		} else if len(versions) > 1 {
			old := versions[1] // the first is the assistant as it is
			previous := personalAssistantOf(agents.Agent{Name: old.Name, Description: old.Description, SystemPrompt: old.SystemPrompt,
				Tools: old.Tools, Provider: old.Provider, Model: old.Model, Options: old.Options, IsActive: mate.IsActive})
			out["previous"] = team.brief(previous, true)
		}
	default:
		mates := make([]gin.H, len(team))
		for i, mate := range team {
			mates[i] = team.brief(mate, false)
		}
		tasks, err := a.tasks(ctx, team)
		if err != nil {
			return nil, err
		}
		out["assistants"], out["tasks"], out["page"] = mates, tasks, a.page("")
		schedules, err := schedulesOf(ctx, a.person)
		if err != nil {
			return nil, err
		}
		out["now"] = a.clock(time.Now())
		if len(schedules) > 0 {
			lines := make([]gin.H, len(schedules))
			for i, sch := range schedules {
				lines[i] = a.scheduleLine(team, sch)
			}
			out["schedules"] = lines
		}
	}
	if in.Options {
		cfg, err := config.Load()
		if err != nil {
			return nil, err
		}
		if out["options"], err = (personalAssistantsAPI{cfg: cfg}).choices(ctx, a.person); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// taskLine is a task in a list; its question comes along when it waits for
// the person, unless it is about data they may not see (hidden).
func (a assistantChat) taskLine(team assistantTeam, t models.AgentTask, hidden bool) gin.H {
	line := gin.H{"task_id": t.ID, "title": t.Title, "assistant": team.name(t.AgentID), "status": t.Status,
		"updated_at": dongNghiepToolTime(&t.UpdatedAt, a.person.tenantID)}
	if hidden {
		line["note"] = errAgentTaskRestricted.Error()
		if t.ID != t.RootID {
			// An assistant names a part, maybe after the data it read.
			delete(line, "title")
		}
		return line
	}
	if q, ok := agenttask.ReadQuestion(t.Question); ok && t.Status == agenttask.WaitingHuman {
		asks := gin.H{"kind": q.Kind, "text": q.Text}
		if len(q.Options) > 0 {
			asks["options"] = q.Options
		}
		if q.Kind == agenttask.AskBudget {
			asks["spent_usd"], asks["budget_usd"] = q.SpentUSD, q.BudgetUSD
		}
		line["waits_for_you"] = asks
	}
	return line
}

// tasks lists the work given last, then what waits for the person in it.
func (a assistantChat) tasks(ctx context.Context, team assistantTeam) ([]gin.H, error) {
	store, scope := AgentTaskStore(), agenttask.Scope{OwnerUserID: a.person.userID}
	waiting, err := store.Waiting(ctx, a.person.tenantID, scope)
	if err != nil {
		return nil, err
	}
	roots, err := store.ListRoots(ctx, a.person.tenantID, agenttask.Query{Scope: scope, Limit: assistantChatTasks})
	if err != nil {
		return nil, err
	}
	tasks := append(waiting, roots...)
	hidden, err := store.DataHidden(ctx, a.person.tenantID, tasks, a.person.may)
	if err != nil {
		return nil, err
	}
	out, listed := []gin.H{}, map[string]bool{}
	for _, t := range tasks {
		if !listed[t.ID] {
			listed[t.ID] = true
			out = append(out, a.taskLine(team, t, hidden[t.RootID]))
		}
	}
	return out, nil
}

// own reads a task of the person's own trees.
func (a assistantChat) own(ctx context.Context, id string) (models.AgentTask, error) {
	t, err := AgentTaskStore().Get(ctx, a.person.tenantID, strings.TrimSpace(id))
	if err == nil && t.OwnerUserID != a.person.userID {
		return t, agenttask.ErrNotFound
	}
	return t, err
}

func (a assistantChat) task(ctx context.Context, team assistantTeam, id string) (gin.H, error) {
	t, err := a.own(ctx, id)
	if err != nil {
		return nil, err
	}
	store := AgentTaskStore()
	if hidden, err := store.DataHidden(ctx, t.TenantID, []models.AgentTask{t}, a.person.may); err != nil {
		return nil, err
	} else if hidden[t.RootID] {
		return nil, errAgentTaskRestricted
	}
	tree, err := store.Tree(ctx, t.TenantID, t.RootID)
	if err != nil {
		return nil, err
	}
	files, err := store.Files(ctx, t.TenantID, t.RootID)
	if err != nil {
		return nil, err
	}
	out := a.taskLine(team, t, false)
	out["goal"], out["page"] = t.Goal, a.page(t.RootID)
	if t.Result != "" {
		out["result"] = truncateRunes(t.Result, assistantChatResultRunes)
		if utf8.RuneCountInString(t.Result) > assistantChatResultRunes {
			out["result_note"] = "Kết quả còn dài hơn đoạn này: nói rõ với người dùng và đưa page để họ xem đủ."
		}
	}
	if t.Error != "" {
		out["error_text"] = t.Error
	}
	parts := []gin.H{}
	for _, part := range tree {
		if part.ID == t.RootID {
			out["spent_usd"], out["budget_usd"] = part.SpentUSD, part.BudgetUSD
		}
		if part.ParentID == t.ID {
			parts = append(parts, a.taskLine(team, part, false))
		}
	}
	if len(parts) > 0 {
		out["parts"] = parts
	}
	names := []string{}
	for _, f := range files {
		if f.UploadedBy == "" { // what the assistants made
			names = append(names, f.Name)
		}
	}
	if len(names) > 0 {
		out["files"] = names
	}
	return gin.H{"task": out}, nil
}

// chooseModel fills in the provider and the model a draft leaves open with
// the company's default.
func (api personalAssistantsAPI) chooseModel(ctx context.Context, person workspacePerson, draft *personalAssistant) error {
	if draft.Provider != "" && strings.TrimSpace(draft.Model) != "" {
		return nil
	}
	choices, err := api.choices(ctx, person)
	if err != nil {
		return err
	}
	for _, choice := range choices.Providers {
		if draft.Provider == "" {
			draft.Provider = choice.Provider
		}
		if draft.Provider != choice.Provider || strings.TrimSpace(draft.Model) != "" {
			continue
		}
		if draft.Model = choice.DefaultModel; draft.Model == "" {
			return assistantRefusal{"needs_model", "Công ty chưa đặt model mặc định cho " + choice.Provider + ": hỏi người dùng muốn dùng model nào rồi truyền model."}
		}
	}
	return nil
}

func (a assistantChat) save(ctx context.Context, args map[string]json.RawMessage) (gin.H, error) {
	var in struct {
		Assistant    string    `json:"assistant"`
		Name         *string   `json:"name"`
		Description  *string   `json:"description"`
		Instructions *string   `json:"instructions"`
		Tools        *[]string `json:"tools"`
		Provider     *string   `json:"provider"`
		Model        *string   `json:"model"`
		BudgetUSD    *float64  `json:"budget_usd"`
		Teammates    *[]string `json:"teammates"`
		IsActive     *bool     `json:"is_active"`
	}
	if !decodeToolArgs(args, &in) {
		return nil, errAssistantArguments
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	api := personalAssistantsAPI{cfg: cfg}
	list, err := assistantsOf(ctx, a.person)
	if err != nil {
		return nil, err
	}
	team := assistantTeam(list)
	old := personalAssistant{IsActive: true}
	if strings.TrimSpace(in.Assistant) != "" {
		if old, err = team.find(in.Assistant); err != nil {
			return nil, err
		}
	}
	draft := old
	// A text left blank is one the model has nothing to say about.
	set := func(field *string, value *string) {
		if value != nil && strings.TrimSpace(*value) != "" {
			*field = *value
		}
	}
	set(&draft.Name, in.Name)
	set(&draft.Description, in.Description)
	set(&draft.SystemPrompt, in.Instructions)
	set(&draft.Provider, in.Provider)
	draft.Provider = strings.ToLower(strings.TrimSpace(draft.Provider))
	if draft.Provider != old.Provider {
		draft.Model = "" // another provider's
	}
	set(&draft.Model, in.Model)
	if in.Tools != nil {
		draft.Tools = *in.Tools
	}
	if in.BudgetUSD != nil {
		draft.BudgetUSD = *in.BudgetUSD
	}
	if in.IsActive != nil {
		draft.IsActive = *in.IsActive
	}
	if in.Teammates != nil {
		draft.Delegates = []string{}
		for _, name := range *in.Teammates {
			mate, err := team.find(name)
			if err != nil {
				return nil, err
			}
			draft.Delegates = append(draft.Delegates, mate.ID)
		}
	}
	if err := api.chooseModel(ctx, a.person, &draft); err != nil {
		return nil, err
	}
	saved, err := api.store(ctx, a.person, draft)
	if err != nil {
		return nil, err
	}
	out := gin.H{"saved": append(team, saved).brief(saved, false), "created": old.ID == "", "page": a.page("")}
	if old.ID != "" {
		out["previous"] = team.brief(old, true)
	}
	return out, nil
}

func (a assistantChat) work(ctx context.Context, args map[string]json.RawMessage) (gin.H, error) {
	var in struct {
		Action    string  `json:"action"`
		Assistant string  `json:"assistant"`
		Title     string  `json:"title"`
		Goal      string  `json:"goal"`
		Expected  string  `json:"expected"`
		TaskID    string  `json:"task_id"`
		Text      string  `json:"text"`
		BudgetUSD float64 `json:"budget_usd"`

		Files []string `json:"files"`
	}
	if !decodeToolArgs(args, &in) {
		return nil, errAssistantArguments
	}
	if in.Action == "give" {
		return a.give(ctx, in.Assistant, in.Files, agentTaskInput{Title: in.Title, Goal: in.Goal, Expected: in.Expected, BudgetUSD: in.BudgetUSD})
	}
	if len(in.Files) > 0 {
		return nil, assistantRefusal{"files_only_with_new_work", "Chưa làm gì: file chỉ kèm được lúc giao việc mới, không thêm được vào việc đang có. Hỏi người dùng muốn giao một việc mới kèm file (action=give), hay làm tiếp việc này không có file (gọi lại, bỏ files)."}
	}
	t, err := a.own(ctx, in.TaskID)
	if err != nil {
		return nil, err
	}
	q, _ := agenttask.ReadQuestion(t.Question)
	reply := agentTaskAnswerInput{Text: in.Text, message: a.turnID}
	switch in.Action {
	case "stop":
		if err := stopAgentTask(ctx, a.person, t.ID); err != nil {
			return nil, err
		}
		return gin.H{"task_id": t.ID, "status": agenttask.Cancelled}, nil
	case "answer":
		switch q.Kind {
		case agenttask.AskApproval:
			return nil, assistantRefusal{"approve_on_page", strings.TrimSpace("Bản nháp này cần người dùng xem nội dung và bấm duyệt trên trang Trợ lý của tôi. " + a.page(t.RootID))}
		case agenttask.AskBudget:
			return nil, assistantRefusal{"needs_budget", "Việc này xin thêm ngân sách: dùng action=raise_budget với budget_usd người dùng đồng ý."}
		}
	case "raise_budget":
		if q.Kind != agenttask.AskBudget {
			return nil, agenttask.ErrNotWaiting
		}
		reply.BudgetUSD = in.BudgetUSD
	case "reject":
		if q.Kind != agenttask.AskApproval || q.Action == nil {
			return nil, agenttask.ErrNotWaiting
		}
		reply.Decision, reply.ApprovalID = "reject", q.Action.ID
	default:
		return nil, errAssistantArguments
	}
	if err := answerAgentTask(ctx, a.person, t.ID, reply); err != nil {
		return nil, err
	}
	return gin.H{"task_id": t.ID, "status": agenttask.Queued, "note": "Trợ lý làm tiếp."}, nil
}

// assistantTaskNamespace makes the IDs of tasks given by chat.
var assistantTaskNamespace = uuid.MustParse("6b0c5d0e-6a55-4f0e-9d0a-3f3d1c1b7a52")

// give gives an assistant one task per message, however often the message is
// processed or the tool called for it. files are the IDs of what the person
// sent here that goes along.
func (a assistantChat) give(ctx context.Context, name string, files []string, in agentTaskInput) (gin.H, error) {
	list, err := assistantsOf(ctx, a.person)
	if err != nil {
		return nil, err
	}
	team := assistantTeam(list)
	mate, err := team.find(name)
	if err != nil {
		return nil, err
	}
	in.AgentID = mate.ID
	in.once = uuid.NewSHA1(assistantTaskNamespace, []byte(strings.Join([]string{a.person.tenantID, a.person.userID, a.turnID, mate.ID}, "\x00"))).String()
	given := func(t models.AgentTask) gin.H {
		note := "Tin nhắn này đã giao cho trợ lý việc trên. Còn ý khác thì nhờ người dùng nhắn thêm một tin."
		if len(files) > 0 {
			note += " Việc giữ đúng những file đã kèm lúc giao, lần gọi này không thêm file."
		}
		return gin.H{"task": a.taskLine(team, t, true), "already_given": true, "goal": t.Goal, "note": note}
	}
	if len(files) > 0 {
		// Zalo may no longer have the files of work that was given before.
		if t, err := AgentTaskStore().Get(ctx, a.person.tenantID, in.once); err == nil {
			return given(t), nil
		} else if !errors.Is(err, agenttask.ErrNotFound) {
			return nil, err
		}
		if !mate.IsActive {
			return nil, agenttask.ErrAgentRefused
		}
		in.filesBy = sentFilesBy(ctx)
		if in.files, err = a.sentFiles(ctx, files, in.filesBy); err != nil {
			return nil, err
		}
	}
	hears, err := a.hearsBack(ctx)
	if err == nil && hears {
		err = AgentTaskStore().ReportTo(ctx, a.person.tenantID, in.once, a.id)
	}
	if err != nil {
		return nil, err
	}
	t, err := giveAgentTask(ctx, a.person, in)
	if errors.Is(err, agenttask.ErrGiven) {
		return given(t), nil
	}
	if len(files) > 0 && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, errSentFilesSlow
	}
	if err != nil {
		return nil, err
	}
	notice := "Bot sẽ tự nhắn vào đoạn chat này khi trợ lý cần hỏi hoặc làm xong."
	if !hears {
		notice = "Ở đoạn chat này bot không tự nhắn trước: người dùng hỏi lại khi muốn biết trợ lý hỏi gì hoặc đã xong chưa."
	}
	out := gin.H{"task": a.taskLine(team, t, false), "page": a.page(t.ID), "notice": notice}
	if len(in.files) > 0 {
		names := make([]string, len(in.files))
		for i, f := range in.files {
			names[i] = f.Name
		}
		out["files"] = names
	}
	return out, nil
}
