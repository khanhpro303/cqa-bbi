package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// assistantProposals prepares what an agent or a personal assistant proposes in
// given work (an order, a complaint, a message to a customer), and does it once
// the person it works for approved it on the app. Each goes the way the app already has for it:
// order drafts, complaint cases, the senders of order notices.
type assistantProposals struct{ cfg *config.Config }

// AssistantProposals serves the proposing tools of given work.
func AssistantProposals(cfg *config.Config) agenttask.Proposer { return assistantProposals{cfg} }

func (a assistantProposals) Propose(ctx context.Context, t models.AgentTask, tool string, args map[string]json.RawMessage) (agenttask.Proposal, error) {
	if err := mayPropose(ctx, t, tool); err != nil {
		return agenttask.Proposal{}, err
	}
	data, err := json.Marshal(args)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	switch tool {
	case agents.ToolProposeOrder:
		return a.proposeOrder(ctx, t, data)
	case agents.ToolProposeComplaint:
		return a.proposeComplaint(ctx, t, data)
	case agents.ToolProposeCustomerMessage:
		return a.proposeCustomerMessage(ctx, t, data)
	case agents.ToolEmailCustomer:
		return a.proposeCustomerEmail(ctx, t, data)
	case agents.ToolProposeReply:
		return a.proposeReplies(ctx, t, args)
	}
	return agenttask.Proposal{}, fmt.Errorf("unknown tool %s", tool)
}

func (a assistantProposals) Carry(ctx context.Context, t models.AgentTask, action agenttask.Action) (string, error) {
	if err := mayPropose(ctx, t, action.Tool); err != nil {
		return "", notStarted(t, err)
	}
	switch action.Tool {
	case agents.ToolProposeOrder:
		return a.carryOrder(ctx, t, action.Args)
	case agents.ToolProposeComplaint:
		return a.carryComplaint(ctx, t, action.Args)
	case agents.ToolProposeCustomerMessage:
		return a.carryCustomerMessage(ctx, t, action.Args)
	case agents.ToolEmailCustomer:
		return a.carryCustomerEmail(ctx, t, action.Args)
	case agents.ToolProposeReply:
		return a.carryReplies(ctx, t, action)
	}
	return "", notStarted(t, fmt.Errorf("unknown tool %s", action.Tool))
}

// notDone is a change that is not made, and why.
func notDone(format string, args ...any) error {
	return agenttask.ProposalRefused{Reason: fmt.Sprintf(format, args...)}
}

// notStarted is err for a change of which nothing was done yet: its reason
// when there is one to tell, else that it could not be checked.
func notStarted(t models.AgentTask, err error) error {
	var refused agenttask.ProposalRefused
	if errors.As(err, &refused) {
		return refused
	}
	log.Printf("[agent-tasks] %s: carry out what was approved: %v", t.ID, err)
	return notDone("lúc này chưa kiểm tra được dữ liệu, chưa có gì được ghi hay gửi. Soạn lại sau ít phút.")
}

// mayPropose checks that the person who gave the work, in whose name the
// change is made, still holds the rights the tool takes.
func mayPropose(ctx context.Context, t models.AgentTask, tool string) error {
	person, err := agentTaskPerson(ctx, t.TenantID, t.CreatedBy)
	if err != nil {
		return err
	}
	if len(agents.ToolsFor([]string{tool}, person.may)) == 0 {
		return notDone("người giao việc không có quyền làm việc này trên app.")
	}
	return nil
}

// proposalCustomer finds the one ERP customer of a code. raw is the short code
// ("S001"), or the ERP's full one ("S001 - Name") when customers share the
// short one.
func proposalCustomer(ctx context.Context, tenantID, raw string) (models.CachedCustomer, error) {
	customer, _, err := findProposalCustomer(ctx, tenantID, raw)
	return customer, err
}

// findProposalCustomer also says whether other customers share the short code.
func findProposalCustomer(ctx context.Context, tenantID, raw string) (customer models.CachedCustomer, shared bool, err error) {
	raw = strings.TrimSpace(raw)
	code := leadingCustomerCode(raw)
	if code == "" {
		return customer, false, notDone("cần customer_code: mã khách hàng trên ERP.")
	}
	like := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(code) + " - %"
	var rows, found []models.CachedCustomer
	if err := db.DB.WithContext(ctx).Select("ma", "ho_va_ten", "email").Where("tenant_id = ? AND (ma = ? OR ma LIKE ? ESCAPE '!')", tenantID, code, like).
		Order("ma").Find(&rows).Error; err != nil {
		return customer, false, err
	}
	var names []string
	for _, row := range rows {
		if row.MA = strings.TrimSpace(row.MA); !strings.EqualFold(leadingCustomerCode(row.MA), code) {
			continue
		}
		if code != raw && strings.EqualFold(row.MA, raw) {
			customer = row
		}
		found, names = append(found, row), append(names, row.MA)
	}
	switch {
	case len(found) == 0:
		return customer, false, notDone("không tìm thấy khách hàng có mã %s trên ERP.", code)
	case len(found) == 1:
		return found[0], false, nil
	case customer.MA != "":
		return customer, true, nil
	}
	return customer, true, notDone("mã %s khớp nhiều khách trên ERP: %s. Truyền nguyên mã đầy đủ của đúng một khách; chưa rõ thì hỏi người giao việc.", code, strings.Join(names, "; "))
}

// proposalCustomerName is the customer as people read it.
func proposalCustomerName(c models.CachedCustomer) string {
	return customerText(leadingCustomerCode(c.MA), strings.TrimSpace(c.HO_VA_TEN))
}

// customerChat is a place where a customer is served on Zalo.
type customerChat struct{ ID, Name, Channel string }

func (c customerChat) String() string { return fmt.Sprintf("%s (kênh %s)", c.Name, c.Channel) }

// chooseCustomerChat picks the chat with id, or the only one there is.
func chooseCustomerChat[C fmt.Stringer](chats []C, idOf func(C) string, id, none string) (C, error) {
	var zero C
	if len(chats) == 0 {
		return zero, notDone("%s", none)
	}
	if len(chats) == 1 && id == "" {
		return chats[0], nil
	}
	names := make([]string, len(chats))
	for i, c := range chats {
		if idOf(c) == id {
			return c, nil
		}
		names[i] = fmt.Sprintf("%s: group=%s", c, idOf(c))
	}
	return zero, notDone("khách này có các nhóm sau, gọi lại với group là mã của đúng một nhóm; chưa rõ thì hỏi người giao việc. %s", strings.Join(names, "; "))
}

// sameCustomerChat is the chat a draft was approved for, while it still serves
// the customer.
func sameCustomerChat[C any](chats []C, idOf func(C) string, id, gone string) (C, error) {
	for _, c := range chats {
		if idOf(c) == id {
			return c, nil
		}
	}
	var zero C
	return zero, notDone("%s", gone)
}

// proposalChannels maps the tenant's active channels among ids.
func proposalChannels(ctx context.Context, tenantID string, ids []string) (map[string]models.Channel, error) {
	var rows []models.Channel
	err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id IN ? AND is_active = ?", tenantID, ids, true).Find(&rows).Error
	out := make(map[string]models.Channel, len(rows))
	for _, ch := range rows {
		out[ch.ID] = ch
	}
	return out, err
}
