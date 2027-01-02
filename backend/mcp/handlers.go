package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/servicequality"
	"github.com/vietbui/chat-quality-agent/zaloimage"
	"gorm.io/gorm"
)

var (
	sinceParam   = param{"since", "string", "Only from this day on: 2026-01-31 (Vietnam time) or an RFC 3339 time"}
	channelParam = param{"channel_id", "string", "Only this channel"}
	pageParam    = param{"page", "integer", "Page number, from 1"}
)

func limitParam(def, highest string) param {
	return param{"limit", "integer", "How many to return, default " + def + ", at most " + highest}
}

// tools is everything an outside AI can use. Names of released tools stay.
var tools = []tool{
	{
		name: "cqa_list_tenants", title: "Danh sách công ty", anyWorkspace: true,
		description: "List the companies this connection can read, with the tenant_id every other tool needs.",
		run:         listTenants,
	},
	{
		name: "cqa_get_tenant", title: "Thông tin công ty",
		description: "Get a company's name and how many channels and jobs it has.",
		run:         getTenant,
	},
	{
		name: "cqa_list_channels", title: "Kênh chat", needs: []string{"channels:r"},
		description: "List a company's chat channels with their last sync and number of conversations.",
		page:        "channels",
		run:         listChannels,
	},
	{
		name: "cqa_list_conversations", title: "Cuộc hội thoại", customers: true, needs: []string{"messages:r"},
		description: "List conversations of every channel, latest first, optionally by channel, customer name or code, date of the last message, " +
			"or only those waiting for an answer. kind is crm (a customer with a code in CRM), internal (colleagues) or other (not sorted in CRM, so a customer or a colleague).",
		params: []param{channelParam, {"customer_name", "string", "Part of the customer's name"},
			{"customer_code", "string", "ERP customer code: their conversations on Zalo OA and personal Zalo, groups too. Other channels are not linked to codes"},
			{"waiting", "boolean", "Only conversations of the last 30 days where the customer wrote last and still needs an answer: without internal ones, those marked as handled, those where only a sticker or a thank-you came within 30 minutes of our reply, and those where the customer only ever sent stickers. A page may then hold fewer than limit"},
			{"latest", "integer", "Also return this many latest messages of each conversation, at most 3, clipped. Then limit is at most 20"},
			sinceParam, pageParam, limitParam("20", "100")},
		page: "messages",
		run:  listConversations,
	},
	{
		name: "cqa_get_messages", title: "Tin nhắn của một cuộc hội thoại", customers: true, needs: []string{"messages:r"},
		description: "Read a conversation: its latest messages, oldest first, with their files by name. To read further back while has_older is true, " +
			"pass the first message's id as before. Long messages make a page shorter than limit.",
		params: []param{{"conversation_id", "string", "Conversation id"},
			{"before", "string", "Message id: return the messages before it"}, limitParam("50", "100")},
		required: []string{"conversation_id"},
		page:     "messages",
		run:      getMessages,
	},
	{
		name: "cqa_search_messages", title: "Tìm trong tin nhắn", customers: true, needs: []string{"messages:r"},
		description: "Find messages containing a text, latest first. Searches the last 30 days unless since says otherwise, at most 90 days back.",
		params:      []param{{"query", "string", "Text to find, at least 3 characters"}, sinceParam, limitParam("20", "50")},
		required:    []string{"query"},
		page:        "messages",
		run:         searchMessages,
	},
	{
		name: "cqa_list_jobs", title: "Công việc phân tích", needs: []string{"jobs:r"},
		description: "List analysis jobs with their schedule and last run. last_run_id is the job_run_id of cqa_get_job_results.",
		page:        "jobs",
		run:         listJobs,
	},
	{
		name: "cqa_get_job_results", title: "Kết quả một lần chạy", customers: true, needs: []string{"jobs:r", "messages:r"},
		description: "Get the quality evaluations, violations and tags of one job run.",
		params:      []param{{"job_run_id", "string", "Job run id, such as last_run_id of cqa_list_jobs"}, pageParam, limitParam("50", "200")},
		required:    []string{"job_run_id"},
		page:        "jobs",
		run:         getJobResults,
	},
	{
		name: "cqa_search_violations", title: "Vi phạm chất lượng", customers: true, needs: []string{"jobs:r", "messages:r"},
		description: "Find quality violations, latest first, by severity, channel or date.",
		params: []param{{"severity", "string", "NGHIEM_TRONG (serious) or CAN_CAI_THIEN (to improve)"},
			channelParam, sinceParam, pageParam, limitParam("20", "200")},
		page: "jobs",
		run:  searchViolations,
	},
	{
		name: "cqa_get_stats", title: "Thống kê", needs: []string{"messages:r"},
		description: "Count conversations, messages, quality violations and tags of a period.",
		params:      []param{{"period", "string", "today (default), week (last 7 days) or month (the past month up to now)"}},
		run:         getStats,
	},
	{
		name: "cqa_get_notification_logs", title: "Nhật ký thông báo", needs: []string{"jobs:r|logs:r"},
		description: "List notifications the app sent, latest first, and whether they arrived.",
		params:      []param{{"status", "string", "sent or failed"}, sinceParam, pageParam, limitParam("20", "200")},
		page:        "notifications",
		run:         getNotificationLogs,
	},
	{
		name: "cqa_list_complaints", title: "Khiếu nại", customers: true, needs: []string{"cases:r"},
		description: "List customer complaints with a count per status. Unresolved ones by default, most urgent first.",
		params: []param{{"status", "string", "active (open and in_progress, the default), open, in_progress, resolved, cancelled or all"},
			{"severity", "string", "high, medium or low"}, {"query", "string", "Part of the title, the customer's name or code"},
			{"since", "string", "Only complaints opened from this day on: 2026-01-31 (Vietnam time)"}, pageParam, limitParam("20", "100")},
		page: "chat-memory?tab=cases",
		run:  listComplaints,
	},
	{
		name: "cqa_list_internal_work", title: "Việc nội bộ",
		description: "List internal work not yet done that this person can see: all of it for managers, otherwise what they own, created or supervise. " +
			"Latest changed first. If incomplete is true, the board has more than the 500 latest changed items read here, so older work may be missing. " +
			"due_suggested_by_ai=true means AI proposed that due time and no person set or stated it.",
		params: []param{{"assignee", "string", "Part of the assignee's name"}, {"query", "string", "Part of the title or detail"},
			{"overdue_only", "boolean", "Only work past its due time"}, pageParam, limitParam("20", "100")},
		page: "chat-memory?tab=internal-work",
		run:  listInternalWork,
	},
	{
		name: "cqa_list_work_suggestions", title: "Đề xuất hôm nay", needs: []string{"work_suggestions:r"},
		description: "List what the app's AI suggests this person do today, after looking through the parts of the app they may see and the internal Zalo groups the company lets it read: " +
			"the reason, what it saw and where, and may_be_done_already=true when there is internal work that looks the same. unsure=true means the AI was not certain, " +
			"from_customers=true that it rests on what customers wrote. " +
			"Read only: to do one or to put it aside, the person opens Đề xuất hôm nay in the app's own chat (Hỏi CQA).",
		params: []param{{"status", "string", "open (default) or closed (done or put aside)"}, pageParam, limitParam("20", "50")},
		run:    listWorkSuggestions,
	},
	{
		name: "cqa_list_activity", title: "Nhật ký hoạt động", needs: []string{"logs:r"},
		page: "activity-logs",
		description: "Count what people did in the app, to spot work repeated by hand: each action with how many times, people, days and things, without names or details. " +
			"With action it lists the things that one action was done to, and between which hours. The last 30 days unless since says otherwise, at most 90 days back.",
		params: []param{{"action", "string", "One action, such as job.trigger, as an earlier answer names it"}, sinceParam, limitParam("30", "100")},
		run:    listActivity,
	},
	{
		name: "cqa_list_chat_sessions", title: "Phiên chat", customers: true, needs: []string{"messages:r"},
		page: "chat-memory?tab=sessions",
		description: "List what the chatbots' sessions with customers came to, latest first: the summary, outcome, intents and issues the app's AI wrote after each one. " +
			"The last 7 days unless since says otherwise.",
		params: []param{{"query", "string", "Part of the customer's name or code"}, {"issues", "string", "any (with an issue) or high (with a serious one)"},
			channelParam, sinceParam, pageParam, limitParam("20", "50")},
		run: listChatSessions,
	},
	{
		name: "cqa_get_ops_report", title: "Báo cáo vận hành ngày", customers: true, needs: []string{"reports:r"},
		description: "Get the daily operations report: Zalo and Messenger volume, issues, complaints, confirmed orders and reply times. " +
			"The latest one by default; available_dates lists the other days.",
		params: []param{{"date", "string", "Report day, such as 2026-01-31"}},
		page:   "ops-reports",
		run:    getOpsReport,
	},
}

func listTenants(ctx context.Context, by caller, _ arguments) (any, error) {
	return openWorkspaces(ctx, by.UserID)
}

func getTenant(ctx context.Context, by caller, _ arguments) (any, error) {
	var row struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Slug          string `json:"slug"`
		ChannelsCount int64  `json:"channels_count"`
		JobsCount     int64  `json:"jobs_count"`
	}
	err := db.DB.WithContext(ctx).Model(&models.Tenant{}).
		Select(`id, name, slug, (SELECT COUNT(*) FROM channels WHERE channels.tenant_id = tenants.id) AS channels_count,
			(SELECT COUNT(*) FROM jobs WHERE jobs.tenant_id = tenants.id) AS jobs_count`).
		Where("id = ?", by.TenantID).Scan(&row).Error
	return row, err
}

func listChannels(ctx context.Context, by caller, _ arguments) (any, error) {
	rows := []struct {
		ID                 string     `json:"id"`
		Name               string     `json:"name"`
		ChannelType        string     `json:"channel_type"`
		IsActive           bool       `json:"is_active"`
		LastSyncAt         *time.Time `json:"last_sync_at"`
		LastSyncStatus     string     `json:"last_sync_status"`
		ConversationsCount int64      `json:"conversations_count"`
	}{}
	if err := db.DB.WithContext(ctx).Model(&models.Channel{}).
		Select(`id, name, channel_type, is_active, last_sync_at, last_sync_status,
			(SELECT COUNT(*) FROM conversations WHERE conversations.channel_id = channels.id) AS conversations_count`).
		Where("tenant_id = ?", by.TenantID).Order("name, id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		inVN(rows[i].LastSyncAt)
	}
	return rows, nil
}

type conversationRow struct {
	ID            string     `json:"id"`
	ChannelID     string     `json:"channel_id"`
	ChannelName   string     `json:"channel_name"`
	ChannelType   string     `json:"channel_type"`
	CustomerName  string     `json:"customer_name"`
	Kind          string     `gorm:"-" json:"kind"`
	CustomerCodes []string   `gorm:"-" json:"customer_codes,omitempty"`
	MessageCount  int        `json:"message_count"`
	LastMessageAt *time.Time `json:"last_message_at"`
	Latest        []message  `gorm:"-" json:"latest_messages,omitempty"`
}

// seesCodes: CRM's pages show whose customer code is whose.
func (by caller) seesCodes() bool { return by.can(models.PermCRM + ":r") }

func listConversations(ctx context.Context, by caller, args arguments) (any, error) {
	since, err := args.since()
	if err != nil {
		return nil, err
	}
	conn, waiting := db.DB.WithContext(ctx), args.flag("waiting")
	latest, page, most := args.number("latest", 0, 3), args.number("page", 1, 1000), 100
	if latest > 0 {
		most = 20
	}
	limit := args.number("limit", 20, most)
	// MySQL itself stops a slow list: it would go on after this request is gone.
	query := conn.Model(&models.Conversation{}).
		Select(`/*+ MAX_EXECUTION_TIME(5000) */ conversations.id, conversations.channel_id, channels.name AS channel_name, channels.channel_type,
			conversations.customer_name, conversations.message_count, conversations.last_message_at`).
		Joins("LEFT JOIN channels ON channels.id = conversations.channel_id").
		Where("conversations.tenant_id = ?", by.TenantID)
	query = by.reach.Chats(query, "conversations.id", "conversations.channel_id")
	if id := args.text("channel_id"); id != "" {
		query = query.Where("conversations.channel_id = ?", id)
	}
	if name := args.text("customer_name"); name != "" {
		query = query.Where("conversations.customer_name LIKE ? ESCAPE '!'", containing(name))
	}
	if code := args.text("customer_code"); code != "" {
		if !by.seesCodes() {
			return nil, refusal("access denied: missing permission " + models.PermCRM + ":r for customer_code")
		}
		ids, err := conversationsOf(conn, by.TenantID, code)
		if err != nil {
			return nil, err
		}
		query = query.Where("conversations.id IN ?", append(ids, ""))
	}
	if !since.IsZero() {
		query = query.Where("conversations.last_message_at >= ?", since)
	}
	if waiting {
		query = db.WaitingConversations(query)
		var ids []string
		if err := query.Session(&gorm.Session{}).Select("/*+ MAX_EXECUTION_TIME(5000) */ conversations.id").Scan(&ids).Error; err != nil {
			return nil, err
		}
		settled, err := servicequality.Settled(conn, by.TenantID, ids)
		if err != nil {
			return nil, err
		}
		if len(settled) > 0 {
			query = query.Where("conversations.id NOT IN ?", slices.Collect(maps.Keys(settled)))
		}
	}
	rows := []conversationRow{}
	if err := query.Order("conversations.last_message_at DESC, conversations.id DESC").
		Offset((page - 1) * limit).Limit(limit + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	rows, more := firstPage(rows, limit)
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	links, err := conversationLinks(conn, by.TenantID, ids)
	if err != nil {
		return nil, err
	}
	if waiting { // colleagues write to each other there: nobody waits for the company
		rows = slices.DeleteFunc(rows, func(row conversationRow) bool { return links[row.ID].Kind == kindInternal })
	}
	for i := range rows {
		row := &rows[i]
		inVN(row.LastMessageAt)
		row.Kind = links[row.ID].Kind
		if by.seesCodes() {
			row.CustomerCodes = links[row.ID].Codes
		}
		if latest > 0 {
			if row.Latest, err = newestOf(conn, by.TenantID, row.ID, latest); err != nil {
				return nil, err
			}
		}
	}
	return gin.H{"conversations": rows, "page": page, "has_more": more}, nil
}

// message is a chat message without the provider's payload, ids or file links.
type message struct {
	ID          string        `json:"id"`
	SenderType  string        `json:"sender_type"`
	SenderName  string        `json:"sender_name"`
	Content     string        `json:"content"`
	ContentType string        `json:"content_type"`
	Attachments int           `json:"attachments"`
	Files       []messageFile `gorm:"-" json:"files,omitempty"`
	Stored      string        `gorm:"column:attachment_list" json:"-"`
	SentAt      time.Time     `json:"sent_at"`
}

// messageFile is a file of a message, without where it is kept.
type messageFile struct {
	// ID opens it in the app's own tools (MessageFileID).
	ID   string `json:"file_id"`
	Name string `json:"name,omitempty"`
	Type string `json:"type"`
}

// A message without files may store JSON null, whose JSON_LENGTH is 1.
const messageColumns = `messages.id, messages.sender_type, messages.sender_name, messages.content, messages.content_type,
	IF(JSON_TYPE(messages.attachments) = 'ARRAY', JSON_LENGTH(messages.attachments), 0) AS attachments,
	IF(JSON_TYPE(messages.attachments) = 'ARRAY', messages.attachments, '') AS attachment_list, messages.sent_at`

const (
	messageRunes = 4000
	previewRunes = 240
	// pageRunes keeps a page of messages whole in what an agent of the app
	// reads of one answer (agents/native, maxToolResultChars).
	pageRunes = 34000
)

// ready is the message as an AI reads it.
func (m *message) ready(runes int) {
	if slices.Contains([]string{"image", "file", "video"}, m.ContentType) && strings.HasPrefix(strings.TrimSpace(m.Content), "{") {
		// Personal Zalo keeps a picture or file as Zalo's own object, of which
		// only the caption is for people. A link, a contact card or a place has
		// what was sent in there: it stays.
		if m.Content = zaloimage.Caption(m.Content); strings.HasPrefix(m.Content, "{") {
			m.Content = ""
		}
	}
	m.Content = quote(m.Content, runes)
	var stored []struct{ Type, Name string }
	_ = json.Unmarshal([]byte(m.Stored), &stored)
	for i, file := range stored {
		m.Files = append(m.Files, messageFile{ID: MessageFileID(m.ID, i), Name: clip(file.Name, 160), Type: file.Type})
	}
	inVN(&m.SentAt)
}

const messageFilePrefix = "msg:"

// MessageFileID names the i-th file of a message.
func MessageFileID(messageID string, i int) string {
	return fmt.Sprintf("%s%s:%d", messageFilePrefix, messageID, i+1)
}

// ParseMessageFileID reads what MessageFileID wrote.
func ParseMessageFileID(id string) (messageID string, i int, ok bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(id), messageFilePrefix)
	messageID, number, named := strings.Cut(rest, ":")
	n, err := strconv.Atoi(number)
	return messageID, n - 1, ok && named && err == nil && n > 0 && messageID != ""
}

func conversationLinks(conn *gorm.DB, tenantID string, ids []string) (map[string]conversationLink, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var refs []conversationRef
	if err := conn.Model(&models.Conversation{}).Select(conversationRefColumns).Joins("JOIN channels ON channels.id = conversations.channel_id").
		Where("conversations.tenant_id = ? AND conversations.id IN ?", tenantID, ids).Scan(&refs).Error; err != nil {
		return nil, err
	}
	return linksOf(conn, tenantID, refs)
}

func getMessages(ctx context.Context, by caller, args arguments) (any, error) {
	conn, conversationID := db.DB.WithContext(ctx), args.text("conversation_id")
	var conversation conversationRow
	found := by.reach.Chats(conn.Model(&models.Conversation{}), "conversations.id", "conversations.channel_id").
		Select(`conversations.id, conversations.channel_id, channels.name AS channel_name, channels.channel_type,
			conversations.customer_name, conversations.message_count, conversations.last_message_at`).
		Joins("LEFT JOIN channels ON channels.id = conversations.channel_id").
		Where("conversations.id = ? AND conversations.tenant_id = ?", conversationID, by.TenantID).Limit(1).Scan(&conversation)
	if found.Error != nil {
		return nil, found.Error
	}
	if found.RowsAffected == 0 {
		return nil, refusal("conversation not found")
	}
	links, err := conversationLinks(conn, by.TenantID, []string{conversation.ID})
	if err != nil {
		return nil, err
	}
	limit := args.number("limit", 50, 100)
	query := conn.Model(&models.Message{}).Select(messageColumns).
		Where("tenant_id = ? AND conversation_id = ?", by.TenantID, conversationID)
	if before := args.text("before"); before != "" {
		var mark models.Message
		found := conn.Select("id", "sent_at").Where("id = ? AND conversation_id = ?", before, conversationID).Limit(1).Find(&mark)
		if found.Error != nil {
			return nil, found.Error
		}
		if found.RowsAffected == 0 {
			return nil, refusal("before is not a message of this conversation")
		}
		query = query.Where("(sent_at < ? OR (sent_at = ? AND id < ?))", mark.SentAt, mark.SentAt, mark.ID)
	}
	rows := []message{}
	if err := query.Order("sent_at DESC, id DESC").Limit(limit + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	rows, more := firstPage(rows, limit)
	size := 0
	for i := range rows { // newest first: what does not fit is the oldest
		rows[i].ready(messageRunes)
		written, _ := json.Marshal(rows[i])
		size += utf8.RuneCount(written)
		if i > 0 && size > pageRunes {
			rows, more = rows[:i], true
			break
		}
	}
	slices.Reverse(rows)
	out := gin.H{"conversation_id": conversation.ID, "customer_name": conversation.CustomerName, "channel_name": conversation.ChannelName,
		"channel_type": conversation.ChannelType, "kind": links[conversation.ID].Kind,
		"message_count": conversation.MessageCount, "messages": rows, "has_older": more}
	if codes := links[conversation.ID].Codes; len(codes) > 0 && by.seesCodes() {
		out["customer_codes"] = codes
	}
	return out, nil
}

func searchMessages(ctx context.Context, by caller, args arguments) (any, error) {
	text := args.text("query")
	if utf8.RuneCountInString(text) < 3 {
		return nil, refusal("query needs at least 3 characters")
	}
	since, err := args.since()
	if err != nil {
		return nil, err
	}
	if now := time.Now(); since.IsZero() {
		since = now.AddDate(0, 0, -30)
	} else if oldest := now.AddDate(0, 0, -90); since.Before(oldest) {
		since = oldest
	}
	limit := args.number("limit", 20, 50)
	rows := []struct {
		ConversationID string  `json:"conversation_id"`
		CustomerName   string  `json:"customer_name"`
		Message        message `gorm:"embedded" json:"message"`
	}{}
	// messages has no index by company and time, so go through the
	// conversations active in the period. MySQL itself stops a slow search:
	// it would go on after this request is gone.
	within, hidden := by.reach.Where("conversations.id", "conversations.channel_id")
	if within != "" {
		within = " AND " + within
	}
	err = db.DB.WithContext(ctx).Raw(`SELECT /*+ MAX_EXECUTION_TIME(5000) */ conversations.id AS conversation_id, conversations.customer_name, `+messageColumns+`
		FROM conversations STRAIGHT_JOIN messages FORCE INDEX (idx_msg_conv_time)
			ON messages.conversation_id = conversations.id AND messages.sent_at >= ?
		WHERE conversations.tenant_id = ? AND conversations.last_message_at >= ? AND messages.tenant_id = conversations.tenant_id
			AND messages.content LIKE ? ESCAPE '!'`+within+`
		ORDER BY messages.sent_at DESC, messages.id DESC LIMIT ?`,
		slices.Concat([]any{since, by.TenantID, since, containing(text)}, hidden, []any{limit + 1})...).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	rows, more := firstPage(rows, limit)
	for i := range rows {
		rows[i].Message.ready(1000)
	}
	return gin.H{"since": pkg.ToVN(since), "results": rows, "has_more": more}, nil
}

// listJobs gives the run that last_run_status is about: runs under way and
// later test runs do not count as the job's last.
func listJobs(ctx context.Context, by caller, _ arguments) (any, error) {
	rows := []struct {
		ID            string     `json:"id"`
		Name          string     `json:"name"`
		Description   string     `json:"description"`
		JobType       string     `json:"job_type"`
		IsActive      bool       `json:"is_active"`
		ScheduleType  string     `json:"schedule_type"`
		ScheduleCron  string     `json:"schedule_cron"`
		LastRunAt     *time.Time `json:"last_run_at"`
		LastRunStatus string     `json:"last_run_status"`
		LastRunID     *string    `json:"last_run_id"`
	}{}
	if err := db.DB.WithContext(ctx).Model(&models.Job{}).
		Select(`id, name, description, job_type, is_active, schedule_type, schedule_cron, last_run_at, last_run_status,
			(SELECT job_runs.id FROM job_runs WHERE job_runs.job_id = jobs.id AND job_runs.started_at <= jobs.last_run_at
				AND job_runs.finished_at IS NOT NULL ORDER BY job_runs.started_at DESC LIMIT 1) AS last_run_id`).
		Where("tenant_id = ?", by.TenantID).Order("created_at DESC").Limit(200).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Description = clip(rows[i].Description, 500)
		inVN(rows[i].LastRunAt)
	}
	return rows, nil
}

func getJobResults(ctx context.Context, by caller, args arguments) (any, error) {
	var run models.JobRun
	found := db.DB.WithContext(ctx).Select("id").Where("id = ? AND tenant_id = ?", args.text("job_run_id"), by.TenantID).Limit(1).Find(&run)
	if found.Error != nil {
		return nil, found.Error
	}
	if found.RowsAffected == 0 {
		return nil, refusal("job run not found")
	}
	return jobResults(ctx, by, args, 50, "job_results.job_run_id = ? AND job_results.result_type IN ?",
		run.ID, []string{"conversation_evaluation", "qc_violation", "classification_tag"})
}

func searchViolations(ctx context.Context, by caller, args arguments) (any, error) {
	severity, err := args.oneOf("severity", "", "NGHIEM_TRONG", "CAN_CAI_THIEN")
	if err != nil {
		return nil, err
	}
	if severity == "" {
		return jobResults(ctx, by, args, 20, "job_results.result_type = ?", "qc_violation")
	}
	return jobResults(ctx, by, args, 20, "job_results.result_type = ? AND job_results.severity = ?", "qc_violation", severity)
}

func jobResults(ctx context.Context, by caller, args arguments, def int, where string, values ...any) (any, error) {
	since, err := args.since()
	if err != nil {
		return nil, err
	}
	page, limit := args.number("page", 1, 1000), args.number("limit", def, 200)
	query := db.DB.WithContext(ctx).Model(&models.JobResult{}).
		Select(`job_results.id, job_results.job_run_id, job_results.conversation_id, conversations.customer_name, job_results.result_type,
			job_results.severity, job_results.rule_name, job_results.evidence, job_results.detail, job_results.created_at`).
		Joins("LEFT JOIN conversations ON conversations.id = job_results.conversation_id").
		Where("job_results.tenant_id = ?", by.TenantID).Where(where, values...)
	query = by.reach.Chats(query, "conversations.id", "conversations.channel_id")
	if id := args.text("channel_id"); id != "" {
		query = query.Where("conversations.channel_id = ?", id)
	}
	if !since.IsZero() {
		query = query.Where("job_results.created_at >= ?", since)
	}
	rows := []struct {
		ID             string    `json:"id"`
		JobRunID       string    `json:"job_run_id"`
		ConversationID string    `json:"conversation_id"`
		CustomerName   string    `json:"customer_name"`
		ResultType     string    `json:"result_type"`
		Severity       string    `json:"severity,omitempty"`
		RuleName       string    `json:"rule_name,omitempty"`
		Evidence       string    `json:"evidence"`
		Detail         string    `json:"-"`
		Explanation    string    `gorm:"-" json:"explanation,omitempty"`
		Suggestion     string    `gorm:"-" json:"suggestion,omitempty"`
		Summary        string    `gorm:"-" json:"summary,omitempty"`
		Score          *float64  `gorm:"-" json:"score,omitempty"`
		CreatedAt      time.Time `json:"created_at"`
	}{}
	if err := query.Order("job_results.created_at DESC, job_results.id DESC").
		Offset((page - 1) * limit).Limit(limit + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	rows, more := firstPage(rows, limit)
	for i := range rows {
		row := &rows[i]
		var detail struct {
			Explanation string   `json:"explanation"`
			Suggestion  string   `json:"suggestion"`
			Summary     string   `json:"summary"`
			Score       *float64 `json:"score"`
		}
		_ = json.Unmarshal([]byte(row.Detail), &detail)
		row.Explanation, row.Suggestion, row.Summary, row.Score = detail.Explanation, detail.Suggestion, detail.Summary, detail.Score
		row.Evidence = quote(row.Evidence, 2000)
		inVN(&row.CreatedAt)
	}
	return gin.H{"results": rows, "page": page, "has_more": more}, nil
}

func getStats(ctx context.Context, by caller, args arguments) (any, error) {
	period, err := args.oneOf("period", "today", "today", "week", "month")
	if err != nil {
		return nil, err
	}
	now := pkg.ToVN(time.Now())
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch period {
	case "week":
		since = now.AddDate(0, 0, -7)
	case "month":
		since = now.AddDate(0, -1, 0)
	}
	var counts struct {
		Conversations int64
		Messages      int64
		Violations    int64
		Tags          int64
	}
	err = db.DB.WithContext(ctx).Raw(`SELECT /*+ MAX_EXECUTION_TIME(5000) */
		(SELECT COUNT(*) FROM conversations WHERE tenant_id = @tenant AND last_message_at >= @since) AS conversations,
		(SELECT COUNT(*) FROM conversations STRAIGHT_JOIN messages FORCE INDEX (idx_msg_conv_time)
			ON messages.conversation_id = conversations.id AND messages.sent_at >= @since
			WHERE conversations.tenant_id = @tenant AND conversations.last_message_at >= @since) AS messages,
		(SELECT COUNT(*) FROM job_results WHERE tenant_id = @tenant AND result_type = 'qc_violation' AND created_at >= @since) AS violations,
		(SELECT COUNT(*) FROM job_results WHERE tenant_id = @tenant AND result_type = 'classification_tag' AND created_at >= @since) AS tags`,
		map[string]any{"tenant": by.TenantID, "since": since}).Scan(&counts).Error
	if err != nil {
		return nil, err
	}
	return gin.H{"period": period, "since": since, "conversations": counts.Conversations, "messages": counts.Messages,
		"violations": counts.Violations, "tags": counts.Tags}, nil
}

func getNotificationLogs(ctx context.Context, by caller, args arguments) (any, error) {
	since, err := args.since()
	if err != nil {
		return nil, err
	}
	status, err := args.oneOf("status", "", "sent", "failed")
	if err != nil {
		return nil, err
	}
	page, limit := args.number("page", 1, 1000), args.number("limit", 20, 200)
	query := db.DB.WithContext(ctx).Model(&models.NotificationLog{}).
		Select("id, source, job_id, channel_type, subject, status, sent_at").Where("tenant_id = ?", by.TenantID)
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if !since.IsZero() {
		query = query.Where("sent_at >= ?", since)
	}
	rows := []struct {
		ID          string    `json:"id"`
		Source      string    `json:"source"`
		JobID       string    `json:"job_id"`
		ChannelType string    `json:"channel_type"`
		Subject     string    `json:"subject"`
		Status      string    `json:"status"`
		SentAt      time.Time `json:"sent_at"`
	}{}
	if err := query.Order("sent_at DESC, id DESC").Offset((page - 1) * limit).Limit(limit + 1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	rows, more := firstPage(rows, limit)
	for i := range rows {
		inVN(&rows[i].SentAt)
	}
	return gin.H{"notifications": rows, "page": page, "has_more": more}, nil
}
