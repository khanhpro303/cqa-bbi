package handlers

import (
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"gorm.io/gorm"
)

func DeleteCustomerCase(c *gin.Context) {
	tenantID, caseID := middleware.GetTenantID(c), c.Param("caseId")
	kind := customercases.CaseKindComplaint
	if c.GetBool(internalWorkOnlyKey) {
		kind = casework.Kind
	}
	err := casework.DeleteCase(c.Request.Context(), tenantID, caseID, kind)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	case err != nil:
		log.Printf("[cases] delete %s in tenant %s: %v", caseID, tenantID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "delete_case_failed"})
	default:
		c.Status(http.StatusNoContent)
	}
}
