package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

var (
	listTaskPromptRules         = engine.TaskPromptRules
	listTaskPromptRuleRevisions = engine.TaskPromptRuleRevisions
	saveTaskPromptRule          = engine.SaveTaskPromptRule
	findTaskPromptRule          = engine.FindTaskPromptRule
	prepareSectionRuleTools     = agents.PrepareSectionRuleTools
	deleteTaskPromptRule        = engine.DeleteTaskPromptRule
	logTaskPromptRuleActivity   = db.LogActivity
)

// SaveTaskPromptRule creates a tenant rule or updates the rule named by id.
// The target task determines the group and where the rule is composed at runtime.
func SaveTaskPromptRule(c *gin.Context) {
	var req engine.TaskPromptRule
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_prompt_rule"})
		return
	}

	id := c.Param("id")
	// A section rule without tools of its own is mapped by the tenant's AI
	// to the tools it is about (only the server sets that mapping).
	var stored engine.TaskPromptRule
	if id != "" {
		stored, _ = findTaskPromptRule(c.Request.Context(), middleware.GetTenantID(c), id)
	}
	req = prepareSectionRuleTools(c.Request.Context(), middleware.GetTenantID(c), req, stored)
	rule, previous, err := saveTaskPromptRule(c.Request.Context(), middleware.GetTenantID(c), id, req)
	switch {
	case errors.Is(err, engine.ErrInvalidTaskPromptRule):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_prompt_rule"})
	case errors.Is(err, engine.ErrTaskPromptRuleIneligible):
		c.JSON(http.StatusBadRequest, gin.H{"error": "prompt_rule_task_ineligible"})
	case errors.Is(err, engine.ErrTaskPromptRuleTooLong):
		c.JSON(http.StatusBadRequest, gin.H{"error": "prompt_too_long"})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "prompt_rule_not_found"})
	case err != nil:
		log.Printf("[task-prompts] save custom rule tenant=%s id=%s: %v", middleware.GetTenantID(c), id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "prompt_rule_save_failed"})
	default:
		action, status := "ai.task_prompt_rule_updated", http.StatusOK
		if id == "" {
			action, status = "ai.task_prompt_rule_created", http.StatusCreated
		}
		if !previous.Same(rule) {
			logTaskPromptRuleActivity(middleware.GetTenantID(c), middleware.GetUserID(c), middleware.GetUserEmail(c), action,
				"ai_prompt_rule", rule.ID, taskPromptRuleAuditDetail(previous, rule), "", c.ClientIP())
		}
		c.JSON(status, rule)
	}
}

// DeleteTaskPromptRule removes a custom rule owned by the current tenant.
func DeleteTaskPromptRule(c *gin.Context) {
	tenantID, id := middleware.GetTenantID(c), c.Param("id")
	deleted, err := deleteTaskPromptRule(c.Request.Context(), tenantID, id)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "prompt_rule_not_found"})
	case err != nil:
		log.Printf("[task-prompts] delete custom rule tenant=%s id=%s: %v", tenantID, id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "prompt_rule_delete_failed"})
	default:
		logTaskPromptRuleActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "ai.task_prompt_rule_deleted",
			"ai_prompt_rule", deleted.ID, taskPromptRuleAuditDetail(deleted, engine.TaskPromptRule{}), "", c.ClientIP())
		c.Status(http.StatusNoContent)
	}
}

// PreviewTaskPrompt returns the saved task block under the same read permission
// as the prompt catalog. Turn-specific data is filled only during execution.
func PreviewTaskPrompt(c *gin.Context) {
	prompt, ok := engine.LookupTaskPrompt(c.Param("key"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown_prompt"})
		return
	}
	tenantID := middleware.GetTenantID(c)
	value, err := engine.PreviewTaskPrompt(c.Request.Context(), tenantID, prompt)
	if err != nil {
		log.Printf("[task-prompts] preview tenant=%s key=%s: %v", tenantID, prompt.Key, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "prompt_preview_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"prompt": value})
}

// ListTaskPromptRuleRevisions returns previous versions for the rule editor.
func ListTaskPromptRuleRevisions(c *gin.Context) {
	tenantID, id := middleware.GetTenantID(c), c.Param("id")
	revisions, err := listTaskPromptRuleRevisions(c.Request.Context(), tenantID, id)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "prompt_rule_not_found"})
	case err != nil:
		log.Printf("[task-prompts] list rule history tenant=%s id=%s: %v", tenantID, id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "prompt_rule_history_failed"})
	default:
		c.JSON(http.StatusOK, gin.H{"data": revisions})
	}
}

func taskPromptRuleAuditDetail(before, after engine.TaskPromptRule) string {
	describe := func(rule engine.TaskPromptRule) string {
		if rule.ID == "" {
			return "(rỗng)"
		}
		return fmt.Sprintf("%q (task=%s, disabled=%t, position=%d, hash=%s)",
			rule.Title, rule.TaskKey, rule.Disabled, rule.Position, shortHash(rule.Value))
	}
	return describe(before) + " → " + describe(after)
}
