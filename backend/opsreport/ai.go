package opsreport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"gorm.io/gorm"
)

const (
	// maxDigests bounds the AI summaries one report asks for; the busiest
	// chats come first (collectZalo sorts them).
	maxDigests        = 300
	digestWorkers     = 4
	digestInputRunes  = 12000
	digestCallTimeout = 90 * time.Second
	maxNoteRunes      = 1800
)

// ErrNoAI means the task has no usable model/key.
var ErrNoAI = errors.New("chưa cấu hình model AI cho tác vụ báo cáo")

var errReportAI = errors.New("không gọi được model AI cho báo cáo")

// AskFunc calls the model of one AI task. Tests replace it.
type AskFunc func(ctx context.Context, tenantID, task, system, input string) (string, error)

// TaskAsker resolves the task's model (Agents AI > Model tác vụ), calls it
// and logs the cost under the task key with engine.RecordAITask.
func TaskAsker(cfg *config.Config) AskFunc {
	return func(ctx context.Context, tenantID, task, system, input string) (string, error) {
		resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, task)
		if err != nil {
			engine.ReportAIFailure(ctx, engine.AIFailure{TenantID: tenantID, Task: task, Err: err})
			return "", errReportAI
		}
		if resolved.Client == nil {
			return "", ErrNoAI
		}
		resp, err := resolved.Client.AnalyzeChat(ctx, system, input)
		engine.RecordAITask(engine.WithAIUsageScope(ctx, engine.AIUsageScope{Source: "job"}), tenantID, task, resolved, resp, err)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", errReportAI
		}
		return strings.TrimSpace(resp.Content), nil
	}
}

type digestResult struct {
	Summary        string   `json:"summary"`
	OpenIssues     []string `json:"open_issues"`
	ResolvedIssues []string `json:"resolved_issues"`
	Complaints     []string `json:"complaints"`
	Orders         []string `json:"orders"`
}

func parseDigest(content string) (digestResult, error) {
	var r digestResult
	body := strings.TrimSpace(content)
	if i := strings.Index(body, "{"); i >= 0 {
		if j := strings.LastIndex(body, "}"); j > i {
			body = body[i : j+1]
		}
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return r, fmt.Errorf("tóm tắt không phải JSON: %w", err)
	}
	r.Summary = clip(r.Summary, 600)
	if r.Summary == "" {
		return r, errors.New("tóm tắt rỗng")
	}
	r.OpenIssues, r.ResolvedIssues = cleanList(r.OpenIssues), cleanList(r.ResolvedIssues)
	r.Complaints, r.Orders = cleanList(r.Complaints), cleanList(r.Orders)
	return r, nil
}

func cleanList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = clip(s, 200); s != "" && len(out) < 8 {
			out = append(out, s)
		}
	}
	return out
}

// digestChats asks the digest model for every chat whose day the session
// summaries do not cover. A failed digest leaves the chat's session data as
// it is and returns a warning. It returns how many chats were summarized.
func digestChats(ctx context.Context, database *gorm.DB, tenantID string, chats []ZaloChat, from, to time.Time, loc *time.Location, ask AskFunc) (int, []string) {
	ours, err := db.LoadCompanyZalos(database.WithContext(ctx), tenantID)
	if err != nil {
		return 0, []string{fmt.Sprintf("Chưa tóm tắt được hội thoại Zalo vì không đọc được danh sách nhân viên: %v", err)}
	}
	system := engine.BuildTaskPrompt(tenantID, engine.PromptOpsReportDigest, nil)
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		done     int
		failures int
		lastErr  error
		skipped  int
	)
	sem := make(chan struct{}, digestWorkers)
	queued := 0
	for i := range chats {
		if !chats[i].needsDigest() {
			continue
		}
		if queued >= maxDigests {
			skipped++
			continue
		}
		queued++
		wg.Add(1)
		sem <- struct{}{}
		go func(c *ZaloChat) {
			defer wg.Done()
			defer func() { <-sem }()
			input, err := digestInput(ctx, database, tenantID, ours, *c, from, to, loc)
			if err == nil && input == "" {
				return
			}
			var r digestResult
			if err == nil {
				callCtx, cancel := context.WithTimeout(ctx, digestCallTimeout)
				var content string
				content, err = ask(callCtx, tenantID, engine.PromptOpsReportDigest, system, input)
				cancel()
				if err == nil {
					r, err = parseDigest(content)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failures++
				lastErr = err
				return
			}
			done++
			applyDigest(c, r)
		}(&chats[i])
	}
	wg.Wait()
	var warnings []string
	if failures > 0 {
		warnings = append(warnings, fmt.Sprintf("AI không tóm tắt được %d hội thoại Zalo (lỗi cuối: %s)", failures, plainerr.Reason(lastErr.Error())))
	}
	if skipped > 0 {
		warnings = append(warnings, fmt.Sprintf("Bỏ qua tóm tắt AI cho %d hội thoại ít tin hơn (giới hạn %d hội thoại mỗi báo cáo)", skipped, maxDigests))
	}
	return done, warnings
}

// applyDigest replaces the session-derived text with the digest, which read
// the whole day; complaint cases and Cloudify orders stay as recorded.
func applyDigest(c *ZaloChat, r digestResult) {
	c.Summary = r.Summary
	c.SummarySource = "ai"
	c.OpenIssues = r.OpenIssues
	c.ResolvedIssues = r.ResolvedIssues
	if len(c.Cases) == 0 {
		c.ChatComplaints = r.Complaints
	}
	if len(c.Orders) == 0 {
		c.ChatOrders = r.Orders
	}
}

// digestInput renders the chat's messages of the day, newest kept when long.
func digestInput(ctx context.Context, database *gorm.DB, tenantID string, ours db.CompanyZalos, c ZaloChat, from, to time.Time, loc *time.Location) (string, error) {
	var msgs []models.Message
	if err := database.WithContext(ctx).Select("sender_type, sender_external_id, sender_name, content, content_type, sent_at, raw_data").
		Where("tenant_id = ? AND conversation_id = ? AND sent_at >= ? AND sent_at < ?", tenantID, c.ConversationID, from, to).
		Order("sent_at ASC, id ASC").Limit(2000).Find(&msgs).Error; err != nil {
		return "", err
	}
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		text := strings.TrimSpace(m.Content)
		if text == "" {
			if m.ContentType == "" || m.ContentType == "text" {
				continue
			}
			text = "[" + m.ContentType + "]"
		}
		lines = append(lines, fmt.Sprintf("%s %s: %s", m.SentAt.In(loc).Format("15:04"), speaker(m, ours.Wrote(c.ChannelID, m)), clip(text, 1000)))
	}
	if len(lines) == 0 {
		return "", nil
	}
	head := fmt.Sprintf("Hội thoại: %s (%s)", c.Name, map[string]string{"group": "nhóm Zalo", "user": "chat 1:1"}[c.Kind])
	if c.CustomerCode != "" {
		head += ", mã KH " + c.CustomerCode
	}
	// Keep the newest lines within the budget.
	budget := digestInputRunes - len([]rune(head))
	start := len(lines)
	for start > 0 {
		n := len([]rune(lines[start-1])) + 1
		if budget-n < 0 {
			break
		}
		budget -= n
		start--
	}
	body := strings.Join(lines[start:], "\n")
	if start > 0 {
		body = fmt.Sprintf("(%d tin đầu ngày đã lược bỏ)\n", start) + body
	}
	return head + "\n<tin_nhan>\n" + body + "\n</tin_nhan>", nil
}

// speaker names who wrote a message; colleague says it is one of ours although
// it is stored as the customer's.
func speaker(m models.Message, colleague bool) string {
	if m.SenderType == "customer" && !colleague {
		return firstNonEmpty(m.SenderName, "Khách") + " (Khách)"
	}
	if !colleague && chatmemory.IsBotMessage(m) {
		return "Bot"
	}
	return firstNonEmpty(m.SenderName, "Nhân viên") + " (Nhân viên)"
}

// zaloOverviewInput is the data handed to the overview model: totals and the
// chats that have something to say, capped so the prompt stays small.
func zaloOverviewInput(r *Report) (string, error) {
	type chat struct {
		Name       string   `json:"ten"`
		Code       string   `json:"ma_kh,omitempty"`
		Summary    string   `json:"tom_tat,omitempty"`
		Open       []string `json:"van_de_mo,omitempty"`
		Resolved   []string `json:"da_xu_ly,omitempty"`
		Complaints []string `json:"khieu_nai,omitempty"`
		Orders     []string `json:"don_xac_nhan,omitempty"`
	}
	chats := []chat{}
	budget := 20000
	for _, c := range r.Zalo.Chats {
		item := chat{Name: c.Name, Code: c.CustomerCode, Summary: clip(c.Summary, 400), Open: c.OpenIssues, Resolved: c.ResolvedIssues, Complaints: c.ChatComplaints, Orders: c.ChatOrders}
		for _, cs := range c.Cases {
			item.Complaints = append(item.Complaints, fmt.Sprintf("%s (mức %s, %s)", cs.Title, cs.Severity, caseStatusName(cs)))
		}
		for _, o := range c.Orders {
			item.Orders = append(item.Orders, o.Code)
		}
		b, _ := json.Marshal(item)
		if budget -= len(b); budget < 0 {
			break
		}
		chats = append(chats, item)
	}
	b, err := json.Marshal(map[string]interface{}{"ngay": r.Date, "so_lieu": r.Zalo.Totals, "nhom_khach": chats, "so_nhom_luoc_bo": len(r.Zalo.Chats) - len(chats)})
	return string(b), err
}

func messengerNoteInput(r *Report) (string, error) {
	type page struct {
		Name          string         `json:"page"`
		Conversations int            `json:"hoi_thoai"`
		Customer      int            `json:"tin_khach"`
		Agent         int            `json:"tin_nhan_vien"`
		Leads         map[string]int `json:"hoi_thoai_theo_tiem_nang"`
		Needs         map[string]int `json:"nhu_cau"`
		Unanalyzed    int            `json:"chua_phan_tich"`
		Quality       *PageQuality   `json:"chat_luong,omitempty"`
		Samples       []string       `json:"mau_hoi_thoai,omitempty"`
	}
	pages := []page{}
	for _, p := range r.Messenger.Pages {
		if p.Conversations == 0 {
			continue
		}
		pages = append(pages, page{p.Name, p.Conversations, p.CustomerMessages, p.AgentMessages, p.LeadConversations, p.Needs, p.Unanalyzed, p.Quality, p.Samples})
	}
	if len(pages) == 0 {
		return "", nil
	}
	b, err := json.Marshal(map[string]interface{}{"ngay": r.Date, "fanpage": pages})
	return string(b), err
}

func caseStatusName(cs CaseItem) string {
	switch {
	case cs.Resolved || cs.Status == "resolved":
		return "đã xử lý"
	case cs.Status == "in_progress":
		return "đang xử lý"
	case cs.Status == "cancelled":
		return "đã huỷ"
	case cs.Opened:
		return "mới mở"
	default:
		return "đang mở"
	}
}
