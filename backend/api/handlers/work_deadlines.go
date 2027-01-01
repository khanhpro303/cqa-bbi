package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/workdeadline"
	"gorm.io/gorm"
)

// GetWorkDeadlines returns how long each level of internal work gives.
func GetWorkDeadlines(c *gin.Context) {
	settings, err := workdeadline.LoadSettings(c.Request.Context(), db.DB, middleware.GetTenantID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không tải được thời hạn theo mức"})
		return
	}
	c.JSON(http.StatusOK, settings)
}

// SaveWorkDeadlines changes the due times AI proposes from now on. Work that
// has one keeps it.
func SaveWorkDeadlines(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var settings workdeadline.Settings
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&settings); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "thời hạn theo mức không hợp lệ"})
		return
	}
	settings, err := settings.Normalize()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	encoded, err := json.Marshal(settings)
	if err == nil {
		err = upsertPlainSetting(tenantID, workdeadline.SettingKey, string(encoded))
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được thời hạn theo mức"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "settings.work_deadlines_saved", "tenant", tenantID, "", "", c.ClientIP())
	c.JSON(http.StatusOK, settings)
}

// SuggestManagedInternalWorkDue proposes a due time for the work being typed
// in the create form. Nothing is saved.
func SuggestManagedInternalWorkDue(c *gin.Context) {
	var request struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.Title+request.Detail) == "" {
		writeManagedWorkError(c, casework.ErrManagedInvalid)
		return
	}
	ctx, scope := c.Request.Context(), managedWorkScope(c)
	employees, err := casework.ListAssignableManagedStaff(ctx, scope.TenantID, scope.UserID)
	if err == nil && (len(employees) == 0 || !engine.AutoDeadlineOn(ctx, scope.TenantID, "")) {
		err = casework.ErrManagedForbidden
	}
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	due, remind := engine.SuggestWorkDue(ctx, scope.TenantID, request.Title, request.Detail)
	c.JSON(http.StatusOK, gin.H{"due_at": due.DueAt, "remind_at": remind, "due_level": due.Level, "due_reason": due.Reason})
}

// changeWorkDue sets or removes (empty raw) the due time of a card and answers
// the request itself when it cannot.
func changeWorkDue(c *gin.Context, caseID, raw string, version uint64, seen *string) (casework.ManagedWorkView, bool) {
	due, err := optionalManagedTime(strings.TrimSpace(raw))
	if err != nil || due != nil && !due.After(time.Now()) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_due_at", "message": "Hạn phải sau thời điểm hiện tại."})
		return casework.ManagedWorkView{}, false
	}
	var seenDue *time.Time
	if seen != nil {
		if seenDue, err = optionalManagedTime(strings.TrimSpace(*seen)); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return casework.ManagedWorkView{}, false
		}
	}
	scope := managedWorkScope(c)
	now := time.Now()
	view, err := engine.ChangeWorkDeadline(c.Request.Context(), casework.DeadlineChange{
		TenantID: scope.TenantID, UserID: scope.UserID, CaseID: caseID, Version: version, DueAt: due, At: now,
		CheckSeen: seen != nil, Seen: seenDue,
		Audit: func(tx *gorm.DB, work models.CustomerCase) error {
			return appendCustomerCaseAudit(tx, c, work.ID, work.Title, now)
		},
	})
	if err != nil {
		if errors.Is(err, casework.ErrManagedForbidden) {
			c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied",
				"message": "Chỉ đổi được hạn của việc đang mở, khi bạn là người giao, quản lý trực tiếp của người phụ trách, chủ đơn vị hoặc quản trị viên."})
			return view, false
		}
		writeManagedWorkError(c, err)
		return view, false
	}
	return view, true
}

// changeRecordedWorkDue is the due time part of the case editor, for work a
// bot recorded. Complaints have their own (complaint_due_at).
func changeRecordedWorkDue(c *gin.Context, work models.CustomerCase, req caseUpdateRequest) {
	due, seen := *req.DueAt, req.SeenDueAt
	req.DueAt, req.SeenDueAt = nil, nil
	if work.CaseKind != casework.Kind || !c.GetBool(internalWorkOnlyKey) || req != (caseUpdateRequest{}) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	view, ok := changeWorkDue(c, work.ID, due, 0, seen)
	if !ok {
		return
	}
	updated := customerCaseView{CustomerCase: view.CustomerCase, DueAt: view.DueAt, DueSource: view.DueSource, DueLevel: view.DueLevel, DueReason: view.DueReason}
	c.JSON(http.StatusOK, gin.H{"case": updated})
}
