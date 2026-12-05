package handlers

import (
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

var (
	listTaskPromptRules       = engine.TaskPromptRules
	saveTaskPromptRule        = engine.SaveTaskPromptRule
	deleteTaskPromptRule      = engine.DeleteTaskPromptRule
	logTaskPromptRuleActivity = db.LogActivity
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
	rule, err := saveTaskPromptRule(c.Request.Context(), middleware.GetTenantID(c), id, req)
	switch {
	case errors.Is(err, engine.ErrInvalidTaskPromptRule):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_prompt_rule"})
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
		logTaskPromptRuleActivity(middleware.GetTenantID(c), middleware.GetUserID(c), middleware.GetUserEmail(c), action,
			"ai_prompt_rule", rule.ID, "", "", c.ClientIP())
		c.JSON(status, rule)
	}
}

// DeleteTaskPromptRule removes a custom rule owned by the current tenant.
func DeleteTaskPromptRule(c *gin.Context) {
	tenantID, id := middleware.GetTenantID(c), c.Param("id")
	err := deleteTaskPromptRule(c.Request.Context(), tenantID, id)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "prompt_rule_not_found"})
	case err != nil:
		log.Printf("[task-prompts] delete custom rule tenant=%s id=%s: %v", tenantID, id, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "prompt_rule_delete_failed"})
	default:
		logTaskPromptRuleActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "ai.task_prompt_rule_deleted",
			"ai_prompt_rule", id, "", "", c.ClientIP())
		c.Status(http.StatusNoContent)
	}
}
