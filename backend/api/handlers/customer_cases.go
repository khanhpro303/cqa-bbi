package handlers

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// ListCustomerCases lists complaint cases for the Quản trị page.
// Query: status (active = open + in_progress, the default; open,
// in_progress, resolved, cancelled, all), type, severity, stream ("none" for
// cases without one), q (title, customer
// name or code), subject_type + subject_id (one chat), customer_code,
// channel_id (required with a stream filter). The response also counts cases
// per status for the tabs.
func ListCustomerCases(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	page, perPage := pageParams(c)
	status := c.DefaultQuery("status", "active")
	caseKind := c.DefaultQuery("case_kind", customercases.CaseKindComplaint)
	if c.GetBool(internalWorkOnlyKey) {
		caseKind = casework.Kind
	}
	if caseKind != customercases.CaseKindComplaint && caseKind != casework.Kind {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_case_kind"})
		return
	}
	caseType, severity, stream := c.Query("type"), c.Query("severity"), c.Query("stream")
	q := strings.TrimSpace(c.Query("q"))
	q = strings.TrimSpace(strings.TrimPrefix(q, "#"))

	subjectType, subjectID := c.Query("subject_type"), c.Query("subject_id")
	customerCode, channelID := strings.TrimSpace(c.Query("customer_code")), c.Query("channel_id")
	if stream != "" && channelID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "stream_requires_channel"})
		return
	}
	ctx := c.Request.Context()
	conn := db.DB.WithContext(ctx)
	channels, err := listComplaintChannels(conn, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}

	if caseKind == casework.Kind && !middleware.IsTenantManager(c) {
		var assignedChannels []string
		err := caseAccessQuery(c, conn.Model(&models.CustomerCase{}).
			Where("tenant_id = ? AND case_kind = ?", tenantID, caseKind)).
			Distinct().Pluck("channel_id", &assignedChannels).Error
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
			return
		}
		channels = slices.DeleteFunc(channels, func(ch complaintChannel) bool {
			return !slices.Contains(assignedChannels, ch.ID)
		})
	}

	base := func(tx *gorm.DB) *gorm.DB {
		tx = caseAccessQuery(c, tx.Where("tenant_id = ? AND case_kind = ?", tenantID, caseKind))
		if subjectID != "" {
			if customerCode != "" {
				// A private (guest) case belongs to its own chat only.
				tx = tx.Where("((subject_type = ? AND subject_id = ?) OR (customer_code = ? AND private = ?))", subjectType, subjectID, customerCode, false)
			} else {
				tx = tx.Where("subject_type = ? AND subject_id = ?", subjectType, subjectID)
			}
		} else if customerCode != "" {
			tx = tx.Where("customer_code = ?", customerCode)
		}
		if channelID != "" {
			tx = tx.Where("channel_id = ?", channelID)
		}
		if caseType != "" {
			tx = tx.Where("type = ?", caseType)
		}
		if severity != "" {
			tx = tx.Where("severity = ?", severity)
		}
		switch stream {
		case "":
		case "none":
			tx = tx.Where("stream = ?", "")
		default:
			tx = tx.Where("stream = ?", stream)
		}
		if q != "" {
			like := "%" + q + "%"
			ref := strings.TrimPrefix(q, "#")
			workLike := like
			if ref != "" {
				workLike = "%" + ref + "%"
			}
			tx = tx.Where("title LIKE ? OR customer_name LIKE ? OR customer_code LIKE ? OR reporter_name LIKE ? OR work_ref LIKE ? OR receipt_code = ? OR id = ?",
				like, like, like, like, workLike, strings.ToUpper(ref), ref)
		}
		return tx
	}
	withStatus := func(tx *gorm.DB) *gorm.DB {
		switch status {
		case "active":
			return tx.Where("status IN ?", []string{customercases.StatusOpen, customercases.StatusInProgress})
		case customercases.StatusOpen, customercases.StatusInProgress, customercases.StatusResolved, customercases.StatusCancelled:
			return tx.Where("status = ?", status)
		}
		return tx
	}

	var total int64
	if err := withStatus(base(conn.Model(&models.CustomerCase{}))).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	var rows []models.CustomerCase
	order := "updated_at DESC"
	if status == "active" {
		// Most urgent first: high severity, then the longest waiting.
		order = "FIELD(severity, 'high', 'medium', 'low'), created_at ASC"
	}
	if err := withStatus(base(conn.Model(&models.CustomerCase{}))).Order(order).
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}

	var counts []struct {
		Status string
		N      int64
	}
	if err := base(conn.Model(&models.CustomerCase{})).Select("status, COUNT(*) AS n").Group("status").Scan(&counts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	byStatus := map[string]int64{}
	for _, row := range counts {
		byStatus[row.Status] = row.N
	}
	cases, err := buildCustomerCaseViews(conn, tenantID, rows, channels)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	streams := make([]complaintStreamOption, 0)
	if caseKind == customercases.CaseKindComplaint {
		streams, err = listComplaintStreamFilters(conn, tenantID, channelID, channels)
	} else if len(cases) > 0 {
		err = loadInternalWorkCaseDeadlines(conn, tenantID, cases)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": cases, "total": total, "page": page, "per_page": perPage, "counts": byStatus,
		"channels": channels, "streams": streams})
}

func loadInternalWorkCaseDeadlines(conn *gorm.DB, tenantID string, cases []customerCaseView) error {
	ids := make([]string, 0, len(cases))
	for _, item := range cases {
		ids = append(ids, item.ID)
	}
	var deadlines []struct {
		CaseID, Source, Level, Reason string
		DueAt                         *time.Time
	}
	// A card has its due time in one of the two tables, by kind.
	if err := conn.Raw(`SELECT case_id, due_at, due_source AS source, due_level AS level, due_reason AS reason
			FROM managed_internal_works WHERE tenant_id = ? AND case_id IN ?
		UNION ALL SELECT case_id, due_at, source, level, reason
			FROM internal_work_deadlines WHERE tenant_id = ? AND case_id IN ?`, tenantID, ids, tenantID, ids).
		Scan(&deadlines).Error; err != nil {
		return err
	}
	byCase := make(map[string]int, len(deadlines))
	for i, deadline := range deadlines {
		byCase[deadline.CaseID] = i
	}
	for i := range cases {
		if at, ok := byCase[cases[i].ID]; ok {
			found := deadlines[at]
			cases[i].DueAt, cases[i].DueSource, cases[i].DueLevel, cases[i].DueReason = found.DueAt, found.Source, found.Level, found.Reason
		}
	}
	return nil
}

// GetCustomerCase returns a case with its history, newest last.
func GetCustomerCase(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	conn := db.DB.WithContext(ctx)
	var cc models.CustomerCase
	if err := readInternalWorkOrLegacyCase(c, conn, &cc); errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	var channel complaintChannel
	if cc.ChannelID != "" {
		err := conn.Model(&models.Channel{}).Select("id, name, channel_type, external_id, metadata").Where("tenant_id = ? AND id = ?", tenantID, cc.ChannelID).First(&channel).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
			return
		}
	}
	cases, err := buildCustomerCaseViews(conn, tenantID, []models.CustomerCase{cc}, []complaintChannel{channel})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	if cc.CaseKind == casework.Kind {
		if err := loadInternalWorkCaseDeadlines(conn, tenantID, cases); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
			return
		}
	}
	// The newest 500 events, shown oldest first.
	var events []models.CustomerCaseEvent
	if err := conn.Where("tenant_id = ? AND case_id = ?", tenantID, cc.ID).Order("created_at DESC, id DESC").Limit(500).Find(&events).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "load_cases_failed"})
		return
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	streams := make([]complaintStreamOption, 0)
	if cc.CaseKind == customercases.CaseKindComplaint {
		streams = complaintStreamOptions(channel)
	}
	response := gin.H{"case": cases[0], "events": events, "streams": streams}
	if c.GetBool(internalWorkOnlyKey) && cc.WorkSource == casework.ManagedWorkSource {
		if err := managedWorkDetails(c, conn, cc, response); err != nil {
			writeManagedWorkError(c, err)
			return
		}
	}
	if mentions, err := customerCaseMentions(ctx, conn, cases[0], events); err != nil {
		// Without them the tags stay plain text.
		log.Printf("[cases] tagged people of case %s: %v", cc.ID, err)
	} else if len(mentions) > 0 {
		response["mentions"] = mentions
	}
	if cc.CaseKind == customercases.CaseKindComplaint {
		if alerts, err := customercases.CaseAlerts(ctx, tenantID, cc.ID); err == nil {
			response["alerts"] = alerts
		} else {
			log.Printf("[cases] alert history for case %s: %v", cc.ID, err)
			response["alerts_unavailable"] = true
		}
	}
	c.JSON(http.StatusOK, response)
}

type caseUpdateRequest struct {
	Status              *string `json:"status"`
	Severity            *string `json:"severity"`
	Type                *string `json:"type"`
	Stream              *string `json:"stream"`
	Title               *string `json:"title"`
	AssigneeID          *string `json:"assignee_id"`
	AssigneeName        *string `json:"assignee_name"`
	AssigneeWhitelistID *string `json:"assignee_whitelist_id"`
	CustomerUpdate      *string `json:"customer_update"`
	ComplaintDueAt      *string `json:"complaint_due_at"`
	Resolution          *string `json:"resolution"`
	Note                string  `json:"note"`
	// DueAt changes the due time of work a bot recorded, alone: RFC 3339, or
	// empty to remove it.
	DueAt *string `json:"due_at"`
	// SeenDueAt is the due time the person was changing (empty: none): another
	// one saved meanwhile answers 409.
	SeenDueAt *string `json:"seen_due_at"`
}

// UpdateCustomerCase changes a case's status, assignee, what the bot may
// tell the customer, the resolution, and adds a note. Each change is written
// to the case history.
func UpdateCustomerCase(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	var req caseUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	var cc models.CustomerCase
	conn := db.DB.WithContext(c.Request.Context())
	if err := caseAccessQuery(c, conn.Where("tenant_id = ? AND id = ?", tenantID, c.Param("caseId"))).First(&cc).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if cc.CaseKind == casework.Kind && cc.WorkSource == casework.ManagedWorkSource {
		c.JSON(http.StatusConflict, gin.H{"error": "managed_work_version_required"})
		return
	}
	if req.DueAt != nil {
		changeRecordedWorkDue(c, cc, req)
		return
	}
	if cc.CaseKind == casework.Kind && !middleware.IsTenantManager(c) &&
		(req.AssigneeID != nil || req.AssigneeName != nil || req.AssigneeWhitelistID != nil || req.Title != nil ||
			req.Severity != nil || req.Type != nil || req.Stream != nil || req.CustomerUpdate != nil) {
		c.JSON(http.StatusForbidden, gin.H{"error": "permission_denied"})
		return
	}
	actor := staffName(c)
	now := time.Now()
	updates := map[string]interface{}{}
	var events []models.CustomerCaseEvent
	event := func(kind, text string) {
		events = append(events, models.CustomerCaseEvent{Kind: kind, Text: text})
	}

	if req.ComplaintDueAt != nil {
		if cc.CaseKind != customercases.CaseKindComplaint {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_complaint_due_at"})
			return
		}
		if value := strings.TrimSpace(*req.ComplaintDueAt); value != "" {
			due, err := time.Parse(time.RFC3339, value)
			due = due.UTC().Truncate(time.Millisecond)
			if err != nil || due.Year() < 1000 || due.Year() > 9999 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_complaint_due_at"})
				return
			}
			if cc.ComplaintDueAt == nil || !cc.ComplaintDueAt.Equal(due) {
				updates["complaint_due_at"] = due
				event("edit", "Hạn xử lý: "+due.Format("02/01/2006 15:04 MST"))
			}
		} else if cc.ComplaintDueAt != nil {
			updates["complaint_due_at"] = nil
			event("edit", "Bỏ hạn xử lý riêng")
		}
	}

	if req.Status != nil && *req.Status != cc.Status {
		s := *req.Status
		if !validCaseStatus(s) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_status"})
			return
		}
		updates["status"] = s
		if s == customercases.StatusResolved || s == customercases.StatusCancelled {
			updates["resolved_at"] = now
		} else {
			updates["resolved_at"] = nil
		}
		event("status", fmt.Sprintf("%s → %s", customercases.StatusLabel(cc.Status), customercases.StatusLabel(s)))
	}
	if req.Severity != nil && *req.Severity != cc.Severity {
		s := customercases.ValidSeverity(*req.Severity)
		updates["severity"] = s
		event("edit", "Mức độ: "+s)
	}
	if req.Type != nil && *req.Type != cc.Type {
		t := customercases.ValidType(*req.Type)
		updates["type"] = t
		event("edit", "Loại: "+customercases.TypeLabel(t))
	}
	streamMoved := false
	if cc.CaseKind == customercases.CaseKindComplaint && req.Stream != nil && strings.TrimSpace(*req.Stream) != cc.Stream {
		s := strings.TrimSpace(*req.Stream)
		var settings customercases.Settings
		if cc.ChannelID != "" {
			var ch models.Channel
			if err := db.DB.Select("metadata").Where("id = ? AND tenant_id = ?", cc.ChannelID, tenantID).First(&ch).Error; err == nil {
				settings = customercases.ParseSettings(ch.Metadata)
			}
		}
		if _, ok := settings.Stream(s); s != "" && !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_stream"})
			return
		}
		updates["stream"] = s
		streamMoved = s != ""
		if s == "" {
			event("edit", "Bỏ luồng xử lý")
		} else {
			event("edit", "Luồng: "+customercases.StreamLabel(settings, s))
		}
	}
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" && strings.TrimSpace(*req.Title) != cc.Title {
		t := truncateRunes(strings.TrimSpace(*req.Title), 200)
		updates["title"] = t
		event("edit", "Tiêu đề: "+t)
	}
	if cc.CaseKind == casework.Kind && req.AssigneeWhitelistID != nil {
		wlID := strings.TrimSpace(*req.AssigneeWhitelistID)
		if wlID == "" {
			if cc.AssigneeWhitelistID != "" || cc.AssigneeID != "" || cc.AssigneeZaloID != "" || cc.AssigneeName != "" {
				updates["assignee_whitelist_id"] = ""
				updates["assignee_id"] = ""
				updates["assignee_zalo_id"] = ""
				updates["assignee_name"] = ""
				event("assign", "Bỏ người phụ trách")
			}
		} else {
			var wl models.ZaloWhitelist
			if err := conn.Where("tenant_id = ? AND id = ? AND status = ?", tenantID, wlID, "active").First(&wl).Error; errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_assignee"})
				return
			} else if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "update_failed"})
				return
			}
			mappedUserID := strings.TrimSpace(wl.UserID)
			if mappedUserID == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "assignee_not_mapped"})
				return
			}
			var user models.User
			if err := conn.Model(&models.User{}).Select("users.id", "users.name", "users.email").
				Joins("JOIN user_tenants ON user_tenants.user_id = users.id AND user_tenants.tenant_id = ?", tenantID).
				Where("users.id = ?", mappedUserID).First(&user).Error; errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "assignee_not_mapped"})
				return
			} else if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "update_failed"})
				return
			}
			name := truncateRunes(firstNonEmpty(strings.TrimSpace(wl.Name), strings.TrimSpace(user.Name), user.Email), 250)
			zaloID := strings.TrimSpace(wl.ZaloUserID)
			if wl.ID != cc.AssigneeWhitelistID || user.ID != cc.AssigneeID || zaloID != cc.AssigneeZaloID || name != cc.AssigneeName {
				updates["assignee_whitelist_id"] = wl.ID
				updates["assignee_id"] = user.ID
				updates["assignee_zalo_id"] = zaloID
				updates["assignee_name"] = name
				if name == "" {
					event("assign", "Bỏ người phụ trách")
				} else {
					event("assign", "Người phụ trách: "+name)
				}
			}
		}
	} else if req.AssigneeName != nil {
		name := truncateRunes(strings.TrimSpace(*req.AssigneeName), 250)
		id := cc.AssigneeID
		if req.AssigneeID != nil {
			id = strings.TrimSpace(*req.AssigneeID)
			if id != "" && !tenantHasUser(tenantID, id) {
				id = ""
			}
		}
		if name == "" {
			id = ""
		}
		// Two staff can share a display name: a different user id is a
		// different assignee.
		if name != cc.AssigneeName || id != cc.AssigneeID ||
			(name == "" && (cc.AssigneeZaloID != "" || cc.AssigneeWhitelistID != "")) {
			updates["assignee_name"], updates["assignee_id"] = name, id
			updates["assignee_zalo_id"] = ""
			updates["assignee_whitelist_id"] = ""
			if name == "" {
				event("assign", "Bỏ người phụ trách")
			} else {
				event("assign", "Người phụ trách: "+name)
			}
		}
	}
	if cc.CaseKind == customercases.CaseKindComplaint && req.CustomerUpdate != nil && strings.TrimSpace(*req.CustomerUpdate) != strings.TrimSpace(cc.CustomerUpdate) {
		u := truncateRunes(strings.TrimSpace(*req.CustomerUpdate), 2000)
		updates["customer_update"] = u
		if u == "" {
			event("update", "Xoá cập nhật cho khách")
		} else {
			event("update", "Cập nhật cho khách (bot được báo): "+u)
		}
	}
	if req.Resolution != nil && strings.TrimSpace(*req.Resolution) != strings.TrimSpace(cc.Resolution) {
		r := truncateRunes(strings.TrimSpace(*req.Resolution), 4000)
		updates["resolution"] = r
		event("edit", "Cách xử lý: "+r)
	}
	if note := strings.TrimSpace(req.Note); note != "" {
		event("note", truncateRunes(note, 4000))
	}
	if len(updates) == 0 && len(events) == 0 {
		c.JSON(http.StatusOK, gin.H{"case": cc})
		return
	}
	updates["updated_at"] = now
	err := conn.Transaction(func(tx *gorm.DB) error {
		// Recheck visibility under the same row lock that deletion takes.
		// An UPDATE of a missing complaint can succeed with zero affected rows.
		var visible models.CustomerCase
		if err := caseAccessQuery(c, tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "title").Where("tenant_id = ? AND id = ? AND case_kind = ?", tenantID, cc.ID, cc.CaseKind)).
			Take(&visible).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.CustomerCase{}).Where("tenant_id = ? AND id = ?", tenantID, cc.ID).Updates(updates).Error; err != nil {
			return err
		}
		if status, ok := updates["status"].(string); ok && cc.CaseKind == casework.Kind {
			if err := casework.StatusChangedTx(tx, tenantID, cc.ID, status, now); err != nil {
				return err
			}
		}
		for _, e := range events {
			if err := customercases.AddEventTx(tx, cc, e.Kind, actor, e.Text); err != nil {
				return err
			}
		}
		auditTitle := visible.Title
		if title, ok := updates["title"].(string); ok {
			auditTitle = title
		}
		return appendCustomerCaseAudit(tx, c, cc.ID, auditTitle, now)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update_failed"})
		return
	}
	var updated models.CustomerCase
	if err := caseAccessQuery(c, conn.Where("tenant_id = ? AND id = ?", tenantID, cc.ID)).First(&updated).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if updated.CaseKind == customercases.CaseKindComplaint && streamMoved && customercases.IsOpen(updated.Status) {
		// The new stream's group hears about the case it now owns.
		customercases.AlertStreamMoved(c.Request.Context(), updated, actor)
	}
	var channel complaintChannel
	if updated.ChannelID != "" {
		_ = conn.Model(&models.Channel{}).Select("id, name, channel_type, external_id, metadata").Where("tenant_id = ? AND id = ?", tenantID, updated.ChannelID).First(&channel).Error
	}
	if views, err := buildCustomerCaseViews(conn, tenantID, []models.CustomerCase{updated}, []complaintChannel{channel}); err == nil && len(views) == 1 {
		if updated.CaseKind == casework.Kind {
			if err := loadInternalWorkCaseDeadlines(conn, tenantID, views); err != nil {
				log.Printf("[cases] due time of work %s: %v", updated.ID, err)
			}
		}
		c.JSON(http.StatusOK, gin.H{"case": views[0]})
		return
	}
	c.JSON(http.StatusOK, gin.H{"case": updated})
}

// appendCustomerCaseAudit must run in the transaction that holds the case lock.
func appendCustomerCaseAudit(tx *gorm.DB, c *gin.Context, caseID, title string, at time.Time) error {
	return tx.Create(&models.ActivityLog{
		ID: pkg.NewUUID(), TenantID: middleware.GetTenantID(c), UserID: middleware.GetUserID(c), UserEmail: middleware.GetUserEmail(c),
		Action: "customer_case.updated", ResourceType: "customer_case", ResourceID: caseID, Detail: title,
		IPAddress: c.ClientIP(), CreatedAt: at,
	}).Error
}

func validCaseStatus(s string) bool {
	for _, known := range customercases.Statuses {
		if s == known {
			return true
		}
	}
	return false
}

func tenantHasUser(tenantID, userID string) bool {
	var n int64
	db.DB.Model(&models.UserTenant{}).Where("tenant_id = ? AND user_id = ?", tenantID, userID).Count(&n)
	return n > 0
}

// staffName is the signed-in user's display name for case history.
func staffName(c *gin.Context) string {
	var u models.User
	if err := db.DB.Select("name, email").Where("id = ?", middleware.GetUserID(c)).First(&u).Error; err == nil {
		if strings.TrimSpace(u.Name) != "" {
			return u.Name
		}
		return u.Email
	}
	return middleware.GetUserEmail(c)
}
