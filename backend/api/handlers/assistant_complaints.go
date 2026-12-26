package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/agenttask"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// complaintProposal is a complaint held for approval on the page.
type complaintProposal struct {
	// ID is the report's turn: recorded once, however often it is carried out.
	ID         string `json:"id"`
	CustomerMA string `json:"customer_ma"`
	Group      string `json:"group"`
	// Code is the customer the group's cases were filed under.
	Code     string `json:"code"`
	Type     string `json:"type"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Evidence string `json:"evidence,omitempty"`
}

// complaintGroup is a customer's group whose channel records complaints.
type complaintGroup struct {
	customerChat
	channelID, zaloGroupID string
	// code is the customer the group's cases are filed under.
	code string
}

// complaintGroups lists the groups a customer's complaint can be filed under,
// as the bot files one reported in the group (Report.FileUnderGroup).
func complaintGroups(ctx context.Context, tenantID, customerMA string) ([]complaintGroup, error) {
	groups, channels, err := customerGroupsOf(ctx, tenantID, customerMA)
	if err != nil {
		return nil, err
	}
	var out []complaintGroup
	for _, g := range groups {
		ch, ok := channels[g.ChannelID]
		if !ok || !customercases.EnabledFor(ch.Metadata) {
			continue
		}
		// Whoever is not staff writes in a group as its customer, under its
		// first code: that customer's cases are the group's.
		access, err := engine.ResolveZaloGroupAccess(ctx, ch, g.ZaloGroupID, "agent-task")
		if err != nil {
			return nil, err
		}
		if !access.Allowed || access.Internal || len(access.CustomerCodes) == 0 {
			continue
		}
		out = append(out, complaintGroup{customerChat{ID: g.ID, Name: g.Name, Channel: ch.Name}, ch.ID, g.ZaloGroupID, access.CustomerCodes[0]})
	}
	return out, nil
}

// customerGroupsOf lists the CRM groups that hold a customer's full ERP code,
// and their channels that are on.
func customerGroupsOf(ctx context.Context, tenantID, customerMA string) ([]models.CRMGroup, map[string]models.Channel, error) {
	var groups []models.CRMGroup
	if err := cloudifyorders.OrderCustomerGroups(db.DB.WithContext(ctx), tenantID, customerMA).Order("name, id").Find(&groups).Error; err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(groups))
	for i, g := range groups {
		ids[i] = g.ChannelID
	}
	channels, err := proposalChannels(ctx, tenantID, ids)
	return groups, channels, err
}

func (assistantProposals) proposeComplaint(ctx context.Context, t models.AgentTask, data []byte) (agenttask.Proposal, error) {
	var args struct {
		complaintArgs
		Group string `json:"group"`
	}
	if json.Unmarshal(data, &args) != nil {
		return agenttask.Proposal{}, notDone("tham số không hợp lệ.")
	}
	d := complaintProposal{ID: uuid.NewString(), Type: customercases.ValidType(args.Type), Severity: customercases.ValidSeverity(args.Severity),
		Title: strings.TrimSpace(args.Title), Detail: strings.TrimSpace(args.Detail), Evidence: strings.TrimSpace(args.Evidence)}
	// As much as a case keeps, and a title short enough to be kept as it is.
	if d.Title == "" || d.Detail == "" || utf8.RuneCountInString(d.Title) > 120 || utf8.RuneCountInString(d.Detail) > 4000 || utf8.RuneCountInString(d.Evidence) > 1000 {
		return agenttask.Proposal{}, notDone("cần title (tối đa 120 ký tự) và detail (tối đa 4000 ký tự); evidence tối đa 1000 ký tự.")
	}
	customer, err := proposalCustomer(ctx, t.TenantID, args.CustomerCode)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	groups, err := complaintGroups(ctx, t.TenantID, customer.MA)
	if err != nil {
		return agenttask.Proposal{}, err
	}
	group, err := chooseCustomerChat(groups, func(g complaintGroup) string { return g.ID }, strings.TrimSpace(args.Group),
		"khách này chưa có nhóm Zalo nào gắn đúng mã khách trong CRM và bật ghi nhận khiếu nại trên kênh.")
	if err != nil {
		return agenttask.Proposal{}, err
	}
	d.CustomerMA, d.Group, d.Code = customer.MA, group.ID, group.code
	var b strings.Builder
	fmt.Fprintf(&b, "Nhóm: %s\n", group)
	if !strings.EqualFold(group.code, customer.MA) {
		fmt.Fprintf(&b, "Hồ sơ nằm dưới mã chính của nhóm: %s\n", group.code)
	}
	fmt.Fprintf(&b, "Loại: %s · Mức độ: %s\n\n%s", customercases.TypeLabel(d.Type), severityName(d.Severity), d.Detail)
	if d.Evidence != "" {
		fmt.Fprintf(&b, "\n\nLời khách: %s", d.Evidence)
	}
	return agenttask.Proposal{Args: d, Summary: fmt.Sprintf("Ghi nhận khiếu nại của %s: %s", proposalCustomerName(customer), d.Title), Text: b.String()}, nil
}

func severityName(severity string) string {
	switch severity {
	case "high":
		return "cao"
	case "low":
		return "thấp"
	}
	return "vừa"
}

func (assistantProposals) carryComplaint(ctx context.Context, t models.AgentTask, data []byte) (string, error) {
	var d complaintProposal
	if err := json.Unmarshal(data, &d); err != nil {
		return "", notStarted(t, err)
	}
	groups, err := complaintGroups(ctx, t.TenantID, d.CustomerMA)
	if err != nil {
		return "", notStarted(t, err)
	}
	group, err := sameCustomerChat(groups, func(g complaintGroup) string { return g.ID }, d.Group, "nhóm đã chọn không còn ghi nhận khiếu nại của khách này.")
	if err == nil && group.code != d.Code {
		err = notDone("mã khách chính của nhóm đã đổi từ lúc soạn. Soạn lại khiếu nại.")
	}
	if err != nil {
		return "", notStarted(t, err)
	}
	reporter := cmp.Or(loadAgentTaskUserNames(ctx, []string{t.CreatedBy})[t.CreatedBy], "Nhân viên")
	out, err := recordComplaint(ctx, customercases.Report{
		TenantID: t.TenantID, ChannelID: group.channelID, SubjectType: "group", SubjectID: group.zaloGroupID, ZaloGroupID: group.zaloGroupID,
		ChatGroup: group.Name, CustomerName: group.Name, CustomerCode: group.code, MatchCustomerOnly: true,
		ReporterName: reporter, Source: customercases.SourceBot, TurnID: d.ID, Retry: true,
		Type: d.Type, Severity: d.Severity, Title: d.Title, Detail: d.Detail, Evidence: d.Evidence,
	})
	if err != nil {
		log.Printf("[agent-tasks] %s: record an approved complaint: %v", t.ID, err)
		return "", errors.New("chưa rõ khiếu nại đã được lưu hay chưa. Kiểm tra ở mục Khiếu nại trước khi soạn lại")
	}
	done := map[string]string{
		customercases.ActionFollowup: "Đã thêm vào khiếu nại đang xử lý",
		customercases.ActionReopened: "Đã mở lại khiếu nại cũ",
	}[out.Action]
	outcome := fmt.Sprintf("%s %s ở nhóm %s.", cmp.Or(done, "Đã ghi nhận khiếu nại mới"), out.Case.DisplayRef(), group)
	switch {
	case out.StaffNotified && out.DeliveryStatus == "suppressed":
		return outcome + " Nhân viên phụ trách vừa được báo về khiếu nại này nên lần này không báo lại.", nil
	case out.StaffNotified:
		return outcome + " Nhân viên phụ trách đã được báo.", nil
	}
	return outcome + " Chưa báo được nhân viên phụ trách: người giao việc cần báo trực tiếp.", nil
}
