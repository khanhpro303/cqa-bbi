package handlers

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

// The in-app chat searches the web with the company's Firecrawl account, when
// the owner switched that on for this chat. What is searched for leaves the
// company: a chat that read customers' data has no web any more.

// appChatWebOn reports whether the owner lets the chat use the web and a key
// is saved.
func appChatWebOn(ctx context.Context, tenantID string) (bool, error) {
	on, err := usesWeb(ctx, tenantID, firecrawlAppChatSetting)
	if err != nil || !on {
		return false, err
	}
	key, _, err := loadFirecrawlKey(ctx, tenantID)
	return key != "", err
}

// appChatWebMCPTool is search_web as this chat has it.
func appChatWebMCPTool() ai.ToolSpec {
	tool := appChatTaskTool(agents.ToolSearchWeb)
	tool.Description = "Tìm trên web và đọc trang web công khai (giá thị trường, đối thủ, quy định, thông số, tin tức...). Dữ liệu của công ty thì dùng công cụ khác, đừng tìm ở đây. " +
		"Có query: các trang khớp nhất kèm đoạn trích. Đoạn trích chưa đủ thì gọi lại với page là page_id của trang đó để đọc cả trang. " +
		"query được gửi ra ngoài công ty: tuyệt đối không đưa vào đó tên, số điện thoại, công nợ của khách, giá nội bộ hay nội dung file, ghi chú nội bộ. " +
		"Cần cả web lẫn dữ liệu khách hàng thì tìm web trước: cuộc chat đã đọc dữ liệu khách hàng thì không ra web được nữa. " +
		"Mỗi câu trả lời chỉ được tìm và đọc tổng cộng " + strconv.Itoa(agenttask.ChatWebCalls) + " lần."
	describeProperty(tool.Parameters, "page", "page_id trong kết quả tìm của cuộc chat này, hoặc link do chính người dùng gửi: đọc trang đó, thay vì tìm.")
	return tool
}

var (
	errAppChatWebData = appChatRefusal{"customer_data", "Cuộc chat này đã đọc dữ liệu khách hàng nên không ra web được nữa, để dữ liệu đó không lọt ra ngoài. " +
		"Trả lời với những gì đã có, và mời người dùng mở cuộc chat mới cho phần tìm web."}
	errAppChatWebAsked = appChatRefusal{"customer_data", "Trợ lý riêng của người dùng đang chờ họ trả lời về một việc có dữ liệu khách hàng, và câu hỏi đó có trong cuộc chat này nên không ra web được. " +
		"Mời người dùng trả lời hoặc dừng việc đang chờ, rồi mở cuộc chat mới cho phần tìm web."}
)

// searchWeb answers search_web while the chat holds no customer's data.
func (s *appChatTools) searchWeb(ctx context.Context, person workspacePerson, args map[string]json.RawMessage) (native.ToolResult, error) {
	var in struct {
		Query string `json:"query"`
		Page  string `json:"page"`
	}
	if !decodeToolArgs(args, &in) {
		return appChatResult(gin.H{"error": "invalid_arguments"}, true), nil
	}
	refused, err := s.webClosed(ctx, person)
	if err != nil {
		return native.ToolResult{}, err
	}
	if refused != nil {
		return appChatResult(gin.H{"error": refused.code, "message": refused.message}, true), nil
	}
	found := agenttask.ChatWeb{Web: s.web, TenantID: person.tenantID, UserID: person.userID, ChatID: s.chatID, AnswerID: s.answerID}.Do(ctx, in.Query, in.Page)
	return native.ToolResult{Text: found.Text, IsError: found.IsError}, nil
}

// webClosed says why the chat may not use the web (any more): what the model
// reads in it, now or before, may hold customers' data.
func (s *appChatTools) webClosed(ctx context.Context, person workspacePerson) (*appChatRefusal, error) {
	if asked, err := s.askedOfCustomers(ctx, person); err != nil {
		return nil, err
	} else if asked {
		return &errAppChatWebAsked, s.markPrivate(ctx, person)
	}
	used, private, err := (appchat.Store{DB: db.DB}).Used(ctx, appChatOwner(person), s.chatID)
	if err != nil {
		return nil, err
	}
	for _, step := range s.Steps() {
		used = append(used, step.Tool)
	}
	if private || slices.ContainsFunc(used, func(tool string) bool { return !agents.AppChatKeepsWeb(tool) }) {
		return &errAppChatWebData, nil
	}
	return nil, nil
}

// askedOfCustomers reports whether one of the member's assistants waits for
// their answer in a work that read customers' data they may read. What it asks
// is in the prompt of every chat (agenttask.AssistantsPrompt), and the answer
// may repeat it.
func (s *appChatTools) askedOfCustomers(ctx context.Context, person workspacePerson) (bool, error) {
	if !s.signed(agents.ToolMyAssistants) {
		return false, nil
	}
	tasks := AgentTaskStore()
	waiting, err := tasks.Waiting(ctx, person.tenantID, agenttask.Scope{OwnerUserID: person.userID})
	if err != nil {
		return false, err
	}
	hold, err := tasks.DataHidden(ctx, person.tenantID, waiting, noRights)
	if err != nil || len(hold) == 0 {
		return false, err
	}
	may, err := agents.MemberRights(ctx, person.tenantID, person.userID)
	if err != nil {
		return false, err
	}
	hidden, err := tasks.DataHidden(ctx, person.tenantID, waiting, may) // from the prompt too
	return len(hold) > len(hidden), err
}

// markPrivate closes the chat to the web for good, for data that came into it
// by a way its messages do not tell (webClosed).
func (s *appChatTools) markPrivate(ctx context.Context, person workspacePerson) error {
	return appchat.Store{DB: db.DB}.MarkPrivate(ctx, appChatOwner(person), s.chatID)
}

// noRights sees no customer's data: what is hidden from it holds some.
func noRights(string, string) bool { return false }

// noteOwnLinks remembers the links the member wrote in a question, which their
// assistants and this chat may open. One that an answer or a report in the
// chat had before is not theirs for that, nor is one in a message they
// forwarded or quoted on Telegram.
func (a *AppChatAPI) noteOwnLinks(ctx context.Context, t appChatTurn, scope *engine.GroupPermissionContext) {
	text := t.question.Text
	if t.telegram || t.chat.Telegram {
		text = telegramOwnText(text)
	}
	if !slices.Contains(scope.AgentTools, agents.ToolMyAssistants) && !slices.Contains(scope.AgentTools, agents.ToolSearchWeb) ||
		len(knowledge.LinksIn(text)) == 0 {
		return
	}
	shown, err := a.store().Shown(ctx, appChatOwner(t.person), t.chat.ID)
	if err != nil { // the pages can still be found by a search
		log.Printf("[app-chat] %s: read what the chat showed: %v", t.chat.ID, err)
		return
	}
	agents.NoteOwnLinks(ctx, t.person.tenantID, t.person.userID, text, shown...)
}
