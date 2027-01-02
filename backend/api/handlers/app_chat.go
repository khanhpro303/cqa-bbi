package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/mcp"
)

// The in-app chat: every member talks to the assistant with their own rights.
// It adds no tools and no engine of its own. A turn runs on the native agent
// runtime with the catalog's tools (agents.AppChatTools), the read tools of
// the MCP module, the shared guides and memory; a change to any of them
// reaches this chat too.

// appChatFollowsAgentSwitch decides whether the company's "Agents AI" switch
// also turns this chat off. The switch is about the bots that answer customers
// and work on their own; here a member asks and reads the answer. The member's
// own assistants stop with the switch either way.
const appChatFollowsAgentSwitch = false

func appChatOn(ctx context.Context, tenantID string) (bool, error) {
	if !appChatFollowsAgentSwitch {
		return true, nil
	}
	return agentswitch.Enabled(db.DB.WithContext(ctx), tenantID)
}

// AppChatAPI serves the chat.
type AppChatAPI struct {
	cfg *config.Config
	hub *appchat.Hub
	erp native.ToolServer
	web agenttask.Web
	// drive holds the company's notes for search_drive.
	drive *drivekb.Service
	// model is appChatModel; tests answer in its place.
	model func(tenantID string) (native.Model, error)
	// title is engine.NameAppChat; tests answer in its place.
	title func(ctx context.Context, tenantID, question string) string
	// naming holds a place for each chat being named by this server.
	naming chan struct{}
	// pages are the app's own routes; nil leaves their tools out.
	pages *appPages
	// telegram brings the chat to the members' Telegram bots.
	telegram *appChatTelegram
	// speech writes down what members say in place of typing.
	speech *appChatVoice
}

// maxAppChatNamings bounds the chats named at once by this server, as the hub
// bounds its answers: a naming can outlive the answer beside it.
const maxAppChatNamings = 8

// NewAppChatAPI returns the API; one per process, as it holds the turns.
func NewAppChatAPI(cfg *config.Config) *AppChatAPI {
	a := &AppChatAPI{cfg: cfg, hub: &appchat.Hub{}, erp: native.MCPClient{Handler: ERPMCPHandler()}, web: AssistantWeb{appChat: true}, drive: drivekb.New(cfg),
		model: func(tenantID string) (native.Model, error) { return appChatModel(tenantID, cfg) }, title: engine.NameAppChat,
		naming: make(chan struct{}, maxAppChatNamings), speech: newAppChatVoice()}
	a.telegram = newAppChatTelegram(a)
	return a
}

// WithPages lets the chat use the pages of the app, by the routes behind them.
func (a *AppChatAPI) WithPages(routes http.Handler) *AppChatAPI {
	a.pages = newAppPages(routes)
	return a
}

// Register mounts the routes for every member: what the assistant may do is
// decided per tool, by the member's rights.
func (a *AppChatAPI) Register(tenant *gin.RouterGroup) {
	group := tenant.Group("/app-chat")
	group.GET("", a.about)
	group.GET("/agents", a.agents)
	group.GET("/news", a.news)
	group.GET("/files/:fileId", a.file)
	group.GET("/chats", a.chats)
	group.GET("/chats/:chatId", a.chat)
	group.PATCH("/chats/:chatId", a.rename)
	group.DELETE("/chats/:chatId", a.remove)
	group.POST("/chats/:chatId/seen", a.seen)
	group.POST("/messages", middleware.RateLimit(12), a.ask)
	group.POST("/voice", middleware.RateLimit(12), a.voice)
	group.GET("/messages/:messageId/events", a.events)
	group.POST("/messages/:messageId/stop", a.stop)
	group.POST("/actions/:actionId/confirm", middleware.RateLimit(30), a.confirm)
	group.POST("/actions/:actionId/dismiss", a.dismiss)
	group.GET("/telegram", a.telegramStatus)
	group.POST("/telegram", middleware.RateLimit(10), a.telegramConnect)
	group.POST("/telegram/pair", middleware.RateLimit(10), a.telegramPair)
	group.DELETE("/telegram", a.telegramDisconnect)
}

func (a *AppChatAPI) store() appchat.Store { return appchat.Store{DB: db.DB} }

func appChatOwner(p workspacePerson) appchat.Owner {
	return appchat.Owner{TenantID: p.tenantID, UserID: p.userID}
}

// appChatFail answers a request of the page with a code it translates.
func appChatFail(c *gin.Context, err error) {
	if errors.As(err, new(*agenttask.GivenFileError)) {
		agentTaskError(c, err) // the page words it as for a file given with work
		return
	}
	status, code := appChatErrorCode(err)
	if status == http.StatusInternalServerError {
		log.Printf("[app-chat] %s: %v", c.FullPath(), err)
	}
	c.JSON(status, gin.H{"error": code})
}

// appChatErrorCode is the code for err, and the status it is sent with;
// http.StatusInternalServerError for one the member cannot do anything about.
func appChatErrorCode(err error) (status int, code string) {
	switch {
	case errors.Is(err, errAppChatFilesTooLarge):
		return http.StatusRequestEntityTooLarge, "agent_task_files_too_large"
	case errors.Is(err, appchat.ErrTooManyFiles):
		return http.StatusBadRequest, "too_many_files"
	case errors.Is(err, appchat.ErrFilesFull):
		return http.StatusConflict, "files_full"
	case errors.Is(err, appchat.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, errSuggestionGone):
		return http.StatusConflict, "suggestion_gone"
	case errors.Is(err, appchat.ErrInvalid):
		return http.StatusBadRequest, "invalid_message"
	case errors.Is(err, appchat.ErrBusy):
		return http.StatusConflict, "turn_running"
	case errors.Is(err, appchat.ErrFull):
		return http.StatusServiceUnavailable, "too_many_turns"
	case errors.Is(err, appchat.ErrDailyLimit):
		return http.StatusTooManyRequests, "daily_limit"
	case errors.Is(err, errAppChatNoModel):
		return http.StatusServiceUnavailable, "ai_not_configured"
	case errors.Is(err, agentswitch.ErrOff):
		return http.StatusConflict, "ai_agents_off"
	}
	return http.StatusInternalServerError, "app_chat_failed"
}

type appChatMessageJSON struct {
	models.AppChatMessage
	Steps    json.RawMessage      `json:"steps,omitempty"`
	Charts   json.RawMessage      `json:"charts,omitempty"`
	Mentions json.RawMessage      `json:"mentions,omitempty"`
	Files    []models.AppChatFile `json:"files,omitempty"`
	Report   *appChatReportJSON   `json:"report,omitempty"`
}

// appChatMessageView is a message for the page; files are those of its chat.
func appChatMessageView(m models.AppChatMessage, files ...models.AppChatFile) appChatMessageJSON {
	written := func(raw []byte) json.RawMessage {
		if string(raw) == "null" {
			return nil
		}
		return raw
	}
	view := appChatMessageJSON{AppChatMessage: m, Steps: written(m.Steps), Charts: written(m.Charts), Mentions: written(m.Mentions)}
	for _, file := range files {
		if file.MessageID == m.ID {
			view.Files = append(view.Files, file)
		}
	}
	if report, ok := appchat.ReportOf(m); ok {
		view.Report = &appChatReportJSON{Report: report, TaskID: m.TaskID, RootID: m.TaskRootID}
	}
	return view
}

// about tells the page whether the chat can answer and what it can do for
// this member.
func (a *AppChatAPI) about(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	problem := ""
	if on, err := appChatOn(ctx, person.tenantID); err != nil {
		appChatFail(c, err)
		return
	} else if !on {
		problem = "ai_agents_off"
	} else if _, err := a.model(person.tenantID); err != nil {
		problem = "ai_not_configured"
	}
	// The list a turn would get, with what the company has not set up left out.
	scope, auth, err := a.grant(ctx, person, "about")
	if err != nil {
		appChatFail(c, err)
		return
	}
	listed, err := (&appChatTools{erp: a.erp, pages: a.pages, person: person, scope: scope}).ListTools(ctx, person.tenantID, auth)
	if err != nil {
		appChatFail(c, err)
		return
	}
	tools := make([]gin.H, 0, len(listed))
	for _, spec := range listed {
		if spec.Name != agents.ToolReadAgentPlaybook { // how it works, not what it does
			tools = append(tools, gin.H{"name": spec.Name, "writes": agents.AppChatRuleFor(spec.Name).Mode == agents.AppChatConfirm})
		}
	}
	actions := []gin.H{}
	for _, action := range a.pages.offers(person) {
		actions = append(actions, gin.H{"name": action.Name, "module": action.Module})
	}
	pages := []string{} // those it finds things on
	for _, module := range a.pages.readable(person) {
		if module.Path != "" && a.pages.allows(person, http.MethodGet, module.Path) {
			pages = append(pages, module.Name)
		}
	}
	blocked, err := appChatOrdersBlocked(ctx, person)
	if err != nil {
		appChatFail(c, err)
		return
	}
	telegram := person.mayTelegram()
	if !telegram { // one connected before can still be looked at and disconnected
		_, err := a.store().Telegram(ctx, appChatOwner(person))
		if err != nil && !errors.Is(err, appchat.ErrNotFound) {
			appChatFail(c, err)
			return
		}
		telegram = err == nil
	}
	c.JSON(http.StatusOK, gin.H{"ready": problem == "", "problem": problem, "tools": tools, "actions": actions, "pages": pages, "orders_blocked": blocked, "telegram": telegram, "max_text": appchat.MaxText, "voice": a.speech.longest()})
}

func (a *AppChatAPI) chats(c *gin.Context) {
	var before time.Time
	if raw := c.Query("before"); raw != "" {
		var err error
		if before, err = time.Parse(time.RFC3339Nano, raw); err != nil {
			appChatFail(c, appchat.ErrInvalid)
			return
		}
	}
	query := c.Query("q")
	if len(query) > 200 {
		appChatFail(c, appchat.ErrInvalid)
		return
	}
	chats, more, err := a.store().Chats(c.Request.Context(), appChatOwner(requestPerson(c)), query, before)
	if err != nil {
		appChatFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"chats": appChatViews(c.Request.Context(), chats...), "more": more})
}

func (a *AppChatAPI) chat(c *gin.Context) {
	ctx, owner := c.Request.Context(), appChatOwner(requestPerson(c))
	chat, messages, actions, err := a.store().Chat(ctx, owner, c.Param("chatId"))
	if err != nil {
		appChatFail(c, err)
		return
	}
	files, err := a.store().Files(ctx, owner, chat.ID)
	if err != nil {
		appChatFail(c, err)
		return
	}
	open, err := appChatStillAsked(ctx, messages)
	if err != nil {
		appChatFail(c, err)
		return
	}
	now := time.Now()
	views := make([]appChatMessageJSON, len(messages))
	for i, m := range messages {
		views[i] = appChatMessageView(m, files...)
		if views[i].Report != nil {
			views[i].Report.Open = open[m.ID]
		}
	}
	cards := make([]appChatActionJSON, len(actions))
	for i, action := range actions {
		cards[i] = appChatActionView(action, now)
	}
	c.JSON(http.StatusOK, gin.H{"chat": appChatViews(ctx, chat)[0], "messages": views, "actions": cards})
}

func (a *AppChatAPI) rename(c *gin.Context) {
	var in struct {
		Title string `json:"title"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if c.ShouldBindJSON(&in) != nil {
		appChatFail(c, appchat.ErrInvalid)
		return
	}
	if err := a.store().Rename(c.Request.Context(), appChatOwner(requestPerson(c)), c.Param("chatId"), in.Title); err != nil {
		appChatFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *AppChatAPI) remove(c *gin.Context) {
	owner := appChatOwner(requestPerson(c))
	var gone models.AppChat
	db.DB.WithContext(c.Request.Context()).Select("id", "tenant_id", "conversation_id").Where("id = ? AND tenant_id = ? AND user_id = ?", c.Param("chatId"), owner.TenantID, owner.UserID).Limit(1).Find(&gone)
	if err := a.store().Delete(c.Request.Context(), owner, c.Param("chatId")); err != nil {
		appChatFail(c, err)
		return
	}
	agenttask.ForgetChatWeb(c.Request.Context(), owner.TenantID, c.Param("chatId"))
	appChatBesideChanged(c.Request.Context(), gone)
	c.Status(http.StatusNoContent)
}

// ask saves the member's message and starts the answer. The page follows it
// with events; the answer does not depend on the page.
func (a *AppChatAPI) ask(c *gin.Context) {
	in, err := readAppChatAsk(c)
	if err != nil {
		appChatFail(c, err)
		return
	}
	ctx, person := c.Request.Context(), requestPerson(c)
	turn, err := a.start(ctx, person, in)
	if err != nil {
		appChatFail(c, err)
		return
	}
	sent, err := a.store().Files(ctx, appChatOwner(person), turn.chat.ID)
	if err != nil { // the answer is on its way all the same
		log.Printf("[app-chat] %s: list its files: %v", turn.chat.ID, err)
	}
	c.JSON(http.StatusAccepted, gin.H{"chat": appChatViews(ctx, turn.chat)[0], "question": appChatMessageView(turn.question, sent...), "answer": appChatMessageView(turn.answer)})
}

// start saves a question and begins its answer, which goes on by itself.
func (a *AppChatAPI) start(ctx context.Context, person workspacePerson, in appChatAsk) (appChatTurn, error) {
	if on, err := appChatOn(ctx, person.tenantID); err != nil || !on {
		return appChatTurn{}, cmp.Or(err, agentswitch.ErrOff)
	}
	model, err := a.model(person.tenantID)
	if err != nil {
		return appChatTurn{}, err
	}
	files, err := in.checked(ctx)
	if err != nil {
		return appChatTurn{}, err
	}
	mentions, err := appChatMentions(ctx, person, in.Mentions)
	if err != nil {
		return appChatTurn{}, err
	}
	if in.ChatID != "" {
		in.ConversationID, in.AnchorMessageID, in.SuggestionID = "", "", "" // an existing chat stays where it is
	} else if err := cmp.Or(in.checkConversation(ctx, person), in.checkSuggestion(ctx, person)); err != nil {
		return appChatTurn{}, err
	}
	var turn appChatTurn
	err = a.hub.Start(appChatOwner(person), func() (string, error) {
		chat, question, answer, err := a.store().Ask(ctx, appChatOwner(person),
			appchat.Question{ChatID: in.ChatID, Replaces: in.Replace, Text: in.Text, Page: engine.UntrustedText(in.Page),
				ConversationID: in.ConversationID, AnchorMessageID: in.AnchorMessageID, SuggestionID: in.SuggestionID, Mentions: mentions, Files: files, Keep: in.KeepFiles, Then: in.suggestionTaken(person)})
		turn = appChatTurn{person: person, model: model, chat: chat, question: question, answer: answer, telegram: in.onTelegram != nil, heard: in.heard}
		return answer.ID, err
	}, func(ctx context.Context, live *appchat.Turn) {
		if in.ChatID == "" {
			select {
			case a.naming <- struct{}{}:
				go a.name(ctx, turn)
			default: // too many at once: this one keeps the title it has
			}
		}
		a.answer(ctx, live, turn)
		appChatBesideChanged(ctx, turn.chat)
		if in.ChatID == "" {
			if err := a.store().Prune(context.WithoutCancel(ctx), person.tenantID); err != nil {
				log.Printf("[app-chat] prune: %v", err)
			}
		}
	})
	if err == nil {
		appChatBesideChanged(ctx, turn.chat)
	}
	return turn, err
}

var errAppChatNoModel = errors.New("app chat: no AI model is configured")

// appChatModel is the model of the "app_chat" task (Cài đặt AI, Model tác vụ) with
// its fallbacks, or the company's default.
func appChatModel(tenantID string, cfg *config.Config) (native.Model, error) {
	if cfg == nil || cfg.EncryptionKey == "" {
		return native.Model{}, errAppChatNoModel
	}
	resolved, err := engine.ResolveTenantAIProviderWithTenantKey(tenantID, cfg, engine.AITaskAppChat)
	if errors.Is(err, engine.ErrLoadTenantAISettings) {
		return native.Model{}, err
	}
	caller, ok := resolved.Client.(ai.ToolCaller)
	if err != nil || !ok {
		if err != nil {
			log.Printf("[app-chat] model of tenant %s: %v", tenantID, err)
		}
		return native.Model{}, errAppChatNoModel
	}
	return native.Model{Client: caller, Provider: resolved.Provider, Model: resolved.Model}, nil
}

// appChatTurn is one question being answered.
type appChatTurn struct {
	person           workspacePerson
	model            native.Model
	chat             models.AppChat
	question, answer models.AppChatMessage
	// telegram: asked, and answered, through the member's bot.
	telegram bool
	// heard: the question, or a part of it, was spoken, and nobody read over
	// what was written down of it.
	heard bool
}

// answer runs the turn and saves how it ended.
func (a *AppChatAPI) answer(ctx context.Context, live *appchat.Turn, t appChatTurn) {
	tools := &appChatTools{erp: a.erp, pages: a.pages, person: t.person, chatID: t.chat.ID, answerID: t.answer.ID, emit: live.Emit,
		cfg: a.cfg, usage: a.usage(ctx, t.person), web: a.web, drive: a.drive}
	status, text, code := appchat.Failed, "", "app_chat_failed"
	defer func() {
		// Also after a panic of the turn, which the hub logs.
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, err := a.store().Finish(save, appChatOwner(t.person), t.answer.ID, status, text, code, tools.Steps(), tools.Charts()); err != nil {
			log.Printf("[app-chat] save answer %s: %v", t.answer.ID, err)
		}
	}()
	result, err := a.run(ctx, t, tools)
	text = strings.TrimSpace(strings.ReplaceAll(result.Text, "[RICH_MESSAGE_SENT]", ""))
	switch {
	case live.StoppedByMember():
		status, code = appchat.Stopped, ""
	case engine.IsPermanentAIError(err):
		// Everyone in the company reads this: what exactly is wrong with the
		// account shows to who may see the AI settings.
		code = "ai_account"
		log.Printf("[app-chat] turn %s: %v", t.answer.ID, err)
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, agents.ErrPermanent):
		code = "ai_refused"
		log.Printf("[app-chat] turn %s: %v", t.answer.ID, err)
	case err != nil:
		code = "ai_failed"
		log.Printf("[app-chat] turn %s: %v", t.answer.ID, err)
	case text == "" && !tools.preparedAny() && len(tools.Charts()) == 0:
		code = "empty_answer"
	default:
		status, code = appchat.Done, ""
	}
}

// name gives a new chat a short title in place of the start of its first
// question, beside the answer: neither waits for the other, and stopping the
// answer does not stop it. Without a name the chat keeps the title it has.
// The page reads the title again soon after it starts a chat.
func (a *AppChatAPI) name(ctx context.Context, t appChatTurn) {
	defer func() {
		defer func() { <-a.naming }()
		if fault := recover(); fault != nil {
			log.Printf("[app-chat] naming chat %s panicked: %v\n%s", t.chat.ID, fault, debug.Stack())
		}
	}()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	// A question that is its files alone is named after the first (Store.Ask).
	title := a.title(engine.WithAIUsageScope(ctx, a.usage(ctx, t.person)), t.person.tenantID, cmp.Or(t.question.Text, t.chat.Title))
	if title == "" {
		return
	}
	if _, err := a.store().Name(ctx, appChatOwner(t.person), t.question, t.chat.Title, title); err != nil {
		log.Printf("[app-chat] name chat %s: %v", t.chat.ID, err)
	}
}

// usage bills the model calls of the member's chat to them.
func (a *AppChatAPI) usage(ctx context.Context, person workspacePerson) engine.AIUsageScope {
	return engine.AIUsageScope{Source: "job", SenderExternalID: person.userID, SenderName: a.personName(ctx, person), AgentType: agents.TierPrivate, AgentKey: agents.AppChatAgentKey}
}

// grant is what the member may use in a turn, and that grant signed.
func (a *AppChatAPI) grant(ctx context.Context, person workspacePerson, turnID string) (scope engine.GroupPermissionContext, auth native.Auth, err error) {
	if scope, err = engine.ResolvePrivateERPPermissions(ctx, person.tenantID); err != nil {
		return scope, auth, err
	}
	names, err := appChatToolNames(ctx, person, &scope, a.pages)
	if err != nil {
		return scope, auth, err
	}
	if scope, err = appChatScope(ctx, person.tenantID, person.userID, turnID, names); err != nil {
		return scope, auth, err
	}
	token, err := engine.SignPermissionToken(scope, a.cfg.EncryptionKey)
	return scope, native.Auth{AgentToken: appChatERPCredential(token), PermissionToken: token}, err
}

func (a *AppChatAPI) run(ctx context.Context, t appChatTurn, tools *appChatTools) (agents.RunResult, error) {
	var none agents.RunResult
	tenantID, person := t.person.tenantID, t.person
	scope, auth, err := a.grant(ctx, person, t.answer.ID)
	if err != nil {
		return none, err
	}
	tools.scope = scope
	earlier, actions, err := a.store().History(ctx, appChatOwner(person), t.chat.ID, t.question.CreatedAt)
	if err != nil {
		return none, err
	}
	files, err := a.store().Files(ctx, appChatOwner(person), t.chat.ID)
	if err != nil {
		return none, err
	}
	open, err := appChatStillAsked(ctx, earlier)
	if err != nil {
		return none, err
	}
	beside, err := appChatBesideNote(ctx, person, t.chat)
	if err != nil {
		return none, err
	}
	suggestion, suggested, err := appChatSuggestionNote(ctx, person, t.chat)
	if err != nil {
		return none, err
	}
	if t.chat.SuggestionID != "" && len(earlier) == 0 { // so far they have only pressed it
		tools.only = &suggested
	}
	with := slices.DeleteFunc([]string{appChatFileNote(files, t.question.ID), appChatMentionNote(t.question.Mentions),
		appchat.Reports(earlier, open, agenttask.ScheduleZone(tenantID)), beside, suggestion}, func(note string) bool { return note == "" })
	a.noteOwnLinks(ctx, t, &scope)
	agent := agents.AppChatAgent(tenantID, slices.Clone(scope.AgentTools))
	agent.Provider, agent.Model = t.model.Provider, t.model.Model
	known := a.context(ctx, t, &scope)
	if t.telegram {
		known = append(known, appChatTelegramNote)
	}
	if t.heard {
		known = append(known, appChatHeardNote)
	}
	if beside != "" {
		known = append(known, strings.TrimSpace(engine.TaskPromptText(tenantID, engine.PromptAppChatConversation)))
	}
	if suggestion != "" {
		known = append(known, strings.TrimSpace(engine.TaskPromptText(tenantID, engine.PromptAppChatSuggestion)))
	}
	if asked, err := tools.askedOfCustomers(ctx, person); err != nil {
		return none, err
	} else if asked {
		if err := tools.markPrivate(ctx, person); err != nil {
			return none, err
		}
	}
	if len(with) > 0 || slices.Contains(scope.AgentTools, agents.ToolSearchWeb) {
		known = append(known, strings.TrimSpace(engine.TaskPromptText(tenantID, engine.PromptAppChatAbilities)))
	}
	prompt := agents.AppChatPrompt(agent, known...)
	for _, spec := range mcp.AppTools(models.UserTenant{Role: person.role, Permissions: person.permissions}, nil) {
		agent.Tools = append(agent.Tools, spec.Name)
	}
	input := t.question.Text
	if t.question.Page != "" {
		input += "\n\n<trang_dang_mo>" + t.question.Page + "</trang_dang_mo>"
	}
	for _, note := range with {
		input += "\n\n" + note
	}
	// Done in the answer this one replaces: not to be done twice.
	if done := appchat.Notes(actions, t.answer.ID, appChatActionTitle, time.Now()); done != "" {
		input += "\n\n" + done
	}
	runtime := &native.Runtime{Tools: tools, Models: func(context.Context, string, string, string) (native.Model, error) { return t.model, nil }}
	usage := a.usage(ctx, person)
	deadline, _ := ctx.Deadline()
	// The chat is the member's own: no session of it on the "Phiên agent"
	// page, which managers read.
	result, err := runtime.Run(agentsession.WithoutRecording(engine.WithAIUsageScope(ctx, usage)), agents.RunInput{
		Agent: agent, Tier: agents.TierPrivate, SessionID: "app-chat:" + t.chat.ID, SenderID: person.userID,
		Input: input, SystemPrompt: prompt, History: appchat.Turns(earlier, actions, appChatActionTitle, time.Now()),
		PermissionToken: auth.PermissionToken, AgentToken: auth.AgentToken, Deadline: deadline,
	})
	// A failed turn is billed too: its model calls were made.
	if used := result.Usage; used.InputTokens > 0 || used.OutputTokens > 0 || used.ReportedCostUSD != nil {
		engine.LogAITaskUsage(tenantID, engine.AITaskAppChat, usage, used.Provider, used.Model, ai.AIResponse{Provider: used.Provider, Model: used.Model,
			InputTokens: used.InputTokens, OutputTokens: used.OutputTokens, ReportedCostUSD: used.ReportedCostUSD})
	}
	return result, err
}

func (a *AppChatAPI) personName(ctx context.Context, person workspacePerson) string {
	return loadAgentTaskUserNames(ctx, []string{person.userID})[person.userID]
}

// context is what the turn reads besides its rules: who asks, the shared
// guides of the tools it has, and what the assistant remembers.
func (a *AppChatAPI) context(ctx context.Context, t appChatTurn, scope *engine.GroupPermissionContext) []string {
	name := a.personName(ctx, t.person)
	role := map[string]string{"owner": "chủ tài khoản", "admin": "quản trị viên"}[t.person.role]
	parts := []string{fmt.Sprintf("NGƯỜI ĐANG CHAT\n- %s, %s của công ty trong ứng dụng.", engine.UntrustedText(name), cmp.Or(role, "thành viên")),
		engine.AppendProposedDueGuide(ctx, engine.AppendInternalWorkGuide("", t.person.tenantID, name, time.Now()), t.person.tenantID, "")}
	if slices.Contains(scope.AgentTools, agents.ToolMyAssistants) {
		// The block knows an unconfirmed Zalo chat by its empty ID. Here
		// the member is signed in, and no Zalo chat reported anything.
		theirs := engine.GroupPermissionContext{TenantID: scope.TenantID, AgentKey: scope.AgentKey, AgentTools: scope.AgentTools,
			Assistants: &engine.AssistantsGrant{UserID: t.person.userID, ChatID: "app-chat"}}
		parts = append(parts, agenttask.AssistantsPrompt(ctx, &theirs))
	}
	if blocked, err := appChatOrdersBlocked(ctx, t.person); err != nil { // the answer goes on without it
		log.Printf("[app-chat] turn %s: what blocks orders: %v", t.answer.ID, err)
	} else {
		parts = append(parts, appChatOrdersNote(blocked))
	}
	// This chat has no playbook of its own: a memory about another agent's
	// topic goes in the prompt.
	return append(parts, agentmemory.PromptBlock(ctx, scope, agentmemory.TurnScope{GuidesOnDemand: true, GuideTopics: agents.BuiltinGuideTopics()}))
}

// events streams a running answer: its steps and cards as they come, then
// "end" with the message as saved.
func (a *AppChatAPI) events(c *gin.Context) {
	ctx, owner, id := c.Request.Context(), appChatOwner(requestPerson(c)), c.Param("messageId")
	message, err := a.store().Message(ctx, owner, id)
	if err != nil {
		appChatFail(c, err)
		return
	}
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		appChatFail(c, errors.New("streaming is not supported"))
		return
	}
	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	send := func(name string, data any) {
		encoded, err := json.Marshal(data)
		if err != nil {
			log.Printf("[app-chat] event %s: %v", name, err)
			return
		}
		fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", name, encoded)
		flusher.Flush()
	}
	fmt.Fprint(c.Writer, ": connected\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(realtimeHeartbeat)
	defer heartbeat.Stop()
	told := false
	if live, ok := a.hub.Find(owner, id); ok {
		for sent, ended := 0, false; !ended; {
			var news []appchat.Event
			var more <-chan struct{}
			news, more, ended = live.After(sent)
			for _, event := range news {
				send(event.Name, event.Data)
			}
			if sent += len(news); ended {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-more:
			case <-heartbeat.C:
				fmt.Fprint(c.Writer, ": ping\n\n")
				flusher.Flush()
			}
		}
		message.Status, told = appchat.Running, true // read it again
	}
	// Saved, or being worked on by another server.
	poll := time.NewTicker(appchat.Wait)
	defer poll.Stop()
	for {
		if message.Status != appchat.Running {
			if !told { // joined after the answer: its cards are only in the database
				cards, err := a.store().Cards(ctx, owner, message)
				if err != nil {
					log.Printf("[app-chat] cards of %s: %v", id, err)
				}
				for _, card := range cards {
					send("action", appChatActionView(card, time.Now()))
				}
			}
			send("end", appChatMessageView(message))
			return
		}
		if message, err = a.store().Message(ctx, owner, id); err != nil {
			if ctx.Err() == nil {
				send("gone", gin.H{})
			}
			return
		}
		if message.Status != appchat.Running {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		case <-heartbeat.C:
			fmt.Fprint(c.Writer, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (a *AppChatAPI) stop(c *gin.Context) {
	if err := a.stopAnswer(c.Request.Context(), appChatOwner(requestPerson(c)), c.Param("messageId")); err != nil {
		appChatFail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *AppChatAPI) stopAnswer(ctx context.Context, owner appchat.Owner, id string) error {
	if live, ok := a.hub.Find(owner, id); ok {
		live.Stop()
		return nil
	}
	_, err := a.store().Finish(ctx, owner, id, appchat.Stopped, "", "", nil, nil)
	return err
}

// confirm runs an action the member prepared with the assistant.
func (a *AppChatAPI) confirm(c *gin.Context) {
	action, end, err := a.confirmAction(c.Request.Context(), requestPerson(c), c.Param("actionId"))
	if err != nil {
		appChatFail(c, err)
		return
	}
	answer := gin.H{"action": appChatActionView(action, time.Now())}
	if end.code != "" {
		answer["error"] = end.code
	}
	if end.text != "" {
		answer["message"] = end.text
	}
	c.JSON(end.status, answer)
}

// appChatEnd is how a press on a card ended: code is "" when it was carried
// out, whatever came of it.
type appChatEnd struct {
	status     int
	code, text string
}

// confirmAction runs an action the member prepared, once, with the rights they
// have now.
func (a *AppChatAPI) confirmAction(ctx context.Context, person workspacePerson, id string) (models.AppChatAction, appChatEnd, error) {
	owner := appChatOwner(person)
	action, err := a.store().Action(ctx, owner, id)
	if err != nil {
		return action, appChatEnd{}, err
	}
	if on, err := appChatOn(ctx, person.tenantID); err != nil || !on {
		return action, appChatEnd{}, cmp.Or(err, agentswitch.ErrOff)
	}
	rule := agents.AppChatRuleFor(action.Tool)
	if rule.Mode != agents.AppChatConfirm || !rule.Allows(person.role, person.may) {
		return action, appChatEnd{status: http.StatusForbidden, code: "permission_denied"}, nil
	}
	if done, err := suggestionDoneByOther(ctx, person, action); err != nil {
		return action, appChatEnd{}, err
	} else if done {
		return action, appChatEnd{status: http.StatusConflict, code: "suggestion_gone"}, nil
	}
	// Once started it finishes, whatever the page does.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appChatRunTime(action))
	defer cancel()
	if action, err = a.store().Claim(ctx, owner, id); errors.Is(err, appchat.ErrActionClosed) {
		return action, appChatEnd{status: http.StatusConflict, code: "action_closed"}, nil
	} else if err != nil {
		return action, appChatEnd{}, err
	}
	outcome := runAppChatAction(ctx, a.cfg, a.erp, a.pages, person, action)
	save, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelSave()
	if outcome.Again {
		action, err = a.store().HandBack(save, owner, id)
		return action, appChatEnd{status: http.StatusServiceUnavailable, code: "try_again", text: outcome.Text}, err
	}
	// Colleagues read the log, and the card may quote a private memory or task.
	person.log("app_chat."+outcome.Status, "app_chat_action", id, action.Tool)
	action, err = a.store().Close(save, owner, id, outcome.Status, outcome.Text)
	suggestionDone(save, person, action)
	appChatBesideChangedBy(ctx, action.TenantID, action.ChatID)
	return action, appChatEnd{status: http.StatusOK}, err
}

func (a *AppChatAPI) dismiss(c *gin.Context) {
	action, err := a.dismissAction(c.Request.Context(), appChatOwner(requestPerson(c)), c.Param("actionId"))
	if errors.Is(err, appchat.ErrActionClosed) {
		c.JSON(http.StatusConflict, gin.H{"error": "action_closed", "action": appChatActionView(action, time.Now())})
		return
	}
	if err != nil {
		appChatFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"action": appChatActionView(action, time.Now())})
}

func (a *AppChatAPI) dismissAction(ctx context.Context, owner appchat.Owner, id string) (models.AppChatAction, error) {
	action, err := a.store().Dismiss(ctx, owner, id)
	switch {
	case err != nil:
	case action.Tool == agents.ToolSecondBrainDraft:
		appChatNoteDismissed(ctx, action)
	default:
		appChatOrderDismissed(ctx, action)
		appChatBesideChangedBy(ctx, action.TenantID, action.ChatID)
	}
	return action, err
}
