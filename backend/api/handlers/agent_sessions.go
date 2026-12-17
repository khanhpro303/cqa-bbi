package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// AgentSessionsAPI serves every agent run in one list: chat and console
// turns recorded by package agentsession, and the runs of each provider that
// keeps its own store (browser tasks).
type AgentSessionsAPI struct {
	Hub agentsession.Hub
}

// NewAgentSessionsAPI reads recorded runs and the given providers' runs.
func NewAgentSessionsAPI(providers ...agentsession.Provider) AgentSessionsAPI {
	all := []agentsession.Provider{agentsession.Recorded{
		DB: db.DB, Permission: models.PermAIAgentManagement,
		KindPermissions: map[string]string{agents.KindSales: models.PermSalesAgentManagement},
	}}
	for _, p := range providers {
		if p != nil {
			all = append(all, p)
		}
	}
	return AgentSessionsAPI{Hub: agentsession.Hub{Providers: all, Enrich: agentsession.Enricher(db.DB)}}
}

// Register mounts the routes: managers who may read agent settings see
// every agent's work (chats included), as for browser tasks.
func (a AgentSessionsAPI) Register(tenant *gin.RouterGroup) {
	group := tenant.Group("/agent-sessions", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIAgentManagement, "r"))
	group.GET("", a.list)
	group.GET("/:sessionId", a.get)
}

func agentSessionViewer(c *gin.Context) agentsession.Viewer {
	return agentsession.Viewer{
		TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c),
		Can: func(permission, action string) bool { return middleware.HasTenantPermission(c, permission, action) },
	}
}

func (a AgentSessionsAPI) list(c *gin.Context) {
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
			return
		}
		q.Before = &agentsession.Cursor{At: at, ID: clipQuery(c.Query("before_id"), 120)}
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

func clipQuery(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
