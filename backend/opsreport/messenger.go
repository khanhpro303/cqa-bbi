package opsreport

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"github.com/vietbui/chat-quality-agent/servicequality"
	"gorm.io/gorm"
)

const maxSamplesPerPage = 8

// collectMessenger counts each Facebook page's messages in [from, to) and
// splits them by the lead potential and need of the latest Messenger insight
// of each conversation. Service quality comes from servicequality.WalkReport, the
// same numbers as the Chất lượng CSKH page.
func collectMessenger(ctx context.Context, database *gorm.DB, tenantID string, channelIDs []string, now, from, to time.Time) (MessengerSection, []string, error) {
	database = database.WithContext(ctx)
	section := MessengerSection{Included: true, Pages: []PageReport{}}
	var warnings []string
	var pages []models.Channel
	q := database.Where("tenant_id = ? AND channel_type = ?", tenantID, "facebook")
	if len(channelIDs) > 0 {
		q = q.Where("id IN ?", channelIDs)
	}
	if err := q.Order("name ASC").Find(&pages).Error; err != nil {
		return section, nil, err
	}
	if len(pages) == 0 {
		section.Included = len(channelIDs) == 0
		return section, nil, nil
	}
	policy, err := servicequality.LoadPolicy(database, tenantID)
	if err != nil {
		log.Printf("[ops-report] tenant %s: service quality policy: %v", tenantID, err)
		warnings = append(warnings, "Cấu hình CSKH lỗi, dùng mặc định: "+plainerr.Reason(err.Error()))
		policy = servicequality.DefaultPolicy()
	}

	for _, page := range pages {
		pr := PageReport{ChannelID: page.ID, Name: page.Name,
			LeadConversations: map[string]int{}, LeadMessages: map[string]int{}, Needs: map[string]int{}}
		type activity struct {
			ConversationID string
			LastMessageAt  *time.Time
			Customer       int
			Agent          int
		}
		var acts []activity
		if err := database.Table("messages AS m").
			Select(`m.conversation_id AS conversation_id, c.last_message_at AS last_message_at,
				SUM(CASE WHEN m.sender_type = 'customer' THEN 1 ELSE 0 END) AS customer,
				SUM(CASE WHEN m.sender_type = 'agent' THEN 1 ELSE 0 END) AS agent`).
			Joins("JOIN conversations AS c ON c.id = m.conversation_id").
			Where("c.tenant_id = ? AND c.channel_id = ? AND m.tenant_id = ? AND m.sent_at >= ? AND m.sent_at < ?", tenantID, page.ID, tenantID, from, to).
			Group("m.conversation_id, c.last_message_at").Scan(&acts).Error; err != nil {
			return section, warnings, fmt.Errorf("page %s activity: %w", page.Name, err)
		}
		if len(acts) == 0 {
			section.Pages = append(section.Pages, pr)
			continue
		}
		convIDs := make([]string, 0, len(acts))
		for _, a := range acts {
			convIDs = append(convIDs, a.ConversationID)
			pr.CustomerMessages += a.Customer
			pr.AgentMessages += a.Agent
		}
		pr.Conversations = len(acts)
		insights, err := latestInsights(database, tenantID, convIDs)
		if err != nil {
			return section, warnings, fmt.Errorf("page %s insights: %w", page.Name, err)
		}
		for _, a := range acts {
			in, ok := insights[a.ConversationID]
			level, need := "unknown", "unknown"
			if ok {
				level, need = in.Level, in.Need
				if servicequality.IsInsightStale(in.Detail, a.LastMessageAt) {
					pr.Unanalyzed++
				}
				if in.Summary != "" && len(pr.Samples) < maxSamplesPerPage && (level == "high" || level == "converted" || need == "complaint" || len(pr.Samples) < 3) {
					pr.Samples = append(pr.Samples, fmt.Sprintf("[%s/%s] %s", LeadLevelNames[level], NeedNames[need], clip(in.Summary, 300)))
				}
			} else {
				pr.Unanalyzed++
			}
			pr.LeadConversations[level]++
			pr.LeadMessages[level] += a.Customer
			pr.Needs[need]++
		}
		quality, err := pageQuality(ctx, database, tenantID, page.ID, now, from, to, policy)
		if err != nil {
			log.Printf("[ops-report] page %s: service quality: %v", page.ID, err)
			warnings = append(warnings, fmt.Sprintf("Không tính được chất lượng CSKH của %s: %s", page.Name, plainerr.Reason(err.Error())))
		} else {
			pr.Quality = quality
		}
		section.Pages = append(section.Pages, pr)
	}
	sort.SliceStable(section.Pages, func(i, j int) bool {
		return section.Pages[i].CustomerMessages > section.Pages[j].CustomerMessages
	})
	return section, warnings, nil
}

type insight struct {
	Level, Need, Summary, Detail string
}

// latestInsights reads the newest conversation_insight per conversation.
func latestInsights(database *gorm.DB, tenantID string, convIDs []string) (map[string]insight, error) {
	out := map[string]insight{}
	for start := 0; start < len(convIDs); start += 500 {
		end := min(start+500, len(convIDs))
		var rows []models.JobResult
		if err := database.Table("job_results AS j").Select("j.conversation_id, j.detail, j.evidence").
			Where("j.tenant_id = ? AND j.conversation_id IN ? AND j.result_type = ?", tenantID, convIDs[start:end], "conversation_insight").
			Where(`NOT EXISTS (SELECT 1 FROM job_results newer WHERE newer.tenant_id = j.tenant_id AND newer.conversation_id = j.conversation_id AND newer.result_type = j.result_type AND (newer.created_at > j.created_at OR (newer.created_at = j.created_at AND newer.id > j.id)))`).
			Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			var d struct {
				Summary     string `json:"summary"`
				Need        string `json:"need"`
				LeadQuality struct {
					Level string `json:"level"`
				} `json:"lead_quality"`
			}
			_ = json.Unmarshal([]byte(r.Detail), &d)
			level := strings.ToLower(strings.TrimSpace(d.LeadQuality.Level))
			if _, ok := LeadLevelNames[level]; !ok {
				level = "unknown"
			}
			need := strings.ToLower(strings.TrimSpace(d.Need))
			if _, ok := NeedNames[need]; !ok {
				need = "unknown"
			}
			out[r.ConversationID] = insight{Level: level, Need: need, Summary: firstNonEmpty(d.Summary, r.Evidence), Detail: r.Detail}
		}
	}
	return out, nil
}

func pageQuality(ctx context.Context, database *gorm.DB, tenantID, channelID string, now, from, to time.Time, policy servicequality.Policy) (*PageQuality, error) {
	q := &PageQuality{TargetMinutes: policy.TargetMinutes, QCVerdicts: map[string]int{}, TopViolations: []RuleCount{}}
	scoreSum, scored := 0, 0
	rules := map[string]int{}
	summary, err := servicequality.WalkReport(ctx, database, tenantID, channelID, now, from, to, policy, func(rep *servicequality.Report) error {
		for _, row := range rep.Rows {
			qa := row.QualityAnalysis
			if qa == nil || len(row.Turns) == 0 {
				continue
			}
			q.QCEvaluated++
			q.QCVerdicts[firstNonEmpty(qa.Verdict, "unknown")]++
			if qa.Score != nil {
				scoreSum += *qa.Score
				scored++
			}
			for _, v := range qa.Violations {
				if v.RuleName != "" {
					rules[v.RuleName]++
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	q.Answered, q.OnTimePercent, q.MedianSeconds = summary.Answered, summary.OnTimePercent, summary.MedianSeconds
	q.FirstMedianSeconds, q.Waiting, q.Overdue = summary.FirstMedianSeconds, summary.Waiting, summary.Overdue
	if scored > 0 {
		avg := float64(scoreSum) / float64(scored)
		q.QCAverageScore = &avg
	}
	for rule, n := range rules {
		q.TopViolations = append(q.TopViolations, RuleCount{Rule: rule, Count: n})
	}
	sort.Slice(q.TopViolations, func(i, j int) bool {
		if q.TopViolations[i].Count != q.TopViolations[j].Count {
			return q.TopViolations[i].Count > q.TopViolations[j].Count
		}
		return q.TopViolations[i].Rule < q.TopViolations[j].Rule
	})
	if len(q.TopViolations) > 5 {
		q.TopViolations = q.TopViolations[:5]
	}
	return q, nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
