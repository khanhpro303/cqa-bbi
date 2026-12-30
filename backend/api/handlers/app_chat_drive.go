package handlers

import (
	"context"
	"encoding/json"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The in-app chat finds in the company's Google Drive notes what the member
// may read there, by the search their personal assistants use.

// searchDriveToo ends what search_knowledge says while the turn has
// search_drive, here and in a staff member's Zalo chat (staff_drive_mcp.go):
// to them both are "tài liệu", and one store does not tell what the other
// holds. It comes with the answers too, whose guide knows of one store and
// would end the search there.
func searchDriveToo(texts engine.ToolTexts) string {
	return texts.Text(engine.PromptToolKnowledgeAppNext, nil)
}

// appChatDriveRestricted comes with notes that only some may read. What the
// chat prepares elsewhere is read by others, the chatbot documents by
// customers.
const appChatDriveRestricted = "Trong các ghi chú này có phần chỉ một số người trong công ty được đọc: trả lời người dùng thì được. " + engine.DriveNotesKeep

// appChatDriveMCPTool is search_drive as this chat has it.
func appChatDriveMCPTool(texts engine.ToolTexts) ai.ToolSpec {
	tool := appChatTaskTool(agents.ToolSearchDrive)
	tool.Description = texts.Text(engine.PromptToolSearchDriveApp, nil)
	return tool
}

// searchDrive answers search_drive as the member may read the notes now.
func (s *appChatTools) searchDrive(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) native.ToolResult {
	found := agenttask.DriveSearch{Drive: s.drive, TenantID: person.tenantID, UserID: person.userID, Who: "người dùng", Log: "[app-chat] " + s.answerID,
		Restricted: func(context.Context) (string, error) { return appChatDriveRestricted, nil }}.Do(ctx, args)
	// To whoever may train the vault, its own files are not missing: another
	// tool reads them.
	if found.IsError && appChatErrorCodeOf(found.Text) == "not_found" && s.signed(agents.ToolSecondBrainRead) {
		var noteID string
		_ = json.Unmarshal(args["note_id"], &noteID)
		if err := drivekb.RefuseRuleFile(ctx, person.tenantID, noteID); err != nil {
			return appChatResult(secondBrainError(person.tenantID, err), true)
		}
	}
	return native.ToolResult{Text: found.Text, IsError: found.IsError}
}
