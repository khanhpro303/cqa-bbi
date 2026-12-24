package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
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
		}
		agent := turn.Agent
		agent.Tools = agents.ToolsFor(agent.Tools, func(perm string) bool { return person.may(perm, "r") })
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
		ctx = agentsession.WithSource(ctx, agentsession.SourceTask)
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
	// Restricted: the tree read customers' data the viewer may not see, so
	// only what the person who gave it wrote is here (agentTaskNames.sees).
	Restricted bool `json:"restricted,omitempty"`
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

// forViewer names who reads the views.
func (n agentTaskNames) forViewer(c *gin.Context) agentTaskNames {
	n.viewer, n.viewerRole = middleware.GetUserID(c), middleware.GetTenantRole(c)
	n.viewerHas = func(permission, action string) bool { return middleware.HasTenantPermission(c, permission, action) }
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
// manage agents follow it, and may stop it, but do not answer in the owner's
// place.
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
// questions, history, files. The person who gave the company's agents work
// and the owner always do; anyone else, and who runs personal assistants,
// needs the rights to the customer data its runs read, as on the pages that
// show it. A tree that read none is open to all who see tasks.
func (n agentTaskNames) sees(root models.AgentTask) bool {
	return (root.OwnerUserID == "" && agentTaskDecides(root, n.viewer, n.viewerRole)) || agenttask.DataVisible(root, n.viewerHas)
}

// restrictedView is a tree for a colleague who may not see its data: the
// task as it was given, and how it goes.
func (n agentTaskNames) restrictedView(root models.AgentTask) agentTaskView {
	v := n.view(root)
	v.Result, v.Error, v.Question, v.Restricted = "", "", nil, true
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
	}
	if q, ok := agenttask.ReadQuestion(t.Question); ok {
		if q.Action != nil {
			q.Action = &agenttask.Action{ID: q.Action.ID, Tool: q.Action.Tool, Summary: q.Action.Summary}
		}
		v.Question = &q
	}
	return v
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

// errAgentTaskRestricted: the tree holds data the viewer may not see
// (agentTaskNames.sees).
var errAgentTaskRestricted = errors.New("Việc này có dữ liệu đơn hàng, khách hàng hoặc công nợ mà tài khoản của bạn chưa được xem.")

func agentTaskError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errAgentTaskRestricted):
		c.JSON(http.StatusForbidden, gin.H{"error": "agent_task_restricted", "message": err.Error()})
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
	out := []agentTaskView{}
	for _, t := range tasks {
		if root, ok := roots[t.RootID]; ok && names.sees(root) {
			out = append(out, names.view(t))
		}
	}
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

func (a AgentTasksAPI) create(c *gin.Context) {
	var req struct {
		AgentID   string          `json:"agent_id"`
		Title     string          `json:"title"`
		Goal      string          `json:"goal"`
		Expected  string          `json:"expected"`
		Inputs    json.RawMessage `json:"inputs"`
		BudgetUSD float64         `json:"budget_usd"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	if refuseWhileAgentsOff(c) {
		return
	}
	ctx := c.Request.Context()
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	agent, err := agents.GetAnyAgent(ctx, tenantID, strings.TrimSpace(req.AgentID))
	if err != nil || !agent.CanRunTasks() || !agent.WorksFor(userID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent_cannot_run_tasks"})
		return
	}
	if !middleware.HasTenantPermission(c, agent.TaskPermission(), "w") {
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
		return
	}
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, tenantID)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	if req.BudgetUSD < 0 || req.BudgetUSD > limits.MaxBudget(agent.OwnerUserID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	t, err := AgentTaskStore().CreateRoot(ctx, agenttask.NewTask{
		TenantID: tenantID, AgentID: agent.ID, OwnerUserID: agent.OwnerUserID, Title: req.Title, Goal: req.Goal, Expected: req.Expected,
		Inputs: req.Inputs, BudgetUSD: limits.TreeBudget(agent, req.BudgetUSD),
	}, userID, limits)
	if err != nil {
		agentTaskError(c, err)
		return
	}
	title := t.Title
	if t.OwnerUserID != "" {
		title = "" // the activity log is open to colleagues
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "agent_tasks.create", "agent_task", t.ID, title, "", c.ClientIP())
	if agentTaskWake != nil {
		agentTaskWake(t)
	}
	c.JSON(http.StatusCreated, gin.H{"task": loadAgentTaskNames(ctx, tenantID, []string{userID}).forViewer(c).view(t)})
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
	eventViews := make([]agentTaskEventView, len(events))
	for i, e := range events {
		eventViews[i] = agentTaskEventView{ID: e.ID, TaskID: e.TaskID, Kind: e.Kind, Actor: names.actor(e.Actor), Text: e.Text, Data: e.Data, At: e.At}
	}
	type fileView struct {
		ID          string    `json:"id"`
		TaskID      string    `json:"task_id"`
		Name        string    `json:"name"`
		ContentType string    `json:"content_type"`
		Size        int       `json:"size"`
		CreatedAt   time.Time `json:"created_at"`
	}
	fileViews := make([]fileView, len(files))
	for i, f := range files {
		fileViews[i] = fileView{ID: f.ID, TaskID: f.TaskID, Name: f.Name, ContentType: f.ContentType, Size: f.Size, CreatedAt: f.CreatedAt}
	}
	c.JSON(http.StatusOK, gin.H{"root_id": t.RootID, "tasks": views, "events": eventViews, "files": fileViews})
}

// agentTaskLoad reads the task of the request for a viewer who may do act to
// its tree; else it has answered the request. A tree the viewer may not
// follow reads as not found.
func agentTaskLoad(c *gin.Context, store agenttask.Store, act agentTaskAct) (models.AgentTask, bool) {
	t, err := store.Get(c.Request.Context(), middleware.GetTenantID(c), c.Param("taskId"))
	viewer := agentTaskNames{}.forViewer(c)
	switch {
	case err != nil:
		agentTaskError(c, err)
	case !viewer.may(t, agentTaskRead):
		agentTaskError(c, agenttask.ErrNotFound)
	case !viewer.may(t, act):
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
	default:
		return t, true
	}
	return t, false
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

// answer applies a reply, an approval decision or a higher budget.
func (a AgentTasksAPI) answer(c *gin.Context) {
	var req struct {
		Text       string  `json:"text"`
		Decision   string  `json:"decision"`
		ApprovalID string  `json:"approval_id"`
		BudgetUSD  float64 `json:"budget_usd"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	ctx := c.Request.Context()
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	id := c.Param("taskId")
	text := strings.TrimSpace(req.Text)
	store := AgentTaskStore()
	t, ok := agentTaskLoad(c, store, agentTaskAnswer)
	if !ok {
		return
	}
	if req.Decision != "" {
		if !agentTaskDecides(t, userID, middleware.GetTenantRole(c)) {
			c.JSON(http.StatusForbidden, gin.H{"error": "agent_task_decision_forbidden",
				"message": "Chỉ người giao việc hoặc chủ tài khoản duyệt được thao tác này."})
			return
		}
	}
	viewer := agentTaskNames{}.forViewer(c)
	open := func(ctx context.Context, s agenttask.Store) (models.AgentTask, error) {
		root, err := s.Get(ctx, tenantID, t.RootID)
		if err == nil && !viewer.sees(root) {
			err = errAgentTaskRestricted
		}
		return root, err
	}
	var err error
	if req.Decision == "approve" {
		box := agentTaskToolbox
		box.Store = store
		if _, err = open(ctx, store); err == nil {
			err = store.ApproveAction(ctx, tenantID, id, userID, req.ApprovalID, text, func(ctx context.Context, t models.AgentTask, action agenttask.Action) (string, error) {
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
			if req.Decision != "" && q.Kind != agenttask.AskApproval {
				return "", nil, agenttask.ErrNotWaiting
			}
			switch q.Kind {
			case agenttask.AskApproval:
				if req.Decision != "reject" {
					return "", nil, agenttask.ErrInvalid
				}
				if req.ApprovalID == "" || q.Action == nil || req.ApprovalID != q.Action.ID {
					return "", nil, agenttask.ErrNotWaiting
				}
				return text, map[string]string{"decision": "Từ chối"}, nil
			case agenttask.AskBudget:
				limits, _, err := agenttask.LoadLimits(ctx, tx.DB, tenantID)
				if err != nil {
					return "", nil, err
				}
				if req.BudgetUSD <= root.SpentUSD || req.BudgetUSD > limits.MaxBudget(t.OwnerUserID) {
					return "", nil, agenttask.ErrInvalid
				}
				if err := tx.RaiseBudget(ctx, tenantID, t.RootID, req.BudgetUSD); err != nil {
					return "", nil, err
				}
				text, data := budgetRaised(req.BudgetUSD)
				return text, data, nil
			default:
				if text == "" || len([]rune(text)) > 4000 {
					return "", nil, agenttask.ErrInvalid
				}
				return text, nil, nil
			}
		})
	}
	if err != nil {
		agentTaskError(c, err)
		return
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "agent_tasks.answer", "agent_task", id, req.Decision, "", c.ClientIP())
	if t.OwnerUserID != "" {
		if err := resumePersonalWork(ctx, store, t, userID); err != nil {
			log.Printf("[agent-tasks] %s: resume what stopped at the budget: %v", t.RootID, err)
		}
	}
	if agentTaskWake != nil {
		agentTaskWake(t)
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a AgentTasksAPI) cancel(c *gin.Context) {
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	if _, ok := agentTaskLoad(c, AgentTaskStore(), agentTaskStop); !ok {
		return
	}
	if err := AgentTaskStore().Cancel(c.Request.Context(), tenantID, c.Param("taskId"), agenttask.UserActor(userID)); err != nil {
		agentTaskError(c, err)
		return
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "agent_tasks.cancel", "agent_task", c.Param("taskId"), "", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// remove deletes an ended tree (by its root).
func (a AgentTasksAPI) remove(c *gin.Context) {
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	if _, ok := agentTaskLoad(c, AgentTaskStore(), agentTaskStop); !ok {
		return
	}
	if err := AgentTaskStore().DeleteTree(c.Request.Context(), tenantID, c.Param("taskId")); err != nil {
		agentTaskError(c, err)
		return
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
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	// ?view=1: the artifact panel's preview (a table, text, html to frame).
	if c.Query("view") == "1" {
		c.JSON(http.StatusOK, artifactview.Preview(f.Name, f.ContentType, f.Data))
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", strings.ReplaceAll(url.PathEscape(f.Name), "'", "%27")))
	c.Data(http.StatusOK, f.ContentType, f.Data)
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
