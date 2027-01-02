package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/customercode"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/workdeadline"
	"github.com/vietbui/chat-quality-agent/worksuggest"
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
		rows[i].Title = quote(rows[i].Title, 255)
		rows[i].Detail, rows[i].Resolution = quote(rows[i].Detail, 1500), quote(rows[i].Resolution, 1000)
		inVN(&rows[i].CreatedAt, rows[i].ComplaintDueAt, rows[i].ResolvedAt)
	}
	return gin.H{"counts": byStatus, "complaints": rows, "page": page, "has_more": more}, nil
}

// boardSize is how many cards casework.ListManagedWork reads.
const boardSize = 500

// listInternalWork reads the board of handlers.ListManagedInternalWork, which
// limits the cards to the person's.
func listInternalWork(ctx context.Context, by caller, args arguments) (any, error) {
	items, err := casework.ListManagedWork(ctx, casework.ManagedWorkScope{TenantID: by.TenantID, UserID: by.UserID})
	if err != nil {
		return nil, err
	}
	page, limit := args.number("page", 1, 1000), args.number("limit", 20, 100)
	text, assignee := customercode.Fold(args.text("query")), customercode.Fold(args.text("assignee"))
	type work struct {
		ID           string     `json:"id"`
		Ref          string     `json:"ref"`
		Status       string     `json:"status"`
		Title        string     `json:"title"`
		Detail       string     `json:"detail"`
		AssigneeName string     `json:"assignee_name"`
		DueAt        *time.Time `json:"due_at"`
		DueByAI      bool       `json:"due_suggested_by_ai,omitempty"`
		ETA          *time.Time `json:"eta,omitempty"`
		Overdue      bool       `json:"overdue"`
		CreatedAt    time.Time  `json:"created_at"`
		UpdatedAt    time.Time  `json:"updated_at"`
	}
	matching, now := []work{}, time.Now()
	for _, item := range items {
		overdue := item.DueAt != nil && item.DueAt.Before(now)
		if (item.Status != "open" && item.Status != "in_progress") || (args.flag("overdue_only") && !overdue) ||
			!strings.Contains(customercode.Fold(item.AssigneeName), assignee) || !strings.Contains(customercode.Fold(item.Title+" "+item.Detail), text) {
			continue
		}
		row := work{item.ID, item.DisplayRef(), item.Status, quote(item.Title, 255), quote(item.Detail, 1000), item.AssigneeName,
			item.DueAt, item.DueAt != nil && item.DueSource == workdeadline.SourceAI, item.ETA, overdue, item.CreatedAt, item.UpdatedAt}
		inVN(row.DueAt, row.ETA, &row.CreatedAt, &row.UpdatedAt)
		matching = append(matching, row)
	}
	total, start := len(matching), min((page-1)*limit, len(matching))
	rows, more := firstPage(matching[start:], limit)
	return gin.H{"total": total, "work": rows, "page": page, "has_more": more, "incomplete": len(items) == boardSize}, nil
}

func listWorkSuggestions(ctx context.Context, by caller, args arguments) (any, error) {
	state := args.text("status")
	if state != "" && state != worksuggest.StateOpen && state != worksuggest.StateClosed {
		return nil, refusal("status must be open or closed")
	}
	all, err := worksuggest.List(ctx, worksuggest.Viewer{TenantID: by.TenantID, UserID: by.UserID}, state, "")
	if err != nil {
		return nil, err
	}
	type because struct {
		Page string     `json:"page,omitempty"`
		Saw  string     `json:"saw,omitempty"`
		From string     `json:"from,omitempty"`
		At   *time.Time `json:"at,omitempty"`
		Text string     `json:"text,omitempty"`
	}
	type suggestion struct {
		ID             string     `json:"id"`
		Title          string     `json:"title"`
		Todo           string     `json:"todo"`
		Reason         string     `json:"reason"`
		At             *time.Time `json:"at,omitempty"`
		Past           bool       `json:"past,omitempty"`
		Unsure         bool       `json:"unsure,omitempty"`
		Group          string     `json:"group,omitempty"`
		ConversationID string     `json:"conversation_id,omitempty"`
		Sources        []string   `json:"sources"`
		Evidence       []because  `json:"evidence"`
		FromCustomers  bool       `json:"from_customers,omitempty"`
		MayBeDone      bool       `json:"may_be_done_already,omitempty"`
		TakenBy        string     `json:"taken_by,omitempty"`
		Done           bool       `json:"done"`
		SeenAt         time.Time  `json:"seen_at"`
	}
	page, limit := args.number("page", 1, 1000), args.number("limit", 20, 50)
	part, more := firstPage(all[min((page-1)*limit, len(all)):], limit)
	rows := make([]suggestion, len(part))
	for i, s := range part {
		row := suggestion{ID: s.ID, Title: quote(s.Title, 255), Todo: quote(s.Todo, 1000), Reason: quote(s.Reason, 1000), At: s.At, Past: s.Past, Unsure: s.Unsure, Group: s.Group.Name,
			ConversationID: s.ConversationID, Sources: s.Sources, Evidence: make([]because, len(s.Evidence)), MayBeDone: s.SameWork != nil, TakenBy: s.TakenBy, Done: s.Done, SeenAt: s.SeenAt}
		for j, e := range s.Evidence {
			row.Evidence[j] = because{e.Title, quote(e.Saw, 400), e.From, e.At, quote(e.Text, 300)}
			row.FromCustomers = row.FromCustomers || e.Customer
			inVN(row.Evidence[j].At)
		}
		inVN(row.At, &row.SeenAt)
		rows[i] = row
	}
	return gin.H{"total": len(all), "suggestions": rows, "page": page, "has_more": more}, nil
}

// listActivity counts what the activity log has, for the same readers.
func listActivity(ctx context.Context, by caller, args arguments) (any, error) {
	since, err := args.since()
	if err != nil {
		return nil, err
	}
	if now := time.Now(); since.IsZero() {
		since = now.AddDate(0, 0, -30)
	} else if oldest := now.AddDate(0, 0, -90); since.Before(oldest) {
		since = oldest
	}
	conn, limit, out := db.DB.WithContext(ctx), args.number("limit", 30, 100), gin.H{"since": pkg.ToVN(since)}
	if action := args.text("action"); action != "" {
		things, err := db.ActivityThings(conn, by.TenantID, action, since, pkg.VNLocation)
		if err != nil {
			return nil, err
		}
		for i := range things {
			inVN(&things[i].LastAt)
		}
		out["action"] = action
		out["things"], out["has_more"] = firstPage(things, limit)
		return out, nil
	}
	uses, err := db.ActivityUses(conn, by.TenantID, "", since, pkg.VNLocation)
	if err != nil {
		return nil, err
	}
	for i := range uses {
		inVN(&uses[i].LastAt)
	}
	out["activity"], out["has_more"] = firstPage(uses, limit)
	return out, nil
}

// listChatSessions reads the sessions of handlers.ListChatSessions that a bot
// had with customers, without Zalo ids.
func listChatSessions(ctx context.Context, by caller, args arguments) (any, error) {
	since, err := args.since()
	if err != nil {
		return nil, err
	}
	if since.IsZero() {
		since = time.Now().AddDate(0, 0, -7)
	}
	issues, err := args.oneOf("issues", "", "any", "high")
	if err != nil {
		return nil, err
	}
	page, limit := args.number("page", 1, 1000), args.number("limit", 20, 50)
	query, err := db.SessionsWithCustomers(db.DB.WithContext(ctx).Model(&models.ChatSession{}), by.TenantID)
	if err != nil {
		return nil, err
	}
	query = query.Joins("LEFT JOIN channels ON channels.id = chat_sessions.channel_id").
		Where("chat_sessions.tenant_id = ? AND chat_sessions.last_activity_at >= ?", by.TenantID, since)
	if text := args.text("query"); text != "" {
		query = query.Where("(chat_sessions.customer_name LIKE ? ESCAPE '!' OR chat_sessions.customer_code LIKE ? ESCAPE '!')", containing(text), containing(text))
	}
	if id := args.text("channel_id"); id != "" {
		query = query.Where("chat_sessions.channel_id = ?", id)
	}
	switch issues {
	case "any":
		query = query.Where("JSON_LENGTH(chat_sessions.issues) > 0")
	case "high":
		query = query.Where("JSON_SEARCH(chat_sessions.issues, 'one', 'high', NULL, '$[*].severity') IS NOT NULL")
	}
	rows := []struct {
		ID             string          `json:"id"`
		ConversationID string          `json:"conversation_id,omitempty"`
		ChannelName    string          `json:"channel_name"`
		CustomerName   string          `json:"customer_name"`
		CustomerCode   string          `json:"customer_code,omitempty"`
		StartedAt      time.Time       `json:"started_at"`
		LastActivityAt time.Time       `json:"last_activity_at"`
		InboundCount   int             `json:"customer_messages"`
		OutboundCount  int             `json:"bot_messages"`
		Status         string          `json:"status"`
		Summary        string          `json:"summary"`
		Outcome        string          `json:"outcome"`
		Sentiment      string          `json:"sentiment"`
		Intents        json.RawMessage `json:"intents,omitempty"`
		Issues         json.RawMessage `json:"issues,omitempty"`
	}{}
	if err := query.Select(`chat_sessions.id, chat_sessions.conversation_id, channels.name AS channel_name, chat_sessions.customer_name, chat_sessions.customer_code,
		chat_sessions.started_at, chat_sessions.last_activity_at, chat_sessions.inbound_count, chat_sessions.outbound_count, chat_sessions.status,
		chat_sessions.summary, chat_sessions.outcome, chat_sessions.sentiment, chat_sessions.intents, chat_sessions.issues`).
		Order("chat_sessions.last_activity_at DESC, chat_sessions.id DESC").Offset((page - 1) * limit).Limit(limit + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	rows, more := firstPage(rows, limit)
	for i := range rows {
		rows[i].Summary = quote(rows[i].Summary, 1000)
		inVN(&rows[i].StartedAt, &rows[i].LastActivityAt)
	}
	return gin.H{"since": pkg.ToVN(since), "sessions": rows, "page": page, "has_more": more}, nil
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
	// A day can have several: made again since, or Zalo and Messenger apart.
	// Each part comes from the newest report that has it.
	var stored []string
	if err := conn.Model(&models.OpsReport{}).Where("tenant_id = ? AND report_date = ?", by.TenantID, date).
		Order("created_at DESC").Limit(10).Pluck("data", &stored).Error; err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, refusal("no report for that day, the latest is " + dates[0])
	}
	readsChats := by.can("messages:r")
	out := gin.H{"date": date, "available_dates": dates}
	for _, data := range stored {
		var report opsreport.Report
		if err := json.Unmarshal([]byte(data), &report); err != nil {
			return nil, err
		}
		if by.reach.Narrows() {
			if err := withinReach(conn, by, &report); err != nil {
				return nil, err
			}
		}
		incomplete := len(report.Warnings) > 0 // the warnings quote raw provider errors
		if out["zalo"] == nil && report.Zalo.Included {
			out["zalo"] = zaloReport(report, readsChats, incomplete)
		}
		if out["messenger"] == nil && report.Messenger.Included {
			pages := report.Messenger.Pages
			for i := range pages {
				pages[i].Samples = nil // customers' chats in short
			}
			messenger := gin.H{"generated_at": report.GeneratedAt, "incomplete": incomplete, "pages": pages}
			if readsChats { // written from those chats
				messenger["note"] = report.Messenger.Note
			}
			out["messenger"] = messenger
		}
	}
	return out, nil
}

// withinReach leaves of a report what the caller's reach has: its summary is
// written from every chat, the others are one by one.
func withinReach(conn *gorm.DB, by caller, report *opsreport.Report) error {
	ids := []string{""}
	for _, chat := range report.Zalo.Chats {
		ids = append(ids, chat.ConversationID)
	}
	var open []string
	if err := by.reach.Chats(conn.Model(&models.Conversation{}), "conversations.id", "conversations.channel_id").
		Where("conversations.tenant_id = ? AND conversations.id IN ?", by.TenantID, ids).Pluck("conversations.id", &open).Error; err != nil {
		return err
	}
	report.Zalo.Overview = ""
	report.Zalo.Chats = slices.DeleteFunc(report.Zalo.Chats, func(chat opsreport.ZaloChat) bool { return !slices.Contains(open, chat.ConversationID) })
	return nil
}

func zaloReport(report opsreport.Report, readsChats, incomplete bool) gin.H {
	zalo := gin.H{"generated_at": report.GeneratedAt, "incomplete": incomplete, "totals": report.Zalo.Totals}
	if !readsChats {
		return zalo
	}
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
		chats = append(chats, chat{one.ConversationID, one.Name, one.ChannelName, quote(one.Summary, 1000),
			one.OpenIssues, one.ResolvedIssues, one.ChatComplaints})
	}
	zalo["overview"], zalo["chats"], zalo["chats_total"] = report.Zalo.Overview, chats, len(report.Zalo.Chats)
	return zalo
}
