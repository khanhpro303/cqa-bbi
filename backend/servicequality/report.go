package servicequality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const PolicyKey = "messenger_service_policy"

type Page struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	LastSyncAt     *time.Time `json:"last_sync_at"`
	LastSyncStatus string     `json:"last_sync_status"`
	IsActive       bool       `json:"is_active"`
}

type Row struct {
	ConversationID       string           `json:"conversation_id"`
	CustomerName         string           `json:"customer_name"`
	ChannelID            string           `json:"channel_id"`
	ChannelName          string           `json:"channel_name"`
	LastMessageAt        *time.Time       `json:"last_message_at"`
	Status               string           `json:"status"`
	Waiting              *Turn            `json:"waiting,omitempty"`
	TurnsDeferred        bool             `json:"turns_deferred,omitempty"`
	Turns                []Turn           `json:"turns"`
	Insight              json.RawMessage  `json:"insight,omitempty"`
	InsightAt            *time.Time       `json:"insight_at,omitempty"`
	InsightJobID         string           `json:"insight_job_id,omitempty"`
	InsightStale         bool             `json:"insight_stale"`
	QualityAnalysis      *QualityAnalysis `json:"quality_analysis,omitempty"`
	QualityAnalysisStale bool             `json:"quality_analysis_stale"`
	ResolutionNote       string           `json:"resolution_note,omitempty"`
	HistoryFrom          *time.Time       `json:"history_from,omitempty"`
}

type QualityAnalysis struct {
	JobRunID    string             `json:"job_run_id"`
	JobName     string             `json:"job_name"`
	EvaluatedAt time.Time          `json:"evaluated_at"`
	Detail      string             `json:"-"`
	Verdict     string             `json:"verdict"`
	Score       *int               `json:"score,omitempty"`
	Review      string             `json:"review,omitempty"`
	Violations  []QualityViolation `json:"violations"`
	DetailError bool               `json:"detail_error,omitempty"`
}

type QualityViolation struct {
	Severity    string `json:"severity"`
	RuleName    string `json:"rule_name"`
	Evidence    string `json:"evidence,omitempty"`
	Explanation string `json:"explanation,omitempty"`
	Suggestion  string `json:"suggestion,omitempty"`
	DetailError bool   `json:"detail_error,omitempty"`
}

type qualityEvaluationRecord struct {
	models.JobResult
	JobName string `gorm:"column:quality_job_name"`
}

func qualityAnalysesForRuns(evaluations []qualityEvaluationRecord, results []models.JobResult) map[string]*QualityAnalysis {
	analyses := make(map[string]*QualityAnalysis, len(evaluations))
	for _, evaluation := range evaluations {
		var detail struct {
			Score *int `json:"score"`
		}
		detailError := json.Unmarshal([]byte(evaluation.Detail), &detail) != nil
		analyses[evaluation.ConversationID] = &QualityAnalysis{
			JobRunID: evaluation.JobRunID, JobName: evaluation.JobName, EvaluatedAt: evaluation.CreatedAt,
			Detail: evaluation.Detail, Verdict: evaluation.Severity, Score: detail.Score, Review: evaluation.Evidence,
			Violations: []QualityViolation{}, DetailError: detailError,
		}
	}
	for _, result := range results {
		analysis := analyses[result.ConversationID]
		if analysis == nil || analysis.JobRunID != result.JobRunID {
			continue
		}
		var detail struct {
			Explanation string `json:"explanation"`
			Suggestion  string `json:"suggestion"`
		}
		detailError := json.Unmarshal([]byte(result.Detail), &detail) != nil
		analysis.Violations = append(analysis.Violations, QualityViolation{
			Severity: result.Severity, RuleName: result.RuleName, Evidence: result.Evidence,
			Explanation: detail.Explanation, Suggestion: detail.Suggestion, DetailError: detailError,
		})
	}
	return analyses
}

func isQualityAnalysisStale(analysis *QualityAnalysis, lastMessageAt *time.Time) bool {
	if analysis == nil {
		return false
	}
	return IsQualityEvaluationStale(analysis.Detail, analysis.EvaluatedAt, lastMessageAt)
}

type Report struct {
	Policy               Policy    `json:"policy"`
	GeneratedAt          time.Time `json:"generated_at"`
	From                 time.Time `json:"from"`
	To                   time.Time `json:"to"`
	Pages                []Page    `json:"pages"`
	Summary              Summary   `json:"summary"`
	Rows                 []Row     `json:"rows"`
	InvalidTimestamps    int       `json:"invalid_timestamps"`
	ConversationsScanned int       `json:"conversations_scanned"`
	MessagesScanned      int       `json:"messages_scanned"`
	AnswerSeconds        []float64 `json:"answer_seconds,omitempty"`
	FirstAnswerSeconds   []float64 `json:"first_answer_seconds,omitempty"`
	NextCursor           string    `json:"next_cursor,omitempty"`
	HistoryComplete      bool      `json:"history_complete"`
}

// IsInsightStale reports whether a stored insight no longer represents the
// latest synced message in its conversation. Legacy insights without a source
// timestamp are stale by definition.
func IsInsightStale(detail string, lastMessageAt *time.Time) bool {
	var source struct {
		LastMessageAt *time.Time `json:"source_last_message_at"`
	}
	if json.Unmarshal([]byte(detail), &source) != nil || source.LastMessageAt == nil {
		return true
	}
	return lastMessageAt != nil && lastMessageAt.After(*source.LastMessageAt)
}

// IsQualityEvaluationStale reports whether a QC evaluation no longer includes
// the latest synced message. New evaluations carry the exact last-message
// timestamp read by the AI. Older evaluations fall back to their creation time
// so existing results keep their previous freshness behaviour.
func IsQualityEvaluationStale(detail string, evaluatedAt time.Time, lastMessageAt *time.Time) bool {
	if lastMessageAt == nil {
		return false
	}
	var source struct {
		LastMessageAt *time.Time `json:"source_last_message_at"`
	}
	if json.Unmarshal([]byte(detail), &source) == nil && source.LastMessageAt != nil {
		return lastMessageAt.After(*source.LastMessageAt)
	}
	return evaluatedAt.IsZero() || lastMessageAt.After(evaluatedAt)
}

func LoadPolicy(database *gorm.DB, tenantID string) (Policy, error) {
	p := DefaultPolicy()
	var setting models.AppSetting
	err := database.Where("tenant_id = ? AND setting_key = ?", tenantID, PolicyKey).First(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal([]byte(setting.ValuePlain), &p); err != nil {
		return p, fmt.Errorf("cấu hình CSKH bị lỗi: %w", err)
	}
	return p, p.Validate()
}

// DateWindow is inclusive of the local start date and exclusive of the day after
// the local end date. Empty defaults cover the last seven local calendar days.
func DateWindow(from, to string, now time.Time, p Policy) (time.Time, time.Time, error) {
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	local := now.In(loc)
	end := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)
	start := end.AddDate(0, 0, -7)
	if from == "all" && to == "" {
		// Earliest MySQL DATETIME. Empty parameters still mean seven days.
		return time.Date(1000, 1, 1, 0, 0, 0, 0, time.UTC), end, nil
	}
	if from != "" {
		start, err = time.ParseInLocation("2006-01-02", from, loc)
		if err != nil {
			return start, end, fmt.Errorf("ngày bắt đầu không hợp lệ")
		}
	}
	if to != "" {
		end, err = time.ParseInLocation("2006-01-02", to, loc)
		if err != nil {
			return start, end, fmt.Errorf("ngày kết thúc không hợp lệ")
		}
		end = end.AddDate(0, 0, 1)
	}
	if !start.Before(end) || start.After(now) || start.Year() < 1000 || end.Year() > 9999 {
		return start, end, fmt.Errorf("chọn khoảng ngày hợp lệ")
	}
	return start, end, nil
}

const reportPageSize = 250

// Only legacy non-paginated endpoints retain all output rows at once.
const maxBufferedRowBytes = 16 << 20

var ErrUsePagination = errors.New("báo cáo cần tải theo đợt")
var ErrReportBusy = errors.New("hệ thống đang xử lý các báo cáo khác")

// Leave capacity in the shared MySQL pool for inbox sync and interactive work.
var reportSlots = make(chan struct{}, 2)

// Build returns a complete report for callers that need all rows.
func Build(ctx context.Context, database *gorm.DB, tenantID, channelID string, now, from, to time.Time, policy Policy) (*Report, error) {
	return buildReport(ctx, database, tenantID, channelID, now, from, to, policy, reportOptions{})
}

// BuildPage advances by the last candidate ID, even if every candidate was
// filtered out (e.g. a closing acknowledgement or a manual resolution).
func BuildPage(ctx context.Context, database *gorm.DB, tenantID, channelID string, now, from, to time.Time, policy Policy, after string) (*Report, error) {
	return buildReport(ctx, database, tenantID, channelID, now, from, to, policy, reportOptions{page: true, after: after})
}

func BuildConversation(ctx context.Context, database *gorm.DB, tenantID, channelID string, now, from, to time.Time, policy Policy, id string) (*Report, error) {
	if id == "" {
		return nil, gorm.ErrRecordNotFound
	}
	return buildReport(ctx, database, tenantID, channelID, now, from, to, policy, reportOptions{conversation: id})
}

// WalkReport feeds one batch at a time to consumers such as the scheduled
// operations report. No conversation bodies or QC evidence survive the callback.
func WalkReport(ctx context.Context, database *gorm.DB, tenantID, channelID string, now, from, to time.Time, policy Policy, visit func(*Report) error) (Summary, error) {
	r, err := buildReport(ctx, database, tenantID, channelID, now, from, to, policy, reportOptions{visit: visit})
	if err != nil {
		return Summary{}, err
	}
	return r.Summary, nil
}

type reportOptions struct {
	page                 bool
	after, conversation  string
	insightsOnly, skipQC bool
	visit                func(*Report) error
}

// BuildInsights omits turns and SLA statistics. The job results view needs QC
// evidence, while the grouping operation only consumes names from each batch.
func BuildInsights(ctx context.Context, database *gorm.DB, tenantID, channelID string, now, from, to time.Time, policy Policy, visit func(*Report) error) (*Report, error) {
	return buildReport(ctx, database, tenantID, channelID, now, from, to, policy, reportOptions{insightsOnly: true, skipQC: visit != nil, visit: visit})
}

func buildReport(ctx context.Context, database *gorm.DB, tenantID, channelID string, now, from, to time.Time, policy Policy, opts reportOptions) (*Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	wait := time.NewTimer(5 * time.Second)
	defer wait.Stop()
	select {
	case <-wait.C:
		return nil, ErrReportBusy
	case reportSlots <- struct{}{}:
		defer func() { <-reportSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	database = database.WithContext(ctx)
	r := &Report{Policy: policy, GeneratedAt: now, From: from, To: to, Pages: []Page{}, Rows: []Row{}}
	var pages []models.Channel
	q := database.Select("id, name, last_sync_at, last_sync_status, is_active").Where("tenant_id = ? AND channel_type = ?", tenantID, "facebook")
	if err := q.Order("name ASC").Find(&pages).Error; err != nil {
		return nil, err
	}
	ids := []string{}
	names := map[string]string{}
	for _, p := range pages {
		if channelID == "" || p.ID == channelID {
			ids = append(ids, p.ID)
		}
		names[p.ID] = p.Name
		r.Pages = append(r.Pages, Page{p.ID, p.Name, p.LastSyncAt, p.LastSyncStatus, p.IsActive})
	}
	if len(ids) == 0 {
		if channelID != "" {
			return nil, gorm.ErrRecordNotFound
		}
		return r, nil
	}

	// A sampled turn must have a customer message in the window. The only
	// other possible rows are live requests: the last customer/agent event
	// must be a customer. Probe the conversation/time index for both cases.
	// Include the leading index column in ORDER BY so MySQL can use a reverse
	// index lookup instead of filesorting each conversation's prior messages.
	// Neither last_message_at nor the last raw sender captures system messages,
	// backfills, or replies sent after the end date.
	candidates := database.Table("conversations AS c").
		Select("c.id, c.channel_id, c.customer_name, c.last_message_at").
		Where("c.tenant_id = ? AND c.channel_id IN ?", tenantID, ids).
		Where(`(EXISTS (SELECT 1 FROM messages m FORCE INDEX (idx_msg_conv_time)
			WHERE m.conversation_id = c.id AND m.tenant_id = c.tenant_id
			AND m.sent_at >= ? AND m.sent_at < ? AND m.sent_at <= ? AND m.sender_type = 'customer')
			OR (SELECT m.sender_type FROM messages m FORCE INDEX (idx_msg_conv_time)
			WHERE m.conversation_id = c.id AND m.tenant_id = c.tenant_id
			AND m.sent_at <= ? AND m.sender_type IN ('customer','agent')
			ORDER BY m.conversation_id DESC, m.sent_at DESC LIMIT 1) = 'customer')`, from, to, now, now)
	if opts.conversation != "" {
		candidates = candidates.Where("c.id = ?", opts.conversation)
	}
	if opts.insightsOnly {
		candidates = candidates.Where(`EXISTS (SELECT 1 FROM job_results j
			WHERE j.conversation_id = c.id AND j.tenant_id = c.tenant_id
			AND j.result_type = 'conversation_insight' AND j.created_at >= ? AND j.created_at < ?)`, from, to)
	}
	clock := newWorkClock(policy)
	after := opts.after
	var samples summarySamples
	bufferedBytes := 0
	for {
		var batch []models.Conversation
		q := candidates.Session(&gorm.Session{}).Where("c.id > ?", after).Order("c.id").Limit(reportPageSize + 1)
		if err := q.Find(&batch).Error; err != nil {
			return nil, err
		}
		more := len(batch) > reportPageSize
		if more {
			batch = batch[:reportPageSize]
		}
		if len(batch) == 0 {
			break
		}
		r.ConversationsScanned += len(batch)
		start := len(r.Rows)
		if err := r.addBatch(database, tenantID, batch, names, clock, opts, &samples); err != nil {
			return nil, err
		}
		if !opts.page && opts.visit == nil && opts.conversation == "" {
			// Bound the combined response before the handler builds another
			// full-size JSON buffer. Never return a partial legacy report.
			for i := start; i < len(r.Rows); i++ {
				encoded, err := json.Marshal(&r.Rows[i])
				if err != nil {
					return nil, err
				}
				bufferedBytes += len(encoded)
				if bufferedBytes > maxBufferedRowBytes {
					return nil, ErrUsePagination
				}
			}
		}
		if opts.visit != nil {
			if err := opts.visit(r); err != nil {
				return nil, err
			}
			r.Rows = nil
		}
		if !more {
			break
		}
		after = batch[len(batch)-1].ID
		if opts.page {
			r.NextCursor = after
			break
		}
	}
	if opts.insightsOnly {
		return r, nil
	}
	if opts.conversation != "" && len(r.Rows) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	r.Summary = samples.summary()
	if opts.page {
		r.AnswerSeconds, r.FirstAnswerSeconds = samples.durations, samples.first
	}
	sort.SliceStable(r.Rows, func(i, j int) bool {
		a, b := r.Rows[i].Waiting, r.Rows[j].Waiting
		if a != nil && b != nil {
			return a.Seconds > b.Seconds
		}
		if a != nil {
			return true
		}
		if b != nil {
			return false
		}
		return r.Rows[i].ConversationID < r.Rows[j].ConversationID
	})
	return r, nil
}

func (r *Report) addBatch(database *gorm.DB, tenantID string, batch []models.Conversation, names map[string]string, clock workClock, opts reportOptions, samples *summarySamples) error {
	cids := make([]string, 0, len(batch))
	for _, c := range batch {
		cids = append(cids, c.ID)
	}
	var resolutions []models.ServiceResolution
	if err := database.Where("tenant_id = ? AND conversation_id IN ? AND resolved_at <= ?", tenantID, cids, r.GeneratedAt).Order("resolved_at, id").Find(&resolutions).Error; err != nil {
		return err
	}
	resolved := map[string][]models.ServiceResolution{}
	for _, v := range resolutions {
		resolved[v.ConversationID] = append(resolved[v.ConversationID], v)
	}
	builders := make(map[string]*timelineBuilder, len(batch))
	for _, id := range cids {
		b := newTimelineBuilder(resolved[id], r.GeneratedAt, clock, r.Policy.OverdueMinutes)
		b.from, b.to = r.From, r.To
		b.compact = opts.page || opts.insightsOnly
		if opts.page {
			b.samples = samples
			b.targetMinutes = r.Policy.TargetMinutes
		}
		builders[id] = b
	}
	// Stream the history of candidates only. Do not retain message bodies or
	// load attachments, raw JSON, or the Page's text into the report.
	rows, err := database.Table("messages FORCE INDEX (idx_msg_conv_time)").
		Select("conversation_id, id, sender_type, sent_at, COALESCE(content_type,''), CASE WHEN sender_type = 'customer' THEN COALESCE(content,'') ELSE '' END").
		Where("tenant_id = ? AND conversation_id IN ?", tenantID, cids).
		Order("conversation_id, sent_at, id").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	var m models.Message
	for rows.Next() {
		if err := rows.Scan(&m.ConversationID, &m.ID, &m.SenderType, &m.SentAt, &m.ContentType, &m.Content); err != nil {
			return err
		}
		b := builders[m.ConversationID]
		if b == nil {
			return fmt.Errorf("unexpected conversation in service quality batch")
		}
		r.MessagesScanned++
		b.message(&m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	start := len(r.Rows)
	for _, c := range batch {
		b := builders[c.ID]
		timeline := b.result()
		r.InvalidTimestamps += timeline.InvalidTimestamps
		if !opts.insightsOnly {
			samples.add(timeline, r.From, r.To, r.Policy)
		}
		if !b.hasTurn && timeline.Pending == nil {
			continue
		}
		row := Row{ConversationID: c.ID, CustomerName: c.CustomerName, ChannelID: c.ChannelID, ChannelName: names[c.ChannelID], LastMessageAt: c.LastMessageAt, Status: timeline.Status, Waiting: timeline.Pending, Turns: timeline.Turns, HistoryFrom: b.historyFrom}
		row.TurnsDeferred = opts.page && b.hasTurn
		if v := resolved[c.ID]; len(v) > 0 {
			row.ResolutionNote = v[len(v)-1].Note
		}
		r.Rows = append(r.Rows, row)
	}
	return enrichRows(database, tenantID, r.Rows[start:], opts.skipQC)
}

func enrichRows(database *gorm.DB, tenantID string, rows []Row, skipQC bool) error {
	if len(rows) == 0 {
		return nil
	}
	cids := make([]string, 0, len(rows))
	for _, row := range rows {
		cids = append(cids, row.ConversationID)
	}
	// Fetch only the latest structured analysis per conversation, including an
	// id tie-break so reruns cannot duplicate aggregation counts.
	type insightRecord struct {
		models.JobResult
		InsightJobID string `gorm:"column:insight_job_id"`
	}
	var insights []insightRecord
	if err := database.Table("job_results AS j").Select("j.conversation_id, j.detail, j.created_at, jr.job_id AS insight_job_id").Joins("LEFT JOIN job_runs AS jr ON jr.id = j.job_run_id AND jr.tenant_id = j.tenant_id").Where("j.tenant_id = ? AND j.conversation_id IN ? AND j.result_type = ?", tenantID, cids, "conversation_insight").Where(`NOT EXISTS (SELECT 1 FROM job_results newer WHERE newer.tenant_id = j.tenant_id AND newer.conversation_id = j.conversation_id AND newer.result_type = j.result_type AND (newer.created_at > j.created_at OR (newer.created_at = j.created_at AND newer.id > j.id)))`).Scan(&insights).Error; err != nil {
		return err
	}
	latest := map[string]insightRecord{}
	for _, v := range insights {
		latest[v.ConversationID] = v
	}
	for i := range rows {
		row := &rows[i]
		if v, ok := latest[row.ConversationID]; ok && json.Valid([]byte(v.Detail)) {
			row.Insight = json.RawMessage(v.Detail)
			row.InsightJobID = v.InsightJobID
			t := v.CreatedAt
			row.InsightAt = &t
			row.InsightStale = IsInsightStale(v.Detail, row.LastMessageAt)
		}
	}
	if skipQC {
		return nil
	}
	var qualityEvaluations []qualityEvaluationRecord
	if err := database.Table("job_results AS j").Select("j.conversation_id, j.job_run_id, j.detail, j.created_at, j.evidence, j.severity, job.name AS quality_job_name").Joins("JOIN job_runs AS jr ON jr.id = j.job_run_id AND jr.tenant_id = j.tenant_id").Joins("JOIN jobs AS job ON job.id = jr.job_id AND job.tenant_id = j.tenant_id AND job.job_type = ?", "qc_analysis").Where("j.tenant_id = ? AND j.conversation_id IN ? AND j.result_type = ?", tenantID, cids, "conversation_evaluation").Where(`NOT EXISTS (
			SELECT 1 FROM job_results newer
			JOIN job_runs newer_run ON newer_run.id = newer.job_run_id
			JOIN jobs newer_job ON newer_job.id = newer_run.job_id AND newer_job.job_type = 'qc_analysis'
			WHERE newer.tenant_id = j.tenant_id AND newer.conversation_id = j.conversation_id AND newer.result_type = j.result_type
			AND (newer.created_at > j.created_at OR (newer.created_at = j.created_at AND newer.id > j.id))
		)`).Scan(&qualityEvaluations).Error; err != nil {
		return err
	}
	qualityRuns := make([]string, 0, len(qualityEvaluations))
	for _, evaluation := range qualityEvaluations {
		qualityRuns = append(qualityRuns, evaluation.JobRunID)
	}
	var qualityResults []models.JobResult
	if len(qualityRuns) > 0 {
		if err := database.Select("id, job_run_id, conversation_id, severity, rule_name, evidence, detail").Where("tenant_id = ? AND conversation_id IN ? AND job_run_id IN ? AND result_type = ?", tenantID, cids, qualityRuns, "qc_violation").Order("created_at ASC, id ASC").Find(&qualityResults).Error; err != nil {
			return err
		}
	}
	qualityAnalyses := qualityAnalysesForRuns(qualityEvaluations, qualityResults)
	for i := range rows {
		row := &rows[i]
		row.QualityAnalysis = qualityAnalyses[row.ConversationID]
		row.QualityAnalysisStale = isQualityAnalysisStale(row.QualityAnalysis, row.LastMessageAt)
		if row.QualityAnalysis != nil {
			row.QualityAnalysis.Detail = ""
		}
	}
	return nil
}
