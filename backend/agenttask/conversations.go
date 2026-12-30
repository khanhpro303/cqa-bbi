package agenttask

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
)

// An agent on a task works with the company's conversations, on every channel
// of the Messages page, as the person who gave the task may: read_conversations
// reads them, propose_reply drafts answers that person approves. An agent has
// both for all conversations when they are ticked on it, and for one when its
// task is about that one (models.AgentTask.ConversationID).

// Conversations is where read_conversations reads.
type Conversations interface {
	// Read answers one of conversationReads with what the person who gave t may
	// see now.
	Read(ctx context.Context, t models.AgentTask, action string, args map[string]json.RawMessage) Result
	// File is a file of a message, by the file_id Read gave. A
	// *fileread.Refusal says why it cannot be opened.
	File(ctx context.Context, t models.AgentTask, id string) (ConversationFile, error)
}

// ConversationFile is a file someone sent in a conversation.
type ConversationFile struct {
	ConversationID, Name string
	Data                 []byte
}

// What read_conversations does.
const (
	ConversationList   = "list"
	ConversationRead   = "read"
	ConversationSearch = "search"
	conversationFile   = "file"
)

// conversationTools come with a task that is about a conversation.
var conversationTools = []string{agents.ToolReadConversations, agents.ToolProposeReply}

// Reaches reports whether an agent on t may use one of the conversationTools on
// a conversation.
func Reaches(agent agents.Agent, t models.AgentTask, tool, conversationID string) bool {
	return agent.HasTool(tool) || conversationID != "" && conversationID == t.ConversationID
}

var (
	errConversationsOff = errors.New("máy chủ chưa bật phần đọc hội thoại")
	errOneConversation  = errors.New("việc này chỉ mở được hội thoại gắn với nó. Cần hội thoại khác thì hỏi người giao, hoặc họ thêm công cụ Đọc hội thoại mọi kênh cho agent")
	errWhichChat        = errors.New("cần conversation_id: lấy từ action=list hoặc action=search")
)

func conversationsSpec() ToolSpec {
	return ToolSpec{agents.ToolReadConversations, worded(engine.PromptToolReadConversations),
		schema([]string{"action"}, map[string]any{
			"action":          map[string]any{"type": "string", "enum": []string{ConversationList, ConversationRead, ConversationSearch, conversationFile}},
			"conversation_id": field("string", "read: mã hội thoại. Để trống là hội thoại gắn với việc này."),
			"before":          field("string", "read: id của một tin, để lấy các tin trước nó."),
			"waiting":         field("boolean", "list: chỉ hội thoại trong 30 ngày qua mà tin cuối là của khách, không tính nhóm nội bộ. Mỗi trang có thể ít hơn limit."),
			"latest":          field("integer", "list: kèm bấy nhiêu tin mới nhất của mỗi hội thoại, tối đa 3, tin dài bị cắt."),
			"customer_code":   field("string", "list: mã khách ERP, để tìm các hội thoại Zalo của khách đó (cần quyền CRM)."),
			"customer_name":   field("string", "list: một phần tên khách hoặc tên nhóm."),
			"channel_id":      field("string", "list: chỉ một kênh."),
			"since":           field("string", "list, search: từ ngày nào, dạng 2026-01-31. search tìm 30 ngày gần nhất nếu để trống, xa nhất 90 ngày."),
			"query":           field("string", "search: chữ cần tìm, ít nhất 3 ký tự."),
			"limit": field("integer", fmt.Sprintf("list: mặc định 20, tối đa %d, còn %d khi có waiting hoặc latest. read: mặc định 50, tối đa 100. search: mặc định 20, tối đa %d.",
				MaxConversations, MaxConversationsFull, MaxConversationHits)),
			"file_id":  field("string", "file: file_id trong files của tin nhắn."),
			"sheet":    field("string", "file: tên sheet (xlsx). Để trống là sheet đầu không bị ẩn."),
			"find":     field("string", "file: chỉ lấy dòng có một ô chứa chữ này."),
			"from":     field("integer", "file: đọc từ dòng số mấy; còn next_from thì gọi lại với from=next_from."),
			"page":     field("integer", "list: trang số mấy. file: trang của ảnh hoặc pdf để AI nhìn rồi chép lại, mỗi lần tối đa 3 trang, tốn chi phí của việc; còn next_page thì gọi lại với page=next_page."),
			"question": field("string", "file: điều cần tìm trên ảnh mà bản chép đầy đủ còn thiếu. Lần đầu để trống."),
		})}
}

// How many conversations or messages one answer holds: the runtime cuts an
// answer at 40,000 characters.
const (
	MaxConversations     = 50
	MaxConversationsFull = 12 // with their latest messages, or what can be sent there
	MaxConversationHits  = 25
)

func (b Toolbox) readConversations(ctx context.Context, t models.AgentTask, agent agents.Agent, c Caller, args map[string]json.RawMessage) Result {
	if b.Conversations == nil {
		return refuse("unavailable", errConversationsOff)
	}
	str := func(key string) string {
		var v string
		_ = json.Unmarshal(args[key], &v)
		return strings.TrimSpace(v)
	}
	switch action := str("action"); action {
	case ConversationList, ConversationSearch:
		if !Reaches(agent, t, agents.ToolReadConversations, "") {
			return refuse("one_conversation", errOneConversation)
		}
		return b.Conversations.Read(ctx, t, action, args)
	case ConversationRead:
		id := cmp.Or(str("conversation_id"), t.ConversationID)
		if id == "" {
			return refuse("invalid_arguments", errWhichChat)
		}
		if !Reaches(agent, t, agents.ToolReadConversations, id) {
			return refuse("one_conversation", errOneConversation)
		}
		args["conversation_id"], _ = json.Marshal(id)
		return b.Conversations.Read(ctx, t, action, args)
	case conversationFile:
		f, err := b.Conversations.File(ctx, t, str("file_id"))
		var refused *fileread.Refusal
		switch {
		case errors.As(err, &refused):
			return refuse("file_unreadable", refused)
		case err != nil:
			log.Printf("[agent-tasks] %s: open a file of a message: %v", t.ID, err)
			return refuse("unavailable", errFileLater)
		case !Reaches(agent, t, agents.ToolReadConversations, f.ConversationID):
			return refuse("one_conversation", errOneConversation)
		}
		q, page, question := fileQuery(args)
		return FileReader{Look: b.lookFor(t, c)}.Read(ctx, f.Name, f.Data, q, page, question)
	}
	return refuse("invalid_arguments", errors.New("action là list, read, search hoặc file"))
}

// mayPass checks that agent may give a part of t about a conversation.
func (b Toolbox) mayPass(ctx context.Context, t models.AgentTask, agent agents.Agent, conversationID string) error {
	if !Reaches(agent, t, agents.ToolReadConversations, conversationID) {
		return errOneConversation
	}
	var there int64
	if err := b.Store.DB.WithContext(ctx).Model(&models.Conversation{}).Where("tenant_id = ? AND id = ?", t.TenantID, conversationID).Count(&there).Error; err != nil {
		return err
	}
	if there == 0 {
		return errors.New("không có hội thoại này")
	}
	return nil
}

// withConversation adds what an agent needs for a task about a conversation.
func withConversation(t models.AgentTask, agent *agents.Agent) {
	if t.ConversationID == "" {
		return
	}
	for _, name := range conversationTools {
		if !slices.Contains(agent.Tools, name) {
			agent.Tools = append(agent.Tools, name)
		}
	}
}

// conversationBrief tells the agent which conversation its task is about: its
// ID alone, for who is in it and what they wrote is read with the tool.
func conversationBrief(t models.AgentTask, agent agents.Agent) string {
	if t.ConversationID == "" {
		return ""
	}
	only := ""
	if !agent.HasTool(agents.ToolReadConversations) {
		only = " Bạn chỉ mở được hội thoại này."
	}
	return "\n# Hội thoại của việc này\nMã hội thoại: " + t.ConversationID + ". Đọc bằng read_conversations với action=read trước khi làm." + only +
		" Cần nhắn cho khách thì soạn bằng propose_reply để người giao duyệt và gửi, thay vì chỉ chép tin nháp vào kết quả; không có công cụ đó thì mới để tin nháp trong kết quả.\n"
}

// MaxReplies bounds the answers of one propose_reply: one person reads them
// all before they go out.
const MaxReplies = 10

// Reply is one answer an agent drafts.
type Reply struct {
	ConversationID string `json:"conversation_id"`
	// LastMessageID is how far the agent has read the conversation.
	LastMessageID string   `json:"last_message_id"`
	Text          string   `json:"text"`
	FileIDs       []string `json:"file_ids"`
}

// Replies reads the answers of a propose_reply call for t.
func Replies(t models.AgentTask, args map[string]json.RawMessage) ([]Reply, error) {
	var out []Reply
	if json.Unmarshal(args["replies"], &out) != nil || len(out) == 0 || len(out) > MaxReplies {
		return nil, ProposalRefused{fmt.Sprintf("cần replies: 1 đến %d tin.", MaxReplies)}
	}
	seen := map[string]bool{}
	for i := range out {
		r := &out[i]
		r.ConversationID, r.Text = cmp.Or(strings.TrimSpace(r.ConversationID), t.ConversationID), strings.TrimSpace(r.Text)
		r.LastMessageID = strings.TrimSpace(r.LastMessageID)
		switch {
		case r.ConversationID == "":
			return nil, ProposalRefused{fmt.Sprintf("tin %d thiếu conversation_id.", i+1)}
		case seen[r.ConversationID]:
			return nil, ProposalRefused{fmt.Sprintf("tin %d vào cùng hội thoại với một tin trước: gộp lại thành một tin.", i+1)}
		case r.Text == "" && len(r.FileIDs) == 0:
			return nil, ProposalRefused{fmt.Sprintf("tin %d không có nội dung: cần text hoặc file_ids.", i+1)}
		}
		seen[r.ConversationID] = true
	}
	return out, nil
}

// ActionItem is one message of a propose_reply as its approver reads it. The
// server writes every field.
type ActionItem struct {
	Key            string `json:"key"`
	ConversationID string `json:"conversation_id"`
	// Name is who the conversation is with, Channel where.
	Name        string `json:"name"`
	Channel     string `json:"channel"`
	ChannelType string `json:"channel_type"`
	// Account is whose Zalo it goes out from (inbox.Ability.Account).
	Account string   `json:"account,omitempty"`
	Text    string   `json:"text"`
	MaxText int      `json:"max_text"`
	Files   []string `json:"files,omitempty"`
	// Warnings are codes the page words (ItemElsewhere...).
	Warnings []string `json:"warnings,omitempty"`
	// Asked is what the customer wrote last when this was drafted, Newer what
	// came after the draft, MoreNewer that the first of it is left out, and
	// LastID the latest message of the conversation. The page has them as they
	// are now.
	Asked     *ItemMessage  `json:"asked,omitempty"`
	Newer     []ItemMessage `json:"newer,omitempty"`
	MoreNewer bool          `json:"more_newer,omitempty"`
	LastID    string        `json:"last_id,omitempty"`
}

// What the approver should look at twice.
const (
	ItemElsewhere  = "elsewhere"   // not the conversation the work is about
	ItemHidePrices = "hide_prices" // the group's owner keeps prices to themselves
	ItemInternal   = "internal"    // colleagues, not a customer
	// ItemFileElsewhere: a file comes from another conversation.
	ItemFileElsewhere = "file_elsewhere"
)

// ItemMessage is a message of the conversation, for the approver to read.
type ItemMessage struct {
	Sender string `json:"sender"`
	Text   string `json:"text"`
}

// ItemChoice is an item the approver lets go out, in their words.
type ItemChoice struct {
	Key    string `json:"key"`
	Text   string `json:"text"`
	LastID string `json:"last_id"`
}
