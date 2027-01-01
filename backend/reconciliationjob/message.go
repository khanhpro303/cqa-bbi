package reconciliationjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"gorm.io/gorm"
)

// AskFunc calls the model of one AI task. Tests replace it.
type AskFunc func(ctx context.Context, tenantID, task, system, input string) (string, error)

var errAIUnavailable = errors.New("chưa cấu hình model AI cho tác vụ đối soát")

// TaskAsker resolves the task's model (Agents AI > Model tác vụ), calls it
// and logs the cost under the task key.
func TaskAsker(cfg *config.Config) AskFunc {
	return func(ctx context.Context, tenantID, task, system, input string) (string, error) {
		resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, task)
		if err != nil {
			engine.ReportAIFailure(ctx, engine.AIFailure{TenantID: tenantID, Task: task, Err: err})
			return "", errAIUnavailable
		}
		if resolved.Client == nil {
			return "", errAIUnavailable
		}
		callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		resp, err := resolved.Client.AnalyzeChat(callCtx, system, input)
		engine.RecordAITask(engine.WithAIUsageScope(callCtx, engine.AIUsageScope{Source: "job"}), tenantID, task, resolved, resp, err)
		if err != nil {
			return "", fmt.Errorf("gọi AI lỗi: %w", err)
		}
		return strings.TrimSpace(resp.Content), nil
	}
}

// Composed is the text sent with one file.
type Composed struct {
	Text    string // Zalo message, or the email body as plain text
	Subject string // email only
	Source  string // ai | template | none
	Warning string // why the template replaced the AI text
}

// letter holds what the message is about.
type letter struct {
	TenantID string
	Code     string
	Name     string
	Via      string
	Year     int
	Month    int
	SendDate time.Time
	Summary  string // "- Nhãn: giá trị" lines, may be empty
	Email    bool
}

func (l letter) period() string { return fmt.Sprintf("%02d/%d", l.Month, l.Year) }

// personalZaloMessageLimit is the gateway's limit for the message sent with a file.
const personalZaloMessageLimit = 2000

// internbotDraftMessage frames the customer's message for the Internbot
// supervisor group with the editable template, within the gateway's limit.
// The customer's message itself is never dropped by the template.
func internbotDraftMessage(l letter, customerIsGroup bool, content string) string {
	where := "chat riêng của khách"
	if customerIsGroup {
		where = "nhóm Zalo của khách"
	}
	text := strings.TrimSpace(engine.FillMessageTemplate(engine.TaskPromptText(l.TenantID, engine.PromptReconSendInternbotDraft),
		map[string]string{"ma_kh": l.Code, "khach": l.Name, "ky": l.period(), "noi_nhan": where, "noi_dung": content}, nil))
	if !strings.Contains(text, content) {
		text = strings.TrimSpace(text + "\n\n" + content)
	}
	if r := []rune(text); len(r) > personalZaloMessageLimit {
		text = strings.TrimSpace(string(r[:personalZaloMessageLimit-1])) + "…"
	}
	return text
}

func (l letter) vars() map[string]string {
	name := l.Name
	if name == "" {
		name = "Quý khách"
	}
	return map[string]string{
		"khach": name, "ma_kh": l.Code, "ky": l.period(),
		"ngay_gui": l.SendDate.Format("02/01/2006"), "so_lieu": l.Summary,
	}
}

func fillTemplate(tenantID, key string, l letter) string {
	text := engine.FillMessageTemplate(engine.TaskPromptInstructions(tenantID, key), l.vars(),
		map[string]bool{"co_so_lieu": l.Summary != ""})
	return tidy(text)
}

// tidy trims trailing spaces and collapses runs of blank lines.
func tidy(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			if blank || len(out) == 0 {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// compose writes the message for one file. AI mode falls back to the
// template when the model is missing, fails or answers something unusable.
func (rn *Runner) compose(ctx context.Context, mode, extra string, l letter) Composed {
	if l.Email {
		subject := tidy(strings.ReplaceAll(fillTemplate(l.TenantID, engine.PromptReconSendEmailSubject, letter{
			TenantID: l.TenantID, Code: l.Code, Name: l.Name, Year: l.Year, Month: l.Month, SendDate: l.SendDate,
		}), "\n", " "))
		c := Composed{Subject: clipRunes(subject, 200)}
		if mode == MessageAI {
			text, err := rn.aiText(ctx, engine.PromptReconSendEmailAI, extra, l, 1500)
			if err == nil {
				if l.Summary != "" {
					text += "\n\nSố liệu chính:\n" + l.Summary
				}
				c.Text, c.Source = text, MessageAI
				return c
			}
			c.Warning = "AI chưa soạn được (" + plainerr.Reason(err.Error()) + "), đã dùng nội dung email mặc định."
		}
		c.Text, c.Source = fillTemplate(l.TenantID, engine.PromptReconSendEmailText, l), MessageTemplate
		return c
	}
	switch mode {
	case MessageNone:
		return Composed{Source: MessageNone}
	case MessageAI:
		text, err := rn.aiText(ctx, engine.PromptReconSendZaloAI, extra, l, 900)
		if err == nil {
			text = channels.ZaloPlainText(text)
			if l.Summary != "" {
				text += "\nSố liệu chính:\n" + l.Summary
			}
			return Composed{Text: clipRunes(text, 1900), Source: MessageAI}
		}
		return Composed{
			Text: clipRunes(fillTemplate(l.TenantID, engine.PromptReconSendZaloText, l), 1900), Source: MessageTemplate,
			Warning: "AI chưa soạn được (" + plainerr.Reason(err.Error()) + "), đã dùng lời nhắn mặc định.",
		}
	default:
		return Composed{Text: clipRunes(fillTemplate(l.TenantID, engine.PromptReconSendZaloText, l), 1900), Source: MessageTemplate}
	}
}

func (rn *Runner) aiText(ctx context.Context, task, extra string, l letter, limit int) (string, error) {
	if rn.Ask == nil {
		return "", errAIUnavailable
	}
	facts, err := loadInsight(ctx, rn.db(), l.TenantID, l.Code)
	if err != nil {
		return "", errors.New("không đọc được insight của khách")
	}
	via := map[string]string{"direct": "chat riêng Zalo", "group": "nhóm Zalo của cửa hàng", ViaEmail: "email"}[l.Via]
	input, err := json.Marshal(struct {
		Customer struct {
			Name string `json:"ten"`
			Code string `json:"ma_kh"`
		} `json:"khach"`
		Period   string  `json:"ky_doi_soat"`
		SendDate string  `json:"ngay_gui"`
		Via      string  `json:"noi_nhan"`
		Insight  insight `json:"insight"`
	}{
		Customer: struct {
			Name string `json:"ten"`
			Code string `json:"ma_kh"`
		}{Name: l.Name, Code: l.Code},
		Period: "tháng " + l.period(), SendDate: l.SendDate.Format("02/01/2006"), Via: via, Insight: facts,
	})
	if err != nil {
		return "", err
	}
	system := engine.BuildTaskPrompt(l.TenantID, task, nil)
	if extra != "" {
		system += "\n\nYêu cầu riêng của tác vụ gửi đối soát này (do nhân viên đặt):\n" + extra
	}
	answer, err := rn.Ask(ctx, l.TenantID, task, system, string(input))
	if err != nil {
		return "", err
	}
	return cleanAIText(answer, limit, !l.Email)
}

// cleanAIText accepts plain text only: no code fences, JSON or template
// leftovers, and nothing a Zalo API could read as a rich message.
func cleanAIText(answer string, limit int, zalo bool) (string, error) {
	text := strings.TrimSpace(answer)
	text = strings.TrimPrefix(text, "```text")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.Trim(strings.TrimSpace(text), "\"“”")
	text = tidy(text)
	switch {
	case text == "":
		return "", errors.New("AI trả lời rỗng")
	case strings.HasPrefix(text, "{") || strings.HasPrefix(text, "["):
		return "", errors.New("AI trả lời sai định dạng")
	case strings.Contains(text, "{{") || strings.Contains(text, "{khach}") || strings.Contains(text, "{ma_kh}"):
		return "", errors.New("AI để sót chỗ trống mẫu")
	case zalo && strings.Contains(text, "@"):
		return "", errors.New("AI chèn ký tự @")
	case utf8.RuneCountInString(text) > limit+100:
		return "", errors.New("AI viết quá dài")
	}
	return clipRunes(text, limit), nil
}

// insight is what the AI reads about a customer: the "Quản trị" data
// (profile, recent chat summaries, open complaints) for the code.
type insight struct {
	Card     string         `json:"the_khach,omitempty"`
	Profile  map[string]any `json:"ho_so,omitempty"`
	Sessions []sessionNote  `json:"lan_chat_gan_day,omitempty"`
	Cases    []caseNote     `json:"khieu_nai_dang_mo,omitempty"`
}

type sessionNote struct {
	Date    string `json:"ngay"`
	Summary string `json:"tom_tat"`
	Outcome string `json:"ket_qua,omitempty"`
}

type caseNote struct {
	Title    string `json:"noi_dung"`
	Status   string `json:"trang_thai"`
	Severity string `json:"muc_do,omitempty"`
	Since    string `json:"tu_ngay"`
}

// Profile fields the writer may use. Contact details never reach the model.
var profileFields = []string{"address_form", "communication_style", "interests", "price_behavior", "service_notes", "risk_flags"}

func loadInsight(ctx context.Context, database *gorm.DB, tenantID, code string) (insight, error) {
	var out insight
	if database == nil {
		return out, nil
	}
	tx := database.WithContext(ctx)
	matches, codeArgs := db.CustomerCodeMatch("customer_code", code)
	var profile models.ChatCustomerProfile
	err := tx.Select("card", "profile").Where("tenant_id = ?", tenantID).Where(matches, codeArgs...).
		Order("last_session_at DESC, updated_at DESC").Take(&profile).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return out, err
	}
	if err == nil {
		out.Card = limitInsight(profile.Card, 500)
		var raw map[string]any
		if json.Unmarshal([]byte(profile.Profile), &raw) == nil {
			out.Profile = map[string]any{}
			for _, key := range profileFields {
				if v, ok := raw[key]; ok && v != nil {
					if lv := limitValue(v); lv != nil && lv != "" {
						out.Profile[key] = lv
					}
				}
			}
			if len(out.Profile) == 0 {
				out.Profile = nil
			}
		}
	}
	var sessions []models.ChatSession
	if err := tx.Select("summary", "outcome", "last_activity_at").
		Where("tenant_id = ? AND status = ? AND summary <> '' AND last_activity_at >= ?",
			tenantID, "summarized", time.Now().AddDate(0, 0, -90)).
		Where(matches, codeArgs...).
		Order("last_activity_at DESC").Limit(3).Find(&sessions).Error; err != nil {
		return out, err
	}
	for _, s := range sessions {
		out.Sessions = append(out.Sessions, sessionNote{
			Date: s.LastActivityAt.Format("02/01/2006"), Summary: limitInsight(s.Summary, 400), Outcome: s.Outcome,
		})
	}
	var cases []models.CustomerCase
	if err := tx.Select("title", "status", "severity", "created_at").
		Where("tenant_id = ? AND case_kind = ? AND private = ? AND status IN ?",
			tenantID, "complaint", false, []string{"open", "in_progress"}).
		Where(matches, codeArgs...).
		Order("created_at DESC").Limit(5).Find(&cases).Error; err != nil {
		return out, err
	}
	for _, c := range cases {
		status := "đang mở"
		if c.Status == "in_progress" {
			status = "đang xử lý"
		}
		out.Cases = append(out.Cases, caseNote{
			Title: limitInsight(c.Title, 200), Status: status, Severity: c.Severity, Since: c.CreatedAt.Format("02/01/2006"),
		})
	}
	return out, nil
}

func limitInsight(text string, n int) string {
	return clipRunes(strings.TrimSpace(engine.RedactPersonalZaloSecrets(text)), n)
}

func limitValue(v any) any {
	switch t := v.(type) {
	case string:
		return limitInsight(t, 300)
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, limitInsight(s, 160))
			}
			if len(out) == 8 {
				break
			}
		}
		return out
	case map[string]any:
		for _, key := range []string{"value", "text", "summary"} {
			if s, ok := t[key].(string); ok && strings.TrimSpace(s) != "" {
				return limitInsight(s, 300)
			}
		}
		return nil
	default:
		return nil
	}
}

// emailHTML turns the plain text body into simple, escaped HTML.
func emailHTML(text string) string {
	paragraphs := strings.Split(text, "\n\n")
	var b strings.Builder
	b.WriteString(`<div style="font-family:Arial,Helvetica,sans-serif;font-size:14px;line-height:1.5;color:#222">`)
	for _, p := range paragraphs {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		b.WriteString("<p>")
		b.WriteString(strings.ReplaceAll(html.EscapeString(p), "\n", "<br>"))
		b.WriteString("</p>")
	}
	b.WriteString("</div>")
	return b.String()
}
