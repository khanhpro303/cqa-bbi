package handlers

import (
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The app's view of the AI's long-term memory (package agentmemory). Every
// member sees their own memories and the company's (those about customers
// only when they may see the customer); whoever may teach company memories
// (agentmemory.CanTeachCompany) lists everyone's (owner=all), edits company
// memories and archives any.

type agentMemoryView struct {
	models.AgentMemory
	ShortID   string `json:"short_id"`
	OwnerName string `json:"owner_name,omitempty"`
	Mine      bool   `json:"mine"`
	CanEdit   bool   `json:"can_edit"`
	// CanArchive: take it out of use (CanEdit, or anyone's for a manager).
	CanArchive bool `json:"can_archive"`
}

func agentMemoryViewer(c *gin.Context) (agentmemory.Viewer, bool) {
	v, err := agentmemory.ViewerForUser(c.Request.Context(), middleware.GetTenantID(c), middleware.GetUserID(c))
	if err != nil {
		agentError(c, "load memory viewer", err)
		return v, false
	}
	// The request's own grants decide, as for every other tenant route.
	v.Manager = agentmemory.CanTeachCompany(middleware.GetTenantRole(c), c.GetString("tenant_permissions"))
	v.Customers.All = agentmemory.ReadsAllCustomers(middleware.GetTenantRole(c), c.GetString("tenant_permissions"))
	return v, true
}

// ListAgentMemories lists memories: ?customer_code= (repeatable: any of
// them), topic=, q=, scope=, origin= and owner=all for a manager.
func ListAgentMemories(c *gin.Context) {
	v, ok := agentMemoryViewer(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var list []models.AgentMemory
	var err error
	all := c.Query("owner") == "all"
	if all && !v.Manager {
		c.JSON(http.StatusForbidden, gin.H{"error": "insufficient_role"})
		return
	}
	if all {
		// A manager reviews everyone's personal memories; customer memories
		// still follow who may see the customer.
		list, err = agentmemory.All(ctx, v.TenantID)
		list = slices.DeleteFunc(list, func(m models.AgentMemory) bool {
			return len(m.CustomerCodes) > 0 && !v.Customers.Allows(m.CustomerCodes) && !v.MayEdit(m)
		})
	} else {
		list, err = agentmemory.Visible(ctx, v)
	}
	if err != nil {
		agentError(c, "list memories", err)
		return
	}
	q := agentmemory.Query{
		Text: c.Query("q"), CustomerCodes: c.QueryArray("customer_code"), Topic: c.Query("topic"),
		Scope: c.Query("scope"), Origin: c.Query("origin"),
	}
	var kept []models.AgentMemory
	for _, m := range list {
		if q.Matches(m) {
			kept = append(kept, m)
		}
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "200"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	total := len(kept)
	if len(kept) > limit {
		kept = kept[:limit]
	}
	c.JSON(http.StatusOK, gin.H{"data": agentMemoryViews(c, v, kept), "total": total, "manager": v.Manager})
}

type agentMemoryInput struct {
	Content       string   `json:"content"`
	CustomerCodes []string `json:"customer_codes"`
	Topics        []string `json:"topics"`
	Scope         string   `json:"scope"`
	GuardsActions bool     `json:"guards_actions"`
}

// CreateAgentMemory writes a memory a person typed in the app.
func CreateAgentMemory(c *gin.Context) {
	v, ok := agentMemoryViewer(c)
	if !ok {
		return
	}
	var in agentMemoryInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	saved, err := agentmemory.Remember(c.Request.Context(), v, agentmemory.Note{
		Content: in.Content, CustomerCodes: in.CustomerCodes, Topics: in.Topics, Scope: in.Scope,
		GuardsActions: in.GuardsActions, Origin: models.AgentMemoryOriginManual, Channel: "app",
	})
	if err != nil {
		agentMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, savedAgentMemory(c, v, saved))
}

// savedAgentMemory is a memory as saved, with the topics and customer codes it
// was not saved with, and whether automatic actions still go out in spite of it
// (agentmemory.GuardGap): guard_gap, and guard_gap_codes when it is for some
// customers only.
func savedAgentMemory(c *gin.Context, v agentmemory.Viewer, saved agentmemory.Saved) gin.H {
	m := saved.Memory
	body := gin.H{"data": agentMemoryViews(c, v, []models.AgentMemory{m})[0], "existing": saved.Existing && !saved.Extended,
		"ignored_topics": saved.IgnoredTopics, "ignored_codes": saved.IgnoredCodes}
	gap, codes, err := agentmemory.GuardGap(c.Request.Context(), v, m)
	if err != nil {
		log.Printf("[agent-memory] tenant %s: does the guard read memory %s: %v", v.TenantID, m.ID, err)
	} else if gap {
		body["guard_gap"], body["guard_gap_codes"] = true, codes
	}
	return body
}

// UpdateAgentMemory edits a memory; the edit is a person's (not highlighted
// as AI-written any more).
func UpdateAgentMemory(c *gin.Context) {
	v, ok := agentMemoryViewer(c)
	if !ok {
		return
	}
	var in agentMemoryInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	saved, err := agentmemory.Update(c.Request.Context(), v, c.Param("memoryId"), agentmemory.Note{
		Content: in.Content, CustomerCodes: in.CustomerCodes, Topics: in.Topics, Scope: in.Scope, GuardsActions: in.GuardsActions,
	})
	if err != nil {
		agentMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, savedAgentMemory(c, v, saved))
}

// DeleteAgentMemory archives a memory.
func DeleteAgentMemory(c *gin.Context) {
	v, ok := agentMemoryViewer(c)
	if !ok {
		return
	}
	if _, err := agentmemory.Forget(c.Request.Context(), v, c.Param("memoryId")); err != nil {
		agentMemoryError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ListAgentMemoryTopics lists the guide topics a memory can be placed in.
func ListAgentMemoryTopics(c *gin.Context) {
	topics, err := agents.TenantGuideTopics(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		agentError(c, "list memory topics", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": topics})
}

// ListAgentGuardDecisions lists what the action guard decided, newest
// first: ?decision=hold&customer_code=.
func ListAgentGuardDecisions(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	q := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ?", tenantID)
	if d := c.Query("decision"); d == "hold" || d == "allow" {
		q = q.Where("decision = ?", d)
	}
	q = q.Where("created_at > ?", time.Now().AddDate(0, 0, -90))
	var rows []models.AgentGuardDecision
	if err := q.Order("created_at DESC").Limit(300).Find(&rows).Error; err != nil {
		agentError(c, "list guard decisions", err)
		return
	}
	if code := strings.TrimSpace(c.Query("customer_code")); code != "" {
		// The log keeps codes as the guard compares them, without the name.
		wanted := agentmemory.NormalizeCodes([]string{code})
		rows = slices.DeleteFunc(rows, func(r models.AgentGuardDecision) bool {
			return !slices.ContainsFunc(r.CustomerCodes, func(x string) bool { return slices.Contains(wanted, x) })
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}

func agentMemoryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, agentmemory.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_memory"})
	case errors.Is(err, agentmemory.ErrInvalidCodes):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_customer_codes"})
	case errors.Is(err, agentmemory.ErrCompanyScope):
		c.JSON(http.StatusForbidden, gin.H{"error": "company_scope_requires_admin"})
	case errors.Is(err, agentmemory.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
	case errors.Is(err, agentmemory.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "memory_not_found"})
	case errors.Is(err, agentmemory.ErrTooMany):
		c.JSON(http.StatusConflict, gin.H{"error": "too_many_memories"})
	case errors.Is(err, agentmemory.ErrNoIdentity):
		c.JSON(http.StatusForbidden, gin.H{"error": "no_identity"})
	default:
		agentError(c, "agent memory", err)
	}
}

// agentMemoryViews adds who owns each memory and what the viewer may do.
func agentMemoryViews(c *gin.Context, v agentmemory.Viewer, list []models.AgentMemory) []agentMemoryView {
	userIDs, staffIDs := map[string]bool{}, map[string]bool{}
	for _, m := range list {
		if m.OwnerUserID != "" {
			userIDs[m.OwnerUserID] = true
		} else if m.OwnerStaffID != "" {
			staffIDs[m.OwnerStaffID] = true
		}
	}
	names := map[string]string{}
	if len(userIDs) > 0 {
		var users []models.User
		db.DB.WithContext(c.Request.Context()).Select("id", "name", "email").Where("id IN ?", memoryKeys(userIDs)).Find(&users)
		for _, u := range users {
			names[u.ID] = strings.TrimSpace(firstNonEmpty(u.Name, u.Email))
		}
	}
	if len(staffIDs) > 0 {
		var staff []models.ZaloWhitelist
		db.DB.WithContext(c.Request.Context()).Select("id", "name").Where("tenant_id = ? AND id IN ?", v.TenantID, memoryKeys(staffIDs)).Find(&staff)
		for _, s := range staff {
			names[s.ID] = s.Name
		}
	}
	out := make([]agentMemoryView, 0, len(list))
	for _, m := range list {
		view := agentMemoryView{AgentMemory: m, ShortID: agentmemory.ShortID(m.ID), CanEdit: v.MayEdit(m), CanArchive: v.MayChange(m)}
		if m.Scope == models.AgentMemoryPersonal {
			view.OwnerName = strings.TrimSpace(firstNonEmpty(names[m.OwnerUserID], names[m.OwnerStaffID]))
			view.Mine = v.Owns(m)
		}
		out = append(out, view)
	}
	return out
}

func memoryKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
