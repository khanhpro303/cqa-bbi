package handlers

import (
	"context"
	"encoding/json"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
)

// The in-app chat finds in the company's Google Drive notes what the member
// may read there, by the search their personal assistants use.

// appChatDriveToo ends what search_knowledge says while the chat has
// search_drive: to a member both are "tài liệu", and one store does not tell
// what the other holds. It comes with the answers too, whose guide knows of
// one store and would end the search there.
const appChatDriveToo = " Đoạn trả về không có hoặc chỉ nhắc sơ điều được hỏi thì phải tìm tiếp bằng search_drive (kho ghi chú nội bộ trên Google Drive) rồi mới được nói là tài liệu chưa có."

// appChatDriveRestricted comes with notes that only some may read. What the
// chat prepares elsewhere is read by others, the chatbot documents by
// customers.
const appChatDriveRestricted = "Trong các ghi chú này có phần chỉ một số người trong công ty được đọc: trả lời người dùng thì được. " + appChatDriveKeep

const appChatDriveKeep = "Không tự đưa nội dung ghi chú vào nơi người khác đọc được (việc giao cho agent của công ty, việc nội bộ, điều ghi nhớ chung, Tài liệu chatbot, tin nhắn). Người dùng yêu cầu thì báo rõ ai sẽ đọc được rồi mới soạn."

// appChatDriveMCPTool is search_drive as this chat has it.
func appChatDriveMCPTool() ai.ToolSpec {
	tool := appChatTaskTool(agents.ToolSearchDrive)
	tool.Description = "Tìm và đọc kho ghi chú nội bộ của công ty trên Google Drive (quy trình, quy định, quy chuẩn, giá nội bộ, hướng dẫn...), chỉ trong phần người dùng được xem. " +
		"Khác search_knowledge (Tài liệu chatbot) và read_file (file gửi trong chat). Hỏi về kiến thức, quy định, tài liệu của công ty thì tìm ở đây, kể cả khi search_knowledge đã trả về đoạn gần nghĩa. " +
		"Có query: các đoạn gần nghĩa nhất, chưa chắc có câu trả lời; không đoạn nào trả lời đúng thì nói kho chưa có, đừng suy đoán. " +
		"Đoạn chưa đủ ý hoặc là một phần của bảng: gọi lại với note_id và from là số nhỏ hơn position của đoạn đó để đọc cả phần quanh nó; còn next_from thì gọi tiếp với from=next_from. " +
		"outdated là true: ghi chú đã sửa trên Drive mà app chưa nạp lại, đoạn này là bản cũ: nói rõ. Dùng nội dung nào thì ghi tên ghi chú và link. " + appChatDriveKeep
	return tool
}

// searchDrive answers search_drive as the member may read the notes now.
func (s *appChatTools) searchDrive(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) native.ToolResult {
	found := agenttask.DriveSearch{Drive: s.drive, TenantID: person.tenantID, UserID: person.userID, Who: "người dùng", Log: "[app-chat] " + s.answerID,
		Restricted: func(context.Context) (string, error) { return appChatDriveRestricted, nil }}.Do(ctx, args)
	return native.ToolResult{Text: found.Text, IsError: found.IsError}
}
