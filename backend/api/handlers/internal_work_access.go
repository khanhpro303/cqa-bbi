package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"gorm.io/gorm"
)

const internalWorkOnlyKey = "internal_work_only"

func InternalWorkOnly(c *gin.Context) {
	if middleware.GetUserID(c) == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authorization_required"})
		return
	}
	c.Set(internalWorkOnlyKey, true)
	c.Next()
}

func caseAccessQuery(c *gin.Context, tx *gorm.DB) *gorm.DB {
	if c.GetBool(internalWorkOnlyKey) {
		tx = tx.Where("case_kind = ?", casework.Kind)
	}
	if !middleware.IsTenantManager(c) {
		tx = tx.Where("(case_kind <> ? OR (assignee_id <> '' AND assignee_id = ?))",
			casework.Kind, middleware.GetUserID(c))
	}
	return tx
}
