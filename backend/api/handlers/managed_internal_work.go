package handlers

import (
	"context"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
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

func managedWorkScope(c *gin.Context) casework.ManagedWorkScope {
	return casework.ManagedWorkScope{TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c)}
}

func ListManagedInternalWork(c *gin.Context) {
	ctx, scope := c.Request.Context(), managedWorkScope(c)
	items, err := casework.ListManagedWork(ctx, scope)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	lists, err := casework.ListBoardLists(ctx, scope.TenantID)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	ids := make([]string, 0, len(items))
	views := make([]customerCaseView, len(items))
	for i, item := range items {
		ids = append(ids, item.ID)
		views[i].CustomerCase = item.CustomerCase
	}
	placements, err := casework.BoardRanks(ctx, scope.TenantID, ids)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	resolveBoardAssigneeAvatars(db.DB.WithContext(ctx), scope.TenantID, views)
	cards := make([]managedWorkBoardItem, len(items))
	for i, item := range items {
		cards[i] = managedWorkBoardItem{ManagedWorkView: item, AssigneeAvatar: views[i].AssigneeAvatar}
	}
	c.JSON(http.StatusOK, gin.H{
		"items": cards, "total": len(cards), "lists": lists, "placements": placements,
		"can_edit_lists": middleware.IsTenantManager(c),
	})
}

func ManagedInternalWorkOptions(c *gin.Context) {
	scope := managedWorkScope(c)
	employees, err := casework.ListAssignableManagedStaff(c.Request.Context(), scope.TenantID, scope.UserID)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	groups, err := casework.ListManagedWorkDeliveryGroups(c.Request.Context(), scope.TenantID, scope.UserID)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	channels, err := listManagedReminderChannels(c.Request.Context(), scope.TenantID)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"can_create": len(employees) > 0, "can_suggest_due": len(employees) > 0 && engine.AutoDeadlineOn(c.Request.Context(), scope.TenantID, ""), "employees": managedEmployeesWithAvatars(c, scope.TenantID, employees), "groups": groups, "reminder_channels": channels})
}

type managedEmployeeOption struct {
	casework.ManagedEmployee
	Avatar string `json:"avatar,omitempty"`
}

// managedEmployeesWithAvatars is best effort: the picker still works with initials.
func managedEmployeesWithAvatars(c *gin.Context, tenantID string, employees []casework.ManagedEmployee) []managedEmployeeOption {
	ids := make([]string, len(employees))
	for i, employee := range employees {
		ids[i] = employee.UserID
	}
	avatars, err := db.UserAvatars(db.DB.WithContext(c.Request.Context()), tenantID, ids...)
	if err != nil {
		log.Printf("managed work options: tenant=%s: load avatars: %v", tenantID, err)
	}
	out := make([]managedEmployeeOption, len(employees))
	for i, employee := range employees {
		out[i] = managedEmployeeOption{ManagedEmployee: employee, Avatar: avatars[employee.UserID]}
	}
	return out
}

type managedReminderChannel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ChannelType string `json:"channel_type"`
}

func listManagedReminderChannels(ctx context.Context, tenantID string) ([]managedReminderChannel, error) {
	var channels []models.Channel
	err := db.DB.WithContext(ctx).Select("id", "name", "channel_type", "external_id", "is_active", "auto_reply_enabled", "personal_zalo_auto_reply_enabled", "metadata").
		Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", tenantID, true, []string{"zalo_oa", "personal_zalo_import"}).
		Order("name, id").Find(&channels).Error
	if err != nil {
		return nil, err
	}
	options := make([]managedReminderChannel, 0, len(channels))
	for _, channel := range channels {
		if casework.ManagedWorkDeliveryChannelEligible(channel) {
			options = append(options, managedReminderChannel{ID: channel.ID, Name: channel.Name, ChannelType: channel.ChannelType})
		}
	}
	return options, nil
}

func CreateManagedInternalWork(c *gin.Context) {
	requestLimit := int64(casework.ManagedUploadMaxFiles*casework.ManagedUploadMaxBytes + (64 << 10))
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, requestLimit)
	if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
		writeManagedWorkError(c, casework.ErrManagedInvalid)
		return
	}
	defer c.Request.MultipartForm.RemoveAll()
	scope := managedWorkScope(c)
	input, err := parseManagedWorkForm(c.Request.MultipartForm, scope)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	for _, assignee := range input.AssigneeUserIDs {
		if err := casework.CanAssignManagedWork(c.Request.Context(), scope.TenantID, scope.UserID, assignee); err != nil {
			writeManagedWorkError(c, err)
			return
		}
	}
	uploads, err := readManagedUploads(c.Request.MultipartForm.File["attachments"])
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	archived, cleanup, err := casework.StageManagedUploads(scope.TenantID, uploads)
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	input.ArchivedFiles = archived
	result, err := casework.CreateManagedBatch(c.Request.Context(), input)
	if err != nil || result.Repeated {
		cleanup()
	}
	if err != nil {
		writeBoardError(c, err)
		return
	}
	status := http.StatusCreated
	if result.Repeated {
		status = http.StatusOK
	}
	c.JSON(status, result)
}

func parseManagedWorkForm(form *multipart.Form, scope casework.ManagedWorkScope) (casework.ManagedCreateInput, error) {
	var input casework.ManagedCreateInput
	value := func(key string) string {
		if values := form.Value[key]; len(values) == 1 {
			return strings.TrimSpace(values[0])
		}
		return ""
	}
	requestID := value("client_request_id")
	if requestID == "" || len(requestID) > 100 || len(form.Value["assignee_ids"]) == 0 || len(form.Value["assignee_ids"]) > 20 {
		return input, casework.ErrManagedInvalid
	}
	if len(form.Value["assignment_channel_id"]) > 1 || len(value("assignment_channel_id")) > 36 || len(form.Value["delivery_group_id"]) > 1 || len(form.Value["reminder_channel_id"]) > 1 || len(value("reminder_channel_id")) > 36 ||
		len(form.Value["board_list_id"]) > 1 || len(value("board_list_id")) > 36 {
		return input, casework.ErrManagedInvalid
	}
	due, err := optionalManagedTime(value("due_at"))
	if err != nil {
		return input, err
	}
	dueSource, dueLevel, dueReason := value("due_source"), value("due_level"), value("due_reason")
	if dueSource != workdeadline.SourceAI {
		// A time in the form was picked by the person who sends it.
		dueSource, dueLevel, dueReason = "", "", ""
		if due != nil {
			dueSource = workdeadline.SourceStaff
		}
	}
	remind, err := optionalManagedTime(value("reminder_at"))
	if err != nil {
		return input, err
	}
	interval := 0
	if raw := value("reminder_every_minutes"); raw != "" {
		interval, err = strconv.Atoi(raw)
		if err != nil {
			return input, casework.ErrManagedInvalid
		}
	}
	return casework.ManagedCreateInput{
		TenantID: scope.TenantID, CreatorUserID: scope.UserID, IdempotencyKey: "web:" + requestID,
		Title: value("title"), Detail: value("detail"), AssigneeUserIDs: form.Value["assignee_ids"], DeliveryGroupID: value("delivery_group_id"),
		DueAt: due, DueSource: dueSource, DueLevel: dueLevel, DueReason: dueReason, RemindAt: remind, ReminderEveryMinutes: interval, ReminderChannelID: value("reminder_channel_id"), AssignmentChannelID: value("assignment_channel_id"),
		BoardListID: value("board_list_id"),
	}, nil
}

func optionalManagedTime(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, casework.ErrManagedInvalid
	}
	return &value, nil
}

func readManagedUploads(files []*multipart.FileHeader) ([]casework.ManagedUpload, error) {
	if len(files) > casework.ManagedUploadMaxFiles {
		return nil, casework.ErrManagedUpload
	}
	uploads := make([]casework.ManagedUpload, 0, len(files))
	for _, file := range files {
		if file.Size <= 0 || file.Size > casework.ManagedUploadMaxBytes {
			return nil, casework.ErrManagedUpload
		}
		part, err := file.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(part, casework.ManagedUploadMaxBytes+1))
		_ = part.Close()
		if err != nil {
			return nil, err
		}
		uploads = append(uploads, casework.ManagedUpload{Name: file.Filename, Data: data})
	}
	return uploads, nil
}

func UpdateManagedInternalWork(c *gin.Context) {
	var request struct {
		Version  uint64     `json:"version"`
		Status   string     `json:"status"`
		ETA      *time.Time `json:"eta"`
		Note     string     `json:"note"`
		Position *int64     `json:"position"`
		DueAt    *string    `json:"due_at"` // alone: RFC 3339, or empty to remove it
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if err := c.ShouldBindJSON(&request); err != nil {
		writeManagedWorkError(c, casework.ErrManagedInvalid)
		return
	}
	scope := managedWorkScope(c)
	if request.DueAt != nil {
		if request.Version == 0 || request.Status != "" || request.ETA != nil || request.Note != "" || request.Position != nil {
			writeManagedWorkError(c, casework.ErrManagedInvalid)
			return
		}
		if item, ok := changeWorkDue(c, c.Param("caseId"), *request.DueAt, request.Version, nil); ok {
			c.JSON(http.StatusOK, gin.H{"item": item})
		}
		return
	}
	item, err := casework.UpdateManagedProgress(c.Request.Context(), casework.ManagedProgressInput{
		TenantID: scope.TenantID, UserID: scope.UserID, CaseID: c.Param("caseId"),
		Version: request.Version, Status: request.Status, ETA: request.ETA, Note: request.Note, Position: request.Position,
	})
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"item": item})
}

func SaveManagedInternalWorkReminder(c *gin.Context) {
	var request struct {
		Version           uint64     `json:"version"`
		RemindAt          *time.Time `json:"reminder_at"`
		EveryMinutes      int        `json:"every_minutes"`
		Now               bool       `json:"now"`
		ReminderChannelID *string    `json:"reminder_channel_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err := c.ShouldBindJSON(&request); err != nil || request.Version == 0 ||
		(request.Now && (request.RemindAt != nil || request.EveryMinutes != 0)) {
		writeManagedWorkError(c, casework.ErrManagedInvalid)
		return
	}
	if request.ReminderChannelID != nil {
		id := strings.TrimSpace(*request.ReminderChannelID)
		if len(id) > 36 {
			writeManagedWorkError(c, casework.ErrManagedInvalid)
			return
		}
		request.ReminderChannelID = &id
	}
	scope := managedWorkScope(c)
	item, err := casework.UpdateManagedReminder(c.Request.Context(), casework.ManagedReminderInput{
		TenantID: scope.TenantID, UserID: scope.UserID, CaseID: c.Param("caseId"), Version: request.Version,
		RemindAt: request.RemindAt, EveryMinutes: request.EveryMinutes, Now: request.Now,
		ReminderChannelID: request.ReminderChannelID,
	})
	if err != nil {
		writeManagedWorkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"item": item})
}

func readInternalWorkOrLegacyCase(c *gin.Context, conn *gorm.DB, work *models.CustomerCase) error {
	tenantID, caseID := middleware.GetTenantID(c), c.Param("caseId")
	err := caseAccessQuery(c, conn.Where("tenant_id = ? AND id = ?", tenantID, caseID)).Take(work).Error
	if !c.GetBool(internalWorkOnlyKey) || !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var candidate models.CustomerCase
	if err := conn.Select("id").Where("tenant_id = ? AND id = ? AND case_kind = ? AND work_source = ?",
		tenantID, caseID, casework.Kind, casework.ManagedWorkSource).Take(&candidate).Error; err != nil {
		return err
	}
	view, err := casework.GetManagedWork(c.Request.Context(), managedWorkScope(c), caseID)
	if err == nil {
		*work = view.CustomerCase
	}
	return err
}

func managedWorkDetails(c *gin.Context, conn *gorm.DB, work models.CustomerCase, response gin.H) error {
	view, err := casework.GetManagedWork(c.Request.Context(), managedWorkScope(c), work.ID)
	if err != nil {
		return err
	}
	var deliveries []struct {
		ID             string     `json:"id"`
		Status         string     `json:"status"`
		AttachmentName string     `json:"attachment_name,omitempty"`
		AttemptedAt    *time.Time `json:"attempted_at"`
		SentAt         *time.Time `json:"sent_at"`
		CreatedAt      time.Time  `json:"created_at"`
	}
	query := conn.Model(&models.InternalWorkReminderDelivery{}).
		Select("id", "status", "attachment_name", "attempted_at", "sent_at", "created_at").
		Where("tenant_id = ?", work.TenantID)
	if view.DeliveryGroupID != "" {
		query = query.Where("(case_id = ? OR occurrence_key LIKE ?)", work.ID, view.BatchID+":group-media:%")
	} else {
		query = query.Where("case_id = ?", work.ID)
	}
	if err := query.
		Order("created_at DESC").Limit(100).Find(&deliveries).Error; err != nil {
		return err
	}
	response["managed"], response["reminders"] = view, deliveries
	return nil
}

func writeManagedWorkError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, casework.ErrManagedForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied", "message": "Bạn không có quyền thực hiện thao tác này."})
	case errors.Is(err, casework.ErrManagedRecipient):
		c.JSON(http.StatusBadRequest, gin.H{"error": "recipient_unverified", "message": "Người nhận cần có danh tính Zalo đã liên kết và có thể nhận tin trên kênh đã chọn."})
	case errors.Is(err, casework.ErrManagedGroupDestination):
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_unverified", "message": "Chọn nhóm Zalo nội bộ đã liên kết và có đủ người phụ trách trong whitelist."})
	case errors.Is(err, casework.ErrManagedUpload):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_attachment", "message": "Tệp phải là PDF hoặc ảnh hợp lệ, tối đa 5 MB mỗi tệp."})
	case errors.Is(err, casework.ErrManagedInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_managed_work", "message": "Kiểm tra tên việc, người nhận và thời gian nhắc."})
	case errors.Is(err, casework.ErrManagedConflict):
		c.JSON(http.StatusConflict, gin.H{"error": "managed_work_conflict", "message": "Việc vừa được cập nhật. Vui lòng thử lại."})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	default:
		log.Printf("[dong-nghiep] dashboard operation failed (%T)", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "managed_work_unavailable"})
	}
}
