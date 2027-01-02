package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

func pageParams(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "20"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	if perPage > 100 {
		perPage = 100
	}
	return page, perPage
}

// ListChatProfiles lists customer profiles built from chatbot sessions.
// Query: q (name, customer code or Zalo id), channel_id, subject_type.
func ListChatProfiles(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	page, perPage := pageParams(c)
	q := strings.TrimSpace(c.Query("q"))
	channelID := c.Query("channel_id")
	subjectType := c.Query("subject_type")
	scope := func(tx *gorm.DB) *gorm.DB {
		tx = tx.Where("tenant_id = ?", tenantID)
		if channelID != "" {
			tx = tx.Where("channel_id = ?", channelID)
		}
		if subjectType == "user" || subjectType == "group" {
			tx = tx.Where("subject_type = ?", subjectType)
		}
		if q != "" {
			tx = searchChatMemory(tx, q)
		}
		return tx
	}
	var total int64
	scope(db.DB.Model(&models.ChatCustomerProfile{})).Count(&total)
	var rows []models.ChatCustomerProfile
	scope(db.DB.Model(&models.ChatCustomerProfile{})).Order("last_session_at DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows)
	channels, byID := chatMemoryChannels(tenantID)
	c.JSON(http.StatusOK, gin.H{"data": chatProfileViews(rows, byID), "channels": channels, "total": total, "page": page, "per_page": perPage})
}

func searchChatMemory(tx *gorm.DB, q string) *gorm.DB {
	like := "%" + q + "%"
	return tx.Where(`(customer_name LIKE ? OR customer_code LIKE ? OR subject_id = ?
		OR JSON_CONTAINS(LOWER(CAST(customer_codes AS CHAR CHARACTER SET utf8mb4)), JSON_QUOTE(LOWER(?))))`, like, like, q, q)
}

// DeleteChatProfile removes a customer profile (e.g. on the customer's
// request). Session summaries stay; the next session starts a new profile.
func DeleteChatProfile(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	id := c.Param("profileId")
	err := chatmemory.DeleteProfile(c.Request.Context(), tenantID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if err != nil {
		log.Printf("[chat-memory] delete profile tenant=%s: %v", tenantID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "delete_failed"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "chat_memory.profile_deleted", "chat_customer_profile", id, "", "", c.ClientIP())
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// DeleteChatSession removes a terminal session and queues index cleanup when needed.
func DeleteChatSession(cfg *config.Config) gin.HandlerFunc {
	vectorConfigured := chatmemory.NewVectorIndex(cfg) != nil
	return func(c *gin.Context) {
		tenantID := middleware.GetTenantID(c)
		auditID, vectorPending, err := chatmemory.DeleteClosedSession(c.Request.Context(), tenantID, c.Param("sessionId"), vectorConfigured)
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		case errors.Is(err, chatmemory.ErrSessionNotDeletable):
			// Keep the existing conflict code for clients of this endpoint.
			c.JSON(http.StatusConflict, gin.H{"error": "session_not_summarized"})
		case err != nil:
			log.Printf("[chat-memory] delete session tenant=%s: %v", tenantID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "delete_failed"})
		default:
			db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "chat_memory.session_deleted", "chat_session", auditID, "", "", c.ClientIP())
			c.JSON(http.StatusOK, gin.H{"ok": true, "vector_cleanup_pending": vectorPending})
		}
	}
}

// ListChatSessions lists chatbot sessions. Query: id (one session),
// subject_type + subject_id
// (one customer or group), q (name, customer code or Zalo id), channel_id, status, issues ("any" or "high"),
// alerted ("true"), from / to (YYYY-MM-DD, last activity), with ("customers":
// not those of staff).
func ListChatSessions(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	page, perPage := pageParams(c)
	subjectType, subjectID := c.Query("subject_type"), c.Query("subject_id")
	channelID, status, issues := c.Query("channel_id"), c.Query("status"), c.Query("issues")
	q := strings.TrimSpace(c.Query("q"))
	alerted := c.Query("alerted") == "true"
	from, to := c.Query("from"), c.Query("to")
	sessionID := c.Query("id")
	sessions := db.DB.Model(&models.ChatSession{})
	if c.Query("with") == "customers" {
		var err error
		if sessions, err = db.SessionsWithCustomers(sessions, tenantID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "load_failed"})
			return
		}
	}
	sessions = sessions.Session(&gorm.Session{})
	scope := func(tx *gorm.DB) *gorm.DB {
		tx = tx.Where("tenant_id = ?", tenantID)
		if sessionID != "" {
			tx = tx.Where("id = ?", sessionID)
		}
		if subjectID != "" {
			tx = tx.Where("subject_type = ? AND subject_id = ?", subjectType, subjectID)
		}
		if channelID != "" {
			tx = tx.Where("channel_id = ?", channelID)
		}
		if q != "" {
			tx = searchChatMemory(tx, q)
		}
		switch status {
		case "open", "summarizing", "summarized", "skipped", "failed":
			tx = tx.Where("status = ?", status)
		}
		switch issues {
		case "any":
			tx = tx.Where("JSON_LENGTH(issues) > 0")
		case "high":
			tx = tx.Where("JSON_SEARCH(issues, 'one', 'high', NULL, '$[*].severity') IS NOT NULL")
		}
		if alerted {
			tx = tx.Where("alerted_at IS NOT NULL")
		}
		if t, err := time.Parse("2006-01-02", from); err == nil {
			tx = tx.Where("last_activity_at >= ?", t)
		}
		if t, err := time.Parse("2006-01-02", to); err == nil {
			tx = tx.Where("last_activity_at < ?", t.AddDate(0, 0, 1))
		}
		return tx
	}
	var total int64
	scope(sessions).Count(&total)
	var rows []models.ChatSession
	scope(sessions).Order("last_activity_at DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows)
	channels, byID := chatMemoryChannels(tenantID)
	c.JSON(http.StatusOK, gin.H{"data": chatSessionViews(rows, byID), "channels": channels, "total": total, "page": page, "per_page": perPage})
}

// GetChatSessionMessages returns a session's transcript.
func GetChatSessionMessages(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var sess models.ChatSession
	if err := db.DB.Where("tenant_id = ? AND id = ?", tenantID, c.Param("sessionId")).First(&sess).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	msgs, err := chatmemory.SessionMessages(c.Request.Context(), sess)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"session": sess, "messages": []interface{}{}})
		return
	}
	personal := chatmemory.IsPersonal(sess)
	var laterRecalls map[string]bool
	if personal && len(msgs) > 0 {
		laterRecalls, err = chatSessionRecalls(c.Request.Context(), sess, msgs)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "transcript_unavailable"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"session": sess, "messages": chatSessionTranscript(msgs, personal, laterRecalls)})
}

// ResummarizeChatSession queues a session to be summarized again (after a
// prompt change, or a failed attempt). The profile counts it again.
func ResummarizeChatSession(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	res := db.DB.Model(&models.ChatSession{}).
		Where("tenant_id = ? AND id = ? AND status IN ?", tenantID, c.Param("sessionId"), []string{"summarized", "skipped", "failed"}).
		Updates(map[string]interface{}{"status": "open", "attempts": 0, "summary_error": "", "indexed_at": nil, "updated_at": time.Now()})
	if res.Error != nil || res.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found_or_busy"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------------------------------------------------------------- prompts --

type taskPromptView struct {
	engine.TaskPrompt
	Value      string `json:"value"`
	Customized bool   `json:"customized"`
	// ChangedBase is the default the edit was made from, when the app has a
	// new one: the page shows it beside Default and Value.
	ChangedBase  string `json:"changed_base,omitempty"`
	RuleEligible bool   `json:"rule_eligible"`
	RunWhen      string `json:"run_when"`
	// Scope: how the prompt reaches the AI (agents.TaskPromptScope); Tools
	// unlock a "tool" prompt.
	Scope string   `json:"scope"`
	Tools []string `json:"tools,omitempty"`
	// ToolGroup files a prompt that words MCP tools under their group.
	ToolGroup string `json:"tool_group,omitempty"`
}

func newTaskPromptView(prompt engine.TaskPrompt) taskPromptView {
	scope, tools := agents.TaskPromptScope(prompt.Key)
	return taskPromptView{
		TaskPrompt: prompt, Value: prompt.Instructions,
		RuleEligible: prompt.AllowsCustomRules(), RunWhen: agents.TaskPromptRunWhen(prompt),
		Scope: scope, Tools: tools, ToolGroup: agents.ToolTextGroup(prompt.DescribesTools),
	}
}

// ListTaskPrompts lists the editable AI task prompts with the tenant's text.
func ListTaskPrompts(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	prompts := engine.TaskPrompts()
	keys := make([]string, 0, len(prompts))
	for _, p := range prompts {
		keys = append(keys, p.SettingKey(), p.BaseKey())
	}
	var settings []models.AppSetting
	db.DB.Where("tenant_id = ? AND setting_key IN ?", tenantID, keys).Find(&settings)
	overrides := map[string]string{}
	for _, s := range settings {
		overrides[s.SettingKey] = s.ValuePlain
	}
	out := make([]taskPromptView, 0, len(prompts))
	for _, p := range prompts {
		v := newTaskPromptView(p)
		if o := strings.TrimSpace(overrides[p.SettingKey()]); o != "" {
			v.Value, v.Customized = o, true
			if base := overrides[p.BaseKey()]; base != "" && o != strings.TrimSpace(p.Instructions) {
				v.ChangedBase = p.ChangedBase(base)
			}
		}
		out = append(out, v)
	}
	rules, err := listTaskPromptRules(c.Request.Context(), tenantID)
	if err != nil {
		log.Printf("[task-prompts] list custom rules tenant=%s: %v", tenantID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "prompt_rules_load_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": out, "rules": rules, "rule_character_limit": engine.TaskPromptRuleCharacterLimit,
		"section_rule_groups": agents.SectionRuleGroups(), "tools": visibleAgentTools(),
		"can_write": middleware.HasTenantPermission(c, models.PermAIEngines, "w"),
	})
}

// inUse reports whether value is the tenant's text for p as it stands.
func inUse(tenantID string, p engine.TaskPrompt, value string) bool {
	return db.DB != nil && value == strings.TrimSpace(getPlainSetting(tenantID, p.SettingKey()))
}

// SaveTaskPrompt stores the tenant's instructions for one task prompt. An
// empty value, or the default text, removes the override. Saving the same
// text again keeps it over a default that has changed since.
func SaveTaskPrompt(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	p, ok := engine.LookupTaskPrompt(c.Param("key"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown_prompt"})
		return
	}
	var req struct {
		Value string `json:"value"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	value := strings.TrimSpace(req.Value)
	if len(value) > 20000 || (p.Key == engine.PromptZaloScopeWaitMessage && !engine.ValidZaloScopeWaitMessageLength(value)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "prompt_too_long"})
		return
	}
	// The code reads these markers in the bot's answer: an edit without one
	// would quietly switch off what the marker drives (handover, images...).
	// A tool text in use may lack a part the app gained since: the bot reads it
	// after the text, so the text can be kept.
	if missing := p.MissingRequired(value); value != "" && len(missing) > 0 && !(p.Kind == engine.TaskKindTool && inUse(tenantID, p, value)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "prompt_missing_required", "missing": missing})
		return
	}
	old := getPlainSetting(tenantID, p.SettingKey())
	if value == strings.TrimSpace(p.Instructions) {
		value = ""
	}
	kept := value != "" && value == strings.TrimSpace(old) && p.ChangedBase(getPlainSetting(tenantID, p.BaseKey())) != ""
	if err := engine.SaveTaskPromptEdit(c.Request.Context(), tenantID, p, value); err != nil {
		log.Printf("[task-prompts] save tenant=%s key=%s: %v", tenantID, p.Key, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	change := fmt.Sprintf("Prompt %s: hash %s→%s", p.Key, shortHash(old), shortHash(value))
	if kept {
		change = fmt.Sprintf("Prompt %s: kept hash %s over the new default %s", p.Key, shortHash(value), shortHash(p.Instructions))
	}
	if value != old || kept {
		db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "ai.task_prompt_updated", "settings", p.SettingKey(),
			change, "", c.ClientIP())
	}
	resp := newTaskPromptView(p)
	if value != "" {
		resp.Value, resp.Customized = value, true
	}
	c.JSON(http.StatusOK, resp)
}
