package appchat

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const (
	historyMessages = 20
	// historyRunes bounds the whole excerpt, messageRunes one message of it:
	// a long table is asked for again rather than paid for on every question.
	historyRunes = 24_000
	messageRunes = 4_000
	// messageNotes are the actions told of in one message, the last ones.
	messageNotes = 10
)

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

// Turns are the messages as the model reads them, newest kept within the
// budget.
func Turns(messages []models.AppChatMessage, actions []models.AppChatAction, title func(models.AppChatAction) string, now time.Time) []chatmemory.RecentTurn {
	var out []chatmemory.RecentTurn
	left := historyRunes
	for i := len(messages) - 1; i >= 0 && left > 0; i-- {
		message := messages[i]
		if message.Role == RoleReport {
			continue // see Reports
		}
		speaker, text := "Khách", clip(message.Text, messageRunes)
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
		if text == "" {
			continue
		}
		left -= utf8.RuneCountInString(text)
		if left < 0 && len(out) > 0 {
			break
		}
		out = append(out, chatmemory.RecentTurn{Speaker: speaker, Text: text})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	// The excerpt opens with the member: an answer whose question was cut
	// off says little on its own.
	for len(out) > 0 && out[0].Speaker == "Bot" {
		out = out[1:]
	}
	return out
}
