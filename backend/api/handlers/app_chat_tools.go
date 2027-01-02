package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/mcp"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// appChatMaxActions bounds the cards one answer can put in front of the member.
const appChatMaxActions = 6

// appChatTools serves the tools of one turn. Each goes to what already serves
// it: the catalog's to the ERP MCP server, the app's own data to the tools of
// the MCP module, the member's assistants and internal work to the functions
// behind the Zalo tools, files, Drive notes and the web to those behind the tools
// of a task run. A tool that writes prepares an action instead.
type appChatTools struct {
	erp    native.ToolServer
	pages  *appPages
	person workspacePerson
	// scope is the turn's grant as signed.
	scope  engine.GroupPermissionContext
	chatID string
	// answerID is the message being written: actions hang on it.
	answerID string
	// emit tells the member's page (appchat.Turn.Emit).
	emit func(name string, data any)
	// cfg and usage are for the model that looks at pictures, web is where
	// search_web goes, drive where search_drive does.
	cfg   *config.Config
	usage engine.AIUsageScope
	web   agenttask.Web
	drive *drivekb.Service
	// only is the one thing the answer may prepare, as a suggestion of the day
	// names it, nil for anything: its words come from what others wrote, and the
	// member has only pressed it.
	only *string

	mu       sync.Mutex
	steps    []appchat.Step
	prepared map[string]string // tool and arguments to action ID
	charts   []appchat.Chart
	looks    int // pages a model looked at
}

var _ native.ToolServer = (*appChatTools)(nil)

// appChatToolNames are the catalog tools of a member in a turn with scope.
func appChatToolNames(ctx context.Context, person workspacePerson, scope *engine.GroupPermissionContext, pages *appPages) ([]string, error) {
	names := agents.AppChatTools(person.role, person.may)
	staff, err := appChatOrderStaff(ctx, person)
	if err != nil {
		return nil, err
	}
	staff = staff && isERPActive(person.tenantID, agents.TierPrivate)
	web, err := appChatWebOn(ctx, person.tenantID)
	if err != nil {
		return nil, err
	}
	drive, err := drivekb.GetSource(ctx, person.tenantID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(names, func(name string) bool {
		if name == agents.ToolSearchWeb {
			return !web
		}
		if name == agents.ToolSearchDrive || agents.IsSecondBrainTool(name) {
			return drive == nil || !drive.Enabled
		}
		if tool, ok := findOrderTool(name); ok {
			allowed, _ := orderactions.WriteScope(scope, tool.resource)
			return !staff || !allowed
		}
		if name == agents.ToolAppFind {
			return len(pages.readable(person)) == 0
		}
		if name == agents.ToolAppDo {
			return len(pages.offers(person)) == 0
		}
		if name == agents.ToolAssignShipment {
			allowed, _ := orderactions.WriteScope(scope, resourceOrderUpdate)
			return !allowed
		}
		return false
	}), nil
}

// appChatOrderStaff reports whether the member may write orders through the
// assistant. The company's staff bot writes them only for staff on its Zalo
// list, so the same people may here, besides the owner and admins.
func appChatOrderStaff(ctx context.Context, person workspacePerson) (bool, error) {
	if person.role == "owner" || person.role == "admin" {
		return true, nil
	}
	var listed int64
	err := db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).
		Where("tenant_id = ? AND user_id = ? AND status = ?", person.tenantID, person.userID, "active").Limit(1).Count(&listed).Error
	return listed > 0, err
}

// appChatTexts replace the words of tools that describe a Zalo chat: here a
// card shows what a tool prepared, and the member presses it.
var appChatTexts = map[string]string{
	"draft_order_create":        engine.PromptToolOrderCreateApp,
	"draft_order_update":        engine.PromptToolOrderUpdateApp,
	"draft_order_cancel":        engine.PromptToolOrderCancelApp,
	agents.ToolInternalWorkPlan: engine.PromptToolWorkPlanApp,
}

// ListTools lists what the member may use in this turn.
func (s *appChatTools) ListTools(ctx context.Context, tenantID string, auth native.Auth) ([]ai.ToolSpec, error) {
	listed, err := s.erp.ListTools(ctx, tenantID, auth)
	if err != nil {
		return nil, err
	}
	out := slices.DeleteFunc(listed, func(spec ai.ToolSpec) bool { return !s.signed(spec.Name) || appChatLocalTool(spec.Name) })
	texts := engine.LoadToolTexts(ctx, tenantID)
	for _, tool := range wordTools(texts, slices.Concat(assistantMCPTools(), dongNghiepMCPTools())) {
		if s.signed(tool.Name) {
			out = append(out, ai.ToolSpec{Name: tool.Name, Description: tool.Description, Parameters: tool.InputSchema})
		}
	}
	for _, spec := range append(appChatSecondBrainTools(texts), appChatFileMCPTool(texts), appChatDriveMCPTool(texts), appChatWebMCPTool(texts), appChatGiveMCPTool(texts)) {
		if s.signed(spec.Name) {
			out = append(out, spec)
		}
	}
	// The Zalo bots create orders through a cart and no longer list this tool;
	// here a card shows the whole order instead.
	if tool, ok := findOrderTool("draft_order_create"); ok && s.signed(tool.Name) {
		out = append(out, ai.ToolSpec{Name: tool.Name, Description: tool.Description, Parameters: tool.InputSchema})
	}
	if s.signed(agents.ToolAppFind) {
		out = append(out, appPageFindTool(texts, s.pages.readable(s.person)))
	}
	if s.signed(agents.ToolAppDo) {
		out = append(out, appPageDoTool(texts, s.pages.offers(s.person)))
	}
	for i, spec := range out {
		if key, ok := appChatTexts[spec.Name]; ok {
			out[i].Description = texts.Text(key, nil)
		}
		switch spec.Name {
		case knowledgeMCPToolName:
			if s.signed(agents.ToolSearchDrive) {
				out[i].Description += " " + searchDriveToo(texts)
			}
		case agents.ToolInternalWorkPlan:
			out[i].Parameters = withoutProperty(spec.Parameters, "files") // sent in a Zalo chat
			if engine.AutoDeadlineOn(ctx, tenantID, "") {
				out[i].Description += " " + engine.WorkDueProposalRules
				out[i].Parameters = withDueLevel(out[i].Parameters)
			}
		case agents.ToolMyAssistantWork:
			describeProperty(spec.Parameters, "files", "give: file_id trong <file_trong_chat> của các file mà việc này cần. Trợ lý chỉ thấy file được truyền ở đây.")
			describeWorkConversation(spec.Parameters)
		case agents.ToolGiveAgentWork:
			describeWorkConversation(spec.Parameters)
		}
	}
	return append(out, mcp.AppTools(models.UserTenant{Role: s.person.role, Permissions: s.person.permissions}, texts)...), nil
}

func (s *appChatTools) signed(name string) bool {
	return slices.Contains(s.scope.AgentTools, name) && agents.AppChatRuleFor(name).Mode != agents.AppChatNo
}

// appChatLocalTool: the ERP MCP server serves these only to a Zalo chat or to
// a task run.
func appChatLocalTool(name string) bool {
	return agents.IsAssistantTool(name) || agents.IsSecondBrainTool(name) || isDongNghiepMCPTool(name) || agenttask.IsTool(name)
}

func withoutProperty(schema map[string]any, name string) map[string]any {
	properties := schemaObject(schema["properties"])
	if properties == nil {
		return schema
	}
	kept := make(map[string]any, len(properties))
	for key, value := range properties {
		if key != name {
			kept[key] = value
		}
	}
	out := make(map[string]any, len(schema))
	for key, value := range schema {
		out[key] = value
	}
	out["properties"] = kept
	return out
}

// CallTool runs a tool that reads, or prepares the action of one that writes,
// and shows the member the step.
func (s *appChatTools) CallTool(ctx context.Context, tenantID string, auth native.Auth, name string, args json.RawMessage) (native.ToolResult, error) {
	started := time.Now()
	n := s.stepStarted(name)
	result, waiting, err := s.call(ctx, tenantID, auth, name, args)
	status := "done"
	switch {
	case err != nil || result.IsError:
		status = "error"
	case waiting:
		status = "waiting"
	}
	s.stepEnded(n, status, time.Since(started))
	logFailedAppChatStep(s.answerID, name, result, err)
	return result, err
}

// appChatStepCode is what a code of a refusal looks like. Anything else may be
// words of the chat or of the company's data.
var appChatStepCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// logFailedAppChatStep leaves the tool and the code of a step that failed in
// the server's log: the chat keeps neither arguments nor results
// (models.AppChatMessage.Steps).
func logFailedAppChatStep(answerID, tool string, result native.ToolResult, err error) {
	code := "call_failed" // the runtime logs err
	if err == nil {
		if !result.IsError {
			return
		}
		code = cmp.Or(appChatErrorCodeOf(result.Text), "no_code")
	}
	log.Printf("[app-chat] turn %s: %s failed: %s", answerID, tool, code)
}

// appChatErrorCodeOf is the code in the answer of a tool that refused, "" when
// it has none.
func appChatErrorCodeOf(text string) string {
	var refusal struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(text), &refusal) != nil || !appChatStepCode.MatchString(refusal.Error) {
		return ""
	}
	return refusal.Error
}

func (s *appChatTools) call(ctx context.Context, tenantID string, auth native.Auth, name string, raw json.RawMessage) (result native.ToolResult, waiting bool, err error) {
	if mcp.IsAppTool(name) {
		text, failed := mcp.CallAppTool(ctx, tenantID, s.person.userID, name, raw)
		result = native.ToolResult{Text: text, IsError: failed}
		if !failed {
			args := map[string]json.RawMessage{}
			_ = json.Unmarshal(raw, &args) // the tool read them
			err = s.addMemories(ctx, s.person, auth, name, args, &result)
		}
		return result, false, err
	}
	person, allowed, err := s.live(ctx, name)
	if err != nil {
		return native.ToolResult{}, false, err
	}
	if !allowed {
		return appChatResult(gin.H{"error": "tool_not_allowed", "message": "Tài khoản này chưa có quyền dùng công cụ này."}, true), false, nil
	}
	args := map[string]json.RawMessage{}
	if len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
		return appChatResult(gin.H{"error": "invalid_arguments"}, true), false, nil
	}
	if result, waiting, here, err := s.serve(ctx, tenantID, auth, person, name, args, raw); here {
		if err == nil && !result.IsError {
			err = s.addMemories(ctx, person, auth, name, args, &result)
		}
		return result, waiting, err
	}
	result, err = s.erp.CallTool(ctx, tenantID, auth, name, raw)
	// What the company taught about a customer may come along with any result.
	if err == nil && agentmemory.HasAddendum(result.Text) {
		err = s.markPrivate(ctx, person)
	}
	if err == nil && !result.IsError && name == knowledgeMCPToolName && s.signed(agents.ToolSearchDrive) {
		result.Text += "\n\n" + searchDriveToo(engine.LoadToolTexts(ctx, tenantID))
	}
	return result, false, err
}

// addMemories adds to the result of a tool served here what the AI was taught
// about its customers, as the ERP MCP server does for its own (jitMemories).
func (s *appChatTools) addMemories(ctx context.Context, person workspacePerson, auth native.Auth, name string,
	args map[string]json.RawMessage, result *native.ToolResult) error {
	taught := jitMemories(ctx, auth.PermissionToken, &s.scope, name, args, result.Text)
	if taught == "" {
		return nil
	}
	result.Text += "\n\n" + taught
	return s.markPrivate(ctx, person)
}

// serve runs a tool that this chat serves itself; here is false for one of the
// ERP MCP server.
func (s *appChatTools) serve(ctx context.Context, tenantID string, auth native.Auth, person workspacePerson, name string,
	args map[string]json.RawMessage, raw json.RawMessage) (result native.ToolResult, waiting, here bool, err error) {
	if agents.AppChatRuleFor(name).Mode == agents.AppChatConfirm {
		result, waiting, err = s.prepare(ctx, person, name, args)
		return result, waiting, true, err
	}
	switch {
	case name == agents.ToolMyAssistants:
		body, err := s.assistants(ctx, person, args)
		if err != nil {
			return appChatResult(assistantToolError(tenantID, err), true), false, true, nil
		}
		return appChatResult(body, false), false, true, nil
	case isDongNghiepMCPTool(name):
		body, err := runDongNghiepMCPTool(ctx, appChatStaff(person), name, args)
		if err != nil {
			return appChatResult(gin.H{"error": appChatWorkError(err)}, true), false, true, nil
		}
		return appChatResult(body, false), false, true, nil
	case name == agents.ToolAppFind:
		body, err := s.pages.find(ctx, person, args)
		if err != nil {
			return appChatResult(appChatRefusalBody(name, appPageRefusal(err)), true), false, true, nil
		}
		s.addSources(ctx, person, body)
		return appChatResult(body, false), false, true, nil
	case name == agents.ToolDrawChart:
		result, err = s.draw(ctx, tenantID, auth, raw)
		return result, false, true, err
	case name == agents.ToolReadFile:
		result, err = s.readFile(ctx, person, args)
		return result, false, true, err
	case name == agents.ToolSearchDrive:
		return s.searchDrive(ctx, person, args), false, true, nil
	case name == agents.ToolSecondBrainRead:
		return readAppChatSecondBrain(ctx, person, args), false, true, nil
	case name == agents.ToolSearchWeb:
		result, err = s.searchWeb(ctx, person, args)
		return result, false, true, err
	}
	return native.ToolResult{}, false, false, nil
}

// addSources lists, beside the conversations, the messages of this chat that
// message_send can send on into one.
func (s *appChatTools) addSources(ctx context.Context, person workspacePerson, found gin.H) {
	if !slices.Contains([]any{"conversations", "scheduled_messages"}, found["module"]) ||
		!slices.ContainsFunc(s.pages.offers(person), func(action appPageAction) bool { return action.Name == "message_send" }) {
		return
	}
	sources, err := appChatSources(ctx, person, s.chatID)
	if err != nil {
		log.Printf("[app-chat] chat %s: messages to send on: %v", s.chatID, err)
	}
	if len(sources) > 0 {
		found["sources"], found["sources_note"] = sources, messageSourcesNote+" Gửi tiếp: truyền source_id trong fields của message_send."
	}
}

// live is the member as they are now; false when they may not use the tool
// any more. A turn takes minutes, and rights can go meanwhile.
func (s *appChatTools) live(ctx context.Context, name string) (workspacePerson, bool, error) {
	person := s.person
	if !s.signed(name) {
		return person, false, nil
	}
	var err error
	if person.agentTaskGrant, err = agentTaskPerson(ctx, person.tenantID, person.userID); err != nil {
		return person, false, err
	}
	names, err := appChatToolNames(ctx, person, &s.scope, s.pages)
	return person, slices.Contains(names, name), err
}

// appChatStaff is the member as the internal work functions name them. There
// is no Zalo channel behind them, so only functions that need none take it.
func appChatStaff(person workspacePerson) dongNghiepCaller {
	return dongNghiepCaller{scope: dongNghiepScope{channel: models.Channel{TenantID: person.tenantID}}, userID: person.userID}
}

func (s *appChatTools) assistants(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (gin.H, error) {
	// The assistants are agents of the company: they stop with its switch.
	if err := agentswitch.Require(db.DB.WithContext(ctx), person.tenantID); err != nil {
		return nil, err
	}
	return assistantChat{person: person, turnID: s.answerID}.show(ctx, args)
}

// draw has the server check a chart, then shows it under the answer.
func (s *appChatTools) draw(ctx context.Context, tenantID string, auth native.Auth, raw json.RawMessage) (native.ToolResult, error) {
	if len(s.Charts()) >= appchat.MaxCharts {
		return appChatResult(gin.H{"error": "too_many_charts", "message": fmt.Sprintf("Câu trả lời này đã có %d biểu đồ, là mức tối đa. "+
			"Trả lời bằng những gì đang có, phần còn lại để người dùng hỏi tiếp.", appchat.MaxCharts)}, true), nil
	}
	result, err := s.erp.CallTool(ctx, tenantID, auth, agents.ToolDrawChart, raw)
	if err != nil || result.IsError {
		return result, err
	}
	chart, err := appchat.ParseChart(raw) // as the server has just read it
	if err != nil {
		return native.ToolResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.charts, func(shown appchat.Chart) bool { return reflect.DeepEqual(shown, chart) }) {
		s.charts = append(s.charts, chart)
		s.emit("chart", gin.H{"index": len(s.charts) - 1, "chart": chart})
	}
	return result, nil
}

// Charts are the charts drawn so far.
func (s *appChatTools) Charts() []appchat.Chart {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.charts)
}

// prepare checks what a tool that writes would do and puts it on a card.
func (s *appChatTools) prepare(ctx context.Context, person workspacePerson, name string, args map[string]json.RawMessage) (native.ToolResult, bool, error) {
	key, _ := json.Marshal(args) // sorted by name
	if s.only != nil && suggestedToolOf(name, key) != *s.only {
		return appChatResult(gin.H{"error": "not_this_suggestion", "message": "Đề xuất này không nêu thao tác đó nên câu trả lời đầu tiên chưa soạn được. Nói cho người dùng biết cần làm gì thêm; họ bảo làm thì soạn ở câu sau."}, true), false, nil
	}
	s.mu.Lock()
	if s.prepared == nil {
		s.prepared = map[string]string{}
	}
	_, again := s.prepared[name+string(key)]
	count := len(s.prepared)
	s.mu.Unlock()
	if again {
		return appChatWaiting(), true, nil
	}
	if count >= appChatMaxActions {
		return appChatResult(gin.H{"error": "too_many_actions", "message": "Mỗi câu trả lời chỉ soạn được " +
			"vài thao tác. Nhờ người dùng xác nhận các thẻ đang có rồi nhắn tiếp."}, true), false, nil
	}
	draft, answer, err := prepareAppChatAction(ctx, person, &s.scope, s.pages, s.chatID, name, args)
	if err != nil {
		return appChatResult(appChatRefusalBody(name, err), true), false, nil
	}
	if answer != nil {
		return appChatResult(answer, true), false, nil
	}
	card, err := json.Marshal(draft.Card)
	if err != nil {
		return native.ToolResult{}, false, err
	}
	action := models.AppChatAction{TenantID: person.tenantID, UserID: person.userID, ChatID: s.chatID, MessageID: s.answerID,
		Tool: name, Arguments: draft.Arguments, Card: card, RefID: draft.RefID, ExpiresAt: draft.ExpiresAt}
	store := appchat.Store{DB: db.DB}
	if agents.IsSecondBrainTool(name) {
		store.DB = drivekb.Unlogged(db.DB) // the card holds the note
	}
	if err := store.Propose(ctx, &action); err != nil {
		return native.ToolResult{}, false, err
	}
	s.mu.Lock()
	s.prepared[name+string(key)] = action.ID
	s.mu.Unlock()
	s.supersede(ctx, person, action)
	s.emit("action", appChatActionView(action, time.Now()))
	return appChatWaiting(), true, nil
}

func (s *appChatTools) preparedAny() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.prepared) > 0
}

func appChatWaiting() native.ToolResult {
	return appChatResult(gin.H{"status": "waiting_confirmation",
		"message": "Thẻ xác nhận đã hiện cho người dùng. Chưa có gì được thực hiện; họ xem nội dung và bấm xác nhận trên thẻ."}, false)
}

func (s *appChatTools) stepStarted(tool string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, appchat.Step{Tool: tool, Status: "running"})
	n := len(s.steps) - 1
	s.emit("step", gin.H{"index": n, "step": s.steps[n]})
	return n
}

func (s *appChatTools) stepEnded(n int, status string, took time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps[n].Status, s.steps[n].MS = status, took.Milliseconds()
	s.emit("step", gin.H{"index": n, "step": s.steps[n]})
}

// Steps are the tools used so far; one cut off by the end of the turn shows
// as failed.
func (s *appChatTools) Steps() []appchat.Step {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.steps)
	for i := range out {
		if out[i].Status == "running" {
			out[i].Status = "error"
		}
	}
	return out
}

func appChatResult(body any, failed bool) native.ToolResult {
	data, err := json.Marshal(body)
	if err != nil {
		return native.ToolResult{Text: `{"error":"tool_unavailable"}`, IsError: true}
	}
	return native.ToolResult{Text: string(data), IsError: failed}
}

// appChatWorkError names a refusal of the internal work functions as the Zalo
// tools do (handleDongNghiepMCPTool).
func appChatWorkError(err error) string {
	var refusal dongNghiepToolError
	switch {
	case errors.As(err, &refusal):
		return refusal.code
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "not_found"
	case errors.Is(err, casework.ErrManagedForbidden):
		return "permission_denied"
	case errors.Is(err, casework.ErrManagedRecipient):
		return "recipient_unverified_on_channel"
	case errors.Is(err, casework.ErrManagedGroupDestination):
		return "group_changed_plan_again"
	case errors.Is(err, casework.ErrManagedConflict):
		return "changed_by_someone_else_retry"
	case errors.Is(err, casework.ErrManagedInvalid):
		return "invalid_request"
	}
	log.Printf("[app-chat] internal work: %v", err)
	return "internal_work_unavailable"
}

// appChatRefusalBody is a refusal to prepare an action, for the agent.
func appChatRefusalBody(tool string, err error) gin.H {
	var order *orderDraftError
	var refused appChatRefusal
	switch {
	case errors.As(err, &refused):
		return gin.H{"error": refused.code, "message": refused.message}
	case errors.As(err, &order):
		return gin.H{"status": "error", "message": order.message}
	case agents.IsSecondBrainTool(tool):
		return secondBrainError("", err)
	case agents.IsAssistantTool(tool), tool == agents.ToolGiveAgentWork:
		return assistantToolError("", err)
	case isDongNghiepMCPTool(tool):
		body := gin.H{}
		var refusal dongNghiepToolError
		if errors.As(err, &refusal) {
			maps.Copy(body, refusal.details)
		}
		body["error"] = appChatWorkError(err)
		return body
	}
	log.Printf("[app-chat] prepare %s: %v", tool, err)
	return gin.H{"error": "tool_unavailable", "message": "Chưa soạn được thao tác này lúc này. Vui lòng thử lại sau."}
}

// appChatRefusal is why an action cannot be prepared or run, in words for the
// member.
type appChatRefusal struct{ code, message string }

func (e appChatRefusal) Error() string { return strings.TrimSpace(e.message) }
