package handlers

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const jobResultsPageSize = 10

// jobResultRow is a result without its texts: enough to count and sort every
// conversation of a job without reading what the AI wrote about each one.
type jobResultRow struct {
	ConversationID string
	JobRunID       string
	ResultType     string
	Severity       string
	RuleName       string
	Score          *string
	CreatedAt      time.Time
}

// jobResultItem is one finding shown under a conversation.
type jobResultItem struct {
	ID             string    `json:"id"`
	JobRunID       string    `json:"-"`
	ConversationID string    `json:"-"`
	ResultType     string    `json:"result_type"`
	Severity       string    `json:"severity"`
	RuleName       string    `json:"rule_name"`
	Evidence       string    `json:"evidence"`
	Detail         string    `json:"detail"`
	CreatedAt      time.Time `json:"created_at"`
}

// jobResultConversation is the newest evaluation of one conversation.
type jobResultConversation struct {
	ConversationID   string          `json:"conversation_id"`
	CustomerName     string          `json:"customer_name"`
	ChannelID        string          `json:"channel_id"`
	ConversationDate time.Time       `json:"conversation_date"`
	Verdict          string          `json:"verdict"`
	Score            *float64        `json:"score"`
	Review           string          `json:"review"`
	Tags             []string        `json:"tags"`
	Violations       []jobResultItem `json:"violations"`

	runID  string
	issues int
}

type jobResultSummary struct {
	Conversations int `json:"conversations"`
	Evaluated     int `json:"evaluated"` // every verdict but SKIP
	Passed        int `json:"passed"`
	Failed        int `json:"failed"`
	Skipped       int `json:"skipped"`
	Issues        int `json:"issues"`
	AverageScore  int `json:"average_score"`
}

type jobResultDay struct {
	Date   string `json:"date"` // YYYY-MM-DD, Vietnam time
	Passed int    `json:"passed"`
	Failed int    `json:"failed"`
}

type jobResultsPage struct {
	Summary       jobResultSummary        `json:"summary"`
	Tags          []string                `json:"tags"`
	Trend         []jobResultDay          `json:"trend"`
	Total         int                     `json:"total"` // conversations that match the filter
	Page          int                     `json:"page"`
	PageSize      int                     `json:"page_size"`
	Conversations []jobResultConversation `json:"conversations"`
}

// ListJobResults returns one page of the conversations a job evaluated, with the
// figures of all of them. Each conversation counts once, by its newest run, or by
// the run in ?run_id=. Optional filters: ?status=pass|fail|skip|classified, ?tag=.
func ListJobResults(c *gin.Context) {
	page, err := loadJobResultsPage(c.Request.Context(), middleware.GetTenantID(c), c.Param("jobId"),
		c.Query("run_id"), c.Query("status"), c.Query("tag"), c.Query("page"))
	if err != nil {
		log.Printf("[jobs] load results of job %s: %v", c.Param("jobId"), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "job_results_failed"})
		return
	}
	c.JSON(http.StatusOK, page)
}

func loadJobResultsPage(ctx context.Context, tenantID, jobID, runID, status, tag, pageParam string) (jobResultsPage, error) {
	database := db.DB.WithContext(ctx)
	ofJob := func() *gorm.DB {
		query := database.Table("job_results AS r").
			Joins("JOIN job_runs AS run ON run.id = r.job_run_id").
			Where("run.job_id = ? AND run.tenant_id = ? AND r.tenant_id = ?", jobID, tenantID, tenantID).
			// Messenger insights are read by the service quality page, not here.
			Where("r.result_type <> ?", "conversation_insight")
		if runID != "" {
			query = query.Where("run.id = ?", runID)
		}
		return query
	}

	var rows []jobResultRow
	if err := ofJob().Select(`r.conversation_id, r.job_run_id, r.result_type, r.severity, r.rule_name, r.created_at,
		CASE WHEN r.result_type = 'conversation_evaluation' THEN JSON_UNQUOTE(JSON_EXTRACT(r.detail, '$.score')) END AS score`).
		Order("r.created_at DESC, r.id").Scan(&rows).Error; err != nil {
		return jobResultsPage{}, err
	}

	var details []jobResultConversationInfo
	if err := database.Table("conversations AS c").
		Select("c.id, c.customer_name, c.channel_id, (SELECT MIN(m.sent_at) FROM messages m WHERE m.conversation_id = c.id) AS started_at").
		Where("c.tenant_id = ? AND c.id IN (?)", tenantID, ofJob().Select("r.conversation_id")).
		Scan(&details).Error; err != nil {
		return jobResultsPage{}, err
	}
	info := make(map[string]jobResultConversationInfo, len(details))
	for _, detail := range details {
		info[detail.ID] = detail
	}

	conversations, trend := groupJobResults(rows, info)
	result := jobResultsPage{Summary: summarizeJobResults(conversations), Tags: jobResultTags(conversations), Trend: trend, PageSize: jobResultsPageSize}
	matching := slices.DeleteFunc(conversations, func(conv jobResultConversation) bool {
		return !matchesJobResultStatus(conv.Verdict, status) || (tag != "" && !slices.Contains(conv.Tags, tag))
	})

	result.Total = len(matching)
	pages := max(1, (result.Total+jobResultsPageSize-1)/jobResultsPageSize)
	requested, _ := strconv.Atoi(pageParam)
	result.Page = min(max(1, requested), pages)
	start := (result.Page - 1) * jobResultsPageSize
	result.Conversations = matching[start:min(start+jobResultsPageSize, result.Total)]
	return result, fillJobResultTexts(database, tenantID, result.Conversations)
}

type jobResultConversationInfo struct {
	ID           string
	CustomerName string
	ChannelID    string
	StartedAt    *time.Time
}

// groupJobResults reads rows sorted newest first and returns the conversations,
// latest chat first, with the passes and failures of each day.
func groupJobResults(rows []jobResultRow, info map[string]jobResultConversationInfo) ([]jobResultConversation, []jobResultDay) {
	type history struct{ failed, skipped bool }
	index := map[string]int{}
	histories := []history{}
	conversations := []jobResultConversation{}
	for _, row := range rows {
		at, seen := index[row.ConversationID]
		if !seen {
			at = len(conversations)
			index[row.ConversationID] = at
			detail := info[row.ConversationID]
			date := row.CreatedAt
			if detail.StartedAt != nil {
				date = *detail.StartedAt
			}
			conversations = append(conversations, jobResultConversation{
				ConversationID: row.ConversationID, CustomerName: detail.CustomerName, ChannelID: detail.ChannelID,
				ConversationDate: date, Verdict: "PASS", Tags: []string{}, Violations: []jobResultItem{}, runID: row.JobRunID,
			})
			histories = append(histories, history{})
		}
		// The chart looks at every run of a conversation, the rest at its newest.
		if row.ResultType == "qc_violation" {
			histories[at].failed = true
		}
		if row.ResultType == "conversation_evaluation" && row.Severity == "SKIP" {
			histories[at].skipped = true
		}
		conv := &conversations[at]
		if row.JobRunID != conv.runID {
			continue
		}
		switch row.ResultType {
		case "conversation_evaluation":
			conv.Verdict = row.Severity
			conv.Score = nil
			if row.Score != nil {
				if score, err := strconv.ParseFloat(*row.Score, 64); err == nil {
					conv.Score = &score
				}
			}
		case "classification_tag":
			conv.Tags = append(conv.Tags, row.RuleName)
			conv.issues++
		case "qc_violation":
			conv.issues++
		}
	}

	days := map[string]*jobResultDay{}
	vietnam := time.FixedZone("ICT", 7*60*60)
	for at, conv := range conversations {
		date := conv.ConversationDate.In(vietnam).Format("2006-01-02")
		if days[date] == nil {
			days[date] = &jobResultDay{Date: date}
		}
		switch {
		case histories[at].skipped:
		case histories[at].failed:
			days[date].Failed++
		default:
			days[date].Passed++
		}
	}
	trend := make([]jobResultDay, 0, len(days))
	for _, day := range days {
		trend = append(trend, *day)
	}
	sort.Slice(trend, func(i, j int) bool { return trend[i].Date < trend[j].Date })
	slices.SortFunc(conversations, func(a, b jobResultConversation) int {
		if order := b.ConversationDate.Compare(a.ConversationDate); order != 0 {
			return order
		}
		return strings.Compare(a.ConversationID, b.ConversationID)
	})
	return conversations, trend
}

func summarizeJobResults(conversations []jobResultConversation) jobResultSummary {
	summary := jobResultSummary{Conversations: len(conversations)}
	total, scored := 0.0, 0
	for _, conv := range conversations {
		switch conv.Verdict {
		case "SKIP":
			summary.Skipped++
			continue
		case "PASS":
			summary.Passed++
		case "FAIL":
			summary.Failed++
		}
		summary.Evaluated++
		summary.Issues += conv.issues
		if conv.Score != nil {
			total += *conv.Score
			scored++
		}
	}
	if scored > 0 {
		summary.AverageScore = int(math.Round(total / float64(scored)))
	}
	return summary
}

func jobResultTags(conversations []jobResultConversation) []string {
	tags := []string{}
	for _, conv := range conversations {
		tags = append(tags, conv.Tags...)
	}
	slices.Sort(tags)
	return slices.Compact(tags)
}

func matchesJobResultStatus(verdict, status string) bool {
	switch status {
	case "pass":
		return verdict == "PASS"
	case "fail":
		return verdict == "FAIL"
	case "skip":
		return verdict == "SKIP"
	case "classified":
		return verdict != "SKIP"
	default:
		return true
	}
}

// fillJobResultTexts reads what the AI wrote about the conversations of one page.
func fillJobResultTexts(database *gorm.DB, tenantID string, conversations []jobResultConversation) error {
	if len(conversations) == 0 {
		return nil
	}
	byID := make(map[string]*jobResultConversation, len(conversations))
	ids, runs := make([]string, 0, len(conversations)), make([]string, 0, len(conversations))
	for i := range conversations {
		conv := &conversations[i]
		byID[conv.ConversationID] = conv
		ids, runs = append(ids, conv.ConversationID), append(runs, conv.runID)
	}
	var items []jobResultItem
	if err := database.Model(&models.JobResult{}).
		Select("id", "job_run_id", "conversation_id", "result_type", "severity", "rule_name", "evidence", "detail", "created_at").
		Where("tenant_id = ? AND conversation_id IN ? AND job_run_id IN ? AND result_type <> ?", tenantID, ids, runs, "conversation_insight").
		Order("created_at DESC, id").Scan(&items).Error; err != nil {
		return err
	}
	fallback := map[string]string{}
	for _, item := range items {
		conv := byID[item.ConversationID]
		if item.JobRunID != conv.runID {
			continue
		}
		switch item.ResultType {
		case "conversation_evaluation":
			conv.Review = item.Evidence
		case "classification_tag":
			conv.Violations = append(conv.Violations, item)
			if fallback[item.ConversationID] == "" {
				var detail struct {
					Summary string `json:"summary"`
				}
				_ = json.Unmarshal([]byte(item.Detail), &detail)
				fallback[item.ConversationID] = detail.Summary
			}
		case "qc_violation":
			conv.Violations = append(conv.Violations, item)
		}
	}
	for id, summary := range fallback {
		if byID[id].Review == "" {
			byID[id].Review = summary
		}
	}
	return nil
}
