package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/crmowners"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/fileread"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/mcp"
)

// propose_reply: answers an agent drafted in conversations of any channel. Once
// the person who gave the work approves, they go out the way that person sends
// on the Messages page (package inbox), in their name: from their own Zalo,
// too, which is why nobody approves in their place (agentTaskApproves).

// repliesProposal is what goes out. The page has the same as
// agenttask.ActionItem.
type repliesProposal struct {
	Replies []replyDraft `json:"replies"`
}

type replyDraft struct {
	Key            string      `json:"key"`
	ConversationID string      `json:"conversation_id"`
	Name           string      `json:"name"`
	Text           string      `json:"text"`
	Files          []replyFile `json:"files,omitempty"`
	MaxText        int         `json:"max_text"`
	// LastID is the latest message of the conversation when this was drafted.
	LastID string `json:"last_id"`
}

type replyFile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

func (a assistantProposals) proposeReplies(ctx context.Context, t models.AgentTask, args map[string]json.RawMessage) (agenttask.Proposal, error) {
	if inboxSender == nil {
		return agenttask.Proposal{}, notDone("máy chủ chưa bật phần gửi tin.")
	}
	replies, err := agenttask.Replies(t, args)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	agent, err := agents.GetAnyAgent(ctx, t.TenantID, t.AgentID)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	var proposal repliesProposal
	var items []agenttask.ActionItem
	var refused, texts, ids []string
	for i, reply := range replies {
		draft, item, err := a.proposeReply(ctx, t, agent, reply)
		var why agenttask.ProposalRefused
		if errors.As(err, &why) {
			refused = append(refused, fmt.Sprintf("Tin %d%s: %s", i+1, nameInBrackets(item.Name), why.Reason))
			continue
		}
		if err != nil {
			return agenttask.Proposal{}, err
		}
		draft.Key = strconv.Itoa(i + 1)
		item.Key = draft.Key
		proposal.Replies, items, ids = append(proposal.Replies, draft), append(items, item), append(ids, item.ConversationID)
		text := fmt.Sprintf("%s (kênh %s)", item.Name, item.Channel)
		if len(item.Files) > 0 {
			text += "\nFile kèm: " + strings.Join(item.Files, ", ")
		}
		texts = append(texts, strings.TrimSpace(text+"\n"+item.Text))
	}
	if len(refused) > 0 {
		return agenttask.Proposal{}, notDone("%s\nChưa soạn tin nào: sửa hoặc bỏ các tin đó rồi gọi lại với những tin còn lại.", strings.Join(refused, "\n"))
	}
	internal, err := mcp.InternalConversations(ctx, t.TenantID, ids)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	for i := range items {
		if internal[items[i].ConversationID] {
			items[i].Warnings = append(items[i].Warnings, agenttask.ItemInternal)
		}
	}
	summary := fmt.Sprintf("Gửi tin vào %d hội thoại", len(items))
	if len(items) == 1 {
		summary = fmt.Sprintf("Gửi tin cho %s (kênh %s)", items[0].Name, items[0].Channel)
	}
	return agenttask.Proposal{Args: proposal, Summary: summary, Text: strings.Join(texts, "\n\n"), Items: items}, nil
}

func nameInBrackets(name string) string {
	if name == "" {
		return ""
	}
	return " (" + name + ")"
}

// proposeReply checks one answer, as the Messages page would when its sender
// presses send. The item has the conversation's name also when it is refused.
func (a assistantProposals) proposeReply(ctx context.Context, t models.AgentTask, agent agents.Agent, reply agenttask.Reply) (draft replyDraft, item agenttask.ActionItem, err error) {
	if !agenttask.Reaches(agent, t, agents.ToolProposeReply, reply.ConversationID) {
		return draft, item, notDone("việc này chỉ trả lời được hội thoại gắn với nó.")
	}
	conn := db.DB.WithContext(ctx)
	var conversation models.Conversation
	err = conn.Preload("Channel").Where("id = ? AND tenant_id = ?", reply.ConversationID, t.TenantID).Take(&conversation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return draft, item, notDone("không có hội thoại này: lấy conversation_id bằng read_conversations.")
	}
	if err != nil {
		return draft, item, err
	}
	item = agenttask.ActionItem{ConversationID: conversation.ID, Name: conversationTitle(conversation), Channel: engine.UntrustedText(conversation.Channel.Name),
		ChannelType: conversation.Channel.ChannelType, Text: reply.Text}
	draft = replyDraft{ConversationID: conversation.ID, Name: item.Name, Text: reply.Text}
	if json.Unmarshal([]byte(reply.Text), &map[string]any{}) == nil {
		return draft, item, notDone("text phải là văn bản thường, không phải JSON.") // some channels take it for a message of another kind
	}
	if conversation.ID != t.ConversationID && t.ConversationID != "" {
		item.Warnings = append(item.Warnings, agenttask.ItemElsewhere)
	}
	if number := mcp.ZaloGroup(conversation); number != "" && crmowners.ChatHidesPrices(ctx, db.DB, t.TenantID, conversation.ChannelID, number) {
		item.Warnings = append(item.Warnings, agenttask.ItemHidePrices)
	}
	var files []inbox.NewFile
	for _, id := range reply.FileIDs {
		file, from, err := openReplyFile(ctx, t, agent, id)
		if err != nil {
			return draft, item, err
		}
		label := file.Name
		if from != "" && from != conversation.ID {
			if !slices.Contains(item.Warnings, agenttask.ItemFileElsewhere) {
				item.Warnings = append(item.Warnings, agenttask.ItemFileElsewhere)
			}
			var other models.Conversation
			if err := conn.Where("id = ? AND tenant_id = ?", from, t.TenantID).Take(&other).Error; err != nil {
				return draft, item, err
			}
			label += " (từ hội thoại " + conversationTitle(other) + ")"
		}
		files = append(files, file)
		draft.Files = append(draft.Files, replyFile{ID: strings.TrimSpace(id), Name: file.Name, SHA256: customerEmailFileSum(file.Data)})
		item.Files = append(item.Files, label)
	}
	able, err := inboxSender.Check(ctx, inbox.Request{TenantID: t.TenantID, UserID: t.CreatedBy, ConversationID: conversation.ID, ClientID: "check", Text: reply.Text, Files: files})
	if err != nil {
		return draft, item, replyRefusal(err, able, reply.Text, len(files))
	}
	draft.MaxText, item.MaxText, item.Account = able.MaxText, able.MaxText, able.Account
	last, err := newestMessages(ctx, t.TenantID, conversation.ID, "", 1)
	if err != nil {
		return draft, item, err
	}
	if len(last) > 0 {
		// An answer to what the agent has not read would go out unnoticed: the
		// page only tells what came after the draft.
		unread, err := newestMessages(ctx, t.TenantID, conversation.ID, reply.LastMessageID, 1)
		if err != nil {
			return draft, item, err
		}
		if len(unread) > 0 {
			return draft, item, notDone("hội thoại có tin bạn chưa đọc. Đọc lại bằng read_conversations với action=read, xem câu trả lời còn đúng không, rồi gọi lại với last_message_id là id của tin cuối.")
		}
		draft.LastID, item.LastID = last[0].ID, last[0].ID
	}
	return draft, item, replyAgain(ctx, t, conversation.ID, reply.Text)
}

// conversationTitle is who the conversation is with, as a line of text.
func conversationTitle(conversation models.Conversation) string {
	return cmp.Or(truncateRunes(engine.UntrustedText(conversation.CustomerName), 80), "Khách chưa có tên")
}

// replyRefusal words why the Messages page would not send an answer.
func replyRefusal(err error, able inbox.Ability, text string, files int) error {
	var closed inbox.CannotSend
	switch {
	case errors.As(err, &closed):
		return notDone("%s.", taskReplyRefusal(closed.Reason))
	case errors.Is(err, inbox.ErrFile) && len(able.Accept) > 0:
		return notDone("có file gửi không được vào kênh này. Loại gửi được: %s.", strings.Join(able.Accept, " "))
	case errors.Is(err, inbox.ErrFile):
		return notDone("kênh này không nhận file.")
	case errors.Is(err, inbox.ErrTooLarge) && able.MaxFileMB == 0:
		return notDone("file quá nặng cho kênh này.")
	case errors.Is(err, inbox.ErrTooLarge):
		return notDone("file quá nặng: mỗi file tối đa %d MB, cả tin tối đa %d MB.", able.MaxFileMB, able.MaxTotalMB)
	case errors.Is(err, inbox.ErrInvalid) && utf8.RuneCountInString(text) > able.MaxText:
		return notDone("text dài %d ký tự, kênh này nhận tối đa %d.", utf8.RuneCountInString(text), able.MaxText)
	case errors.Is(err, inbox.ErrInvalid) && files > able.MaxFiles:
		return notDone("kênh này nhận tối đa %d file mỗi tin.", able.MaxFiles)
	case errors.Is(err, inbox.ErrInvalid):
		return notDone("nội dung tin không hợp lệ.")
	case errors.Is(err, inbox.ErrNotFound):
		return notDone("hội thoại không còn.")
	}
	return err
}

// openReplyFile reads a file to send: one of the work's, or one of a message,
// with the conversation that is from.
func openReplyFile(ctx context.Context, t models.AgentTask, agent agents.Agent, id string) (file inbox.NewFile, from string, err error) {
	id = strings.TrimSpace(id)
	if _, _, ok := mcp.ParseMessageFileID(id); !ok {
		f, err := (agenttask.Store{DB: db.DB}).File(ctx, t.TenantID, t.RootID, id)
		if errors.Is(err, agenttask.ErrNotFound) {
			return file, "", notDone("không có file %s: dùng file_id của file trong việc này, hoặc trong files của tin nhắn.", id)
		}
		return inbox.NewFile{Name: f.Name, Data: f.Data}, "", err
	}
	if agentTaskToolbox.Conversations == nil {
		return file, "", notDone("máy chủ chưa bật phần đọc hội thoại.")
	}
	f, err := agentTaskToolbox.Conversations.File(ctx, t, id)
	var refused *fileread.Refusal
	if errors.As(err, &refused) {
		return file, "", notDone("file %s: %s.", id, refused.Message)
	}
	if err == nil && !agenttask.Reaches(agent, t, agents.ToolReadConversations, f.ConversationID) {
		return file, "", notDone("file %s thuộc hội thoại mà việc này không được mở.", id)
	}
	return inbox.NewFile{Name: f.Name, Data: f.Data}, f.ConversationID, err
}

// newestMessages are the latest messages of a conversation, newest first; with
// after set, only those that came after that message.
func newestMessages(ctx context.Context, tenantID, conversationID, after string, n int) ([]models.Message, error) {
	conn := db.DB.WithContext(ctx)
	query := conn.Select("id", "sender_type", "sender_name", "content", "content_type", "sent_at").
		Where("tenant_id = ? AND conversation_id = ? AND sender_type <> 'system'", tenantID, conversationID)
	if after != "" {
		var seen models.Message
		err := conn.Select("id", "sent_at").Where("tenant_id = ? AND conversation_id = ? AND id = ?", tenantID, conversationID, after).Take(&seen).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if err == nil {
			query = query.Where("(sent_at > ? OR (sent_at = ? AND id > ?))", seen.SentAt, seen.SentAt, seen.ID)
		}
	}
	var rows []models.Message
	err := query.Order("sent_at DESC, id DESC").Limit(n).Find(&rows).Error
	return rows, err
}

// replyAgain refuses an answer that is there already: said since the customer
// last wrote, on its way, or drafted by another part of the person's work.
func replyAgain(ctx context.Context, t models.AgentTask, conversationID, text string) error {
	conn := db.DB.WithContext(ctx)
	if text != "" {
		var said int64
		if err := conn.Model(&models.Message{}).Where("tenant_id = ? AND conversation_id = ? AND sender_type = 'agent' AND content = ?", t.TenantID, conversationID, text).
			Where("sent_at >= (SELECT COALESCE(MAX(c.sent_at), '1970-01-02') FROM messages c WHERE c.conversation_id = ? AND c.sender_type = 'customer')", conversationID).
			Limit(1).Count(&said).Error; err != nil {
			return err
		}
		if said > 0 {
			return notDone("đúng tin này đã gửi rồi và khách chưa nhắn gì thêm.")
		}
		unsent, err := inboxSender.Waiting(ctx, t.TenantID, conversationID)
		if err != nil {
			return err
		}
		if at := slices.IndexFunc(unsent, func(row models.InboxOutgoing) bool { return row.Status == inbox.Scheduled && row.Text == text }); at >= 0 {
			return notDone("đúng tin này đã được hẹn gửi lúc %s, đến giờ hệ thống tự gửi.", unsent[at].SendAt.In(tenantLocation(t.TenantID)).Format(inboxWhen))
		}
		if slices.ContainsFunc(unsent, func(row models.InboxOutgoing) bool { return row.Status != inbox.Failed && row.Text == text }) {
			return notDone("đúng tin này đang chờ gửi, hoặc chưa rõ đã tới khách hay chưa.")
		}
	}
	var waiting []models.AgentTask
	if err := conn.Select("id", "question").Where("tenant_id = ? AND created_by = ? AND status = ? AND id <> ?", t.TenantID, t.CreatedBy, agenttask.WaitingHuman, t.ID).
		Limit(200).Find(&waiting).Error; err != nil {
		return err
	}
	for _, other := range waiting {
		if q, ok := agenttask.ReadQuestion(other.Question); ok && q.Action != nil &&
			slices.ContainsFunc(q.Action.Items, func(item agenttask.ActionItem) bool { return item.ConversationID == conversationID }) {
			return notDone("đã có một tin khác cho hội thoại này đang chờ người giao duyệt.")
		}
	}
	return nil
}

// replyChoices reads what the approver decided about each draft against what
// was drafted: the ones to send, in their words. moved is true when a message
// came that they were not shown: they read it before anything goes out.
func replyChoices(ctx context.Context, tenantID string, action agenttask.Action, chosen []agenttask.ItemChoice) (choices []agenttask.ItemChoice, moved bool, err error) {
	var d repliesProposal
	if err := json.Unmarshal(action.Args, &d); err != nil {
		return nil, false, err
	}
	for _, draft := range d.Replies {
		choice := agenttask.ItemChoice{Key: draft.Key, Text: draft.Text, LastID: draft.LastID}
		if chosen != nil {
			at := slices.IndexFunc(chosen, func(c agenttask.ItemChoice) bool { return c.Key == draft.Key })
			if at < 0 {
				continue
			}
			choice.Text, choice.LastID = strings.TrimSpace(chosen[at].Text), cmp.Or(chosen[at].LastID, draft.LastID)
			if choice.Text == "" && len(draft.Files) == 0 || utf8.RuneCountInString(choice.Text) > draft.MaxText {
				return nil, false, agenttask.ErrInvalid
			}
		}
		newer, err := newestMessages(ctx, tenantID, draft.ConversationID, choice.LastID, 1)
		if err != nil {
			return nil, false, err
		}
		moved = moved || len(newer) > 0
		choices = append(choices, choice)
	}
	if len(choices) == 0 {
		return nil, false, agenttask.ErrInvalid // to send none of them is to reject
	}
	return choices, moved, nil
}

// maxNewer is how many messages that came after a draft the approver reads
// beside it; for more they open the conversation.
const maxNewer = 10

// showNewer adds to the answers an action waits with what the customer had
// written, and what was written since: the approver decides on the
// conversation as it is now.
func showNewer(ctx context.Context, tenantID string, q *agenttask.Question) {
	if q == nil || q.Action == nil {
		return
	}
	for i := range q.Action.Items {
		item := &q.Action.Items[i]
		asked, err := lastAsked(ctx, tenantID, item.ConversationID, item.LastID)
		rows, newerErr := newestMessages(ctx, tenantID, item.ConversationID, item.LastID, maxNewer+1)
		if err := errors.Join(err, newerErr); err != nil {
			log.Printf("[agent-tasks] what is around a draft for %s: %v", item.ConversationID, err)
			return
		}
		if len(asked) > 0 {
			said := itemMessage(asked[0])
			item.Asked = &said
		}
		if len(rows) == 0 {
			continue
		}
		item.LastID = rows[0].ID
		if item.MoreNewer = len(rows) > maxNewer; item.MoreNewer {
			rows = rows[:maxNewer]
		}
		slices.Reverse(rows)
		for _, row := range rows {
			item.Newer = append(item.Newer, itemMessage(row))
		}
	}
}

// lastAsked is what the customer wrote last, up to a message.
func lastAsked(ctx context.Context, tenantID, conversationID, upTo string) (rows []models.Message, err error) {
	conn := db.DB.WithContext(ctx)
	err = conn.Select("id", "sender_name", "content", "content_type").Where("tenant_id = ? AND conversation_id = ? AND sender_type = 'customer'", tenantID, conversationID).
		Where("(sent_at, id) <= (?)", conn.Model(&models.Message{}).Select("sent_at", "id").Where("tenant_id = ? AND conversation_id = ? AND id = ?", tenantID, conversationID, upTo)).
		Order("sent_at DESC, id DESC").Limit(1).Find(&rows).Error
	return rows, err
}

func itemMessage(m models.Message) agenttask.ItemMessage {
	return agenttask.ItemMessage{Sender: m.SenderName, Text: truncateRunes(cmp.Or(saidIn(m), "["+m.ContentType+"]"), 500)}
}

// saidIn is what a person reads in a message. Personal Zalo keeps a link, a
// contact card or a place as Zalo's own object.
func saidIn(m models.Message) string {
	var object struct{ Title, Description, Href string }
	switch {
	case m.ContentType == "text":
		return m.Content
	case m.ContentType == "image" || m.ContentType == "file" || m.ContentType == "video" || !strings.HasPrefix(strings.TrimSpace(m.Content), "{"):
		return inboxText(m)
	}
	_ = json.Unmarshal([]byte(m.Content), &object) // one odd field leaves the others
	said := ""
	for _, part := range []string{object.Title, object.Description, object.Href} {
		if part = strings.TrimSpace(part); part != "" && !strings.HasPrefix(part, "{") && !strings.Contains(said, part) {
			said = strings.TrimSpace(said + " " + part)
		}
	}
	return said
}

const (
	// replyWait is kept back from the time an approval has, to write down
	// what happened.
	replyWait = 3 * time.Second
	replyPoll = 400 * time.Millisecond
)

// carryReplies sends what was approved, and waits a little to say how it went.
// Each conversation gets its message once: the inbox knows the request by the
// approval and the item.
func (a assistantProposals) carryReplies(ctx context.Context, t models.AgentTask, action agenttask.Action) (string, error) {
	if inboxSender == nil {
		return "", notDone("máy chủ chưa bật phần gửi tin.")
	}
	var d repliesProposal
	if err := json.Unmarshal(action.Args, &d); err != nil {
		return "", notStarted(t, err)
	}
	agent, err := agents.GetAnyAgent(ctx, t.TenantID, t.AgentID)
	if err != nil {
		return "", notStarted(t, err)
	}
	sender := cmp.Or(loadAgentTaskUserNames(ctx, []string{t.CreatedBy})[t.CreatedBy], "Nhân viên")
	email, err := userEmail(ctx, t.CreatedBy)
	if err != nil {
		return "", notStarted(t, err)
	}
	lines, edits := make([]string, len(d.Replies)), []string{}
	waiting := map[string]int{} // by request
	for i, draft := range d.Replies {
		// Short, for the agent reads the start of the result: how all of them went.
		name, text := truncateRunes(draft.Name, 40), draft.Text
		if action.Chosen != nil {
			at := slices.IndexFunc(action.Chosen, func(c agenttask.ItemChoice) bool { return c.Key == draft.Key })
			if at < 0 {
				lines[i] = fmt.Sprintf("%s: người duyệt bỏ tin này, không gửi.", name)
				continue
			}
			if text = action.Chosen[at].Text; text != draft.Text {
				edits = append(edits, fmt.Sprintf("Người duyệt đã sửa lời cho %s thành: %s", name, truncateRunes(text, 300)))
			}
		}
		request := action.ID + ":" + draft.Key
		err := a.sendReply(ctx, t, agent, draft, request, sender, text)
		if refused := (agenttask.ProposalRefused{}); errors.As(err, &refused) {
			lines[i] = fmt.Sprintf("%s: chưa gửi, %s", name, refused.Reason)
			continue
		}
		if err != nil { // it may be in the queue all the same
			log.Printf("[agent-tasks] %s: send an approved answer: %v", t.ID, err)
		}
		db.LogActivity(t.TenantID, t.CreatedBy, email, "conversation.reply", "conversation", draft.ConversationID, "Duyệt tin trả lời khách do AI soạn trong việc được giao", "", "agent_task")
		waiting[request] = i
	}
	if len(waiting) == 0 {
		return "", notDone("%s", strings.Join(lines, "\n"))
	}
	requests := make([]string, 0, len(waiting))
	for request := range waiting {
		requests = append(requests, request)
	}
	rows := awaitReplies(ctx, t, requests)
	for request, i := range waiting {
		lines[i] = fmt.Sprintf("%s: %s", truncateRunes(d.Replies[i].Name, 40), replyOutcome(rows[request]))
	}
	return strings.Join(append(lines, edits...), "\n"), nil
}

func (a assistantProposals) sendReply(ctx context.Context, t models.AgentTask, agent agents.Agent, draft replyDraft, request, sender, text string) error {
	var files []inbox.NewFile
	for _, want := range draft.Files {
		file, _, err := openReplyFile(ctx, t, agent, want.ID)
		if err != nil {
			return err
		}
		if customerEmailFileSum(file.Data) != want.SHA256 {
			return notDone("file \"%s\" không còn như lúc soạn.", want.Name)
		}
		files = append(files, file)
	}
	_, err := inboxSender.Send(ctx, inbox.Request{TenantID: t.TenantID, UserID: t.CreatedBy, SenderName: sender,
		ConversationID: draft.ConversationID, ClientID: request, Text: text, Files: files})
	return replyRefusal(err, inbox.Ability{}, "", 0)
}

// awaitReplies follows the requests until each message arrived or did not, or
// there is no time left.
func awaitReplies(ctx context.Context, t models.AgentTask, requests []string) map[string][]models.InboxOutgoing {
	until := time.Now().Add(40 * time.Second)
	if deadline, ok := ctx.Deadline(); ok {
		until = deadline.Add(-replyWait)
	}
	for {
		var rows []models.InboxOutgoing
		err := db.DB.WithContext(ctx).Select("client_id", "kind", "file_name", "status", "error").
			Where("tenant_id = ? AND user_id = ? AND client_id IN ?", t.TenantID, t.CreatedBy, requests).Order("client_id, seq").Find(&rows).Error
		if err != nil {
			log.Printf("[agent-tasks] %s: follow approved answers: %v", t.ID, err)
		}
		going := slices.ContainsFunc(rows, func(row models.InboxOutgoing) bool { return row.Status == inbox.Queued || row.Status == inbox.Sending })
		if err == nil && !going || !time.Now().Add(replyPoll).Before(until) {
			out := map[string][]models.InboxOutgoing{}
			for _, row := range rows {
				out[row.ClientID] = append(out[row.ClientID], row)
			}
			return out
		}
		select {
		case <-ctx.Done():
		case <-time.After(replyPoll):
		}
	}
}

// replyCodes say why a channel did not deliver a message.
var replyCodes = map[string]string{
	inbox.CodeChannelOff:     "kênh đang tắt",
	inbox.CodeGatewayOffline: "kênh đang mất kết nối",
	inbox.CodeExpired:        "chờ gửi quá lâu nên đã dừng",
	inbox.CodeRejected:       "kênh từ chối tin",
	inbox.CodeWindowClosed:   "đã quá thời hạn được nhắn cho khách này",
	inbox.CodeQuota:          "đã hết lượt nhắn cho khách này",
	inbox.CodeFile:           "kênh không nhận loại file này",
	inbox.CodeFileLarge:      "file quá nặng",
	inbox.CodeNoAccess:       "Pancake không nhận token của trang này, chủ workspace cần lưu lại Page access token (Messenger: Chất lượng CSKH › Phân loại › Pancake; Instagram, Shopee: cài đặt kênh ở trang Kênh chat)",
	inbox.CodeNoPermission:   "người giao việc không còn quyền nhắn bằng tài khoản này",
}

// replyOutcome says what became of the messages of one answer.
func replyOutcome(rows []models.InboxOutgoing) string {
	var parts []string
	sent := 0
	for _, row := range rows {
		what := "tin"
		if row.Kind != inbox.Text {
			what = "file " + row.FileName
		}
		switch row.Status {
		case inbox.Sent:
			sent++
		case inbox.Failed:
			parts = append(parts, fmt.Sprintf("%s không gửi được: %s.", what, cmp.Or(replyCodes[row.Error], "kênh báo lỗi")))
		case inbox.Unknown:
			parts = append(parts, what+" chưa rõ đã tới hay chưa: xem trong hội thoại, không soạn lại.")
		default:
			parts = append(parts, what+" đang chờ gửi: hệ thống tự gửi trong 10 phút tới, trạng thái hiện trong hội thoại, không soạn lại.")
		}
	}
	switch {
	case len(rows) == 0:
		return "chưa rõ tin đã tới hay chưa: xem trong hội thoại, không soạn lại."
	case sent == len(rows):
		return "đã gửi."
	case sent > 0:
		return "đã gửi một phần, " + strings.Join(parts, " ")
	}
	return strings.Join(parts, " ")
}
