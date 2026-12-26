package engine

import "strings"

// appChatWords turns the rules written for a task given on the app into the
// rules of the in-app chat: the same calls and the same limits, but the
// person who asks is there to answer. One text serves both, so a change to
// the task rules reaches the chat too.
var appChatWords = strings.NewReplacer(
	"VIỆC ĐƯỢC GIAO TRÊN APP", "CHAT TRONG APP",
	"trong việc được giao", "trong chat này",
	"Người giao việc", "Người dùng",
	"người giao việc", "người dùng",
	"Không có cuộc chat để hỏi lại", "Hệ thống không tự hỏi hộ",
	"Không có cuộc chat để ERP hỏi lại", "ERP không tự hỏi lại người dùng",
	"Việc được giao không có cuộc chat nên câu hỏi này chưa gửi cho ai.", "Câu hỏi này chưa gửi cho người dùng.",
)

// NoChatWording is a rule or an answer written for a task, worded for the
// turn's own surface.
func NoChatWording(p *GroupPermissionContext, text string) string {
	if p == nil || p.AppChatTurnID == "" {
		return text
	}
	return appChatWords.Replace(text)
}
