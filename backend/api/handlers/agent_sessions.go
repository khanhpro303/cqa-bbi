package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agentreview"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/realtime"
)

// AgentSessionsAPI serves every agent run in one list: chat and console
// turns recorded by package agentsession, and the runs of each provider that
// keeps its own store (browser tasks).
type AgentSessionsAPI struct {
	Hub agentsession.Hub
	// Ask is how a review asks the tenant's AI; nil turns reviews off.
	Ask agentreview.Ask
	// Config opens the channels a requester's photo is read from; nil reads none.
	Config *config.Config
}

// NewAgentSessionsAPI reads recorded runs and the given providers' runs.
func NewAgentSessionsAPI(providers ...agentsession.Provider) AgentSessionsAPI {
	all := []agentsession.Provider{recordedRuns{agentsession.Recorded{
		DB: db.DB, Permission: models.PermAIAgentManagement,
		KindPermissions: map[string]string{agents.KindSales: models.PermSalesAgentManagement},
	}}}
	for _, p := range providers {
		if p != nil {
			all = append(all, p)
		}
	}
	return AgentSessionsAPI{Hub: agentsession.Hub{Providers: all, Enrich: agentsession.Enricher(db.DB)}}
}

// Register mounts the routes: managers who may read agent settings see
// every agent's work (chats included), as for browser tasks, except tasks of
// others whose content is not theirs to read (recordedRuns). Deleting runs
// and having the AI review them take the edit grant. Workspace retention also affects Sales runs.
func (a AgentSessionsAPI) Register(tenant *gin.RouterGroup) {
	group := tenant.Group("/agent-sessions", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIAgentManagement, "r"))
	write := middleware.RequirePermission(models.PermAIAgentManagement, "w")
	group.GET("", a.list)
	group.GET("/photos", a.listPhotos)
	group.GET("/retention", a.retention)
	group.PUT("/retention", write, middleware.RequirePermission(models.PermSalesAgentManagement, "w"), a.saveRetention)
	// A review reads the tenant's prompts and rules, as the prompt preview.
	group.POST("/review", write, middleware.RequirePermission(models.PermAIEngines, "r"), middleware.RateLimit(6), a.review)
	group.POST("/delete", write, a.deleteIDs)
	group.POST("/delete-matching", write, a.deleteMatching)
	group.GET("/:sessionId", a.get)
	group.GET("/:sessionId/requester-photo", a.requesterPhoto)
	group.DELETE("/:sessionId", write, a.deleteOne)
}

func agentSessionViewer(c *gin.Context) agentsession.Viewer {
	return agentsession.Viewer{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c),
		Can: func(permission, action string) bool {
			if permission == readsEveryAssistant {
				return middleware.GetTenantRole(c) == "owner"
			}
			return middleware.HasTenantPermission(c, permission, action)
		},
	}
}

// sessionQuery reads the list's filters (source, state, agent, q) and
// cursor (before, before_id) from the query string.
func sessionQuery(c *gin.Context) (agentsession.Query, bool) {
	q := agentsession.Query{
		Source: strings.TrimSpace(c.Query("source")), State: strings.TrimSpace(c.Query("state")),
		AgentID: strings.TrimSpace(c.Query("agent")), Text: clipQuery(c.Query("q"), 120),
	}
	if limit, err := strconv.Atoi(c.DefaultQuery("limit", "30")); err == nil {
		q.Limit = limit
	}
	if before := c.Query("before"); before != "" {
		at, err := time.Parse(time.RFC3339Nano, before)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_cursor"})
			return q, false
		}
		q.Before = &agentsession.Cursor{At: at, ID: clipQuery(c.Query("before_id"), 120)}
	}
	return q, true
}

func (a AgentSessionsAPI) list(c *gin.Context) {
	q, ok := sessionQuery(c)
	if !ok {
		return
	}
	page, err := a.Hub.List(c.Request.Context(), agentSessionViewer(c), q)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, page)
}

func (a AgentSessionsAPI) get(c *gin.Context) {
	session, events, err := a.Hub.Get(c.Request.Context(), agentSessionViewer(c), c.Param("sessionId"))
	switch {
	case errors.Is(err, agentsession.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "agent_session_not_found"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"session": session, "events": events})
}

// review has the tenant's AI read the runs picked on the page and say what
// caused what went wrong. The answer goes back to the page only: nothing is
// stored and no agent changes. Each run is read as the viewer may read it.
func (a AgentSessionsAPI) review(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.IDs) == 0 || len(req.IDs) > agentreview.MaxRuns {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	ctx, viewer := c.Request.Context(), agentSessionViewer(c)
	tenantID := middleware.GetTenantID(c)
	runs := make([]agentreview.Run, 0, len(req.IDs))
	for i, id := range req.IDs {
		if slices.Contains(req.IDs[:i], id) {
			continue
		}
		session, events, err := a.Hub.Get(ctx, viewer, id)
		switch {
		case errors.Is(err, agentsession.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "agent_session_not_found"})
			return
		case err != nil:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
			return
		case !agentreview.Reviewable(*session):
			c.JSON(http.StatusConflict, gin.H{"error": "agent_session_not_reviewable"})
			return
		}
		runs = append(runs, agentreview.Run{Session: *session, Events: events})
	}
	if err := setUpReviewRuns(ctx, tenantID, runs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	report, err := agentreview.Review(ctx, tenantID, runs, a.Ask)
	switch {
	case errors.Is(err, agentreview.ErrNoAI):
		c.JSON(http.StatusConflict, gin.H{"error": "ai_not_configured"})
		return
	case err != nil:
		log.Printf("[agentreview] tenant=%s runs=%d: %v", tenantID, len(runs), err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "ai_review_failed"})
		return
	}
	detail, _ := json.Marshal(map[string]any{"ids": req.IDs, "findings": len(report.Findings)})
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "agent_sessions.review", "agent_session", "", string(detail), "", c.ClientIP())
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, report)
}

// setUpReviewRuns adds to each run what its agent is given now, from the prompt
// preview of the agent editor; none for a run whose agent is gone. Runs of one
// agent in one team share a setup. A run that kept its own setup gets it too,
// with the same description of today's to compare it with.
func setUpReviewRuns(ctx context.Context, tenantID string, runs []agentreview.Run) error {
	kept, err := keptSetups(ctx, tenantID, runs)
	if err != nil {
		return err
	}
	setups, today := map[string]*agentreview.Setup{}, map[string]*agents.Setup{}
	for i := range runs {
		ref := runs[i].Session.Agent
		if was := kept[ref.Setup]; was != nil {
			runs[i].AtRun = was
			ref.ID = was.Agent.ID // the page may name a later agent with this key
		}
		if ref.ID == "" {
			continue
		}
		agent, err := agents.GetAnyAgent(ctx, tenantID, ref.ID)
		if errors.Is(err, agents.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		team, err := reviewTeam(ctx, tenantID, agent, runs[i].Session.Channel)
		if err != nil {
			return err
		}
		plan := agents.Plan{Mode: agents.ModeAgent, Selection: agents.Selection{Team: team, Agent: agent}}
		tier := cmp.Or(ref.Tier, agents.TierPublic)
		var now *agents.Setup
		if was := runs[i].AtRun; was != nil {
			key := agent.ID + " " + team.ID + " " + ref.Setup
			if today[key] == nil {
				today[key] = setupToday(tenantID, plan, *was)
			}
			now = today[key]
			runs[i].Now = now
			// The turn may have been signed for less than its agent has.
			plan.Selection.Agent.Tools = now.Tools()
			plan.Selection.Agent.Options.InlineGuides = agent.Options.InlineGuides || !now.ReadsGuides()
		}
		guest := now != nil && now.Guest
		key := fmt.Sprintf("%s %s %s %t %q %t %t %t", agent.ID, team.ID, tier, plan.GuidesOnDemand(), plan.Selection.Agent.Tools,
			guest, guest && now.PersonalZalo, guest && now.AllowQuiet)
		if setups[key] == nil {
			setups[key] = reviewSetup(ctx, tenantID, plan, tier, now)
		}
		runs[i].Setup = setups[key]
	}
	return nil
}

// reviewSetup is what the agent of plan is given today: as the prompt preview
// lists it, or for a run that answered an unverified guest, what now (its
// setup today) holds with the blocks such a turn may add.
func reviewSetup(ctx context.Context, tenantID string, plan agents.Plan, tier string, now *agents.Setup) *agentreview.Setup {
	agent := plan.Selection.Agent
	out := &agentreview.Setup{Name: agent.Name, Audience: agent.Audience, Tools: agent.Tools}
	if now != nil && now.Guest {
		blocks := []string{engine.PromptChatMemoryContext, engine.PromptComplaintBot}
		if !now.PersonalZalo {
			blocks = append(blocks, engine.PromptUnansweredHandover)
		}
		out.Guest, out.Parts = true, append(now.Parts(), conditionalParts(tenantID, plan, blocks...)...)
		return out
	}
	preview := buildPromptPreview(ctx, tenantID, plan, tier)
	out.Parts = slices.Concat(preview.Parts, preview.Context)
	return out
}

// keptSetups are the setups recorded with runs, by id.
func keptSetups(ctx context.Context, tenantID string, runs []agentreview.Run) (map[string]*agents.Setup, error) {
	var ids []string
	for _, run := range runs {
		if id := run.Session.Agent.Setup; id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	bodies, err := agentsession.Setups(ctx, db.DB, tenantID, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]*agents.Setup{}
	for id, body := range bodies {
		var setup agents.Setup
		if err := json.Unmarshal([]byte(body), &setup); err != nil {
			// The review still works without it, as for a run that kept none.
			log.Printf("[agentreview] tenant=%s read setup %s: %v", tenantID, id, err)
			continue
		}
		out[id] = &setup
	}
	return out, nil
}

// setupToday is the setup a turn like the one of was would have now: plan is
// today's agent, signed the way that turn was. A turn signed for less than its
// agent has was kept to documents
// (engine.GroupPermissionContext.RestrictToKnowledge), a guest's also to the
// complaint tool on a turn that took complaints.
func setupToday(tenantID string, plan agents.Plan, was agents.Setup) *agents.Setup {
	grant := engine.GroupPermissionContext{TenantID: tenantID, AgentType: was.Tier, PersonalZalo: was.PersonalZalo}
	plan.Sign(&grant)
	var now agents.Setup
	if was.Guest {
		grant.Complaints = slices.Contains(was.SignedTools, agents.ToolComplaintRecord) && plan.Allows(agents.ToolComplaintRecord)
		restrictPersonalZaloGuestTools(&grant)
		now = plan.GuestTurn(&grant, was.AllowQuiet).Setup
	} else {
		var full engine.GroupPermissionContext
		agents.Selection{Agent: was.Agent}.ApplyTo(&full)
		if slices.ContainsFunc(full.AgentTools, func(tool string) bool { return !slices.Contains(was.SignedTools, tool) }) {
			grant.RestrictToKnowledge()
		}
		plan = plan.ForGrant(&grant)
		now = plan.Setup(was.Tier, was.AllowQuiet, was.PersonalZalo, plan.ReplyGuideParts(tenantID, was.AllowQuiet, was.PersonalZalo))
	}
	now.SignedTools = grant.AgentTools
	return &now
}

// reviewTeam is the team whose persona the agent speaks with on a channel: the
// sales team for a sales agent, else the channel's team when the agent is in
// it.
func reviewTeam(ctx context.Context, tenantID string, agent agents.Agent, channel *agentsession.Ref) (agents.Team, error) {
	if agent.IsSales() {
		team, _, err := agents.SalesTeam(ctx, tenantID)
		return team, err
	}
	channelID := ""
	if channel != nil {
		channelID = channel.ID
	}
	team, _, err := agents.TeamForChannel(ctx, tenantID, channelID)
	if err != nil || !slices.ContainsFunc(team.Members, func(a agents.Agent) bool { return a.ID == agent.ID }) {
		return agents.Team{}, err
	}
	return team, nil
}

// deleteOne deletes one run: 404 when the viewer cannot see it, 409 when
// it may not be deleted now (still at work, or its agent needs a grant
// the viewer lacks).
func (a AgentSessionsAPI) deleteOne(c *gin.Context) {
	id := c.Param("sessionId")
	v := agentSessionViewer(c)
	deleted, err := a.Hub.Delete(c.Request.Context(), v, []string{id})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	if len(deleted) == 0 {
		if _, _, err := a.Hub.Get(c.Request.Context(), v, id); errors.Is(err, agentsession.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "agent_session_not_found"})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"error": "agent_session_not_deletable"})
		return
	}
	a.afterDelete(c, deleted, nil)
	c.JSON(http.StatusOK, gin.H{"deleted": deleted})
}

// deleteIDs deletes the runs picked on the page; it returns the ones it
// removed (the others are still at work or not the viewer's to delete).
func (a AgentSessionsAPI) deleteIDs(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.IDs) == 0 || len(req.IDs) > agentsession.MaxDeleteIDs {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	deleted, err := a.Hub.Delete(c.Request.Context(), agentSessionViewer(c), req.IDs)
	if len(deleted) > 0 {
		a.afterDelete(c, deleted, nil)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": deleted, "kept": len(req.IDs) - len(deleted)})
}

// deleteMatching deletes the runs the list's filters select, up to the
// time given in before (required: runs that arrive later stay). With
// dry_run=1 it only counts them, for the confirmation.
func (a AgentSessionsAPI) deleteMatching(c *gin.Context) {
	q, ok := sessionQuery(c)
	if !ok {
		return
	}
	if q.Before == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "before_required"})
		return
	}
	dryRun := c.Query("dry_run") == "1" || c.Query("dry_run") == "true"
	bulk, err := a.Hub.DeleteMatching(c.Request.Context(), agentSessionViewer(c), q, agentsession.MaxDeleteMatching, dryRun)
	if len(bulk.Deleted) > 0 {
		a.afterDelete(c, bulk.Deleted, map[string]any{
			"source": q.Source, "state": q.State, "agent": q.AgentID, "q": q.Text, "before": q.Before.At,
		})
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	c.JSON(http.StatusOK, bulk)
}

// afterDelete records who deleted what and tells open pages to refresh.
func (a AgentSessionsAPI) afterDelete(c *gin.Context, deleted []string, filter map[string]any) {
	tenantID := middleware.GetTenantID(c)
	detail := map[string]any{"count": len(deleted), "ids": deleted[:min(len(deleted), 50)]}
	if filter != nil {
		detail["filter"] = filter
	}
	raw, _ := json.Marshal(detail)
	resource := ""
	if len(deleted) == 1 {
		resource = deleted[0]
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "agent_sessions.delete", "agent_session", resource, string(raw), "", c.ClientIP())
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		realtime.Publish(ctx, tenantID, agentsession.EventSessionsUpdated)
	}()
}

// agentSessionRetention is a tenant's policy as the page shows it.
type agentSessionRetention struct {
	Policy  agentsession.Policy `json:"policy"`
	Default agentsession.Policy `json:"default"`
	Custom  bool                `json:"custom"`
	MaxDays int                 `json:"max_days"`
}

func (a AgentSessionsAPI) retentionView(c *gin.Context) (agentSessionRetention, error) {
	policy, custom, err := agentsession.TenantPolicy(c.Request.Context(), db.DB, middleware.GetTenantID(c))
	return agentSessionRetention{Policy: policy, Default: agentsession.DefaultPolicy(), Custom: custom, MaxDays: agentsession.MaxRetentionDays}, err
}

func (a AgentSessionsAPI) retention(c *gin.Context) {
	view, err := a.retentionView(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	c.JSON(http.StatusOK, view)
}

// saveRetention sets how long the tenant keeps steps and runs (0 = the
// server default; both 0 = back to the default).
func (a AgentSessionsAPI) saveRetention(c *gin.Context) {
	var req agentsession.Policy
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tenantID := middleware.GetTenantID(c)
	if err := agentsession.SaveTenantPolicy(c.Request.Context(), db.DB, tenantID, req); errors.Is(err, agentsession.ErrInvalidPolicy) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_retention"})
		return
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	raw, _ := json.Marshal(req)
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "agent_sessions.retention", "settings", agentsession.RetentionSettingKey, string(raw), "", c.ClientIP())
	view, err := a.retentionView(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent_sessions_unavailable"})
		return
	}
	c.JSON(http.StatusOK, view)
}

func clipQuery(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
