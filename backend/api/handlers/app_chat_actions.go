package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// A tool of the in-app chat that writes never runs in the turn. prepare puts
// what it would do on a card; the member confirms the card; run does exactly
// that, once, after checking again what they may do now.

// appChatDraft is a prepared action.
type appChatDraft struct {
	// Arguments are what runs on confirmation.
	Arguments json.RawMessage
	Card      appChatCard
	RefID     string
	ExpiresAt time.Time // zero: appchat.ActionTTL
}

// appChatCard is what the member reads before confirming. The app names the
// tool and the fields in the member's language; every value comes from the
// server's data or is the exact text that will be written.
type appChatCard struct {
	// Action is the button of a page (appPageAction) that the card presses.
	Action string `json:"action,omitempty"`
	// Title names it in place of Action where that says too little: apc_a_<title>.
	Title string `json:"title,omitempty"`
	// Subject names the thing in a few words, for the history the model reads.
	Subject string         `json:"subject,omitempty"`
	Fields  []appChatField `json:"fields,omitempty"`
	// Body is a longer text shown as it is (the lines of an order).
	Body string `json:"body,omitempty"`
}

type appChatField struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	// Coded: the value is a code the app has words for.
	Coded bool `json:"coded,omitempty"`
}

// add adds a field unless it says nothing.
func (c *appChatCard) add(key, value string) {
	if value = strings.TrimSpace(value); value != "" {
		c.Fields = append(c.Fields, appChatField{Key: key, Value: value})
	}
}

// code adds a value the app has words for.
func (c *appChatCard) code(key, value string) {
	if value != "" {
		c.Fields = append(c.Fields, appChatField{Key: key, Value: value, Coded: true})
	}
}

// appChatOutcome is what became of a confirmed action.
type appChatOutcome struct {
	Status string // appchat.Succeeded, Refused or Unknown
	Text   string // for the member
	// Again: nothing was done, and confirming again may work.
	Again bool
}

func appChatDone(text string) appChatOutcome {
	return appChatOutcome{Status: appchat.Succeeded, Text: text}
}

func appChatRefused(text string) appChatOutcome {
	return appChatOutcome{Status: appchat.Refused, Text: text}
}

const appChatTryAgain = "Chưa thực hiện được lúc này, dữ liệu chưa thay đổi. Vui lòng bấm xác nhận lại sau ít phút."

func appChatAgain() appChatOutcome { return appChatOutcome{Text: appChatTryAgain, Again: true} }

// prepareAppChatAction checks what name would do with args for the member.
// answer, when not nil, is for the agent instead of a card (something to
// choose or fix first). chatID is the chat it is for.
func prepareAppChatAction(ctx context.Context, person workspacePerson, scope *engine.GroupPermissionContext, pages *appPages, chatID, name string,
	args map[string]json.RawMessage) (draft appChatDraft, answer gin.H, err error) {
	switch name {
	case "draft_order_create", "draft_order_update", "draft_order_cancel":
		draft, err = prepareAppChatOrder(ctx, person, scope, name, args)
		return draft, nil, err
	case agents.ToolInternalWorkPlan:
		return prepareAppChatWork(ctx, person, args)
	case agents.ToolInternalWorkProgress:
		draft, err = prepareAppChatProgress(ctx, person, args)
		return draft, nil, err
	case agents.ToolInternalWorkReminder:
		return prepareAppChatReminder(ctx, person, args)
	case agents.ToolRemember:
		return prepareAppChatMemory(ctx, person, scope, args)
	case agents.ToolForgetMemory:
		draft, err = prepareAppChatForget(ctx, person, args)
		return draft, nil, err
	case agents.ToolSaveMyAssistant:
		draft, err = prepareAppChatAssistant(ctx, person, args)
		return draft, nil, err
	case agents.ToolMyAssistantWork:
		draft, err = prepareAppChatAssistantWork(ctx, person, chatID, args)
		return draft, nil, err
	case agents.ToolGiveAgentWork:
		draft, err = prepareAppChatAgentWork(ctx, person, chatID, args)
		return draft, nil, err
	case agents.ToolAppDo:
		draft, err = pages.prepareAppPageAction(ctx, person, chatID, args)
		return draft, nil, err
	case agents.ToolAssignShipment:
		return prepareAppChatShipment(ctx, person, scope, args)
	case agents.ToolSecondBrainDraft:
		draft, err = prepareAppChatNote(ctx, person, args)
		return draft, nil, err
	}
	return draft, nil, appChatRefusal{"tool_not_allowed", "Công cụ này chưa dùng được trong chat của ứng dụng."}
}

// runAppChatAction does what the member confirmed. The caller holds the claim
// on the action, so it runs once.
func runAppChatAction(ctx context.Context, cfg *config.Config, erp native.ToolServer, pages *appPages, person workspacePerson, action models.AppChatAction) appChatOutcome {
	if work, ok := appChatGives(action); ok {
		return runAppChatGive(ctx, person, action, work)
	}
	switch action.Tool {
	case "draft_order_create", "draft_order_update", "draft_order_cancel":
		return runAppChatOrder(ctx, cfg, person, action)
	case agents.ToolInternalWorkPlan:
		return runAppChatWork(ctx, person, action)
	case agents.ToolInternalWorkProgress:
		return runAppChatProgress(ctx, person, action)
	case agents.ToolInternalWorkReminder:
		return runAppChatReminder(ctx, person, action)
	case agents.ToolRemember, agents.ToolForgetMemory:
		return runAppChatMemory(ctx, cfg, erp, person, action)
	case agents.ToolAssignShipment:
		return runAppChatShipment(ctx, cfg, person, action)
	case agents.ToolAppDo:
		return pages.runAppPageAction(ctx, person, action)
	case agents.ToolSaveMyAssistant, agents.ToolMyAssistantWork:
		return runAppChatAssistant(ctx, person, action)
	case agents.ToolSecondBrainDraft:
		return runAppChatNote(ctx, person, action)
	}
	return appChatRefused("Thao tác này không còn được hỗ trợ.")
}

// runAppChatMemory runs the memory tool on the ERP MCP server, with a grant
// for this tool and this action alone.
func runAppChatMemory(ctx context.Context, cfg *config.Config, erp native.ToolServer, person workspacePerson, action models.AppChatAction) appChatOutcome {
	scope, err := appChatScope(ctx, person.tenantID, person.userID, action.MessageID, []string{action.Tool})
	if err != nil {
		log.Printf("[app-chat] action %s: %v", action.ID, err)
		return appChatAgain()
	}
	scope.AppChatActionID = action.ID
	token, err := engine.SignPermissionToken(scope, cfg.EncryptionKey)
	if err != nil {
		log.Printf("[app-chat] action %s: %v", action.ID, err)
		return appChatAgain()
	}
	// The card and the activity log keep it; the turn has no agent session.
	result, err := erp.CallTool(agentsession.WithoutRecording(ctx), person.tenantID, native.Auth{AgentToken: appChatERPCredential(token), PermissionToken: token},
		action.Tool, action.Arguments)
	if err != nil {
		log.Printf("[app-chat] action %s (%s): %v", action.ID, action.Tool, err)
		return appChatAgain() // these tools do the same thing twice only once
	}
	var body struct {
		Error        string   `json:"error"`
		Message      string   `json:"message"`
		AlreadyKnown bool     `json:"already_known"`
		Related      []string `json:"related"`
	}
	// The answer comes first; guides for the agent may follow it.
	if err := json.NewDecoder(strings.NewReader(result.Text)).Decode(&body); err != nil {
		log.Printf("[app-chat] action %s (%s): unreadable result: %v", action.ID, action.Tool, err)
	}
	switch {
	case result.IsError && slices.Contains([]string{"memory_unavailable", "tool_unavailable", "too_many_requests"}, body.Error):
		return appChatAgain()
	case result.IsError:
		return appChatRefused(cmp.Or(body.Message, "Hệ thống từ chối thao tác này. Dữ liệu chưa thay đổi."))
	case action.Tool == agents.ToolForgetMemory:
		return appChatDone("Đã bỏ ghi nhớ.")
	}
	text := "Đã lưu ghi nhớ."
	if body.AlreadyKnown {
		text = "Ghi nhớ này đã có sẵn."
	}
	if len(body.Related) > 0 {
		text += " Các ghi nhớ liên quan đang có, nên xem lại nếu mâu thuẫn:\n- " + strings.Join(body.Related, "\n- ")
	}
	return appChatDone(text)
}

// maxMemoryRunes is the longest memory package agentmemory keeps.
const maxMemoryRunes = agentmemory.MaxContentRunes

func prepareAppChatMemory(ctx context.Context, person workspacePerson, scope *engine.GroupPermissionContext, args map[string]json.RawMessage) (appChatDraft, gin.H, error) {
	var in struct {
		Content    string `json:"content"`
		SourceText string `json:"source_text,omitempty"`
		// Stored whole: what is on the card, not what it was inherited from.
		CustomerCodes []string `json:"customer_codes"`
		Topics        []string `json:"topics"`
		Scope         string   `json:"scope,omitempty"`
		GuardsActions *bool    `json:"guards_actions,omitempty"`
		Replaces      []string `json:"replaces,omitempty"`
		CustomerHints []string `json:"customer_hints,omitempty"`
	}
	if !decodeToolArgs(args, &in) {
		return appChatDraft{}, nil, appChatRefusal{"invalid_arguments", "Tham số không hợp lệ."}
	}
	in.Content = strings.TrimSpace(in.Content)
	if in.Content == "" || utf8.RuneCountInString(in.Content) > maxMemoryRunes {
		return appChatDraft{}, memoryError(agentmemory.ErrInvalid), nil
	}
	viewer, err := agentmemory.ViewerForUser(ctx, person.tenantID, person.userID)
	if err != nil {
		return appChatDraft{}, nil, err
	}
	if len(agentmemory.NormalizeCodes(in.CustomerCodes)) == 0 && len(in.CustomerHints) > 0 {
		candidates, err := findMemoryCustomers(ctx, scope, viewer, in.CustomerHints)
		if err != nil {
			return appChatDraft{}, nil, err
		}
		if len(candidates) > 0 {
			return appChatDraft{}, gin.H{"status": "choose_customer", "customer_candidates": candidates,
				"next": "Gọi lại remember với customer_codes là mã đúng; không khách nào đúng thì gọi lại và bỏ customer_hints."}, nil
		}
		in.CustomerCodes = []string{}
	}
	in.CustomerHints = nil
	note, replaced, err := agentmemory.WithReplaced(ctx, viewer, agentmemory.Note{
		Content: in.Content, CustomerCodes: in.CustomerCodes, Topics: in.Topics, Scope: in.Scope, Replaces: in.Replaces,
		GuardsActions: in.GuardsActions != nil && *in.GuardsActions, GuardsUnsaid: in.GuardsActions == nil,
	})
	if errors.Is(err, agentmemory.ErrNotFound) || errors.Is(err, agentmemory.ErrForbidden) {
		return appChatDraft{}, memoryError(err), nil
	}
	if err != nil {
		return appChatDraft{}, nil, err
	}
	if note.Scope == models.AgentMemoryCompany && !viewer.Manager {
		return appChatDraft{}, memoryError(agentmemory.ErrCompanyScope), nil
	}
	codes := agentmemory.NormalizeCodes(note.CustomerCodes)
	if len(codes) == 0 && len(note.CustomerCodes) > 0 {
		return appChatDraft{}, memoryError(agentmemory.ErrInvalidCodes), nil
	}
	in.CustomerCodes, in.Topics = append([]string{}, codes...), append([]string{}, note.Topics...)
	in.Scope, in.GuardsActions = cmp.Or(note.Scope, models.AgentMemoryPersonal), &note.GuardsActions
	card := appChatCard{Subject: appChatShort(in.Content)}
	card.add("memory", in.Content)
	card.add("memory_scope", agentmemory.ScopeLabel(in.Scope))
	card.add("customer", strings.Join(codes, ", "))
	card.add("topics", strings.Join(in.Topics, ", "))
	card.add("source", in.SourceText)
	if note.GuardsActions {
		card.add("guards", "on")
	}
	in.Replaces = nil
	for _, m := range replaced {
		in.Replaces = append(in.Replaces, m.ID) // the one on the card
		card.add("replaces", m.Content+" ("+agentmemory.ScopeLabel(m.Scope)+")")
	}
	if agentmemory.DropsCompanyRule(in.Scope, replaced) {
		card.add("note", "Ghi nhớ cũ là của toàn công ty. Xác nhận thì không ai khác còn được áp dụng nó.")
	}
	gap, missed, err := agentmemory.GuardGap(ctx, viewer, models.AgentMemory{Scope: in.Scope, CustomerCodes: codes, GuardsActions: note.GuardsActions})
	if err != nil {
		return appChatDraft{}, nil, err
	}
	if gap {
		whom := "khách nào"
		if len(missed) > 0 {
			whom = strings.Join(missed, ", ")
		}
		how := "Muốn chặn thì lưu cho toàn công ty."
		if !viewer.Manager {
			how = "Muốn chặn thì nhờ người phụ trách khách dạy, hoặc nhờ người có quyền Cấu hình AI (ghi) lưu cho toàn công ty."
		}
		card.add("note", "Chưa chặn được tin hệ thống tự gửi, vì bạn không phụ trách "+whom+" trong CRM. "+how)
	}
	stored, err := json.Marshal(in)
	return appChatDraft{Arguments: stored, Card: card}, nil, err
}

func prepareAppChatForget(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (appChatDraft, error) {
	var in struct {
		MemoryID string `json:"memory_id"`
	}
	if !decodeToolArgs(args, &in) {
		return appChatDraft{}, appChatRefusal{"invalid_arguments", "Tham số không hợp lệ."}
	}
	viewer, err := agentmemory.ViewerForUser(ctx, person.tenantID, person.userID)
	if err != nil {
		return appChatDraft{}, err
	}
	visible, err := agentmemory.Visible(ctx, viewer)
	if err != nil {
		return appChatDraft{}, err
	}
	m, ok := appChatMemory(visible, in.MemoryID)
	if !ok {
		return appChatDraft{}, appChatRefusal{"memory_not_found", "Không tìm thấy đúng một ghi nhớ với mã này."}
	}
	card := appChatCard{Subject: appChatShort(m.Content)}
	card.add("memory", m.Content)
	card.add("memory_scope", agentmemory.ScopeLabel(m.Scope))
	card.add("customer", strings.Join(m.CustomerCodes, ", "))
	in.MemoryID = m.ID // the one on the card
	stored, err := json.Marshal(in)
	return appChatDraft{Arguments: stored, Card: card}, err
}

// appChatMemory finds the one memory a reference names, as agentmemory does.
func appChatMemory(list []models.AgentMemory, ref string) (models.AgentMemory, bool) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	var found []models.AgentMemory
	for _, m := range list {
		if ref != "" && (m.ID == ref || (len(ref) >= 6 && strings.HasPrefix(m.ID, ref))) {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		return models.AgentMemory{}, false
	}
	return found[0], true
}

func appChatTeam(ctx context.Context, person workspacePerson) (assistantTeam, error) {
	if err := agentswitch.Require(db.DB.WithContext(ctx), person.tenantID); err != nil {
		return nil, err
	}
	list, err := assistantsOf(ctx, person)
	return assistantTeam(list), err
}

func prepareAppChatAssistant(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (appChatDraft, error) {
	var in struct {
		Assistant    string    `json:"assistant,omitempty"`
		Name         string    `json:"name,omitempty"`
		Description  string    `json:"description,omitempty"`
		Instructions string    `json:"instructions,omitempty"`
		Tools        *[]string `json:"tools,omitempty"`
		Provider     string    `json:"provider,omitempty"`
		Model        string    `json:"model,omitempty"`
		BudgetUSD    *float64  `json:"budget_usd,omitempty"`
		Teammates    *[]string `json:"teammates,omitempty"`
		IsActive     *bool     `json:"is_active,omitempty"`
	}
	if !decodeToolArgs(args, &in) {
		return appChatDraft{}, errAssistantArguments
	}
	team, err := appChatTeam(ctx, person)
	if err != nil {
		return appChatDraft{}, err
	}
	card := appChatCard{Subject: in.Name}
	var mate personalAssistant
	if strings.TrimSpace(in.Assistant) != "" {
		mate, err = team.find(in.Assistant)
		if err != nil {
			return appChatDraft{}, err
		}
		in.Assistant, card.Subject = mate.ID, mate.Name
		card.add("assistant", mate.Name)
	} else if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Instructions) == "" {
		return appChatDraft{}, assistantRefusal{"invalid_assistant", "Trợ lý mới cần tên và lời hướng dẫn."}
	}
	card.add("name", in.Name)
	card.add("description", in.Description)
	card.add("instructions", in.Instructions)
	if in.Tools != nil {
		card.add("tools", cmp.Or(strings.Join(*in.Tools, ", "), "none"))
	}
	// The model sets the cost: the card names the one it will be, also when it
	// is the company's default.
	in.Provider, in.Model = strings.ToLower(strings.TrimSpace(in.Provider)), strings.TrimSpace(in.Model)
	if mate.ID == "" || in.Provider != "" && in.Provider != mate.Provider || in.Model != "" {
		runs := personalAssistant{Provider: cmp.Or(in.Provider, mate.Provider), Model: in.Model}
		cfg, err := config.Load()
		if err != nil {
			return appChatDraft{}, err
		}
		if err := (personalAssistantsAPI{cfg: cfg}).chooseModel(ctx, person, &runs); err != nil {
			return appChatDraft{}, err
		}
		in.Provider, in.Model = runs.Provider, runs.Model
	} else {
		in.Provider = "" // the one it has
	}
	card.add("model", strings.Trim(in.Provider+" / "+in.Model, " /"))
	if in.BudgetUSD != nil {
		card.add("budget", appChatUSD(*in.BudgetUSD))
	}
	if in.Teammates != nil {
		names := make([]string, 0, len(*in.Teammates))
		for i, name := range *in.Teammates {
			mate, err := team.find(name)
			if err != nil {
				return appChatDraft{}, err
			}
			(*in.Teammates)[i] = mate.ID
			names = append(names, mate.Name)
		}
		card.add("teammates", cmp.Or(strings.Join(names, ", "), "none"))
	}
	if in.IsActive != nil {
		card.add("active", map[bool]string{true: "on", false: "off"}[*in.IsActive])
	}
	if len(card.Fields) == 0 || (in.Assistant != "" && len(card.Fields) == 1) {
		return appChatDraft{}, assistantRefusal{"nothing_to_update", "Chưa có gì để thay đổi ở trợ lý này."}
	}
	stored, err := json.Marshal(in)
	return appChatDraft{Arguments: stored, Card: card}, err
}

func appChatUSD(amount float64) string {
	return strconv.FormatFloat(amount, 'f', -1, 64) + " USD"
}

func prepareAppChatAssistantWork(ctx context.Context, person workspacePerson, chatID string, args map[string]json.RawMessage) (appChatDraft, error) {
	var in struct {
		Action    string  `json:"action"`
		Assistant string  `json:"assistant,omitempty"`
		Title     string  `json:"title,omitempty"`
		Goal      string  `json:"goal,omitempty"`
		Expected  string  `json:"expected,omitempty"`
		TaskID    string  `json:"task_id,omitempty"`
		Text      string  `json:"text,omitempty"`
		BudgetUSD float64 `json:"budget_usd,omitempty"`
		// Question is when the question on the card was asked.
		Question *time.Time `json:"question,omitempty"`

		Files []string `json:"files,omitempty"`
		// ConversationID is the conversation new work is about.
		ConversationID string `json:"conversation_id,omitempty"`
	}
	if !decodeToolArgs(args, &in) || !slices.Contains([]string{"give", "answer", "raise_budget", "reject", "stop"}, in.Action) {
		return appChatDraft{}, errAssistantArguments
	}
	if in.Action != "give" && len(in.Files) > 0 {
		return appChatDraft{}, assistantRefusal{"files_only_with_new_work", "File chỉ kèm được lúc giao việc mới (action=give). Gọi lại không có files, hoặc hỏi người dùng muốn giao một việc mới kèm file."}
	}
	team, err := appChatTeam(ctx, person)
	if err != nil {
		return appChatDraft{}, err
	}
	in.Question = nil
	card := appChatCard{}
	card.add("assistant_action", in.Action)
	if in.Action == "give" {
		mate, err := team.find(in.Assistant)
		if err != nil {
			return appChatDraft{}, err
		}
		if strings.TrimSpace(in.Goal) == "" {
			return appChatDraft{}, assistantRefusal{"invalid_request", "Cần nói rõ việc giao cho trợ lý."}
		}
		if !mate.IsActive {
			return appChatDraft{}, agenttask.ErrAgentRefused
		}
		in.Assistant, card.Subject = mate.ID, mate.Name
		card.add("assistant", mate.Name)
		card.add("title", in.Title)
		conversation, err := appChatWorkConversation(ctx, person, chatID, in.ConversationID, appchat.Mention{ID: mate.ID, Personal: true})
		if err != nil {
			return appChatDraft{}, err
		}
		in.ConversationID = conversation.ID
		card.addConversation(conversation)
	} else {
		in.ConversationID = ""
		task, err := assistantChat{person: person}.own(ctx, in.TaskID)
		if err != nil {
			return appChatDraft{}, err
		}
		if hidden, err := AgentTaskStore().DataHidden(ctx, task.TenantID, []models.AgentTask{task}, person.may); err != nil {
			return appChatDraft{}, err
		} else if hidden[task.RootID] {
			return appChatDraft{}, errAgentTaskRestricted
		}
		in.TaskID, card.Subject = task.ID, task.Title
		card.add("assistant", team.name(task.AgentID))
		card.add("title", task.Title)
		if in.Action != "stop" {
			question, waiting := agenttask.ReadQuestion(task.Question)
			fits := map[string]bool{"answer": question.Kind != agenttask.AskApproval && question.Kind != agenttask.AskBudget,
				"raise_budget": question.Kind == agenttask.AskBudget, "reject": question.Kind == agenttask.AskApproval}
			if !waiting || !fits[in.Action] {
				return appChatDraft{}, agenttask.ErrNotWaiting
			}
			in.Question = &question.At
			card.add("question", question.Text)
		}
	}
	card.add("goal", in.Goal)
	card.add("expected", in.Expected)
	card.add("answer", in.Text)
	if in.BudgetUSD > 0 {
		card.add("budget", appChatUSD(in.BudgetUSD))
	}
	files, err := appChatGivenFiles(ctx, person, chatID, in.Files, false)
	if err != nil {
		return appChatDraft{}, err
	}
	names := make([]string, len(files))
	in.Files = make([]string, len(files))
	for i, f := range files {
		in.Files[i], names[i] = f.ID, f.Name
	}
	card.add("files", strings.Join(names, ", "))
	stored, err := json.Marshal(in)
	return appChatDraft{Arguments: stored, Card: card}, err
}

// appChatSameQuestion refuses an answer to a question that is no longer the
// one the card showed.
func appChatSameQuestion(ctx context.Context, chat assistantChat, args map[string]json.RawMessage) error {
	var in struct {
		TaskID   string     `json:"task_id"`
		Question *time.Time `json:"question"`
	}
	if !decodeToolArgs(args, &in) {
		return errAssistantArguments
	}
	if in.Question == nil {
		return nil
	}
	task, err := chat.own(ctx, in.TaskID)
	if err != nil {
		return err
	}
	if question, ok := agenttask.ReadQuestion(task.Question); !ok || !question.At.Equal(*in.Question) {
		return agenttask.ErrNotWaiting
	}
	return nil
}

func runAppChatAssistant(ctx context.Context, person workspacePerson, action models.AppChatAction) appChatOutcome {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(action.Arguments, &args); err != nil {
		return appChatRefused("Nội dung thẻ không đọc được. Nhờ trợ lý soạn lại.")
	}
	chat := assistantChat{person: person, turnID: "app:" + action.ID}
	err := agentswitch.Require(db.DB.WithContext(ctx), person.tenantID)
	if err == nil {
		if action.Tool == agents.ToolSaveMyAssistant {
			_, err = chat.save(ctx, args)
		} else if err = appChatSameQuestion(ctx, chat, args); err == nil {
			_, err = chat.work(ctx, args)
		}
	}
	if err != nil {
		body := assistantToolError(person.tenantID, err)
		switch body["error"] { // the others speak to the member already
		case "assistants_unavailable":
			return appChatAgain()
		case "task_changed":
			return appChatRefused("Việc này đã đổi sau khi soạn thẻ. Nhờ trợ lý xem lại.")
		case "assistant_off":
			return appChatRefused("Trợ lý này đang tắt.")
		}
		return appChatRefused(fmt.Sprint(body["message"]))
	}
	if action.Tool == agents.ToolSaveMyAssistant {
		return appChatDone("Đã lưu trợ lý. Xem ở trang Trợ lý của tôi.")
	}
	return appChatDone("Đã chuyển cho trợ lý. Theo dõi ở trang Trợ lý của tôi.")
}

// appChatActionNames name the actions in the history the model reads. The app
// has its own names for the member.
var appChatActionNames = map[string]string{
	"draft_order_create": "tạo đơn hàng", "draft_order_update": "sửa đơn hàng", "draft_order_cancel": "hủy đơn hàng",
	agents.ToolAssignShipment: "gắn vận đơn", agents.ToolInternalWorkPlan: "giao việc nội bộ",
	agents.ToolInternalWorkProgress: "cập nhật việc nội bộ", agents.ToolInternalWorkReminder: "đổi lịch nhắc việc",
	agents.ToolRemember: "lưu ghi nhớ", agents.ToolForgetMemory: "bỏ ghi nhớ",
	agents.ToolSaveMyAssistant: "lưu trợ lý riêng", agents.ToolMyAssistantWork: "việc của trợ lý riêng",
	agents.ToolGiveAgentWork: "giao việc cho agent của công ty", agents.ToolAppDo: "thao tác trong ứng dụng",
	agents.ToolSecondBrainDraft: "ghi vào second brain",
}

func appChatActionTitle(action models.AppChatAction) string {
	var card appChatCard
	_ = json.Unmarshal(action.Card, &card)
	title := appChatActionNames[action.Tool]
	if does, ok := findAppPageAction(card.Action); ok {
		title = strings.TrimSuffix(does.Name+": "+does.Does, ".")
		if does.Name == "message_send" { // what it says, so that a new wish can change a part of it
			return appChatMessageTitle(card)
		}
	}
	if card.Subject != "" {
		title += ", " + appChatShort(card.Subject)
	}
	return title
}

func appChatShort(text string) string {
	return dongNghiepShort(strings.Join(strings.Fields(text), " "), 80)
}

type appChatActionJSON struct {
	ID        string          `json:"id"`
	MessageID string          `json:"message_id"`
	Tool      string          `json:"tool"`
	Status    string          `json:"status"`
	Result    string          `json:"result,omitempty"`
	Card      json.RawMessage `json:"card"`
	ExpiresAt time.Time       `json:"expires_at"`
}

func appChatActionView(action models.AppChatAction, now time.Time) appChatActionJSON {
	card := json.RawMessage(action.Card)
	if len(card) == 0 {
		card = json.RawMessage(`{}`)
	}
	return appChatActionJSON{ID: action.ID, MessageID: action.MessageID, Tool: action.Tool, Status: appchat.ActionStatus(action, now),
		Result: action.Result, Card: card, ExpiresAt: action.ExpiresAt}
}

var errAppChatStored = errors.New("app chat: stored action is unreadable")
