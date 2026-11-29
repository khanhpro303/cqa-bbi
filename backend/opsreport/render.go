package opsreport

import (
	"fmt"
	"html"
	"math"
	"strings"
	"time"
)

// Messages renders the report as plain-text messages, in sending order:
// the Zalo part, the chats needing attention, then Messenger. link (may be
// empty) points to the full report page.
func Messages(r *Report, opts Options, link string) []string {
	date := r.Date
	if d, err := time.Parse("2006-01-02", r.Date); err == nil {
		date = d.Format("02/01/2006")
	}
	var out []string
	head := []string{"📊 BÁO CÁO VẬN HÀNH NGÀY " + date}
	if r.To.Sub(r.From) < 23*time.Hour {
		loc, _ := time.LoadLocation(r.Timezone)
		if loc == nil {
			loc = time.UTC
		}
		head[0] += " (đến " + r.To.In(loc).Format("15:04") + ")"
	}

	if r.Zalo.Included {
		t := r.Zalo.Totals
		head = append(head, "", "ZALO",
			fmt.Sprintf("%d nhóm/khách có trao đổi · %d tin khách · %d tin nhân viên · %d tin bot", t.Chats, t.CustomerMessages, t.StaffMessages, t.BotMessages),
			fmt.Sprintf("Khiếu nại: %d mới, %d đang mở, %d đã xử lý · Đơn đã xác nhận: %d", t.ComplaintsNew, t.ComplaintsOpen, t.ComplaintsDone, t.OrdersConfirmed),
			fmt.Sprintf("Vấn đề chưa xử lý: %d · đã xử lý: %d", t.OpenIssues, t.ResolvedIssues))
		if strings.TrimSpace(r.Zalo.Overview) != "" {
			head = append(head, "", strings.TrimSpace(r.Zalo.Overview))
		}
		if t.Chats == 0 {
			head = append(head, "Không có hội thoại Zalo nào trong ngày.")
		}
	}
	out = append(out, strings.Join(head, "\n"))

	if r.Zalo.Included && len(r.Zalo.Chats) > 0 {
		limit := min(opts.ZaloChatsInMessage, len(r.Zalo.Chats))
		lines := []string{fmt.Sprintf("CHI TIẾT NHÓM KHÁCH ZALO (%d/%d, ưu tiên khiếu nại và việc chưa xử lý)", limit, len(r.Zalo.Chats))}
		for i, c := range r.Zalo.Chats[:limit] {
			lines = append(lines, "", chatBlock(i+1, c))
		}
		if link != "" {
			lines = append(lines, "", "Xem đầy đủ: "+link)
		}
		out = append(out, strings.Join(lines, "\n"))
	}

	if r.Messenger.Included {
		lines := []string{"MESSENGER"}
		active := 0
		for _, p := range r.Messenger.Pages {
			if p.Conversations == 0 {
				continue
			}
			active++
			lines = append(lines, "", pageBlock(p))
		}
		if active == 0 {
			lines = append(lines, "Không có tin nhắn Messenger trong ngày.")
		}
		if strings.TrimSpace(r.Messenger.Note) != "" {
			lines = append(lines, "", "Nhận xét:", strings.TrimSpace(r.Messenger.Note))
		}
		if link != "" && !(r.Zalo.Included && len(r.Zalo.Chats) > 0) {
			lines = append(lines, "", "Xem đầy đủ: "+link)
		}
		out = append(out, strings.Join(lines, "\n"))
	}
	if len(r.Warnings) > 0 {
		out[len(out)-1] += "\n\n(Lưu ý: " + strings.Join(r.Warnings, "; ") + ")"
	}
	return out
}

func chatBlock(n int, c ZaloChat) string {
	title := fmt.Sprintf("%d. %s", n, c.Name)
	if c.CustomerCode != "" {
		title += " (" + c.CustomerCode + ")"
	}
	lines := []string{title}
	if c.Summary != "" {
		lines = append(lines, "  "+clip(c.Summary, 400))
	}
	if len(c.OpenIssues) > 0 {
		lines = append(lines, "  ⚠ Chưa xử lý: "+strings.Join(c.OpenIssues, "; "))
	}
	if len(c.ResolvedIssues) > 0 {
		lines = append(lines, "  ✓ Đã xử lý: "+strings.Join(c.ResolvedIssues, "; "))
	}
	for _, cs := range c.Cases {
		lines = append(lines, fmt.Sprintf("  ❗ Khiếu nại: %s (%s, %s)", clip(cs.Title, 160), severityName(cs.Severity), caseStatusName(cs)))
	}
	for _, s := range c.ChatComplaints {
		lines = append(lines, "  ❗ Khiếu nại (chưa ghi case): "+s)
	}
	if len(c.Orders) > 0 || len(c.ChatOrders) > 0 {
		orders := []string{}
		for _, o := range c.Orders {
			s := o.Code
			if o.Total > 0 {
				s += " (" + money(o.Total) + ")"
			}
			orders = append(orders, s)
		}
		orders = append(orders, c.ChatOrders...)
		lines = append(lines, "  🧾 Đơn đã xác nhận: "+strings.Join(orders, "; "))
	}
	return strings.Join(lines, "\n")
}

func pageBlock(p PageReport) string {
	lines := []string{fmt.Sprintf("• %s: %d hội thoại, %d tin khách, %d tin nhân viên", p.Name, p.Conversations, p.CustomerMessages, p.AgentMessages)}
	leads := []string{}
	for _, l := range LeadLevels {
		if n := p.LeadConversations[l]; n > 0 {
			leads = append(leads, fmt.Sprintf("%s %d", LeadLevelNames[l], n))
		}
	}
	if len(leads) > 0 {
		lines = append(lines, "  Tiềm năng: "+strings.Join(leads, " · "))
	}
	needs := []string{}
	for _, k := range []string{"complaint", "warranty", "order", "price", "stock", "advice", "other"} {
		if n := p.Needs[k]; n > 0 {
			needs = append(needs, fmt.Sprintf("%s %d", NeedNames[k], n))
		}
	}
	if len(needs) > 0 {
		lines = append(lines, "  Nhu cầu: "+strings.Join(needs, " · "))
	}
	if q := p.Quality; q != nil {
		parts := []string{}
		if q.OnTimePercent != nil {
			parts = append(parts, fmt.Sprintf("đúng hạn %.0f%% (mục tiêu %d phút)", *q.OnTimePercent, q.TargetMinutes))
		}
		if q.MedianSeconds != nil {
			parts = append(parts, "trung vị "+duration(*q.MedianSeconds))
		}
		if q.Overdue > 0 || q.Waiting > 0 {
			parts = append(parts, fmt.Sprintf("%d khách đang chờ, %d quá hạn", q.Waiting+q.Overdue, q.Overdue))
		}
		if len(parts) > 0 {
			lines = append(lines, "  Phản hồi: "+strings.Join(parts, ", "))
		}
		if q.QCEvaluated > 0 {
			s := fmt.Sprintf("  QC: %d hội thoại được chấm", q.QCEvaluated)
			if q.QCAverageScore != nil {
				s += fmt.Sprintf(", điểm TB %.1f", *q.QCAverageScore)
			}
			if len(q.TopViolations) > 0 {
				rules := []string{}
				for _, v := range q.TopViolations[:min(3, len(q.TopViolations))] {
					rules = append(rules, fmt.Sprintf("%s (%d)", v.Rule, v.Count))
				}
				s += "; lỗi hay gặp: " + strings.Join(rules, ", ")
			}
			lines = append(lines, s)
		}
	}
	if p.Unanalyzed > 0 {
		lines = append(lines, fmt.Sprintf("  (%d hội thoại chưa được AI phân loại tiềm năng)", p.Unanalyzed))
	}
	return strings.Join(lines, "\n")
}

func severityName(s string) string {
	switch s {
	case "high":
		return "mức cao"
	case "low":
		return "mức thấp"
	default:
		return "mức TB"
	}
}

func duration(seconds float64) string {
	if seconds < 60 {
		return fmt.Sprintf("%.0f giây", seconds)
	}
	if seconds < 3600 {
		return fmt.Sprintf("%.0f phút", math.Round(seconds/60))
	}
	return fmt.Sprintf("%.1f giờ", seconds/3600)
}

// money formats VND with dot thousands separators.
func money(v float64) string {
	n := int64(math.Round(v))
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String() + "đ"
	}
	return b.String() + "đ"
}

// ForOutput adapts a plain-text message to an output type: Telegram and
// email read HTML, so the text is escaped (and kept as lines for email).
func ForOutput(outputType, text string) string {
	switch outputType {
	case "telegram":
		return html.EscapeString(text)
	case "email":
		return `<div style="font-family:Arial,sans-serif;white-space:pre-wrap;line-height:1.5">` + html.EscapeString(text) + `</div>`
	default:
		return text
	}
}
