package appchat

import (
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// messageNotes are the actions told of in one message, the last ones.
const messageNotes = 10

// actionOutcome is how the model reads what became of an action.
var actionOutcome = map[string]string{
	Pending: "đang chờ người dùng xác nhận", "expired": "đã hết hạn, chưa thực hiện", Executing: "đang thực hiện",
	Succeeded: "người dùng đã xác nhận, đã thực hiện", Refused: "người dùng đã xác nhận nhưng không thực hiện được",
	Unknown: "chưa rõ đã thực hiện hay chưa", Dismissed: "người dùng đã bỏ qua, không thực hiện",
}

// Notes tell the model what became of the actions of a message; title names an
// action from its card.
func Notes(actions []models.AppChatAction, messageID string, title func(models.AppChatAction) string, now time.Time) string {
	var notes []string
	for _, action := range actions {
		if action.MessageID != messageID {
			continue
		}
		note := "[Thao tác đã soạn: " + title(action) + " — " + actionOutcome[ActionStatus(action, now)] + "."
		if action.Result != "" {
			note += " Kết quả: " + clip(action.Result, 600)
		}
		notes = append(notes, note+"]")
	}
	if more := len(notes) - messageNotes; more > 0 {
		notes = append([]string{fmt.Sprintf("[Còn %d thao tác cũ hơn không ghi ở đây: hỏi lại người dùng trước khi soạn lại việc có thể đã làm.]", more)}, notes[more:]...)
	}
	return strings.Join(notes, "\n")
}

// Turns are the messages as the model reads them, within the limits that every
// channel has (chatmemory.History).
func Turns(messages []models.AppChatMessage, actions []models.AppChatAction, title func(models.AppChatAction) string, now time.Time) []chatmemory.RecentTurn {
	var lines []chatmemory.Line
	for _, message := range messages {
		if message.Role == RoleReport {
			continue // see Reports
		}
		speaker, text := "Khách", clip(message.Text, chatmemory.HistoryMessageRunes)
		if message.Role == RoleUser && text == "" {
			text = "(Chỉ gửi file, không nói gì.)"
		}
		if message.Role == RoleAssistant {
			speaker = "Bot"
			charts := chartNotes(message.Charts)
			if text == "" && (charts == "" || message.Status != Done) {
				text = "(Câu này chưa trả lời xong.)"
			}
			if charts != "" {
				text = strings.TrimSpace(text + "\n" + charts)
			}
			if notes := Notes(actions, message.ID, title, now); notes != "" {
				text += "\n" + notes
			}
		}
		lines = append(lines, chatmemory.Line{Speaker: speaker, Text: text, At: message.CreatedAt})
	}
	out, _ := chatmemory.History(lines)
	// The excerpt opens with the member: an answer whose question was cut
	// off says little on its own.
	for len(out) > 0 && out[0].Speaker == "Bot" {
		out = out[1:]
	}
	return out
}
