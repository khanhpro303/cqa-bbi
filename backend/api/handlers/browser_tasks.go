package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

type BrowserTaskAPI struct {
	Store    browseragent.Store
	Settings browseragent.Settings
	Policies *browseragent.Policies
	Client   *playwright.Client
	// Browsers opens browsers at Steel or Kitesurf and keeps the saved sign-ins.
	// Without it every browser comes from Client.
	Browsers *browseragent.Browsers
	Config   *config.Config
	Enqueue  func(context.Context, string, string) error
	Release  func(context.Context, string, string, uint64) error
}

func (a BrowserTaskAPI) Register(tenant *gin.RouterGroup) {
	group := tenant.Group("/browser-tasks", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIAgentManagement, "r"))
	group.GET("", a.list)
	group.POST("/:taskId/review", middleware.RequirePermission(models.PermAIAgentManagement, "w"), a.review)
	if a.Policies != nil {
		engines := tenant.Group("/browser-tasks/settings", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIEngines, "r"))
		engines.GET("", a.settings)
		engines.PUT("", middleware.RequirePermission(models.PermAIEngines, "w"), a.settings)
		if a.Browsers != nil {
			a.registerSteel(engines)
			a.registerKitesurf(engines)
		}
		group.GET("/agents/:agentId", a.grant)
		group.PUT("/agents/:agentId", middleware.RequirePermission(models.PermAIAgentManagement, "w"), a.grant)
		group.POST("/agents/:agentId/test", middleware.RequirePermission(models.PermAIAgentManagement, "w"), a.test)
	}
	group.POST("", middleware.RequirePermission(models.PermAIAgentManagement, "w"), a.create)
	group.GET("/:taskId", a.get)
	group.GET("/:taskId/logs", a.logs)
	group.POST("/:taskId/approval", middleware.RequirePermission(models.PermAIAgentManagement, "w"), a.decide)
}

func browserAgentAllowed(c *gin.Context, agent agents.Agent, action string) bool {
	return !agent.IsSales() || middleware.HasTenantPermission(c, models.PermSalesAgentManagement, action)
}

// Deleted agents have no reliable kind. Only operators with both grants can
// access their historical tasks.
func (a BrowserTaskAPI) accessibleTask(c *gin.Context, action string) (models.BrowserTask, error) {
	ctx, tenant := c.Request.Context(), middleware.GetTenantID(c)
	task, err := a.Store.Get(ctx, tenant, c.Param("taskId"))
	if err != nil || middleware.HasTenantPermission(c, models.PermSalesAgentManagement, action) {
		return task, err
	}
	agent, err := agents.GetAgent(ctx, tenant, task.AgentID)
	if err != nil || !browserAgentAllowed(c, agent, action) {
		return models.BrowserTask{}, gorm.ErrRecordNotFound
	}
	return task, nil
}

func (a BrowserTaskAPI) create(c *gin.Context) {
	var input struct {
		Goal     string `json:"goal"`
		AgentID  string `json:"agent_id"`
		EntryURL string `json:"entry_url"`
	}
	if refuseWhileAgentsOff(c) {
		return
	}
	ctx := c.Request.Context()
	tenant := middleware.GetTenantID(c)
	settings, err := a.current(ctx, tenant)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32768)
	if c.ShouldBindJSON(&input) != nil || strings.TrimSpace(input.Goal) == "" ||
		len([]rune(input.Goal)) > 4000 || !settings.AllowsEntry(tenant, input.EntryURL) && !settings.OpenEntry(tenant, input.EntryURL) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_browser_task"})
		return
	}
	agent, err := agents.GetAgent(ctx, tenant, input.AgentID)
	if err != nil || !browserAgentAllowed(c, agent, "w") || !settings.AllowsAgent(tenant, agent) || !settings.AllowsTask(models.BrowserTask{TenantID: tenant, AgentID: agent.ID, Runtime: agent.Runtime, EntryURL: input.EntryURL}) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "browser_task_agent_unavailable"})
		return
	}
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: agent.ID, Runtime: agent.Runtime,
		TokenLimit: settings.MaxTokens, TimeLimit: settings.MaxSeconds, CreatedBy: middleware.GetUserID(c), Goal: strings.TrimSpace(input.Goal), EntryURL: input.EntryURL}
	if a.Browsers != nil {
		if err := a.Browsers.Ready(ctx, task); err != nil {
			steelError(c, err)
			return
		}
	}
	if err := a.Store.Create(ctx, &task); err != nil {
		browserTaskError(c, err)
		return
	}
	agentsession.NameLater(func(ctx context.Context, name agentsession.Namer) {
		title := name(ctx, agentsession.NameRequest{TenantID: tenant, Ask: task.Goal, Meta: agentsession.Meta{
			Source: SourceBrowser, RequesterID: task.CreatedBy, AgentID: agent.ID, AgentKey: agent.Key,
		}})
		if title == "" {
			return // the task is listed by the start of its goal
		}
		if err := a.Store.Name(ctx, tenant, task.ID, title); err != nil {
			log.Printf("[browser-task] name task %s: %v", task.ID, err)
		}
	})
	// A failed enqueue is recovered from the queued MySQL row by the worker.
	if a.Enqueue != nil {
		_ = a.Enqueue(ctx, tenant, task.ID)
	}
	c.JSON(http.StatusAccepted, gin.H{"id": task.ID, "status": task.Status, "runtime": task.Runtime})
}

func (a BrowserTaskAPI) get(c *gin.Context) {
	ctx := c.Request.Context()
	task, err := a.accessibleTask(c, "r")
	if err != nil {
		browserTaskError(c, err)
		return
	}
	rows, err := a.Store.Steps(ctx, task.TenantID, task.ID)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	steps := make([]gin.H, 0, len(rows))
	for _, step := range rows {
		steps = append(steps, gin.H{"revision": step.Revision, "position": step.Position, "status": step.Status,
			"attempts": step.Attempts, "tool_calls": step.Calls, "definition": json.RawMessage(step.Definition), "evidence": json.RawMessage(step.Evidence)})
	}
	result := gin.H{"goal": task.Goal, "entry_url": task.EntryURL, "id": task.ID, "status": task.Status, "runtime": task.Runtime, "agent_id": task.AgentID,
		"revision": task.Revision, "position": task.Position, "tokens": task.Tokens, "error_code": task.ErrorCode,
		"steps": steps, "created_at": task.CreatedAt, "updated_at": task.UpdatedAt}
	if task.Status == browseragent.WaitingForHuman && middleware.HasTenantPermission(c, models.PermAIAgentManagement, "w") {
		approval, err := browseragent.PendingApproval(task)
		if err != nil {
			browserTaskError(c, err)
			return
		}
		result["approval"] = gin.H{"id": approval.ID, "tool": approval.Tool, "url": approval.URL,
			"target_labels": approval.TargetLabels, "arguments": approval.Arguments, "origin": approval.Origin, "requested_at": task.ApprovalAt}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, result)
}

func (a BrowserTaskAPI) logs(c *gin.Context) {
	ctx := c.Request.Context()
	task, err := a.accessibleTask(c, "r")
	if err != nil {
		browserTaskError(c, err)
		return
	}
	after, err := strconv.ParseUint(c.DefaultQuery("after", "0"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_cursor"})
		return
	}
	rows, err := a.Store.Logs(ctx, task.TenantID, task.ID, after, 100)
	if err != nil {
		browserTaskError(c, err)
		return
	}
	logs := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		after = row.ID
		logs = append(logs, gin.H{"id": row.ID, "kind": row.Kind, "detail": row.Detail, "revision": row.Revision,
			"position": row.Position, "created_at": row.CreatedAt})
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"logs": logs, "next_after": strconv.FormatUint(after, 10)})
}

func (a BrowserTaskAPI) decide(c *gin.Context) {
	var input struct {
		ID       string `json:"approval_id"`
		Decision string `json:"decision"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if c.ShouldBindJSON(&input) != nil || len(input.ID) != 36 || (input.Decision != "approve" && input.Decision != "reject") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_browser_approval"})
		return
	}
	ctx := c.Request.Context()
	tenant, id := middleware.GetTenantID(c), c.Param("taskId")
	if _, err := a.accessibleTask(c, "w"); err != nil {
		browserTaskError(c, err)
		return
	}
	approve := input.Decision == "approve"
	if err := a.Store.Decide(ctx, tenant, id, input.ID, middleware.GetUserID(c), approve, time.Now()); err != nil {
		browserTaskError(c, err)
		return
	}
	if !approve && a.Release != nil {
		if task, err := a.Store.Get(ctx, tenant, id); err == nil {
			_ = a.Release(ctx, tenant, id, task.Lease)
		}
	}
	if approve && a.Enqueue != nil {
		_ = a.Enqueue(ctx, tenant, id)
	}
	c.Status(http.StatusAccepted)
}

func browserTaskError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "browser_task_not_found"})
	case errors.Is(err, browseragent.ErrApprovalConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "browser_approval_conflict"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "browser_task_unavailable"})
	}
}
