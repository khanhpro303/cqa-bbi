package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/text/unicode/norm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// personalAssistantsAPI serves "Trợ lý của tôi": the assistants a staff
// member makes for themselves. The work they do is agent tasks
// (AgentTasksAPI, scope "mine").
type personalAssistantsAPI struct{ cfg *config.Config }

// RegisterPersonalAssistantRoutes mounts the routes of "Trợ lý của tôi".
func RegisterPersonalAssistantRoutes(tenant *gin.RouterGroup, cfg *config.Config) {
	a := personalAssistantsAPI{cfg: cfg}
	group := tenant.Group("/my-assistants", middleware.RequirePermission(models.PermPersonalAssistants, "r"))
	write := middleware.RequirePermission(models.PermPersonalAssistants, "w")
	group.GET("", a.list)
	group.GET("/options", a.options)
	group.POST("", write, a.save)
	group.PUT("/:assistantId", write, a.save)
	group.DELETE("/:assistantId", write, a.remove)
	group.GET("/chats", a.chats)
	group.GET("/schedules", a.schedules)
	group.POST("/schedules", write, a.saveSchedule)
	group.PUT("/schedules/:scheduleId", write, a.saveSchedule)
	group.DELETE("/schedules/:scheduleId", write, a.removeSchedule)

	// Training the second brain waits for the same confirmation (secondBrainPerson).
	tenant.GET("/my-assistants/chats/:chatId", middleware.RequireAnyPermission(models.PermPersonalAssistants+":r", models.PermSecondBrain+":w"), a.chat)
	tenant.POST("/my-assistants/chats/:chatId/confirm", middleware.RequireAnyPermission(models.PermPersonalAssistants+":w", models.PermSecondBrain+":w"), a.confirmChat)
}

// personalAssistant is what a person sets on their assistant. The rest of an
// agent is not theirs to choose: it always works natively, for staff.
type personalAssistant struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	SystemPrompt  string   `json:"system_prompt"`
	Tools         []string `json:"tools"`
	KnowledgeTags []string `json:"knowledge_tags"`
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	// BudgetUSD caps the cost of each task given to it (0 = the default).
	BudgetUSD float64 `json:"budget_usd"`
	// Delegates are the person's other assistants it may give work to.
	Delegates []string `json:"delegates"`
	IsActive  bool     `json:"is_active"`
}

func personalAssistantOf(a agents.Agent) personalAssistant {
	return personalAssistant{
		ID: a.ID, Name: a.Name, Description: a.Description, SystemPrompt: a.SystemPrompt, Tools: a.Tools, KnowledgeTags: a.KnowledgeTags,
		Provider: a.Provider, Model: a.Model, BudgetUSD: a.Options.TaskBudgetUSD, Delegates: append([]string{}, a.Options.Delegates...), IsActive: a.IsActive,
	}
}

func (p personalAssistant) agent() agents.Agent {
	return agents.Agent{
		ID: p.ID, Name: p.Name, Description: p.Description, SystemPrompt: p.SystemPrompt, Tools: p.Tools, KnowledgeTags: p.KnowledgeTags,
		Provider: p.Provider, Model: p.Model, IsActive: p.IsActive,
		Options: agents.Options{TaskBudgetUSD: p.BudgetUSD, Delegates: p.Delegates},
	}
}

// list returns the person's assistants and what each is on now.
func (a personalAssistantsAPI) list(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	out, err := assistantsOf(ctx, person)
	if err != nil {
		agentError(c, "list personal assistants", err)
		return
	}
	open, err := AgentTaskStore().OpenOf(ctx, person.tenantID, person.userID)
	if err != nil {
		agentServerError(c, "list open work", err)
		return
	}
	hidden, err := AgentTaskStore().DataHidden(ctx, person.tenantID, open, person.may)
	if err != nil {
		agentServerError(c, "check the data of open work", err)
		return
	}
	given := map[string]string{}
	for _, t := range open {
		if t.ID == t.RootID {
			given[t.ID] = t.Title
		}
	}
	type workView struct {
		AssistantID string `json:"assistant_id"`
		TaskID      string `json:"task_id"`
		RootID      string `json:"root_id"`
		Title       string `json:"title"`
		Status      string `json:"status"`
	}
	work := make([]workView, len(open))
	for i, t := range open {
		work[i] = workView{AssistantID: t.AgentID, TaskID: t.ID, RootID: t.RootID, Title: t.Title, Status: t.Status}
		if hidden[t.RootID] {
			// An assistant names a part, maybe after the data it read.
			work[i].Title = given[t.RootID]
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"assistants": out, "work": work})
}

// assistantsOf returns a person's assistants, oldest first.
func assistantsOf(ctx context.Context, person workspacePerson) ([]personalAssistant, error) {
	if person.userID == "" {
		return nil, agents.ErrNotFound
	}
	own, err := agents.ListAgentsOf(ctx, person.tenantID, person.userID)
	if err != nil {
		return nil, err
	}
	mine := make(map[string]bool, len(own))
	for _, listed := range own {
		mine[listed.ID] = true
	}
	out := make([]personalAssistant, len(own))
	for i, listed := range own {
		full, err := agents.GetPersonalAgent(ctx, person.tenantID, person.userID, listed.ID)
		if err != nil {
			return nil, err
		}
		out[i] = personalAssistantOf(full)
		// One deleted since is no teammate any more.
		out[i].Delegates = slices.DeleteFunc(out[i].Delegates, func(id string) bool { return !mine[id] })
	}
	return out, nil
}

// assistantChoices is what a person may give their assistants: the tools and
// what each still needs, the providers the company has a key for, and the
// limits in force; enabled is the company's AI Agents switch, without which
// no work starts.
type assistantChoices struct {
	Tools     []agents.PersonalTool `json:"tools"`
	Providers []assistantProvider   `json:"providers"`
	Enabled   bool                  `json:"enabled"`
	Limits    assistantLimits       `json:"limits"`
}

type assistantProvider struct {
	Provider     string `json:"provider"`
	DefaultModel string `json:"default_model"`
}

type assistantLimits struct {
	Agents       int     `json:"agents"`
	OpenTasks    int     `json:"open_tasks"`
	BudgetUSD    float64 `json:"budget_usd"`
	MaxBudgetUSD float64 `json:"max_budget_usd"`
	// Schedules a person may keep; 0 = the company has them off.
	Schedules int `json:"schedules"`
}

func (a personalAssistantsAPI) options(c *gin.Context) {
	choices, err := a.choices(c.Request.Context(), requestPerson(c))
	if err != nil {
		agentServerError(c, "load the choices for assistants", err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, choices)
}

func (a personalAssistantsAPI) choices(ctx context.Context, person workspacePerson) (assistantChoices, error) {
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, person.tenantID)
	if err != nil {
		return assistantChoices{}, err
	}
	enabled, err := agentswitch.Enabled(db.DB.WithContext(ctx), person.tenantID)
	if err != nil {
		return assistantChoices{}, err
	}
	schedules := limits.PersonalSchedules
	if limits.PersonalSchedulesOff {
		schedules = 0
	}
	out := assistantChoices{
		Tools:     agents.PersonalTools(person.may),
		Providers: []assistantProvider{},
		Enabled:   enabled,
		Limits: assistantLimits{Agents: limits.PersonalAgents, OpenTasks: limits.PersonalOpen,
			BudgetUSD: limits.TreeBudget(agents.Agent{OwnerUserID: person.userID}, 0), MaxBudgetUSD: limits.PersonalBudgetUSD,
			Schedules: schedules},
	}
	// The company's own choice of AI comes first, with its model.
	company, err := engine.TenantDefaultAIModel(person.tenantID)
	if err != nil {
		return assistantChoices{}, err
	}
	for _, provider := range ai.Providers {
		switch {
		case !a.hasKey(person.tenantID, provider):
		case provider == company.Provider:
			out.Providers = slices.Insert(out.Providers, 0, assistantProvider{Provider: provider, DefaultModel: company.Model})
		default:
			out.Providers = append(out.Providers, assistantProvider{Provider: provider, DefaultModel: ai.DefaultModel(provider)})
		}
	}
	return out, nil
}

func (a personalAssistantsAPI) hasKey(tenantID, provider string) bool {
	key, _, err := engine.TenantProviderCredentials(tenantID, a.cfg, provider)
	return err == nil && key != ""
}

// errTooManyAssistants: the person already has limit assistants.
type errTooManyAssistants struct{ limit int }

func (e errTooManyAssistants) Error() string {
	return fmt.Sprintf("bạn đã có đủ %d trợ lý", e.limit)
}

func (a personalAssistantsAPI) save(c *gin.Context) {
	var in personalAssistant
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	in.ID = c.Param("assistantId")
	saved, err := a.store(c.Request.Context(), requestPerson(c), in)
	var tooMany errTooManyAssistants
	if errors.As(err, &tooMany) {
		c.JSON(http.StatusConflict, gin.H{"error": "too_many_assistants", "limit": tooMany.limit})
		return
	}
	if err != nil {
		agentError(c, "save personal assistant", err)
		return
	}
	c.JSON(http.StatusOK, saved)
}

// store creates (without an ID) or changes one of the person's assistants.
func (a personalAssistantsAPI) store(ctx context.Context, person workspacePerson, in personalAssistant) (personalAssistant, error) {
	limits, _, err := agenttask.LoadLimits(ctx, db.DB, person.tenantID)
	if err != nil {
		return personalAssistant{}, err
	}
	if err := a.check(ctx, person.tenantID, person.userID, in, limits); err != nil {
		return personalAssistant{}, err
	}
	saved, err := agents.SavePersonalAgent(ctx, person.tenantID, person.userID, in.agent(), limits.PersonalAgents)
	if errors.Is(err, agents.ErrTooManyPersonal) {
		return personalAssistant{}, errTooManyAssistants{limits.PersonalAgents}
	}
	if err != nil {
		return personalAssistant{}, err
	}
	action := "personal_assistant.updated"
	if in.ID == "" {
		action = "personal_assistant.created"
	}
	// Without its name or purpose: the activity log is open to colleagues.
	person.log(action, "ai_agent", saved.ID, "model="+saved.Provider+"/"+saved.Model)
	return personalAssistantOf(saved), nil
}

// sameAssistantName compares names but for case and how accents are encoded.
func sameAssistantName(a, b string) bool {
	return strings.EqualFold(norm.NFC.String(strings.TrimSpace(a)), norm.NFC.String(strings.TrimSpace(b)))
}

// check refuses what would only fail once the assistant works.
func (a personalAssistantsAPI) check(ctx context.Context, tenantID, userID string, in personalAssistant, limits agenttask.Limits) error {
	if in.BudgetUSD > limits.PersonalBudgetUSD {
		return &agents.ValidationError{Field: "budget_usd", Message: "vượt hạn mức quản trị cho phép"}
	}
	if provider := strings.ToLower(strings.TrimSpace(in.Provider)); ai.ValidProvider(provider) && !a.hasKey(tenantID, provider) {
		return &agents.ValidationError{Field: "provider", Message: "công ty chưa kết nối nhà cung cấp này"}
	}
	own, err := agents.ListAgentsOf(ctx, tenantID, userID)
	if err != nil {
		return err
	}
	mine, taken, kept := map[string]bool{}, false, false
	for _, mate := range own {
		mine[mate.ID] = true
		same := sameAssistantName(mate.Name, in.Name)
		taken = taken || (same && mate.ID != in.ID)
		kept = kept || (same && mate.ID == in.ID)
	}
	// Work is given by name in chat: one name, one assistant.
	if taken && !kept {
		return &agents.ValidationError{Field: "name", Message: "bạn đã có trợ lý tên này"}
	}
	for _, id := range in.Delegates {
		if !mine[id] {
			return &agents.ValidationError{Field: "delegates", Message: "chỉ giao việc được cho trợ lý khác của bạn"}
		}
	}
	return nil
}

// remove deletes an assistant and stops what it was on.
func (a personalAssistantsAPI) remove(c *gin.Context) {
	ctx, tenantID, userID, id := c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c), c.Param("assistantId")
	if err := agents.DeletePersonalAgent(ctx, tenantID, userID, id); err != nil {
		agentError(c, "delete personal assistant", err)
		return
	}
	stopPersonalWork(ctx, tenantID, userID, userID, func(t models.AgentTask) bool { return t.AgentID == id })
	logAgentActivity(c, "personal_assistant.deleted", "ai_agent", id, "")
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// stopPersonalWork stops the open work of userID's assistants that which
// picks, with the approvals it waits for; by is who had it stopped.
func stopPersonalWork(ctx context.Context, tenantID, userID, by string, which func(models.AgentTask) bool) {
	store := AgentTaskStore()
	open, err := store.OpenOf(ctx, tenantID, userID)
	for _, t := range open {
		if !which(t) {
			continue
		}
		// Stopping a task stops what is under it, which may come next here.
		if stop := store.Cancel(ctx, tenantID, t.ID, agenttask.UserActor(by)); !errors.Is(stop, agenttask.ErrEnded) {
			err = errors.Join(err, stop)
		}
	}
	if err != nil {
		// Its next run would fail the work anyway: the assistants are gone.
		log.Printf("[my-assistants] stop the work of %s: %v", userID, err)
	}
}
