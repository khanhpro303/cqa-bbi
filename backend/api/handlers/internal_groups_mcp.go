package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/engine"
)

// One answer of internal_work_groups: this many groups by name, employees only
// when the question narrows it to a few groups.
const (
	internalGroupsMax       = 30
	internalGroupDetailsMax = 5
	internalGroupMembersMax = 50
)

// internalGroupMCPTools come with a staff member's own chat with the bot
// (agents.Selection.ApplyTo). Nobody ticks them for an agent.
func internalGroupMCPTools() []erpMCPTool {
	return []erpMCPTool{
		dongNghiepMCPTool(agents.ToolInternalGroups,
			toolWords(engine.PromptToolStaffGroups, nil),
			nil, map[string]any{
				"query": dongNghiepField("string", "Tên nhóm hoặc một phần tên. Để trống để xem danh sách nhóm; có tên thì kết quả kèm nhân viên trong nhóm."),
			}),
		dongNghiepMCPTool(agents.ToolInternalNoticeDraft,
			toolWords(engine.PromptToolNoticeDraft, nil),
			[]string{"group", "text"}, map[string]any{
				"group": dongNghiepField("string", "Tên nhóm như người nhắn viết, hoặc id trong groups của lần soạn trước."),
				"text":  dongNghiepField("string", "Nội dung báo cho cả nhóm, giữ nguyên giờ, ngày, số liệu người nhắn đưa. Hệ thống tự thêm tên người gửi ở đầu tin."),
			}),
		dongNghiepMCPTool(agents.ToolInternalNoticeSend,
			toolWords(engine.PromptToolNoticeSend, nil),
			nil, map[string]any{
				"notice_id": dongNghiepField("string", "notice_id của lần soạn gần nhất. Không còn thấy trong hội thoại thì để trống: kết quả trả lại các tin đang chờ để đối chiếu, hoặc tin vừa gửi gần đây."),
			}),
	}
}

func isInternalGroupMCPTool(name string) bool {
	return name == agents.ToolInternalGroups || slices.Contains(agents.InternalNoticeTools, name)
}

// internalGroupMCPCaller is the staff member the turn was signed for, if they
// still are and, on personal Zalo, their chat is still approved.
func internalGroupMCPCaller(ctx context.Context, tenantID, agentType string, permission *engine.GroupPermissionContext) (internalNoticeCaller, bool) {
	channel, userID, ok := staffInboxMCPScope(ctx, tenantID, agentType, permission)
	if !ok || userID != permission.StaffUserID {
		return internalNoticeCaller{}, false
	}
	caller := internalNoticeCaller{dongNghiepCaller: dongNghiepCaller{scope: dongNghiepScope{channel: channel}, userID: userID,
		sender: permission.ZaloUserID, turnID: permission.InternalWorkTurnID, retry: permission.Retry}, turnAt: permission.InternalWorkTurnAt}
	return caller, ensureDongNghiepCaller(ctx, caller.dongNghiepCaller, dongNghiepClock()) == nil
}

// noticeRefusal is why the caller may not post to a whole group, as a tool
// error, or empty for an owner or admin in a chat that Đồng nghiệp serves.
func (c internalNoticeCaller) noticeRefusal(ctx context.Context, permission *engine.GroupPermissionContext) string {
	admin, err := casework.ManagedAdmin(ctx, c.scope.channel.TenantID, c.userID)
	if err == nil && !admin {
		return `{"error":"owner_or_admin_only","message":"Chỉ chủ đơn vị và quản trị viên nhờ gửi tin chung vào nhóm được."}`
	}
	if err == nil && c.servedByDongNghiep(ctx, permission) {
		return ""
	}
	return `{"error":"forbidden_token"}`
}

func (c internalNoticeCaller) servedByDongNghiep(ctx context.Context, permission *engine.GroupPermissionContext) bool {
	scope, enabled, err := dongNghiepScopeForChannel(ctx, c.scope.channel)
	return err == nil && enabled && scope.agent.Key == permission.AgentKey
}

func visibleInternalGroupMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if turn.permissions == nil {
		return nil
	}
	tools := turn.filter(internalGroupMCPTools())
	if len(tools) == 0 {
		return nil
	}
	caller, ok := internalGroupMCPCaller(ctx, tenantID, agentType, turn.permissions)
	if !ok {
		return nil
	}
	isNotice := func(tool erpMCPTool) bool { return tool.Name != agents.ToolInternalGroups }
	if slices.ContainsFunc(tools, isNotice) && caller.noticeRefusal(ctx, turn.permissions) != "" {
		return slices.DeleteFunc(tools, isNotice)
	}
	return tools
}

func handleInternalGroupMCPTool(ctx context.Context, tenantID, agentType string,
	permission *engine.GroupPermissionContext, name string, raw map[string]json.RawMessage) gin.H {
	if permission == nil || !permission.ToolAllowed(name) {
		return erpMCPResult([]byte(`{"error":"forbidden_token"}`), true)
	}
	caller, ok := internalGroupMCPCaller(ctx, tenantID, agentType, permission)
	if !ok {
		return erpMCPResult([]byte(`{"error":"forbidden_token"}`), true)
	}
	if name != agents.ToolInternalGroups {
		if refusal := caller.noticeRefusal(ctx, permission); refusal != "" {
			return erpMCPResult([]byte(refusal), true)
		}
	}
	values := map[string]string{}
	for _, key := range []string{"query", "group", "text", "notice_id"} {
		value, err := mcpString(raw, key, false)
		if err != nil {
			return dongNghiepMCPResult(nil, casework.ErrManagedInvalid)
		}
		values[key] = value
	}
	switch name {
	case agents.ToolInternalNoticeDraft:
		return dongNghiepMCPResult(draftInternalNotice(ctx, caller, values["group"], values["text"]))
	case agents.ToolInternalNoticeSend:
		return dongNghiepMCPResult(sendInternalNotice(ctx, caller, values["notice_id"]))
	}
	return dongNghiepMCPResult(findInternalGroups(ctx, caller, permission, values["query"]))
}

// internalGroupProblems says why an internal group cannot be used yet, to the
// owner or admin who can fix it.
var internalGroupProblems = map[string]string{
	casework.InternalGroupChannelOff:   "kênh Zalo của nhóm đang tắt",
	casework.InternalGroupNoZalo:       "chưa liên kết với nhóm Zalo nào",
	casework.InternalGroupHasCustomers: "nhóm có gắn mã khách hàng nên không được coi là nhóm nội bộ",
	casework.InternalGroupDuplicate:    "nhóm Zalo này đang được tạo hai lần trong CRM",
	casework.InternalGroupNoEmployees:  "chưa thêm nhân viên vào nhóm trong CRM",
	casework.InternalGroupNotLinked:    "có nhân viên trong nhóm chưa liên kết Zalo với tài khoản CQA",
	casework.InternalGroupNotConfirmed: "nhóm chưa được xác nhận là chỉ có nhân viên trong phần cài đặt kênh",
}

func internalGroupProblemText(code string) string {
	return cmp.Or(internalGroupProblems[code], "nhóm chưa đủ điều kiện, cần xem lại nhóm và nhân viên trong CRM")
}

// findInternalGroups is what the sender may know of the staff's own groups.
// They see the groups they may send work to, an owner or admin all of them.
// What can be done with a group is told only to a turn that can do it.
func findInternalGroups(ctx context.Context, caller internalNoticeCaller, permission *engine.GroupPermissionContext, query string) (gin.H, error) {
	tenantID := caller.scope.channel.TenantID
	groups, err := casework.ListInternalGroups(ctx, tenantID, caller.userID)
	if err != nil {
		return nil, err
	}
	admin, err := casework.ManagedAdmin(ctx, tenantID, caller.userID)
	if err != nil {
		return nil, err
	}
	served := caller.servedByDongNghiep(ctx, permission)
	canPlan := served && permission.ToolAllowed(agents.ToolInternalWorkPlan)
	canNotice := served && admin && permission.ToolAllowed(agents.ToolInternalNoticeDraft)
	answer := gin.H{"total": len(groups)}
	if !admin {
		answer["note"] = "Người nhắn chỉ tra được nhóm mà họ được gửi việc vào. Công ty có thể còn nhóm nội bộ khác ngoài quyền của họ."
	}
	shown, details := groups, false
	if strings.TrimSpace(query) != "" {
		matched := matchDongNghiepNames(groups, query, func(group casework.InternalGroup) string { return group.Name })
		if len(matched) == 0 {
			answer["not_found"] = engine.UntrustedText(query)
		} else {
			shown, details = matched, len(matched) <= internalGroupDetailsMax
		}
	}
	if len(shown) > internalGroupsMax {
		answer["not_shown"] = len(shown) - internalGroupsMax
		shown = shown[:internalGroupsMax]
	}
	list := make([]gin.H, 0, len(shown))
	for _, group := range shown {
		item := gin.H{"name": engine.UntrustedText(group.Name), "channel": engine.UntrustedText(group.Channel)}
		if canPlan {
			item["can_receive_work"] = group.Problem == ""
		}
		if canNotice {
			item["can_notice"] = group.Problem == ""
		}
		if group.Problem != "" {
			item["problem"] = internalGroupProblemText(group.Problem)
		}
		if details {
			members, err := casework.InternalGroupMembers(ctx, tenantID, caller.userID, group.ID)
			if err != nil {
				return nil, err
			}
			employees := make([]gin.H, 0, len(members))
			for _, member := range members {
				// Others learn only of the people they may give work to.
				if member.Name == "" || !admin && !member.Assignable || len(employees) == internalGroupMembersMax {
					continue
				}
				employee := gin.H{"name": engine.UntrustedText(member.Name)}
				if canPlan {
					employee["can_assign"] = member.Assignable
				}
				if member.UserID == "" {
					employee["zalo_not_linked"] = true
				}
				employees = append(employees, employee)
			}
			item["employees"], item["employee_count"] = employees, len(members)
		}
		list = append(list, item)
	}
	answer["groups"] = list
	return answer, nil
}
