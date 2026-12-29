package handlers

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/inbox"
)

// Which Zalo a conversation is on, and the same group on the member's other
// ones. Who may write with an account is package inbox's question.

// inboxAccount is whose Zalo a conversation is on, for its row in the list.
type inboxAccount struct {
	Account      string `json:"account,omitempty"`
	AccountOwner string `json:"account_owner,omitempty"` // a colleague's name
}

func inboxAccounts(ctx context.Context, userID string, channels map[string]models.Channel) (map[string]inboxAccount, error) {
	accounts, owners := map[string]inboxAccount{}, map[string]string{}
	for id, channel := range channels {
		account, ownerID, err := inbox.AccountFor(db.DB.WithContext(ctx), channel, userID)
		if err != nil {
			return nil, err
		}
		if accounts[id] = (inboxAccount{Account: account}); account == inbox.AccountStaff && ownerID != "" {
			owners[id] = ownerID
		}
	}
	var ids []string
	for _, ownerID := range owners {
		ids = append(ids, ownerID)
	}
	names := loadAgentTaskUserNames(ctx, ids)
	for id, ownerID := range owners {
		accounts[id] = inboxAccount{Account: accounts[id].Account, AccountOwner: names[ownerID]}
	}
	return accounts, nil
}

// inboxAccountRefusals are words for the reasons that are about whose Zalo it
// is. The other ones can pass, and are told when the message is sent.
var inboxAccountRefusals = map[string]string{
	inbox.ReasonCompanyAccount: "Hội thoại này nằm trên Zalo công ty. Người đang chat chưa có quyền Nhắn bằng Zalo công ty; quản trị viên bật quyền này ở trang Người dùng.",
	inbox.ReasonStaffAccount:   "Hội thoại này nằm trên Zalo riêng của một nhân viên khác, chỉ người đó nhắn được.",
}

// loadAppPageAccount adds to a conversation whose Zalo it is on now, and why
// the member cannot write there.
func loadAppPageAccount(ctx context.Context, call appPageCall) error {
	var conversation models.Conversation
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", call.ID, call.Person.tenantID).Take(&conversation).Error; err != nil {
		return err
	}
	able := inboxAbility(ctx, call.Person, conversation)
	call.Row["account"], call.Row["cannot_send"] = able.Account, able.Reason
	return nil
}

// ListConversationAccounts lists the conversation's Zalo group as the member's
// other accounts have it. Zalo gives every account an ID of its own for a
// group, and so CQA keeps a conversation per account: changing the account one
// writes with is going to the other conversation. Only those the member may
// write in are listed. A chat with one customer has none: nothing kept here tells
// that two accounts talk to the same person.
func ListConversationAccounts(c *gin.Context) {
	ctx, person := c.Request.Context(), requestPerson(c)
	conn := db.DB.WithContext(ctx)
	var conversation models.Conversation
	err := conn.Where("id = ? AND tenant_id = ?", c.Param("conversationId"), person.tenantID).Take(&conversation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = inbox.ErrNotFound
	}
	if err != nil {
		inboxFail(c, err)
		return
	}
	accounts, err := conversationAccounts(ctx, conn, person, conversation)
	if err != nil {
		inboxFail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"accounts": accounts})
}

type conversationAccount struct {
	ConversationID string `json:"conversation_id"`
	ChannelID      string `json:"channel_id"`
	SenderName     string `json:"sender_name"`
	Account        string `json:"account"`
}

func conversationAccounts(ctx context.Context, conn *gorm.DB, person workspacePerson, conversation models.Conversation) ([]conversationAccount, error) {
	accounts := []conversationAccount{}
	groupID, group := strings.CutPrefix(conversation.ExternalConversationID, personalZaloGroupConversationPrefix)
	if !group || inboxSender == nil {
		return accounts, nil
	}
	var channels []models.Channel
	if err := conn.Where("tenant_id = ? AND channel_type = ?", person.tenantID, "personal_zalo_import").Order("name, id").Find(&channels).Error; err != nil {
		return nil, err
	}
	at := slices.IndexFunc(channels, func(channel models.Channel) bool { return channel.ID == conversation.ChannelID })
	if at < 0 {
		return accounts, nil
	}
	roster, err := loadPersonalZaloInternbotRoster(conn, channels[at])
	if err != nil {
		return nil, err
	}
	// The one ID that every account sees; the gateway may not have read it yet.
	here, _ := roster.find(groupID)
	if here.GlobalID == "" {
		return accounts, nil
	}
	for i, channel := range channels {
		if i == at || !channel.IsActive {
			continue
		}
		if account, _, err := inbox.AccountFor(conn, channel, person.userID); err != nil {
			return nil, err
		} else if account == inbox.AccountStaff {
			continue
		}
		roster, err := loadPersonalZaloInternbotRoster(conn, channel)
		if err != nil {
			return nil, err
		}
		there := slices.IndexFunc(roster.Groups, func(group personalZaloInternbotGroup) bool { return group.GlobalID == here.GlobalID })
		if there < 0 {
			continue
		}
		var twin models.Conversation
		if err := conn.Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?", person.tenantID, channel.ID,
			personalZaloGroupConversationPrefix+roster.Groups[there].ID).Limit(1).Find(&twin).Error; err != nil {
			return nil, err
		}
		if twin.ID == "" {
			continue // nobody wrote there since the account was connected
		}
		if able := inboxAbility(ctx, person, twin); able.Allowed {
			accounts = append(accounts, conversationAccount{ConversationID: twin.ID, ChannelID: channel.ID, SenderName: able.SenderName, Account: able.Account})
		}
	}
	return accounts, nil
}
