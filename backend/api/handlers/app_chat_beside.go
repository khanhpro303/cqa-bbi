package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/realtime"
)

// A chat of the in-app chat can be opened beside a customer conversation on the
// Messages page: the member asks there, or gives an agent work, while they go
// on answering the customer. It is a chat like any other, private to them; the
// model is told which conversation it is about and reads it with the tool the
// member's rights give it.

const appChatAnchorRunes = 1000

// checkConversation reads that the question may start a chat where it says.
func (in *appChatAsk) checkConversation(ctx context.Context, person workspacePerson) error {
	if in.ConversationID == "" {
		in.AnchorMessageID = ""
		return nil
	}
	if !person.may(models.PermMessages, "r") {
		return appchat.ErrNotFound
	}
	conn := db.DB.WithContext(ctx)
	err := conn.Select("id").Where("id = ? AND tenant_id = ?", in.ConversationID, person.tenantID).Take(&models.Conversation{}).Error
	if err == nil && in.AnchorMessageID != "" {
		err = conn.Select("id").Where("id = ? AND conversation_id = ?", in.AnchorMessageID, in.ConversationID).Take(&models.Message{}).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return appchat.ErrNotFound
	}
	return err
}

// appChatBesideNote tells the model which conversation the chat is beside, ""
// when it is beside none or the member may no longer read it.
func appChatBesideNote(ctx context.Context, person workspacePerson, chat models.AppChat) (string, error) {
	if chat.ConversationID == "" || !person.may(models.PermMessages, "r") {
		return "", nil
	}
	conn := db.DB.WithContext(ctx)
	var conversation models.Conversation
	err := conn.Preload("Channel").Where("id = ? AND tenant_id = ?", chat.ConversationID, chat.TenantID).Take(&conversation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var b strings.Builder
	kind := "chat riêng"
	if strings.HasPrefix(conversation.ExternalConversationID, "group:") {
		kind = "nhóm"
	}
	fmt.Fprintf(&b, "<hoi_thoai_dang_mo>\nconversation_id: %s\nKênh: %s (%s, %s)\nTên: %s", conversation.ID,
		engine.UntrustedText(conversation.Channel.Name), conversation.Channel.ChannelType, kind, engine.UntrustedText(conversation.CustomerName))
	if chat.AnchorMessageID != "" {
		var anchor models.Message
		err := conn.Where("id = ? AND conversation_id = ?", chat.AnchorMessageID, conversation.ID).Take(&anchor).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", err
		}
		if err == nil {
			text := []rune(anchor.Content)
			if len(text) > appChatAnchorRunes {
				text = append(text[:appChatAnchorRunes], '…')
			}
			fmt.Fprintf(&b, "\nMở luồng từ tin nhắn (message_id %s) lúc %s của %s, loại %s: %s", anchor.ID,
				anchor.SentAt.In(tenantLocation(chat.TenantID)).Format("15:04 02/01/2006"), engine.UntrustedText(anchor.SenderName), anchor.ContentType, engine.UntrustedText(string(text)))
		}
	}
	b.WriteString("\n</hoi_thoai_dang_mo>")
	return b.String(), nil
}

// noConversation is what the model passes for work that is not about the
// conversation the chat is beside.
const noConversation = "none"

// describeWorkConversation adds to a tool that gives work which conversation
// the work is about.
func describeWorkConversation(schema map[string]any) {
	schemaObject(schema["properties"])["conversation_id"] = gin.H{"type": "string",
		"description": "Hội thoại khách mà việc này xử lý (conversation_id trong <hoi_thoai_dang_mo> hoặc trong kết quả cqa_list_conversations, cqa_search_messages). Agent nhận việc đọc được hội thoại đó và soạn được tin trả lời để người dùng duyệt, nhưng việc như vậy không tìm được trên web. " +
			"Để trống thì theo hội thoại đang mở, nếu có; riêng việc tới được agent hay trợ lý có công cụ tra web thì phải ghi rõ. Việc không cần tới hội thoại đang mở thì truyền \"" + noConversation + "\"."}
}

// appChatWorkConversation is the conversation work given to worker in a chat is
// about: the one named, or else the one the chat is beside. The zero one is none.
func appChatWorkConversation(ctx context.Context, person workspacePerson, chatID, named string, worker appchat.Mention) (models.Conversation, error) {
	named = strings.TrimSpace(named)
	if named == noConversation {
		return models.Conversation{}, nil
	}
	if named != "" {
		return conversationToGive(ctx, person, named)
	}
	var chat models.AppChat
	err := db.DB.WithContext(ctx).Select("conversation_id").Where("id = ? AND tenant_id = ? AND user_id = ?", chatID, person.tenantID, person.userID).Limit(1).Find(&chat).Error
	if err != nil || chat.ConversationID == "" {
		return models.Conversation{}, err
	}
	conversation, err := conversationToGive(ctx, person, chat.ConversationID)
	if errors.Is(err, errNoConversation) { // gone, or no longer theirs to read
		return models.Conversation{}, nil
	}
	if err != nil {
		return models.Conversation{}, err
	}
	owner := ""
	if worker.Personal {
		owner = person.userID
	}
	team, err := agents.ListAgentsOf(ctx, person.tenantID, owner)
	if err != nil {
		return models.Conversation{}, err
	}
	if searchesWeb(team, worker.ID) {
		// Work about a customer may not go to the web, which this one could be
		// for: the model says which it is.
		return models.Conversation{}, assistantRefusal{"which_conversation", "Agent này (hoặc agent được nó giao việc) có công cụ tra web, mà việc gắn với hội thoại khách thì không ra web được. " +
			"Việc cần đọc hay trả lời hội thoại đang mở thì gọi lại với conversation_id \"" + conversation.ID + "\". Việc cần tra web thì gọi lại với conversation_id \"" + noConversation + "\"."}
	}
	return conversation, nil
}

// searchesWeb reports whether the agent id of team, or one its work can reach,
// reads the web.
func searchesWeb(team []agents.Agent, id string) bool {
	reached := []string{id}
	for i := 0; i < len(reached); i++ {
		at := slices.IndexFunc(team, func(agent agents.Agent) bool { return agent.ID == reached[i] && agent.CanRunTasks() })
		if at < 0 {
			continue
		}
		if slices.Contains(team[at].Tools, agents.ToolSearchWeb) {
			return true
		}
		for _, mate := range team[at].Options.Delegates {
			if !slices.Contains(reached, mate) {
				reached = append(reached, mate)
			}
		}
	}
	return false
}

// addConversation names on a card the conversation of the work it gives.
func (c *appChatCard) addConversation(conversation models.Conversation) {
	if conversation.ID != "" {
		c.add("conversation", fmt.Sprintf("%s (%s)", conversationTitle(conversation), engine.UntrustedText(conversation.Channel.Name)))
	}
}

// appChatBesideChanged tells the open Messages pages that a chat beside a
// conversation is at something else now.
func appChatBesideChanged(ctx context.Context, chat models.AppChat) {
	if chat.ConversationID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	realtime.Publish(ctx, chat.TenantID, realtime.EventInboxThreadsUpdated)
}

// appChatBesideChangedBy is appChatBesideChanged for a chat known by its ID.
func appChatBesideChangedBy(ctx context.Context, tenantID, chatID string) {
	var chat models.AppChat
	err := db.DB.WithContext(context.WithoutCancel(ctx)).Select("id", "tenant_id", "conversation_id").Where("id = ? AND tenant_id = ?", chatID, tenantID).Limit(1).Find(&chat).Error
	if err != nil {
		log.Printf("[app-chat] %s: tell the Messages page: %v", chatID, err)
	}
	appChatBesideChanged(ctx, chat)
}

type appChatJSON struct {
	models.AppChat
	ConversationName string `json:"conversation_name,omitempty"`
}

// appChatViews are chats for the page, with the names of their conversations.
func appChatViews(ctx context.Context, chats ...models.AppChat) []appChatJSON {
	views, ids := make([]appChatJSON, len(chats)), []string{}
	for i, chat := range chats {
		if views[i].AppChat = chat; chat.ConversationID != "" {
			ids = append(ids, chat.ConversationID)
		}
	}
	if len(ids) == 0 {
		return views
	}
	var conversations []models.Conversation
	if err := db.DB.WithContext(ctx).Select("id", "customer_name").Where("tenant_id = ? AND id IN ?", chats[0].TenantID, ids).Find(&conversations).Error; err != nil {
		log.Printf("[app-chat] names of conversations: %v", err)
	}
	for _, conversation := range conversations {
		for i := range views {
			if views[i].ConversationID == conversation.ID {
				views[i].ConversationName = conversation.CustomerName
			}
		}
	}
	return views
}
