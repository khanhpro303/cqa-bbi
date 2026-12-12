package handlers

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/casework"
)

func dongNghiepGroupInstruction(text, previous string) (string, string) {
	var details []string
	for _, line := range strings.Split(text, "\n") {
		command := strings.TrimSpace(line)
		lower := strings.ToLower(command)
		switch {
		case lower == "gửi riêng":
			previous = ""
		case strings.HasPrefix(lower, "gửi vào nhóm:"):
			previous = strings.TrimSpace(strings.SplitN(command, ":", 2)[1])
		default:
			details = append(details, line)
		}
	}
	return strings.TrimSpace(strings.Join(details, "\n")), previous
}

func selectDongNghiepGroup(ctx context.Context, tenantID, actorID string, draft dongNghiepDraft) (casework.ManagedWorkGroupDeliveryDestination, map[string]casework.ManagedGroupAssignee, string) {
	var selected casework.ManagedWorkGroupDeliveryDestination
	assignees := make(map[string]casework.ManagedGroupAssignee, len(draft.ExpectedWhitelistUsers))
	groups, err := casework.ListManagedWorkDeliveryGroups(ctx, tenantID, actorID)
	if err != nil {
		return selected, nil, "Chưa kiểm tra được nhóm. Bạn thử lại hoặc nhắn “gửi riêng” nhé."
	}
	chosen := ""
	for _, group := range groups {
		if !strings.EqualFold(strings.TrimSpace(group.Name), draft.GroupRequested) {
			continue
		}
		if chosen != "" {
			return selected, nil, "Có nhiều nhóm cùng tên. Bạn chọn nhóm khi tạo thẻ trên Kanban hoặc nhắn “gửi riêng” nhé."
		}
		chosen = group.ID
	}
	if chosen == "" {
		return selected, nil, "Mình chưa tìm thấy nhóm nội bộ được phép. Bạn kiểm tra tên nhóm hoặc nhắn “gửi riêng” nhé."
	}
	for _, userID := range draft.ExpectedWhitelistUsers {
		fresh, err := casework.ManagedWorkGroupDestination(ctx, tenantID, chosen, actorID, userID, "")
		if err != nil || (selected.CRMGroupID != "" && (selected.ZaloGroupID != fresh.ZaloGroupID || selected.Channel.ID != fresh.Channel.ID)) {
			return selected, nil, "Chưa xác minh được tất cả người nhận trong nhóm đó. Bạn chọn nhóm khác hoặc nhắn “gửi riêng” nhé."
		}
		assignees[userID] = casework.ManagedGroupAssignee{WhitelistID: fresh.WhitelistID, ZaloUserID: fresh.MentionUserID}
		selected = fresh
	}
	if selected.CRMGroupID == "" {
		return selected, nil, "Bạn chọn lại người nhận rồi thử gửi vào nhóm nhé."
	}
	return selected, assignees, ""
}
