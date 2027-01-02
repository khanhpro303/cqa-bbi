package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/mcp"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/worksuggest"
)

// The AI of "Đề xuất hôm nay" looks through the app with the reading tools of
// the in-app chat (appChatTools), as the person it looks for. It asks nobody
// and nobody reads along, so it gets less than that chat: nothing that writes
// or prepares, nothing of one person's own (agents.ReadsForLook,
// appPageModule.NotForLook), and of the chats only those with customers
// (db.Reach).

const (
	// lookReads bounds the tools of a round. The round goes on without them: it
	// still has to say what it suggests.
	lookReads = 14
	// lookCalls is that with room for suggesting, and for doing it over.
	lookCalls = lookReads + 8
	// lookResult bounds what one tool gives and lookText what all of them do: a
	// round keeps every one, and sends them along with every call.
	lookResult = 10_000
	lookText   = 80_000
	// lookLast is how long before its end a round stops to look and says what it
	// has.
	lookLast = 75 * time.Second
	// Of every page at the beginning.
	glanceRows = "5"
	glanceSize = 5_000
	glanceLong = "too_long"
)

// workSuggestionExplore is worksuggest.Explore.
func workSuggestionExplore(cfg *config.Config) worksuggest.Explore {
	return func(ctx context.Context, round worksuggest.Round) (string, error) {
		chat := servedAppChat.Load()
		if chat == nil {
			return "", errors.New("the in-app chat is not served here")
		}
		model, err := workSuggestionModel(round.Person.TenantID, cfg)
		if err != nil {
			return "", err
		}
		return chat.look(ctx, round, model)
	}
}

// workSuggestionModel is the model of the task (Model tác vụ), with the
// company's own key. Tests answer in its place.
var workSuggestionModel = func(tenantID string, cfg *config.Config) (native.Model, error) {
	resolved, err := engine.ResolveTenantAIProviderWithTenantKey(tenantID, cfg, engine.PromptWorkSuggestions)
	if errors.Is(err, engine.ErrLoadTenantAISettings) {
		return native.Model{}, err
	}
	if err != nil {
		return native.Model{}, fmt.Errorf("%w: %w", worksuggest.ErrNoAI, err)
	}
	caller, ok := resolved.Client.(ai.ToolCaller)
	if !ok {
		return native.Model{}, fmt.Errorf("%w: %s cannot call tools", worksuggest.ErrNoAI, resolved.Provider)
	}
	return native.Model{Client: caller, Provider: resolved.Provider, Model: resolved.Model}, nil
}

// look runs one round.
func (a *AppChatAPI) look(ctx context.Context, round worksuggest.Round, model native.Model) (string, error) {
	tenantID := round.Person.TenantID
	tools, auth, err := a.lookTools(ctx, round)
	if err != nil {
		return "", err
	}
	usage := engine.AIUsageScope{Source: "job", AgentType: agents.TierPrivate}
	// Every call is billed at once, so that the next one knows what is left.
	model.Client = lookModel{ToolCaller: model.Client, provider: model.Provider, model: model.Model, tenantID: tenantID, usage: usage, budget: round.Budget, asked: tools.asked, done: tools.done.Load}
	agent := agents.AppChatAgent(tenantID, append(slices.Clone(tools.chat.scope.AgentTools), agents.ToolSuggestWork))
	agent.Provider, agent.Model, agent.Options.MaxToolCalls = model.Provider, model.Model, lookCalls
	for _, spec := range mcp.AppTools(models.UserTenant{Role: round.Person.Role, Permissions: round.Person.Permissions}, nil) {
		agent.Tools = append(agent.Tools, spec.Name)
	}
	deadline, _ := ctx.Deadline()
	runtime := &native.Runtime{Tools: tools, Models: func(context.Context, string, string, string) (native.Model, error) { return model, nil }}
	// What it reads is somebody's own data: no session of it on the "Phiên
	// agent" page.
	result, err := runtime.Run(agentsession.WithoutRecording(engine.WithAIUsageScope(ctx, usage)), agents.RunInput{
		Agent: agent, Tier: agents.TierPrivate, SessionID: tools.chat.scope.TurnID, SenderID: round.Person.UserID,
		Input: round.Input, SystemPrompt: round.System, PermissionToken: auth.PermissionToken, AgentToken: auth.AgentToken, Deadline: deadline,
	})
	return result.Text, err
}

// lookTools are the tools of a round, and what signs for them.
func (a *AppChatAPI) lookTools(ctx context.Context, round worksuggest.Round) (*lookTools, native.Auth, error) {
	var none native.Auth
	// Their mail signs the calls of the pages.
	real, err := appChatPerson(ctx, appchat.Owner{TenantID: round.Person.TenantID, UserID: round.Person.UserID})
	if err != nil {
		return nil, none, err
	}
	person := lookPerson(round.Person)
	person.email = real.email
	scope, err := engine.ResolvePrivateERPPermissions(ctx, person.tenantID)
	if err != nil {
		return nil, none, err
	}
	names, err := appChatToolNames(ctx, person, &scope, a.pages)
	if err != nil {
		return nil, none, err
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !round.App || !agents.ReadsForLook(name) })
	if scope, err = appChatScope(ctx, person.tenantID, person.userID, "look-"+pkg.NewUUID(), names); err != nil {
		return nil, none, err
	}
	token, err := engine.SignPermissionToken(scope, a.cfg.EncryptionKey)
	if err != nil {
		return nil, none, err
	}
	return &lookTools{round: round, chat: &appChatTools{erp: a.erp, pages: a.pages, person: person, scope: scope, emit: func(string, any) {}, cfg: a.cfg}},
		native.Auth{AgentToken: appChatERPCredential(token), PermissionToken: token}, nil
}

func lookPerson(p worksuggest.Person) workspacePerson {
	return workspacePerson{agentTaskGrant: agentTaskGrant{role: p.Role, permissions: p.Permissions}, tenantID: p.TenantID, userID: p.UserID}
}

// lookModel is the model of a round: it answers while the day's budget lasts,
// and is not asked for a closing word once it has suggested.
type lookModel struct {
	ai.ToolCaller
	provider, model string
	tenantID        string
	usage           engine.AIUsageScope
	budget          func(ctx context.Context) (spent, budget float64, err error)
	asked           func(spent float64)
	done            func() bool
}

func (m lookModel) ChatWithTools(ctx context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
	if m.done() {
		return ai.ToolChatResponse{AIResponse: ai.AIResponse{Content: "xong"}, Message: ai.ToolChatMessage{Role: ai.RoleAssistant, Text: "xong"}}, nil
	}
	spent, budget, err := m.budget(ctx)
	if err != nil {
		return ai.ToolChatResponse{}, err
	}
	if spent >= budget {
		return ai.ToolChatResponse{}, worksuggest.ErrSpent
	}
	m.asked(spent)
	resp, err := m.ToolCaller.ChatWithTools(ctx, req)
	engine.LogAITaskUsage(m.tenantID, engine.PromptWorkSuggestions, m.usage, m.provider, m.model, resp.AIResponse)
	return resp, err
}

// lookTools serve one round. What a tool answers goes on the round's trail, and
// to the model with the code it is there by.
type lookTools struct {
	chat  *appChatTools
	round worksuggest.Round

	mu          sync.Mutex
	reads, text int
	// What was spent before the latest call of the model, and what the dearest
	// call of the round came to.
	before, dearest float64
	// done: what it suggested is taken, and the round over.
	done atomic.Bool
}

var _ native.ToolServer = (*lookTools)(nil)

func (l *lookTools) asked(spent float64) {
	l.mu.Lock()
	l.before = spent
	l.mu.Unlock()
}

// modules are the pages it finds things on.
func (l *lookTools) modules() []appPageModule {
	return slices.DeleteFunc(l.chat.pages.readable(l.chat.person), func(m appPageModule) bool { return m.NotForLook != "" })
}

// ListTools lists the reading tools, when it may look things up, and the one to
// suggest with.
func (l *lookTools) ListTools(ctx context.Context, tenantID string, auth native.Auth) ([]ai.ToolSpec, error) {
	texts := engine.LoadToolTexts(ctx, tenantID)
	suggest := lookSuggestTool(texts)
	if !l.round.App {
		return []ai.ToolSpec{suggest}, nil
	}
	listed, err := l.chat.ListTools(ctx, tenantID, auth)
	if err != nil {
		return nil, err
	}
	modules := l.modules()
	out := []ai.ToolSpec{suggest}
	for _, spec := range listed {
		switch spec.Name {
		case agents.ToolAppFind:
			if len(modules) == 0 {
				continue
			}
			spec = appPageFindTool(texts, modules)
		case agents.ToolInternalWorkFind:
			if l.together() {
				spec.Parameters = withoutProperty(spec.Parameters, "mine")
			}
		}
		out = append(out, spec)
	}
	return out, nil
}

// together: it looks for the managers, and nothing is one person's.
func (l *lookTools) together() bool { return l.round.Person.Role == "admin" }

// lookSuggestTool takes the suggestions: worksuggest.Round.Suggest reads them.
func lookSuggestTool(texts engine.ToolTexts) ai.ToolSpec {
	text := func(about string) map[string]any { return map[string]any{"type": "string", "description": about} }
	list := func(about string, of map[string]any) map[string]any {
		return map[string]any{"type": "array", "description": about, "items": of}
	}
	object := func(required []string, properties map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	return ai.ToolSpec{Name: agents.ToolSuggestWork, Description: texts.Text(engine.PromptToolSuggestWork, nil), Parameters: object([]string{"suggestions"}, map[string]any{
		"suggestions": list("Việc có ích nhất đặt trước. Không có gì đáng đề xuất thì [].", object([]string{"title", "why", "todo", "because"}, map[string]any{
			"same_as": text("Mã trong suggested khi đây là chuyện cũ tiếp diễn."),
			"title":   text("Việc nên làm, một câu ngắn."),
			"why":     text("Bạn thấy gì và làm việc này đỡ được gì, một hai câu, có số thì nêu số."),
			"todo":    text("Làm gì, viết như lời nhờ."),
			"tool":    text("Tên mục trong tools làm được việc này. Không có mục nào thì bỏ trống."),
			"at":      text("Ngày giờ của việc theo dạng YYYY-MM-DD HH:MM, bỏ trống khi không rõ."),
			"sure":    map[string]any{"type": "boolean", "description": "false khi chưa chắc."},
			"because": list("Những chỗ đề xuất dựa vào.", object([]string{"source"}, map[string]any{
				"source": text("Mã bạn đã được xem: M1 là tin trong groups, L1 là trang trong app hoặc kết quả công cụ."),
				"id":     text("id của đúng mục trong kết quả đó (tin nhắn, hội thoại, khiếu nại...), nếu có."),
				"saw":    text("Với mã L: một câu nói bạn thấy gì ở đó, có số thì nêu số."),
			})),
		})),
		"settled": list("Mã trong suggested mà điều vừa xem cho thấy đã xong.", map[string]any{"type": "string"}),
		"note":    text("Một hai câu ghi cho lần xem sau: việc gì đang diễn ra, việc gì lặp lại."),
		"more":    text("Nếu còn chỗ đáng xem mà vòng này chưa kịp: muốn xem gì tiếp và vì sao. Đã xem đủ thì bỏ trống."),
	})}
}

// CallTool takes the suggestions, or reads.
func (l *lookTools) CallTool(ctx context.Context, tenantID string, auth native.Auth, name string, raw json.RawMessage) (native.ToolResult, error) {
	if name == agents.ToolSuggestWork {
		text, failed, done := l.round.Suggest(raw)
		l.done.Store(done)
		return native.ToolResult{Text: text, IsError: failed}, nil
	}
	if over, err := l.over(ctx); err != nil || over != "" {
		return appChatResult(gin.H{"error": "stop_looking", "message": over + " Gọi suggest_work ngay với những gì đã thấy."}, true), err
	}
	args := map[string]json.RawMessage{}
	if len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
		return appChatResult(gin.H{"error": "invalid_arguments"}, true), nil
	}
	source, result, err := l.read(ctx, tenantID, auth, name, args)
	if err != nil || result.IsError {
		return result, err
	}
	// What a person taught for themselves comes along with a result, and is not
	// for everyone a suggestion is for.
	source.Text = agentmemory.WithoutAddendum(result.Text)
	if text := []rune(source.Text); len(text) > lookResult {
		source.Text = string(text[:lookResult]) + "\n(còn nữa: lọc hẹp hơn để xem tiếp)"
	}
	l.mu.Lock()
	l.text += len([]rune(source.Text))
	l.mu.Unlock()
	result.Text = "[" + l.round.Trail.Add(source) + "] " + source.Title + "\n" + source.Text
	return result, nil
}

// over says why the round is to stop looking, "" while it may go on.
func (l *lookTools) over(ctx context.Context) (string, error) {
	l.mu.Lock()
	l.reads++
	over := l.reads > lookReads || l.text > lookText
	l.mu.Unlock()
	if over {
		return "Đã hết lượt tra của vòng này.", nil
	}
	if end, ok := ctx.Deadline(); ok && time.Until(end) < lookLast {
		return "Sắp hết giờ của vòng này.", nil
	}
	spent, budget, err := l.round.Budget(ctx)
	if err != nil {
		return "", err
	}
	// Each call sends all it has read again. There has to be enough left for the
	// one that suggests, and for putting that right, or the day's money is gone
	// with nothing said.
	l.mu.Lock()
	l.dearest = max(l.dearest, spent-l.before)
	left := budget - spent - 2*l.dearest
	l.mu.Unlock()
	if left <= 0 || spent >= budget*worksuggest.Near {
		return "Sắp chạm mức chi của hôm nay.", nil
	}
	return "", nil
}

// read answers one tool as the in-app chat does, and says which page that is.
func (l *lookTools) read(ctx context.Context, tenantID string, auth native.Auth, name string, args map[string]json.RawMessage) (worksuggest.Source, native.ToolResult, error) {
	source := worksuggest.Source{Title: appChatToolWord(name)}
	if mcp.IsAppTool(name) {
		source.Title, source.Page, source.Customers = mcp.AppToolPage(name)
		source = appPageSource(source)
		raw, err := json.Marshal(args)
		if err != nil {
			return source, native.ToolResult{}, err
		}
		text, failed := mcp.CallLookTool(ctx, tenantID, l.chat.person.userID, name, raw)
		return source, native.ToolResult{Text: text, IsError: failed}, nil
	}
	real, allowed, err := l.chat.live(ctx, name)
	if err != nil {
		return source, native.ToolResult{}, err
	}
	if !allowed {
		return source, appChatResult(gin.H{"error": "tool_not_allowed"}, true), nil
	}
	switch name {
	case agents.ToolAppFind:
		reach, err := db.LoadReach(db.DB.WithContext(ctx), tenantID)
		if err != nil {
			return source, native.ToolResult{}, err
		}
		body, err := l.chat.pages.findIn(ctx, l.chat.person, l.modules(), args, func(module appPageModule, row appPageRow) bool {
			return module.Chat == nil || reach.Subject(module.Chat(row))
		})
		if err != nil {
			return source, appChatResult(appChatRefusalBody(name, appPageRefusal(err)), true), nil
		}
		delete(body, "actions") // it presses nothing
		if module, ok := findAppPageModule(fmt.Sprint(body["module"])); ok {
			source = appPageSource(worksuggest.Source{Title: module.Name, Page: module.Page})
		}
		return source, appChatResult(body, false), nil
	case agents.ToolAppRead:
		if m, ok := findAppReadModule(args["module"]); ok {
			source = appPageSource(worksuggest.Source{Title: m.title, Page: m.page})
		}
	case agents.ToolInternalWorkFind:
		source.Page = "chat-memory?tab=internal-work"
		source = appPageSource(source)
		if l.together() {
			delete(args, "mine")
		}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return source, native.ToolResult{}, err
	}
	result, _, here, err := l.chat.serve(ctx, tenantID, auth, real, name, args, raw)
	if !here {
		result, err = l.chat.erp.CallTool(ctx, tenantID, auth, name, raw)
	}
	return source, result, err
}

// appPageSource is the source as the page it is of, whichever tool read it: by
// the name people know that page by, as the in-app chat names it where it finds
// things or reads its numbers, and whether customers' words are on it.
func appPageSource(s worksuggest.Source) worksuggest.Source {
	if s.Page == "" {
		return s
	}
	for _, m := range appPageModules {
		if m.Page == s.Page {
			s.Title, s.Customers = appChatWordOf(s.Title, "apc_m_"+m.Name), s.Customers || m.Customers
			return s
		}
	}
	for _, m := range appReadModules() {
		if m.page == s.Page {
			s.Title = m.title
			break
		}
	}
	return s
}

func findAppReadModule(raw json.RawMessage) (appReadModule, bool) {
	var key string
	_ = json.Unmarshal(raw, &key)
	modules := appReadModules()
	at := slices.IndexFunc(modules, func(m appReadModule) bool { return m.key == strings.TrimSpace(key) })
	if at < 0 {
		return appReadModule{}, false
	}
	return modules[at], true
}

// workSuggestionGlance is worksuggest.Runner.Glance: every page that app_read
// has numbers of for the person, as they stood the last seven days. A new module
// is here by itself.
func workSuggestionGlance(ctx context.Context, p worksuggest.Person, trail *worksuggest.Trail) []worksuggest.Page {
	out, now := []worksuggest.Page{}, time.Now()
	person := appReadPerson{tenantID: p.TenantID, userID: p.UserID, may: p.May}
	for _, m := range appReadModules() {
		if m.background || !agents.HasGrants(m.needs, p.May) {
			continue
		}
		raw := map[string]json.RawMessage{"module": json.RawMessage(`"` + m.key + `"`)}
		if slices.Contains(m.params, "period") {
			raw["period"] = json.RawMessage(`"last_7_days"`)
		}
		if slices.Contains(m.params, "limit") {
			raw["limit"] = json.RawMessage(glanceRows)
		}
		_, in, err := parseAppRead(person, []appReadModule{m}, raw)
		if err != nil {
			log.Printf("[work-suggestions] %s: open %s: %v", p.TenantID, m.key, err)
			continue
		}
		in.now = now
		body, err := glanceAt(ctx, m, in)
		if long := (*appReadRefusal)(nil); errors.As(err, &long) && long.code == glanceLong { // named, for it to open
			body, err = json.Marshal(gin.H{"note": "Trang này dài: mở bằng app_read module=" + m.key})
		}
		if err != nil {
			if refusal := (*appReadRefusal)(nil); !errors.As(err, &refusal) { // nothing there yet
				log.Printf("[work-suggestions] %s: open %s: %v", p.TenantID, m.key, err)
			}
			continue
		}
		out = append(out, worksuggest.Page{Code: trail.Add(appPageSource(worksuggest.Source{Title: m.title, Page: m.page, Text: string(body)})), Page: m.title, Says: body})
	}
	return out
}

func glanceAt(ctx context.Context, m appReadModule, in appReadInput) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, appReadTimeout)
	defer cancel()
	select {
	case appReadSlots <- struct{}{}:
		defer func() { <-appReadSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	out, err := m.run(ctx, in)
	if err != nil {
		return nil, err
	}
	body, err := cleanAppRead(out)
	if err == nil && len([]rune(string(body))) > glanceSize {
		err = refuseAppRead(glanceLong, "%s is long: the AI can open it itself", m.key)
	}
	return body, err
}

// workSuggestionTools is what the app can do for a person that a suggestion may
// name: tools of the in-app chat and buttons of pages, as that chat describes
// them, where they say that they may (agents.ToolInfo.Suggested,
// appPageAction.Suggested).
func workSuggestionTools(ctx context.Context, p worksuggest.Person) []worksuggest.Tool {
	texts, out, person := engine.LoadToolTexts(ctx, p.TenantID), []worksuggest.Tool{}, lookPerson(p)
	for _, name := range agents.SuggestedTools() {
		if !agents.AppChatRuleFor(name).Allows(p.Role, p.May) {
			continue
		}
		key := appChatTexts[name]
		if key == "" {
			key = engine.ToolTextKey(name)
		}
		out = append(out, worksuggest.Tool{Name: name, Does: texts.Text(key, nil)})
	}
	if chat := servedAppChat.Load(); chat != nil {
		for _, action := range chat.pages.offers(person) {
			if action.Suggested {
				out = append(out, worksuggest.Tool{Name: suggestedAction(action.Name), Does: action.Does})
			}
		}
	}
	return out
}

// suggestedAction is how a suggestion names a button of a page.
func suggestedAction(name string) string { return agents.ToolAppDo + ":" + name }
