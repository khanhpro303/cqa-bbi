package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// maxCustomerMessage is what one text message to a Zalo group holds: the OA
// sends a longer one in parts, some of which may not arrive.
const maxCustomerMessage = 1800

// messageProposal is a message to a customer held for approval on the page.
type messageProposal struct {
	// ID is the delivery: the gateway sends one once.
	ID         string `json:"id"`
	CustomerMA string `json:"customer_ma"`
	Customer   string `json:"customer"`
	Chat       string `json:"chat"`
	Text       string `json:"text"`
}

// messageChat is where a message for a customer can go: a group of theirs, or
// the supervisors of a personal Zalo account that only drafts (Internbot).
type messageChat struct {
	customerChat
	oa       *cloudifyorders.Recipient
	personal *cloudifyorders.InternbotDraftRecipient
}

func (c messageChat) draft() bool { return c.personal != nil && !c.personal.CustomerDelivery }

func (c messageChat) hidesPrices() bool {
	return (c.oa != nil && c.oa.HidePrices) || (c.personal != nil && c.personal.HidePrices)
}

// messageChats lists where the notices of a customer's orders go, on every
// kind of Zalo channel.
func (a assistantProposals) messageChats(ctx context.Context, tenantID, customerMA string) ([]messageChat, error) {
	groups, channelsOf, err := customerGroupsOf(ctx, tenantID, customerMA)
	if err != nil {
		return nil, err
	}
	var out []messageChat
	recipients, err := cloudifyorders.ZaloGroupSender{DB: db.DB.WithContext(ctx)}.Recipients(tenantID, customerMA)
	if err != nil {
		return nil, err
	}
	for _, to := range recipients {
		if ch, ok := channelsOf[to.ChannelID]; ok {
			out = append(out, messageChat{customerChat: customerChat{ID: to.GroupID, Name: to.Name, Channel: ch.Name}, oa: &to})
		}
	}
	personal := NewPersonalZaloOrderDraftSender(a.cfg)
	if personal == nil {
		return out, nil
	}
	targets, err := personal.Recipients(ctx, tenantID, customerMA, time.Now())
	if err != nil || len(targets) == 0 {
		return out, err
	}
	ids := make([]string, len(targets))
	for i, to := range targets {
		ids[i] = to.ChannelID
	}
	accounts, err := proposalChannels(ctx, tenantID, ids)
	if err != nil {
		return nil, err
	}
	for _, to := range targets {
		chat := messageChat{customerChat: customerChat{ID: to.ChannelID, Name: "nhóm giám thị", Channel: accounts[to.ChannelID].Name}, personal: &to}
		if to.CustomerDelivery {
			for _, g := range groups {
				if g.ChannelID == to.ChannelID && g.ZaloGroupID == to.GroupID {
					chat.ID, chat.Name = g.ID, g.Name
				}
			}
		}
		out = append(out, chat)
	}
	return out, nil
}

func (a assistantProposals) proposeCustomerMessage(ctx context.Context, t models.AgentTask, data []byte) (agenttask.Proposal, error) {
	var args struct {
		CustomerCode string `json:"customer_code"`
		Group        string `json:"group"`
		Text         string `json:"text"`
	}
	if json.Unmarshal(data, &args) != nil {
		return agenttask.Proposal{}, notDone("tham số không hợp lệ.")
	}
	d := messageProposal{ID: uuid.NewString(), Text: strings.TrimSpace(channels.ZaloPlainText(args.Text))}
	if d.Text == "" || utf8.RuneCountInString(d.Text) > maxCustomerMessage {
		return agenttask.Proposal{}, notDone("cần text, tối đa %d ký tự.", maxCustomerMessage)
	}
	if json.Unmarshal([]byte(d.Text), &map[string]any{}) == nil {
		// The OA takes it for a message of another kind.
		return agenttask.Proposal{}, notDone("text phải là văn bản thường, không phải JSON.")
	}
	customer, err := proposalCustomer(ctx, t.TenantID, args.CustomerCode)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	chats, err := a.messageChats(ctx, t.TenantID, customer.MA)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	chat, err := chooseCustomerChat(chats, func(c messageChat) string { return c.ID }, strings.TrimSpace(args.Group),
		"khách này chưa có nhóm Zalo nào gắn đúng mã khách trong CRM mà bot được gửi tin.")
	if err != nil {
		return agenttask.Proposal{}, err
	}
	d.CustomerMA, d.Customer, d.Chat = customer.MA, proposalCustomerName(customer), chat.ID
	summary := fmt.Sprintf("Gửi tin cho %s vào %s", d.Customer, chat)
	var notes []string
	if chat.draft() {
		summary = fmt.Sprintf("Đưa bản nháp tin cho %s vào %s", d.Customer, chat)
		notes = append(notes, "Kênh này chạy Internbot: tin vào nhóm giám thị, nhân viên ở đó chuyển cho khách.")
	}
	if chat.hidesPrices() {
		notes = append(notes, "Nhóm này có chủ nhóm giữ giá riêng: kiểm tra để tin không lộ giá.")
	}
	return agenttask.Proposal{Args: d, Summary: summary, Text: strings.TrimSpace(strings.Join(notes, "\n") + "\n\n" + d.Text)}, nil
}

var errMessageUnsure = errors.New("chưa rõ tin đã tới nhóm hay chưa. Xem trong nhóm trước khi gửi lại")

func (a assistantProposals) carryCustomerMessage(ctx context.Context, t models.AgentTask, data []byte) (string, error) {
	var d messageProposal
	if err := json.Unmarshal(data, &d); err != nil {
		return "", notStarted(t, err)
	}
	const gone = "bot không còn được gửi tin cho khách này vào nhóm đã chọn."
	chats, err := a.messageChats(ctx, t.TenantID, d.CustomerMA)
	if err != nil {
		return "", notStarted(t, err)
	}
	chat, err := sameCustomerChat(chats, func(c messageChat) string { return c.ID }, d.Chat, gone)
	if err != nil {
		return "", notStarted(t, err)
	}
	if chat.oa != nil {
		err := cloudifyorders.ZaloGroupSender{DB: db.DB}.Send(ctx, t.TenantID, *chat.oa, d.Text)
		if engine.StaffMessageRejected(err) {
			var rejected *channels.ZaloAPIError
			if errors.As(err, &rejected) {
				return "", notDone("Zalo từ chối gửi tin (mã %d).", rejected.Code)
			}
			return "", notDone("kênh Zalo OA cần được kết nối lại. Kết nối xong rồi soạn lại tin.")
		}
		if err != nil {
			log.Printf("[agent-tasks] %s: send an approved message: %v", t.ID, err)
			return "", errMessageUnsure
		}
		return fmt.Sprintf("Đã gửi tin vào %s.", chat), nil
	}
	sender, ok := NewPersonalZaloOrderDraftSender(a.cfg).(cloudifyorders.PersonalNoticeSender)
	if !ok {
		return "", notDone(gone)
	}
	text := d.Text
	if chat.draft() {
		approver := cmp.Or(loadAgentTaskUserNames(ctx, []string{t.CreatedBy})[t.CreatedBy], "Nhân viên")
		text = engine.AssistantMessageDraftText(t.TenantID, d.Customer, approver, d.Text)
	}
	err = sender.SendNotice(ctx, t.TenantID, d.CustomerMA, time.Now(), *chat.personal, personalCampaignDeliveryID(d.ID, chat.personal.GroupID), text)
	var uncertain *cloudifyorders.PersonalNoticeDeliveryUncertain
	switch {
	case err == nil && chat.draft():
		return fmt.Sprintf("Đã đưa bản nháp vào %s. Khách chưa nhận được tin: nhân viên trong nhóm đó phải chuyển cho khách.", chat), nil
	case err == nil:
		return fmt.Sprintf("Đã gửi tin vào %s.", chat), nil
	case errors.Is(err, cloudifyorders.ErrInternbotDraftTargetChanged):
		return "", notDone(gone)
	case errors.Is(err, errPersonalZaloGatewayDisconnected):
		return "", notDone("tài khoản Zalo của kênh đang mất kết nối. Kết nối lại rồi soạn lại tin.")
	case errors.Is(err, cloudifyorders.ErrInternbotDraftDeliveryUnknown), errors.As(err, &uncertain):
		log.Printf("[agent-tasks] %s: send an approved message: %v", t.ID, err)
		return "", errMessageUnsure
	}
	return "", notStarted(t, err)
}
