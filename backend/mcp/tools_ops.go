package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"gorm.io/gorm"
)

// listComplaints reads the queue of handlers.ListCustomerCases, without the
// chat evidence, pictures and Zalo ids that page also loads.
func listComplaints(ctx context.Context, by caller, args arguments) (any, error) {
	since, err := args.since()
	if err != nil {
		return nil, err
	}
	status, err := args.oneOf("status", "active", customercases.StatusOpen, customercases.StatusInProgress,
		customercases.StatusResolved, customercases.StatusCancelled, "all")
	if err != nil {
		return nil, err
	}
	severity, err := args.oneOf("severity", "", "high", "medium", "low")
	if err != nil {
		return nil, err
	}
	page, limit := args.number("page", 1, 1000), args.number("limit", 20, 100)
	matching := func() *gorm.DB {
		query := db.DB.WithContext(ctx).Model(&models.CustomerCase{}).
			Where("tenant_id = ? AND case_kind = ?", by.TenantID, customercases.CaseKindComplaint)
		if severity != "" {
			query = query.Where("severity = ?", severity)
		}
		if text := args.text("query"); text != "" {
			like := containing(text)
			query = query.Where("(title LIKE ? ESCAPE '!' OR customer_name LIKE ? ESCAPE '!' OR customer_code LIKE ? ESCAPE '!')", like, like, like)
		}
		if !since.IsZero() {
			query = query.Where("created_at >= ?", since)
		}
		return query
	}

	var counts []struct {
		Status string
		N      int64
	}
	if err := matching().Select("status, COUNT(*) AS n").Group("status").Scan(&counts).Error; err != nil {
		return nil, err
	}
	byStatus := gin.H{}
	for _, row := range counts {
		byStatus[row.Status] = row.N
	}

	query, order := matching(), "updated_at DESC, id"
	switch status {
	case "active":
		query = query.Where("status IN ?", []string{customercases.StatusOpen, customercases.StatusInProgress})
		order = "FIELD(severity, 'high', 'medium', 'low'), created_at, id"
	case "all":
	default:
		query = query.Where("status = ?", status)
	}
	rows := []struct {
		ID             string     `json:"id"`
		ReceiptCode    *string    `json:"receipt_code,omitempty"`
		Status         string     `json:"status"`
		Type           string     `json:"type"`
		Severity       string     `json:"severity"`
		Title          string     `json:"title"`
		Detail         string     `json:"detail"`
		CustomerName   string     `json:"customer_name"`
		CustomerCode   string     `json:"customer_code"`
		AssigneeName   string     `json:"assignee_name"`
		Resolution     string     `json:"resolution,omitempty"`
		FollowupCount  int        `json:"followup_count"`
		CreatedAt      time.Time  `json:"created_at"`
		ComplaintDueAt *time.Time `json:"due_at,omitempty"`
		ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	}{}
	if err := query.Select(`id, receipt_code, status, type, severity, title, detail, customer_name, customer_code, assignee_name,
		resolution, followup_count, created_at, complaint_due_at, resolved_at`).
		Order(order).Offset((page - 1) * limit).Limit(limit + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	rows, more := firstPage(rows, limit)
	for i := range rows {
		rows[i].Detail, rows[i].Resolution = clip(rows[i].Detail, 1500), clip(rows[i].Resolution, 1000)
		inVN(&rows[i].CreatedAt, rows[i].ComplaintDueAt, rows[i].ResolvedAt)
	}
	return gin.H{"counts": byStatus, "complaints": rows, "page": page, "has_more": more}, nil
}

func listInternalWork(ctx context.Context, by caller, args arguments) (any, error) {
	const most = 50 // SearchManagedWork's highest limit
	items, err := casework.SearchManagedWork(ctx, casework.ManagedWorkScope{TenantID: by.TenantID, UserID: by.UserID},
		casework.ManagedWorkQuery{Text: args.text("query"), AssigneeName: args.text("assignee"), ActiveOnly: true, Limit: most})
	if errors.Is(err, casework.ErrManagedInvalid) {
		return nil, refusal("query or assignee is too long")
	}
	if err != nil {
		return nil, err
	}
	type work struct {
		ID           string     `json:"id"`
		Ref          string     `json:"ref"`
		Status       string     `json:"status"`
		Title        string     `json:"title"`
		Detail       string     `json:"detail"`
		AssigneeName string     `json:"assignee_name"`
		DueAt        *time.Time `json:"due_at"`
		ETA          *time.Time `json:"eta,omitempty"`
		Overdue      bool       `json:"overdue"`
		CreatedAt    time.Time  `json:"created_at"`
		UpdatedAt    time.Time  `json:"updated_at"`
	}
	out, now := []work{}, time.Now()
	for _, item := range items {
		overdue := item.DueAt != nil && item.DueAt.Before(now)
		if args.flag("overdue_only") && !overdue {
			continue
		}
		row := work{item.ID, item.DisplayRef(), item.Status, item.Title, clip(item.Detail, 1000), item.AssigneeName,
			item.DueAt, item.ETA, overdue, item.CreatedAt, item.UpdatedAt}
		inVN(row.DueAt, row.ETA, &row.CreatedAt, &row.UpdatedAt)
		out = append(out, row)
	}
	return gin.H{"work": out, "truncated": len(items) == most}, nil
}

func getOpsReport(ctx context.Context, by caller, args arguments) (any, error) {
	conn := db.DB.WithContext(ctx)
	dates := []string{}
	if err := conn.Model(&models.OpsReport{}).Where("tenant_id = ?", by.TenantID).
		Distinct("report_date").Order("report_date DESC").Limit(31).Pluck("report_date", &dates).Error; err != nil {
		return nil, err
	}
	if len(dates) == 0 {
		return nil, refusal("this company has no operations report yet")
	}
	date := args.text("date")
	if date == "" {
		date = dates[0]
	}
	// A day can have several: the scheduled one and previews made since.
	var row models.OpsReport
	found := conn.Where("tenant_id = ? AND report_date = ?", by.TenantID, date).Order("created_at DESC").Limit(1).Find(&row)
	if found.Error != nil {
		return nil, found.Error
	}
	if found.RowsAffected == 0 {
		return nil, refusal("no report for that day, the latest is " + dates[0])
	}
	var report opsreport.Report
	if err := json.Unmarshal([]byte(row.Data), &report); err != nil {
		return nil, err
	}

	readsChats := by.can("messages:r")
	pages := report.Messenger.Pages
	for i := range pages {
		pages[i].Samples = nil // customers' chats in short
	}
	zalo := gin.H{"included": report.Zalo.Included, "totals": report.Zalo.Totals}
	if readsChats {
		type chat struct {
			ConversationID string   `json:"conversation_id"`
			Name           string   `json:"name"`
			ChannelName    string   `json:"channel_name"`
			Summary        string   `json:"summary"`
			OpenIssues     []string `json:"open_issues"`
			ResolvedIssues []string `json:"resolved_issues"`
			Complaints     []string `json:"complaints"`
		}
		chats := []chat{}
		// The report puts the chats that need attention first.
		for _, one := range report.Zalo.Chats[:min(20, len(report.Zalo.Chats))] {
			chats = append(chats, chat{one.ConversationID, one.Name, one.ChannelName, clip(one.Summary, 1000),
				one.OpenIssues, one.ResolvedIssues, one.ChatComplaints})
		}
		zalo["overview"], zalo["chats"], zalo["chats_total"] = report.Zalo.Overview, chats, len(report.Zalo.Chats)
	}
	return gin.H{
		"date": report.Date, "generated_at": report.GeneratedAt, "zalo": zalo, "available_dates": dates,
		"incomplete": len(report.Warnings) > 0, // the warnings quote raw provider errors
		"messenger":  gin.H{"included": report.Messenger.Included, "note": report.Messenger.Note, "pages": pages},
	}, nil
}
