package handlers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/artifactview"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/realtime"
)

// EventAgentTasksUpdated tells open pages that a task changed.
const EventAgentTasksUpdated = "agent_tasks_updated"

// agentTaskWake runs a task now instead of at the queue's next poll (set
// by SetAgentTasks; nil: the poll picks it up).
var agentTaskWake func(t models.AgentTask)

// SetAgentTasks installs what serves task tools and runs tasks: the
// toolbox (its mailer) and the queue's wake.
func SetAgentTasks(box agenttask.Toolbox, wake func(t models.AgentTask)) {
	agentTaskToolbox, agentTaskWake = box, wake
}

// AgentTaskStore is the task store that tells open pages about changes.
func AgentTaskStore() agenttask.Store {
	return agenttask.Store{DB: db.DB, Changed: func(tenantID string) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			realtime.Publish(ctx, tenantID, EventAgentTasksUpdated)
		}()
	}}
}

// AgentTaskExec runs one turn of an agent on a task: the native runtime,
// with a grant signed for the task (private tier, the task tools and the
// agent's tools that work without a chat) and a credential tied to it.
func AgentTaskExec(cfg *config.Config) agenttask.Exec {
	return func(ctx context.Context, turn agenttask.Turn) (agenttask.Outcome, error) {
		rt, ok := agents.RuntimeFor(agents.RuntimeNative)
		if !ok || cfg == nil || cfg.EncryptionKey == "" {
			return agenttask.Outcome{}, fmt.Errorf("%w: native runtime unavailable", agents.ErrPermanent)
		}
		t := turn.Task
		var unsaved func() float64
		if t.OwnerUserID != "" {
			rt, unsaved = cappedRuntime(rt, t)
		}
		// The agent works for the person behind the tree: each run checks
		// they still may give tasks, and keeps only the tools whose data
		// the app would show them.
		person, err := agentTaskPerson(ctx, t.TenantID, t.CreatedBy)
		if err != nil {
			return agenttask.Outcome{}, fmt.Errorf("load task assigner: %w", err)
		}
		if !person.may(turn.Agent.TaskPermission(), "w") {
			return agenttask.Outcome{}, fmt.Errorf("%w: người giao việc không còn quyền giao việc cho AI", agents.ErrPermanent)
		}
		if t.OwnerUserID != "" {
			// The run is told what the tree found so far.
			root, err := AgentTaskStore().Get(ctx, t.TenantID, t.RootID)
			if err != nil {
				return agenttask.Outcome{}, fmt.Errorf("load task root: %w", err)
			}
			if owner := (agentTaskNames{viewer: t.CreatedBy, viewerRole: person.role, viewerHas: person.may}); !owner.sees(root) {
				return agenttask.Outcome{}, fmt.Errorf("%w: người giao không còn quyền xem dữ liệu mà việc này đã đọc", agents.ErrPermanent)
			}
			turn.SystemPrompt += assistantMemory(ctx, turn)
		}
		agent := turn.Agent
		agent.Tools = agents.ToolsFor(agent.Tools, person.may)
		scope, err := engine.ResolvePrivateERPPermissions(ctx, t.TenantID)
		if err != nil {
			return agenttask.Outcome{}, fmt.Errorf("resolve task ERP permissions: %w", err)
		}
		scope.AgentTaskID = t.ID
		scope.TurnID = agentTaskTurnID(t.ID, t.Runs)
		agents.Selection{Agent: agent}.ApplyTo(&scope)
		permission, err := engine.SignPermissionToken(scope, cfg.EncryptionKey)
		if err != nil {
			return agenttask.Outcome{}, err
		}
		prompt := turn.SystemPrompt
		if !agent.GuidesOnDemand() {
			// This agent reads its rules in the prompt; the others get them
			// with their first lookup (withJITGuides).
			_, prompt = engine.AddOrderLookupInstruction("", prompt, &scope, false)
			_, prompt = engine.AddDebtLookupInstruction("", prompt, &scope, false)
		}
		ctx = agentsession.WithAsk(agentsession.WithSource(ctx, agentsession.SourceTask), t.Goal, agentTaskOwnTitle(t))
		res, err := rt.Run(ctx, agents.RunInput{
			Agent: agent, Tier: agents.TierPrivate, SessionID: "agent-task:" + t.ID, SenderID: t.CreatedBy,
			Input: turn.Input, SystemPrompt: prompt, PermissionToken: permission,
			AgentToken: agentTaskERPCredential(permission), Deadline: turn.Deadline,
		})
		// A failed run is billed too: its model calls were made.
		usage := ai.AIResponse{Provider: res.Usage.Provider, Model: res.Usage.Model, InputTokens: res.Usage.InputTokens,
			OutputTokens: res.Usage.OutputTokens, ReportedCostUSD: res.Usage.ReportedCostUSD}
		recordAgentTaskCost(ctx, t, agent.Key, usage)
		spent := usage.UsageCostUSD()
		if unsaved != nil {
			spent = unsaved() // each call was counted as it was made
		}
		return agenttask.Outcome{Text: res.Text, CostUSD: spent, SessionID: "run:" + agentsession.RunID(t.TenantID, permission)}, err
	}
}

// agentTaskTurnID names one run of a task in its grant and its session.
func agentTaskTurnID(taskID string, run int) string {
	return "agent-task:" + taskID + ":" + strconv.Itoa(run)
}

// agentTaskCostTask is the cost logs' task of the runs of given tasks.
const agentTaskCostTask = "agent_task"

// recordAgentTaskCost adds a run to the cost logs under its agent and the
// person who gave the task, as background work: no chat asked for it, so the
// chatbot's figures leave it out. The calls its tools make are logged on
// their own.
func recordAgentTaskCost(ctx context.Context, t models.AgentTask, agentKey string, usage ai.AIResponse) {
	if usage.InputTokens == 0 && usage.OutputTokens == 0 && usage.ReportedCostUSD == nil {
		return
	}
	names := loadAgentTaskUserNames(context.WithoutCancel(ctx), []string{t.CreatedBy})
	engine.LogAITaskUsage(t.TenantID, agentTaskCostTask, engine.AIUsageScope{
		Source: "job", SenderExternalID: t.CreatedBy, SenderName: names[t.CreatedBy], AgentKey: agentKey,
	}, usage.Provider, usage.Model, usage)
}

// workspacePerson is who gives tasks and has assistants made: the member
// signed in on the app, or the one behind a chat turn (chatPerson).
type workspacePerson struct {
	agentTaskGrant
	tenantID, userID, email string
	// from is where they act from, for the activity log: an IP or "zalo".
	from string
}

func requestPerson(c *gin.Context) workspacePerson {
	return workspacePerson{
		agentTaskGrant: agentTaskGrant{role: middleware.GetTenantRole(c), permissions: c.GetString("tenant_permissions")},
		tenantID:       middleware.GetTenantID(c), userID: middleware.GetUserID(c), email: middleware.GetUserEmail(c), from: c.ClientIP(),
	}
}

func (p workspacePerson) log(action, resourceType, resourceID, detail string) {
	db.LogActivity(p.tenantID, p.userID, p.email, action, resourceType, resourceID, detail, "", p.from)
}

// agentTaskGrant is a person's workspace grant, read fresh for a task run.
type agentTaskGrant struct{ role, permissions string }

func (g agentTaskGrant) may(resource, action string) bool {
	return g.role != "" && models.HasMemberPermission(g.role, g.permissions, resource, action)
}

// agentTaskPerson reads the grant of the person who gave a task tree; none
// (the zero grant) when they are no longer a member of the workspace.
func agentTaskPerson(ctx context.Context, tenantID, userID string) (agentTaskGrant, error) {
	if db.DB == nil || userID == "" {
		return agentTaskGrant{}, nil
	}
	var member models.UserTenant
	err := db.DB.WithContext(ctx).Select("role", "permissions").Where("tenant_id = ? AND user_id = ?", tenantID, userID).Take(&member).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return agentTaskGrant{}, nil
	}
	if err != nil {
		return agentTaskGrant{}, err
	}
	return agentTaskGrant{role: member.Role, permissions: member.Permissions}, nil
}

// AgentTasksAPI serves the "Giao việc" page and "Trợ lý của tôi": give tasks
// to agents, follow their trees, answer what they ask.
type AgentTasksAPI struct {
	// Sessions reads what a run did (see session).
	Sessions agentsession.Hub
}

// Register mounts the routes. The company's tasks take the AI Agents grant:
// reading to follow them, editing to give, answer and cancel them. Work with
// personal assistants takes the personal grant and stays with its owner
// (agentTaskNames.may). Limits, which cap cost, are for owners and admins.
func (a AgentTasksAPI) Register(tenant *gin.RouterGroup) {
	group := tenant.Group("/agent-tasks", middleware.RequireAnyPermission(models.PermAIAgentManagement+":r", models.PermPersonalAssistants+":r"))
	write := middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermPersonalAssistants+":w")
	group.GET("", a.list)
	group.GET("/inbox", a.inbox)
	group.GET("/agents", a.agents)
	group.GET("/limits", a.limits)
	group.PUT("/limits", middleware.RequirePermission(models.PermAIAgentManagement, "w"), middleware.RequireRole("owner", "admin"), a.saveLimits)
	group.POST("", write, a.create)
	group.GET("/:taskId", a.get)
	group.GET("/:taskId/session", a.session)
	group.POST("/:taskId/answer", write, a.answer)
	group.POST("/:taskId/cancel", write, a.cancel)
	group.DELETE("/:taskId", write, a.remove)
	group.GET("/:taskId/files/:fileId", a.file)
}

type agentTaskRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type agentTaskView struct {
	ID        string              `json:"id"`
	RootID    string              `json:"root_id"`
	ParentID  string              `json:"parent_id,omitempty"`
	Depth     int                 `json:"depth"`
	Title     string              `json:"title"`
	Goal      string              `json:"goal"`
	Expected  string              `json:"expected,omitempty"`
	Inputs    json.RawMessage     `json:"inputs,omitempty"`
	Status    string              `json:"status"`
	Result    string              `json:"result,omitempty"`
	Error     string              `json:"error,omitempty"`
	Question  *agenttask.Question `json:"question,omitempty"`
	Runs      int                 `json:"runs"`
	BudgetUSD float64             `json:"budget_usd,omitempty"`
	SpentUSD  float64             `json:"spent_usd"`
	Agent     agentTaskRef        `json:"agent"`
	Assigner  agentTaskRef        `json:"assigner"`
	CreatedAt time.Time           `json:"created_at"`
	UpdatedAt time.Time           `json:"updated_at"`
	EndedAt   *time.Time          `json:"ended_at,omitempty"`
	// CanDecide: the viewer may approve or reject the action the task waits
	// on (agentTaskDecides).
	CanDecide bool `json:"can_decide"`
	// CanAnswer: the viewer may answer what the task asks (agentTaskNames.may).
	CanAnswer bool `json:"can_answer"`
	// AboutConversation: company work about a customer conversation, which is
	// Conversation for a viewer who may read it.
	AboutConversation bool                   `json:"about_conversation,omitempty"`
	Conversation      *agentTaskConversation `json:"conversation,omitempty"`
	// Restricted: the viewer may not read what the tree holds
	// (agentTaskNames.sees), so only restrictedView is here.
	Restricted bool `json:"restricted,omitempty"`
}

type agentTaskConversation struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ChannelName string `json:"channel_name"`
	ChannelType string `json:"channel_type"`
}

type agentTaskEventView struct {
	ID     uint64          `json:"id"`
	TaskID string          `json:"task_id"`
	Kind   string          `json:"kind"`
	Actor  agentTaskRef    `json:"actor"`
	Text   string          `json:"text,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	At     time.Time       `json:"at"`
}

// agentTaskNames resolves agent and person names for views.
type agentTaskNames struct {
	agents map[string]string
	users  map[string]string
	// viewer / viewerRole / viewerHas are who reads the views (for
	// CanDecide, may and sees).
	viewer, viewerRole string
	viewerHas          func(permission, action string) bool
}

// agentTaskDecides is who approves or rejects an action an agent wants to
// take (an email): the person who gave the task tree, for whom the agent
// works, or the workspace owner. Other colleagues follow the tree but do
// not send in that person's place.
func agentTaskDecides(t models.AgentTask, userID, role string) bool {
	return userID != "" && (role == "owner" || t.CreatedBy == userID)
}

// agentTaskApproves is who decides on the action a task waits with. An answer
// to a customer goes out in the name of the person who gave the work, from
// their own Zalo too: nobody approves that one in their place.
func agentTaskApproves(t models.AgentTask, action *agenttask.Action, userID, role string) bool {
	if action != nil && action.Tool == agents.ToolProposeReply {
		return userID != "" && t.CreatedBy == userID
	}
	return agentTaskDecides(t, userID, role)
}

// forViewer names who reads the views.
func (n agentTaskNames) forViewer(c *gin.Context) agentTaskNames {
	return n.forPerson(requestPerson(c))
}

func (n agentTaskNames) forPerson(p workspacePerson) agentTaskNames {
	n.viewer, n.viewerRole, n.viewerHas = p.userID, p.role, p.may
	return n
}

// What a request does to a task tree.
type agentTaskAct int

const (
	agentTaskRead agentTaskAct = iota
	agentTaskAnswer
	agentTaskStop // cancel or delete
)

// may reports whether the viewer may do act to the tree t is in, by whose it
// is; what a tree they follow holds is for sees. The company's trees go by the
// AI Agents grant. Work with a personal assistant is its owner's; staff who
// manage agents see that it is there (restrictedView), and may stop it, but do
// not answer in the owner's place.
func (n agentTaskNames) may(t models.AgentTask, act agentTaskAct) bool {
	action := "w"
	if act == agentTaskRead {
		action = "r"
	}
	if t.OwnerUserID == "" || t.OwnerUserID == n.viewer {
		return n.viewerHas(agents.TaskPermission(t.OwnerUserID), action)
	}
	return act != agentTaskAnswer && n.viewerHas(models.PermAIAgentManagement, action)
}

// sees reports whether the viewer may read what root's tree holds: results,
// questions, history, files. Work with a personal assistant, and a tree marked
// agenttask.GivenFiles, is the giver's and the workspace owner's alone. The
// person who gave the company's agents work and the owner always do; anyone
// else, and who runs personal assistants, needs the rights to the customer
// data its runs read, as on the pages that show it. A company tree that read
// none is open to all who see tasks.
func (n agentTaskNames) sees(root models.AgentTask) bool {
	if (root.OwnerUserID != "" || agenttask.HoldsGivenFiles(root)) && !agentTaskDecides(root, n.viewer, n.viewerRole) {
		return false
	}
	return (root.OwnerUserID == "" && agentTaskDecides(root, n.viewer, n.viewerRole)) || agenttask.DataVisible(root, n.viewerHas)
}

// agentTaskOwnTitle is the name a task was given; "" when its title is only the
// request's own first line.
func agentTaskOwnTitle(t models.AgentTask) string {
	if strings.HasPrefix(t.Goal, strings.TrimSuffix(t.Title, "…")) {
		return ""
	}
	return t.Title
}

// restrictedView is a tree for a colleague who may not see its data: the
// task as it was given, and how it goes. What someone asks their own
// assistant is theirs too: of that, only the task's name is left, none when it
// is the request's own first line. Of work about a customer's conversation
// nothing is left of what was asked.
func (n agentTaskNames) restrictedView(root models.AgentTask) agentTaskView {
	v := n.view(root)
	v.Result, v.Error, v.Question, v.Restricted = "", "", nil, true
	if root.OwnerUserID != "" && root.OwnerUserID != n.viewer {
		v.Title, v.Goal, v.Expected, v.Inputs = agentTaskOwnTitle(root), "", "", nil
	}
	if root.ConversationID != "" {
		v.Title, v.Goal, v.Expected, v.Inputs = "", "", "", nil
	}
	return v
}

func loadAgentTaskNames(ctx context.Context, tenantID string, userIDs []string) agentTaskNames {
	names, err := agents.AgentNames(ctx, tenantID)
	if err != nil {
		log.Printf("[agent-tasks] agent names: %v", err)
	}
	return agentTaskNames{agents: names, users: loadAgentTaskUserNames(ctx, userIDs)}
}

// loadAgentTaskUserNames maps people to their name, or their email.
func loadAgentTaskUserNames(ctx context.Context, userIDs []string) map[string]string {
	names := map[string]string{}
	if len(userIDs) == 0 || db.DB == nil {
		return names
	}
	var users []models.User
	db.DB.WithContext(ctx).Select("id", "name", "email").Where("id IN ?", userIDs).Find(&users)
	for _, u := range users {
		names[u.ID] = strings.TrimSpace(u.Name)
		if names[u.ID] == "" {
			names[u.ID] = u.Email
		}
	}
	return names
}

func (n agentTaskNames) ref(kind, id string) agentTaskRef {
	switch kind {
	case agenttask.AssignerAgent:
		return agentTaskRef{Kind: kind, ID: id, Name: n.agents[id]}
	case agenttask.AssignerUser:
		return agentTaskRef{Kind: kind, ID: id, Name: n.users[id]}
	}
	return agentTaskRef{Kind: kind, ID: id}
}

// actor reads "user:<id>", "agent:<id>" or "system".
func (n agentTaskNames) actor(actor string) agentTaskRef {
	kind, id, _ := strings.Cut(actor, ":")
	return n.ref(kind, id)
}

func (n agentTaskNames) view(t models.AgentTask) agentTaskView {
	v := agentTaskView{
		ID: t.ID, RootID: t.RootID, ParentID: t.ParentID, Depth: t.Depth, Title: t.Title, Goal: t.Goal, Expected: t.Expected,
		Inputs: t.Inputs, Status: t.Status, Result: t.Result, Error: t.Error, Runs: t.Runs, BudgetUSD: t.BudgetUSD, SpentUSD: t.SpentUSD,
		Agent: n.ref(agenttask.AssignerAgent, t.AgentID), Assigner: n.ref(t.AssignerKind, t.AssignerID),
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, EndedAt: t.EndedAt,
		CanDecide: agentTaskDecides(t, n.viewer, n.viewerRole), CanAnswer: n.may(t, agentTaskAnswer),
		AboutConversation: t.ConversationID != "" && t.OwnerUserID == "",
	}
	if q, ok := questionView(t.Question); ok {
		v.Question = &q
		v.CanDecide = agentTaskApproves(t, q.Action, n.viewer, n.viewerRole)
	}
	return v
}

// questionView is a question as the page shows it: the held action by what it
// is, never with its arguments.
func questionView(raw []byte) (agenttask.Question, bool) {
	q, ok := agenttask.ReadQuestion(raw)
	if ok && q.Action != nil {
		q.Action = &agenttask.Action{ID: q.Action.ID, Tool: q.Action.Tool, Summary: q.Action.Summary, Items: q.Action.Items}
	}
	return q, ok
}

// now adds to the views of tasks what is read from the Messages page as it is
// now: the conversation each is about, and what came there after an answer was
// drafted. Only someone who may open that page gets it.
func (n agentTaskNames) now(ctx context.Context, tenantID string, tasks []models.AgentTask, views []agentTaskView) {
	if !n.viewerHas(models.PermMessages, "r") {
		return
	}
	var ids []string
	for i, t := range tasks {
		showNewer(ctx, tenantID, views[i].Question)
		if t.ConversationID != "" {
			ids = append(ids, t.ConversationID)
		}
	}
	if len(ids) == 0 {
		return
	}
	var found []models.Conversation
	if err := db.DB.WithContext(ctx).Preload("Channel").Select("id", "channel_id", "customer_name").Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&found).Error; err != nil {
		log.Printf("[agent-tasks] conversations of tasks: %v", err)
	}
	for _, c := range found {
		for i, t := range tasks {
			if t.ConversationID == c.ID {
				views[i].Conversation = &agentTaskConversation{ID: c.ID, Name: c.CustomerName, ChannelName: c.Channel.Name, ChannelType: c.Channel.ChannelType}
			}
		}
	}
}

func agentTaskUserIDs(tasks []models.AgentTask, events []models.AgentTaskEvent) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, t := range tasks {
		if t.AssignerKind == agenttask.AssignerUser {
			add(t.AssignerID)
		}
	}
	for _, e := range events {
		if kind, id, _ := strings.Cut(e.Actor, ":"); kind == agenttask.AssignerUser {
			add(id)
		}
	}
	return ids
}

// Refusals of giving or answering a task, beside the store's.
var (
	errPermissionDenied  = errors.New("tài khoản chưa có quyền làm việc này")
	errAgentTaskDecision = errors.New("Chỉ người giao việc hoặc chủ tài khoản duyệt được thao tác này.")
	errAgentTaskReply    = errors.New("Chỉ người giao việc duyệt được: tin gửi khách đi dưới tên họ.")
	// errConversationMoved: a message came that the approver has not read.
	errConversationMoved = errors.New("Hội thoại vừa có tin mới. Đọc tin mới rồi bấm duyệt lại.")
	// errAlreadyAnswered: the message being processed again has answered this
	// task; what the task asks now is a new question.
	errAlreadyAnswered = errors.New("tin nhắn này đã trả lời việc đó rồi")
)

// errBudgetRange: the budget a person gives is not above what the work has
// spent, or is over their cap.
type errBudgetRange struct{ over, max float64 }

func (e errBudgetRange) Error() string {
	if e.over >= e.max {
		return fmt.Sprintf("việc này đã dùng %.2f USD, hết trần %.2f USD cho mỗi việc: quản trị nâng trần thì mới làm tiếp được, hoặc dừng việc", e.over, e.max)
	}
	return fmt.Sprintf("ngân sách của cả việc phải trên %.2f và không quá %.2f USD", e.over, e.max)
}

func (e errBudgetRange) Unwrap() error { return agenttask.ErrInvalid }

// errAgentTaskRestricted: the tree holds data the viewer may not see
// (agentTaskNames.sees).
var errAgentTaskRestricted = errors.New("Việc này có dữ liệu đơn hàng, khách hàng, công nợ mà tài khoản của bạn chưa được xem, hoặc là việc của trợ lý riêng của người khác.")

func agentTaskError(c *gin.Context, err error) {
	var file *agenttask.GivenFileError
	switch {
	case errors.As(err, &file):
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent_task_file_refused", "file": file.Name, "reason": file.Reason.Code, "message": err.Error()})
	case errors.Is(err, errNoConversation):
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent_task_conversation_refused", "message": err.Error()})
	case errors.Is(err, agenttask.ErrFilesRefused):
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent_task_files_refused", "message": err.Error()})
	case errors.Is(err, errAgentTaskRestricted):
		c.JSON(http.StatusForbidden, gin.H{"error": "agent_task_restricted", "message": err.Error()})
	case errors.Is(err, errConversationMoved):
		c.JSON(http.StatusConflict, gin.H{"error": "agent_task_conversation_moved", "message": err.Error()})
	case errors.Is(err, errAgentTaskDecision), errors.Is(err, errAgentTaskReply):
		c.JSON(http.StatusForbidden, gin.H{"error": "agent_task_decision_forbidden", "message": err.Error()})
	case errors.Is(err, errPermissionDenied):
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
	case errors.Is(err, agenttask.ErrAgentRefused):
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent_cannot_run_tasks"})
	case errors.Is(err, agenttask.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "agent_task_not_found"})
	case errors.Is(err, agenttask.ErrEnded), errors.Is(err, agenttask.ErrNotRunning), errors.Is(err, agenttask.ErrNotWaiting):
		c.JSON(http.StatusConflict, gin.H{"error": "agent_task_conflict", "message": err.Error()})
	case errors.Is(err, agenttask.ErrTooManyOpen):
		c.JSON(http.StatusConflict, gin.H{"error": "agent_task_too_many_open", "message": err.Error()})
	case errors.Is(err, agentswitch.ErrOff):
		agentsOffError(c)
	case errors.Is(err, agenttask.ErrInvalid), errors.Is(err, agenttask.ErrInvalidLimits):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "message": err.Error()})
	default:
		log.Printf("[agent-tasks] %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_tasks_unavailable"})
	}
}

// agentTaskScope reads whose trees the request lists: "mine" (the viewer's
// own, with their personal assistants), "personal" (everyone's) or none (the
// company's). Without the grant for it, it has answered the request.
func agentTaskScope(c *gin.Context) (agenttask.Scope, bool) {
	var scope agenttask.Scope
	permission := models.PermAIAgentManagement
	switch c.Query("scope") {
	case "":
	case "personal":
		scope.Personal = true
	case "mine":
		scope.OwnerUserID, permission = middleware.GetUserID(c), models.PermPersonalAssistants
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return scope, false
	}
	if !middleware.HasTenantPermission(c, permission, "r") {
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
		return scope, false
	}
	return scope, true
}

func (a AgentTasksAPI) list(c *gin.Context) {
	scope, ok := agentTaskScope(c)
	if !ok {
		return
	}
	q := agenttask.Query{Status: strings.TrimSpace(c.Query("status")), AgentID: strings.TrimSpace(c.Query("agent")), Scope: scope}
	if limit, err := strconv.Atoi(c.DefaultQuery("limit", "30")); err == nil {
		q.Limit = limit
	}
	if before := c.Query("before"); before != "" {
		at, err := time.Parse(time.RFC3339Nano, before)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_cursor"})
			return
		}
		q.Before = &at
	}
	tenantID := middleware.GetTenantID(c)
	tasks, err := AgentTaskStore().ListRoots(c.Request.Context(), tenantID, q)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	names := loadAgentTaskNames(c.Request.Context(), tenantID, agentTaskUserIDs(tasks, nil)).forViewer(c)
	out := make([]agentTaskView, len(tasks))
	for i, t := range tasks {
		if names.sees(t) {
			out[i] = names.view(t)
		} else {
			out[i] = names.restrictedView(t)
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"tasks": out})
}

// inbox lists what agents wait for from a person, oldest first: only what
// the viewer may read, since the question can hold what the agent found.
func (a AgentTasksAPI) inbox(c *gin.Context) {
	scope, ok := agentTaskScope(c)
	if !ok {
		return
	}
	tenantID := middleware.GetTenantID(c)
	tasks, err := AgentTaskStore().Waiting(c.Request.Context(), tenantID, scope)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	rootIDs := make([]string, len(tasks))
	for i, t := range tasks {
		rootIDs[i] = t.RootID
	}
	var rootRows []models.AgentTask
	if len(rootIDs) > 0 {
		if err := db.DB.WithContext(c.Request.Context()).Select("id", "created_by", "owner_user_id", "data_permissions").
			Where("tenant_id = ? AND id IN ?", tenantID, rootIDs).Find(&rootRows).Error; err != nil {
			agentTaskError(c, err)
			return
		}
	}
	roots := map[string]models.AgentTask{}
	for _, r := range rootRows {
		roots[r.ID] = r
	}
	names := loadAgentTaskNames(c.Request.Context(), tenantID, agentTaskUserIDs(tasks, nil)).forViewer(c)
	out, seen := []agentTaskView{}, []models.AgentTask{}
	for _, t := range tasks {
		if root, ok := roots[t.RootID]; ok && names.sees(root) {
			out, seen = append(out, names.view(t)), append(seen, t)
		}
	}
	names.now(c.Request.Context(), tenantID, seen, out)
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"tasks": out})
}

// agents lists the agents a task can be given to, each with the budget a
// task gets when the person sets none, and the most they may set.
func (a AgentTasksAPI) agents(c *gin.Context) {
	scope, ok := agentTaskScope(c)
	if !ok {
		return
	}
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	list, err := agents.ListAgentsOf(ctx, tenantID, scope.OwnerUserID)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, tenantID)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	type agentView struct {
		ID          string   `json:"id"`
		Key         string   `json:"key"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Delegates   []string `json:"delegates"`
		BudgetUSD   float64  `json:"budget_usd"`
	}
	out := []agentView{}
	for _, ag := range list {
		if ag.CanRunTasks() {
			out = append(out, agentView{ID: ag.ID, Key: ag.Key, Name: ag.Name, Description: ag.Description,
				Delegates: append([]string{}, ag.Options.Delegates...), BudgetUSD: limits.TreeBudget(ag, 0)})
		}
	}
	c.JSON(http.StatusOK, gin.H{"agents": out, "max_budget_usd": limits.MaxBudget(scope.OwnerUserID)})
}

// agentTaskInput is a task a person gives.
type agentTaskInput struct {
	AgentID   string          `json:"agent_id"`
	Title     string          `json:"title"`
	Goal      string          `json:"goal"`
	Expected  string          `json:"expected"`
	Inputs    json.RawMessage `json:"inputs"`
	BudgetUSD float64         `json:"budget_usd"`
	// ConversationID is the customer conversation the task is about, if any.
	ConversationID string `json:"conversation_id"`
	// AgainOf is the task whose words the page put in the form.
	AgainOf string `json:"again_of"`
	// once names the task when it may be given again (a chat message that is
	// processed twice); see agenttask.NewTask.ID.
	once string
	// files come with work for a personal assistant.
	files []agenttask.GivenFile
	// filesBy is when files must have been read, for a chat that has to answer
	// in time; zero for no limit.
	filesBy time.Time
}

// maxAgentTaskUpload is the most a request to give a task may hold: the files
// (agenttask.MaxGivenBytes), and room for the task itself.
const maxAgentTaskUpload = agenttask.MaxGivenBytes + 512<<10

// readAgentTaskInput reads a task sent as JSON or, with files, as a form: the
// same JSON in the field "task" and each file under "files".
func readAgentTaskInput(c *gin.Context) (agentTaskInput, error) {
	var req agentTaskInput
	if c.ContentType() != gin.MIMEMultipartPOSTForm {
		return req, c.ShouldBindJSON(&req)
	}
	var err error
	req.files, err = readFilesForm(c, "task", &req)
	return req, err
}

// readFilesForm reads a form that brings files under "files" and, in field,
// what they come with as JSON.
func readFilesForm(c *gin.Context, field string, into any) ([]agenttask.GivenFile, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAgentTaskUpload)
	form, err := c.MultipartForm()
	if err != nil {
		return nil, err
	}
	defer func() { _ = form.RemoveAll() }()
	if err := json.Unmarshal([]byte(c.PostForm(field)), into); err != nil {
		return nil, err
	}
	var files []agenttask.GivenFile
	for _, header := range form.File["files"] {
		f, err := header.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		files = append(files, agenttask.GivenFile{Name: header.Filename, Data: data})
	}
	return files, nil
}

func (a AgentTasksAPI) create(c *gin.Context) {
	req, err := readAgentTaskInput(c)
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "agent_task_files_too_large"})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	person := requestPerson(c)
	written := req.Goal + "\n" + req.Expected
	shown := ""
	if req.AgainOf != "" {
		shown = written // when the task is gone, nobody knows what they changed
		if again, err := AgentTaskStore().Get(c.Request.Context(), person.tenantID, req.AgainOf); err == nil {
			shown = again.Goal + "\n" + again.Expected
		}
	}
	agents.NoteOwnLinks(c.Request.Context(), person.tenantID, person.userID, written, shown)
	t, err := giveAgentTask(c.Request.Context(), person, req)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"task": loadAgentTaskNames(c.Request.Context(), person.tenantID, []string{person.userID}).forPerson(person).view(t)})
}

// giveAgentTask gives a task to one of the company's agents or of the
// person's own assistants, and starts it.
func giveAgentTask(ctx context.Context, person workspacePerson, in agentTaskInput) (models.AgentTask, error) {
	if err := agentswitch.Require(db.DB.WithContext(ctx), person.tenantID); err != nil {
		return models.AgentTask{}, err
	}
	agent, err := agents.GetAnyAgent(ctx, person.tenantID, strings.TrimSpace(in.AgentID))
	if err != nil && !errors.Is(err, agents.ErrNotFound) {
		return models.AgentTask{}, err
	}
	if err != nil || !agent.CanRunTasks() || !agent.WorksFor(person.userID) {
		return models.AgentTask{}, agenttask.ErrAgentRefused
	}
	if !person.may(agent.TaskPermission(), "w") {
		return models.AgentTask{}, errPermissionDenied
	}
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, person.tenantID)
	if err != nil {
		return models.AgentTask{}, err
	}
	if most := limits.MaxBudget(agent.OwnerUserID); in.BudgetUSD < 0 || in.BudgetUSD > most {
		return models.AgentTask{}, errBudgetRange{0, most}
	}
	if len(in.files) > 0 && agent.OwnerUserID == "" {
		return models.AgentTask{}, agenttask.ErrFilesRefused
	}
	if in.ConversationID != "" {
		if _, err := conversationToGive(ctx, person, in.ConversationID); err != nil {
			return models.AgentTask{}, err
		}
	}
	reading := ctx
	if !in.filesBy.IsZero() {
		var cancel context.CancelFunc
		reading, cancel = context.WithDeadline(ctx, in.filesBy)
		defer cancel()
	}
	files, err := agenttask.CheckGivenFiles(reading, in.files)
	if err != nil {
		return models.AgentTask{}, err
	}
	t, err := AgentTaskStore().CreateRoot(ctx, agenttask.NewTask{
		ID: in.once, TenantID: person.tenantID, AgentID: agent.ID, OwnerUserID: agent.OwnerUserID, Title: in.Title, Goal: in.Goal, Expected: in.Expected,
		Inputs: in.Inputs, BudgetUSD: limits.TreeBudget(agent, in.BudgetUSD), Files: files, ConversationID: in.ConversationID,
	}, person.userID, limits)
	if err != nil {
		return t, err
	}
	title := t.Title
	if t.OwnerUserID != "" || t.ConversationID != "" {
		title = "" // the activity log is open to colleagues
	}
	person.log("agent_tasks.create", "agent_task", t.ID, title)
	if agentTaskWake != nil {
		agentTaskWake(t)
	}
	return t, nil
}

// errNoConversation: the conversation a task would be about is not there, or
// not for the person who gives it.
var errNoConversation = errors.New("Hội thoại này không còn, hoặc bạn chưa có quyền xem tin nhắn.")

// conversationToGive reads the conversation a person gives work about.
func conversationToGive(ctx context.Context, person workspacePerson, id string) (models.Conversation, error) {
	var conversation models.Conversation
	if !person.may(models.PermMessages, "r") {
		return conversation, errNoConversation
	}
	err := db.DB.WithContext(ctx).Preload("Channel").Where("id = ? AND tenant_id = ?", id, person.tenantID).Take(&conversation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = errNoConversation
	}
	return conversation, err
}

// get returns the whole tree of the task: its tasks, history and files.
func (a AgentTasksAPI) get(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := middleware.GetTenantID(c)
	store := AgentTaskStore()
	t, ok := agentTaskLoad(c, store, agentTaskRead)
	if !ok {
		return
	}
	tree, err := store.Tree(ctx, tenantID, t.RootID)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	ids := make([]string, len(tree))
	for i, x := range tree {
		ids[i] = x.ID
	}
	// Results are read per task: the tree's list leaves them out.
	var results []models.AgentTask
	if err := db.DB.WithContext(ctx).Select("id", "result").Where("tenant_id = ? AND root_id = ?", tenantID, t.RootID).Find(&results).Error; err != nil {
		agentTaskError(c, err)
		return
	}
	byID := map[string]string{}
	for _, r := range results {
		byID[r.ID] = r.Result
	}
	events, err := store.Events(ctx, tenantID, ids, 500)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	var notes []models.AgentTaskNotice
	if t.OwnerUserID != "" {
		if notes, err = store.NoticeNotes(ctx, tenantID, ids); err != nil {
			log.Printf("[agent-tasks] %s: read its notices: %v", t.RootID, err)
		}
	}
	files, err := store.Files(ctx, tenantID, t.RootID)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	// Read last: a run marks the root before it reads customers' data, so what
	// was loaded above holds none that this row does not name.
	root, err := store.Get(ctx, tenantID, t.RootID)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	names := loadAgentTaskNames(ctx, tenantID, agentTaskUserIDs(tree, events)).forViewer(c)
	c.Header("Cache-Control", "private, no-store")
	if !names.sees(root) {
		c.JSON(http.StatusOK, gin.H{"root_id": t.RootID, "tasks": []agentTaskView{names.restrictedView(root)}, "events": []any{}, "files": []any{}})
		return
	}
	views := make([]agentTaskView, len(tree))
	for i, x := range tree {
		x.Result = byID[x.ID]
		views[i] = names.view(x)
	}
	names.now(ctx, tenantID, tree, views)
	eventViews := make([]agentTaskEventView, len(events))
	for i, e := range events {
		if q, ok := questionView(e.Data); ok && e.Kind == agenttask.EventAsked {
			e.Data, _ = json.Marshal(q)
		}
		eventViews[i] = agentTaskEventView{ID: e.ID, TaskID: e.TaskID, Kind: e.Kind, Actor: names.actor(e.Actor), Text: e.Text, Data: e.Data, At: e.At}
	}
	if len(notes) > 0 {
		for _, n := range notes {
			eventViews = append(eventViews, agentTaskEventView{TaskID: n.TaskID, Kind: "notified", Actor: names.actor("system"), Text: n.Note, At: *n.ClosedAt})
		}
		slices.SortStableFunc(eventViews, func(a, b agentTaskEventView) int { return a.At.Compare(b.At) })
	}
	type fileView struct {
		ID          string    `json:"id"`
		TaskID      string    `json:"task_id"`
		Name        string    `json:"name"`
		ContentType string    `json:"content_type"`
		Size        int       `json:"size"`
		CreatedAt   time.Time `json:"created_at"`
		// Uploaded: the person who gave the task sent it.
		Uploaded bool `json:"uploaded,omitempty"`
	}
	fileViews := make([]fileView, len(files))
	for i, f := range files {
		fileViews[i] = fileView{ID: f.ID, TaskID: f.TaskID, Name: f.Name, ContentType: f.ContentType, Size: f.Size, CreatedAt: f.CreatedAt, Uploaded: f.UploadedBy != ""}
	}
	c.JSON(http.StatusOK, gin.H{"root_id": t.RootID, "tasks": views, "events": eventViews, "files": fileViews})
}

// agentTaskLoad reads the task of the request for a viewer who may do act to
// its tree; else it has answered the request.
func agentTaskLoad(c *gin.Context, store agenttask.Store, act agentTaskAct) (models.AgentTask, bool) {
	t, err := agentTaskFor(c.Request.Context(), store, requestPerson(c), c.Param("taskId"), act)
	if err != nil {
		agentTaskError(c, err)
	}
	return t, err == nil
}

// agentTaskFor reads a task for a person who may do act to its tree. A tree
// they may not follow reads as not found.
func agentTaskFor(ctx context.Context, store agenttask.Store, person workspacePerson, id string, act agentTaskAct) (models.AgentTask, error) {
	t, err := store.Get(ctx, person.tenantID, id)
	viewer := agentTaskNames{}.forPerson(person)
	switch {
	case err != nil:
		return t, err
	case !viewer.may(t, agentTaskRead):
		return t, agenttask.ErrNotFound
	case !viewer.may(t, act):
		return t, errPermissionDenied
	}
	return t, nil
}

// agentTaskOpen is agentTaskLoad for a request that reads what the tree
// holds: the viewer may see that too.
func agentTaskOpen(c *gin.Context, store agenttask.Store) (models.AgentTask, bool) {
	t, ok := agentTaskLoad(c, store, agentTaskRead)
	if !ok {
		return t, false
	}
	root := t
	if t.RootID != t.ID {
		var err error
		if root, err = store.Get(c.Request.Context(), t.TenantID, t.RootID); err != nil {
			agentTaskError(c, err)
			return t, false
		}
	}
	if !(agentTaskNames{}).forViewer(c).sees(root) {
		agentTaskError(c, errAgentTaskRestricted)
		return t, false
	}
	return t, true
}

// session shows the steps of one of the task's runs (?id=, as its history
// names it) or, without one, of the run at work now. The Phiên agent page is
// for managers; here the person the agent works for, and the owner, read the
// runs of that tree only.
func (a AgentTasksAPI) session(c *gin.Context) {
	t, ok := agentTaskOpen(c, AgentTaskStore())
	if !ok {
		return
	}
	// The runs of the company's agents are read on the sessions page, by who
	// may open it.
	if t.OwnerUserID == "" || !agentTaskDecides(t, middleware.GetUserID(c), middleware.GetTenantRole(c)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
		return
	}
	ctx := c.Request.Context()
	runs := db.DB.WithContext(ctx).Model(&models.AgentSession{}).Where("tenant_id = ?", t.TenantID)
	if id := strings.TrimPrefix(c.Query("id"), "run:"); id != "" {
		runs = runs.Where("id = ? AND turn_id LIKE ?", id, "agent-task:"+t.ID+":%")
	} else {
		// The history names a run's session once it ends: a live one is found
		// by its turn, among the sessions written since the run began.
		runs = runs.Where("updated_at >= ? AND turn_id = ?", t.UpdatedAt.Add(-time.Minute), agentTaskTurnID(t.ID, t.Runs))
	}
	var ids []string
	if err := runs.Limit(1).Pluck("id", &ids).Error; err != nil {
		agentTaskError(c, err)
		return
	}
	if len(ids) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent_session_not_found"})
		return
	}
	// The tree gave access; the viewer holds no grant on the sessions page.
	viewer := agentsession.Viewer{TenantID: t.TenantID, UserID: middleware.GetUserID(c), Can: func(_, action string) bool { return action == "r" }}
	session, events, err := a.Sessions.Get(ctx, viewer, "run:"+ids[0])
	if errors.Is(err, agentsession.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent_session_not_found"})
		return
	}
	if err != nil {
		agentTaskError(c, err)
		return
	}
	if p := session.Requester; p != nil && p.Name == "" {
		p.Name = loadAgentTaskUserNames(ctx, []string{p.ID})[p.ID]
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"session": session, "events": events})
}

// agentTaskAnswerInput is a person's answer to what a task waits for: a
// reply, an approval decision or a higher budget.
type agentTaskAnswerInput struct {
	Text       string  `json:"text"`
	Decision   string  `json:"decision"`
	ApprovalID string  `json:"approval_id"`
	BudgetUSD  float64 `json:"budget_usd"`
	// Items, with an approval of several things, are the ones to do.
	Items []agenttask.ItemChoice `json:"items"`
	// message is the chat message that brings the answer: it answers a task
	// once, however often it is processed. "" on the page.
	message string
}

func (a AgentTasksAPI) answer(c *gin.Context) {
	var req agentTaskAnswerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	person := requestPerson(c)
	var asked agenttask.Question
	known := false
	if t, err := AgentTaskStore().Get(c.Request.Context(), person.tenantID, c.Param("taskId")); err == nil {
		asked, known = agenttask.ReadQuestion(t.Question)
	}
	if err := answerAgentTask(c.Request.Context(), person, c.Param("taskId"), req); err != nil {
		agentTaskError(c, err)
		return
	}
	if known { // the page sends an option as the answer
		agents.NoteOwnLinks(c.Request.Context(), person.tenantID, person.userID, req.Text, append(asked.Options, asked.Text)...)
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// answerAgentTask applies a person's answer and lets the task run again.
func answerAgentTask(ctx context.Context, person workspacePerson, id string, in agentTaskAnswerInput) error {
	tenantID, userID := person.tenantID, person.userID
	text := strings.TrimSpace(in.Text)
	store := AgentTaskStore()
	t, err := agentTaskFor(ctx, store, person, id, agentTaskAnswer)
	if err != nil {
		return err
	}
	held, _ := agenttask.ReadQuestion(t.Question)
	if in.Decision != "" && !agentTaskApproves(t, held.Action, userID, person.role) {
		if agentTaskDecides(t, userID, person.role) {
			return errAgentTaskReply
		}
		return errAgentTaskDecision
	}
	viewer := agentTaskNames{}.forPerson(person)
	open := func(ctx context.Context, s agenttask.Store) (models.AgentTask, error) {
		root, err := s.Get(ctx, tenantID, t.RootID)
		if err == nil && !viewer.sees(root) {
			err = errAgentTaskRestricted
		}
		return root, err
	}
	if in.Decision == "approve" {
		box := agentTaskToolbox
		box.Store = store
		_, err = open(ctx, store)
		var chosen []agenttask.ItemChoice
		if err == nil && held.Action != nil && held.Action.Tool == agents.ToolProposeReply && held.Action.ID == in.ApprovalID {
			var moved bool
			if chosen, moved, err = replyChoices(ctx, tenantID, *held.Action, in.Items); moved {
				err = errConversationMoved // the approval still waits
			}
		}
		if err == nil {
			err = store.ApproveAction(ctx, tenantID, id, userID, in.ApprovalID, text, func(ctx context.Context, t models.AgentTask, action agenttask.Action) (string, error) {
				action.Chosen = chosen
				// The rest of the tree may have read more since.
				if _, err := open(ctx, store); err != nil {
					return "", err
				}
				return box.RunAction(ctx, t, action)
			})
		}
	} else {
		_, err = store.Answer(ctx, tenantID, id, userID, func(tx agenttask.Store, t models.AgentTask, q agenttask.Question) (string, any, error) {
			// Under the task's lock: a run marks the root before it asks, so
			// this row names the data behind the question.
			root, err := open(ctx, tx)
			if err != nil {
				return "", nil, err
			}
			if in.Decision != "" && q.Kind != agenttask.AskApproval {
				return "", nil, agenttask.ErrNotWaiting
			}
			data := map[string]any{}
			if in.message != "" {
				if done, err := tx.AnsweredBy(ctx, tenantID, id, in.message); err != nil || done {
					return "", nil, cmp.Or(err, errAlreadyAnswered)
				}
				data["message"] = in.message
			}
			switch q.Kind {
			case agenttask.AskApproval:
				if in.Decision != "reject" {
					return "", nil, agenttask.ErrInvalid
				}
				if in.ApprovalID == "" || q.Action == nil || in.ApprovalID != q.Action.ID {
					return "", nil, agenttask.ErrNotWaiting
				}
				data["decision"] = "Từ chối"
				return text, data, nil
			case agenttask.AskBudget:
				limits, _, err := agenttask.LoadLimits(ctx, tx.DB, tenantID)
				if err != nil {
					return "", nil, err
				}
				if most := limits.MaxBudget(t.OwnerUserID); in.BudgetUSD <= root.SpentUSD || in.BudgetUSD > most {
					return "", nil, errBudgetRange{root.SpentUSD, most}
				}
				if err := tx.RaiseBudget(ctx, tenantID, t.RootID, in.BudgetUSD); err != nil {
					return "", nil, err
				}
				text, raised := budgetRaised(in.BudgetUSD)
				maps.Copy(data, raised)
				return text, data, nil
			default:
				if text == "" || len([]rune(text)) > 4000 {
					return "", nil, agenttask.ErrInvalid
				}
				if in.message == "" {
					return text, nil, nil
				}
				return text, data, nil
			}
		})
	}
	if err != nil {
		return err
	}
	person.log("agent_tasks.answer", "agent_task", id, in.Decision)
	if t.OwnerUserID != "" {
		if err := resumePersonalWork(ctx, store, t, userID); err != nil {
			log.Printf("[agent-tasks] %s: resume what stopped at the budget: %v", t.RootID, err)
		}
	}
	if agentTaskWake != nil {
		agentTaskWake(t)
	}
	return nil
}

func (a AgentTasksAPI) cancel(c *gin.Context) {
	if err := stopAgentTask(c.Request.Context(), requestPerson(c), c.Param("taskId")); err != nil {
		agentTaskError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// stopAgentTask stops a task and what is under it.
func stopAgentTask(ctx context.Context, person workspacePerson, id string) error {
	store := AgentTaskStore()
	if _, err := agentTaskFor(ctx, store, person, id, agentTaskStop); err != nil {
		return err
	}
	if err := store.Cancel(ctx, person.tenantID, id, agenttask.UserActor(person.userID)); err != nil {
		return err
	}
	person.log("agent_tasks.cancel", "agent_task", id, "")
	return nil
}

// remove deletes an ended tree (by its root). Whoever manages agents may stop
// someone's work with their own assistant, but it is not theirs to delete.
func (a AgentTasksAPI) remove(c *gin.Context) {
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	t, ok := agentTaskLoad(c, AgentTaskStore(), agentTaskStop)
	if !ok {
		return
	}
	if t.OwnerUserID != "" && !agentTaskDecides(t, userID, middleware.GetTenantRole(c)) {
		agentTaskError(c, errPermissionDenied)
		return
	}
	if err := AgentTaskStore().DeleteTree(c.Request.Context(), tenantID, c.Param("taskId")); err != nil {
		agentTaskError(c, err)
		return
	}
	agenttask.ForgetWeb(c.Request.Context(), tenantID, c.Param("taskId"))
	if err := (appchat.Store{DB: db.DB}).ForgetWork(context.WithoutCancel(c.Request.Context()), tenantID, c.Param("taskId")); err != nil {
		log.Printf("[agent-tasks] %s: forget its reports in the in-app chat: %v", c.Param("taskId"), err)
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "agent_tasks.delete", "agent_task", c.Param("taskId"), "", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a AgentTasksAPI) file(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := middleware.GetTenantID(c)
	store := AgentTaskStore()
	t, ok := agentTaskOpen(c, store)
	if !ok {
		return
	}
	f, err := store.File(ctx, tenantID, t.RootID, c.Param("fileId"))
	if err != nil {
		agentTaskError(c, err)
		return
	}
	if err := serveFile(c, f.Name, f.ContentType, f.Data); err != nil {
		agentTaskError(c, err)
	}
}

// serveFile answers with a file someone sent or an agent made: to save or, with
// ?view=1, as the artifact panel shows it (a table, text, html to frame).
func serveFile(c *gin.Context, name, contentType string, data []byte) error {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	if c.Query("view") == "1" {
		// A file someone sent may take far more memory than its size:
		// PreviewFile bounds how many are read at once.
		view, err := artifactview.PreviewFile(c.Request.Context(), name, contentType, int64(len(data)), bytes.NewReader(data))
		if err == nil {
			c.JSON(http.StatusOK, view)
		}
		return err
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", strings.ReplaceAll(url.PathEscape(name), "'", "%27")))
	c.Data(http.StatusOK, contentType, data)
	return nil
}

type agentTaskLimitsView struct {
	Limits  agenttask.Limits `json:"limits"`
	Default agenttask.Limits `json:"default"`
	Custom  bool             `json:"custom"`
	// EmailReady: approved emails have a route to go through.
	EmailReady bool `json:"email_ready"`
	// RunnerReady: this server runs tasks (Redis is configured).
	RunnerReady bool `json:"runner_ready"`
}

func (a AgentTasksAPI) limits(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	l, custom, err := agenttask.LoadLimits(ctx, db.DB, tenantID)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	emailReady := agentTaskToolbox.Mailer != nil && agentTaskToolbox.Mailer.Ready(ctx, tenantID) == nil
	c.JSON(http.StatusOK, agentTaskLimitsView{Limits: l, Default: agenttask.DefaultLimits(), Custom: custom,
		EmailReady: emailReady, RunnerReady: agentTaskWake != nil})
}

func (a AgentTasksAPI) saveLimits(c *gin.Context) {
	var req agenttask.Limits
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tenantID := middleware.GetTenantID(c)
	if req.EmailRouteID != "" {
		if _, err := notifications.EmailRouteSender(c.Request.Context(), tenantID, req.EmailRouteID); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_email_route"})
			return
		}
	}
	if err := agenttask.SaveLimits(c.Request.Context(), db.DB, tenantID, req); err != nil {
		agentTaskError(c, err)
		return
	}
	raw, _ := json.Marshal(req)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "agent_tasks.limits", "settings", agenttask.LimitsSettingKey, string(raw), "", c.ClientIP())
	a.limits(c)
}
