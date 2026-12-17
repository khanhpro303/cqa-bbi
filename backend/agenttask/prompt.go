package agenttask

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// Guide is how an agent works on a task given on the app. It joins the
// agent's own prompt; the tools' descriptions carry their arguments.
const Guide = `## Làm việc được giao trên app
Bạn đang làm một việc được giao (không phải trả lời khách). Đọc kỹ mục tiêu, kết quả mong đợi, dữ liệu và lịch sử bên dưới rồi làm tiếp từ chỗ đang dở.
- Tự làm bằng công cụ của bạn. Không bịa số liệu; thiếu dữ liệu thì nói rõ.
- Phần việc hợp với đồng nghiệp hơn: xem list_teammates, giao bằng delegate_task (mỗi phần một việc, ghi rõ mục tiêu và kết quả cần trả), rồi gọi wait_for_tasks và dừng lượt. Bạn sẽ được gọi lại khi các việc con xong; đọc kết quả bằng check_task.
- Cần người quyết hoặc thiếu thông tin: gọi ask_coordinator rồi dừng lượt.
- Xong việc: gọi finish_task với kết quả đầy đủ (tóm tắt, số liệu chính, tên file đã tạo). Không làm được: finish_task với status=failed và lý do.
- Mỗi lượt chỉ có một số lần gọi công cụ; việc dài thì làm từng phần qua nhiều lượt.`

// Brief is the task as the agent reads it on a run: what to do, what
// happened so far (history, sub-tasks), and its remaining room.
func Brief(t models.AgentTask, root models.AgentTask, events []models.AgentTaskEvent, children []models.AgentTask, limits Limits, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Việc của bạn (mã %s)\n", t.ID)
	fmt.Fprintf(&b, "Mục tiêu: %s\n", t.Goal)
	if t.Expected != "" {
		fmt.Fprintf(&b, "Kết quả mong đợi: %s\n", t.Expected)
	}
	if len(t.Inputs) > 0 {
		fmt.Fprintf(&b, "Dữ liệu kèm theo (JSON): %s\n", clip(string(t.Inputs), 8000))
	}
	if t.ParentID != "" {
		fmt.Fprintf(&b, "Việc này là một phần của việc lớn: %s\n", root.Title)
	}
	fmt.Fprintf(&b, "Lượt chạy: %d/%d. Giờ hiện tại: %s.\n", t.Runs, limits.MaxRuns, now.Format("2006-01-02 15:04"))
	if root.BudgetUSD > 0 {
		fmt.Fprintf(&b, "Ngân sách cây việc còn: %.2f USD.\n", max(0, root.BudgetUSD-root.SpentUSD))
	}
	if len(events) > 0 {
		b.WriteString("\n# Lịch sử việc\n")
		for _, e := range events {
			fmt.Fprintf(&b, "- %s %s%s\n", e.At.Format("01-02 15:04"), eventLabel(e.Kind), eventDetail(e))
		}
	}
	if len(children) > 0 {
		b.WriteString("\n# Việc con đã giao\n")
		for _, c := range children {
			fmt.Fprintf(&b, "- %s · %s · %s", c.ID, c.Title, c.Status)
			switch {
			case c.Status == Succeeded && c.Result != "":
				fmt.Fprintf(&b, "\n  Kết quả: %s", clip(c.Result, 3000))
			case c.Error != "":
				fmt.Fprintf(&b, "\n  Lỗi: %s", c.Error)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func eventLabel(kind string) string {
	switch kind {
	case EventAssigned:
		return "Được giao việc"
	case EventRun:
		return "Lượt chạy trước"
	case EventDelegated:
		return "Đã giao việc con"
	case EventChildDone:
		return "Việc con kết thúc"
	case EventWaiting:
		return "Chờ việc con"
	case EventAsked:
		return "Đã hỏi người điều phối"
	case EventAnswered:
		return "Người điều phối trả lời"
	case EventFile:
		return "Đã tạo file"
	case EventActionResult:
		return "Kết quả thao tác đã duyệt"
	default:
		return kind
	}
}

func eventDetail(e models.AgentTaskEvent) string {
	text := clip(e.Text, 1500)
	if e.Kind == EventAnswered && len(e.Data) > 0 {
		var data map[string]any
		if json.Unmarshal(e.Data, &data) == nil {
			if d, _ := data["decision"].(string); d != "" {
				text = strings.TrimSpace(d + ". " + text)
			}
			if o, _ := data["outcome"].(string); o != "" {
				text = strings.TrimSpace(text + " Kết quả: " + o)
			}
		}
	}
	if text == "" {
		return ""
	}
	return ": " + text
}
