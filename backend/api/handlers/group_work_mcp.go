package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// The internal work tools of a staff member's turn in an internal group that
// takes work updates (casework.WorkGroup, answerGroupWork): find and progress,
// about the group's work only, because the whole group reads the answer.

var groupWorkTools = []string{agents.ToolInternalWorkFind, agents.ToolInternalWorkProgress}

func groupWorkMCPTools() []erpMCPTool {
	return []erpMCPTool{
		dongNghiepMCPTool(agents.ToolInternalWorkFind,
			toolWords(engine.PromptToolWorkFindGroup, nil),
			nil, map[string]any{
				"query":    dongNghiepField("string", "Mã việc (T + 12 số) hoặc từ khóa trong nội dung việc. Để trống để xem các việc gần nhất của nhóm."),
				"assignee": dongNghiepField("string", "Tên người phụ trách, một phần tên cũng được."),
				"scope":    map[string]any{"type": "string", "enum": []string{"open", "all"}, "description": "open: chỉ việc chưa xong (mặc định); all: cả việc đã xong hoặc đã hủy."},
				"limit":    dongNghiepField("integer", "Số việc tối đa, mặc định 20, tối đa 50."),
			}),
		dongNghiepMCPTool(agents.ToolInternalWorkProgress,
			toolWords(engine.PromptToolWorkProgressGroup, nil),
			[]string{"ref"}, map[string]any{
				"ref":    dongNghiepField("string", "Mã việc (T + 12 số) trong <viec_trong_nhom>."),
				"status": map[string]any{"type": "string", "enum": []string{"in_progress", "resolved"}, "description": "resolved: đã xong; in_progress: đang làm."},
				"eta":    dongNghiepField("string", "Dự kiến xong. "+dongNghiepTimeFormat+" Việc recorded_from_chat không có trường này, ghi giờ hẹn vào note."),
				"note":   dongNghiepField("string", "Ghi chú: lý do, vướng mắc, kết quả."),
			}),
	}
}

// groupWorkGranted reports whether the grant p for the work of a group still
// holds for access, the sender's live access to that group: the group takes
// work updates, the sender is staff, and the turn has no other tool.
func groupWorkGranted(ctx context.Context, channel models.Channel, p *engine.GroupPermissionContext, access engine.ZaloGroupAccess) (bool, error) {
	if !access.Internal || !access.Staff || access.CRMGroupID != p.GroupWorkID ||
		slices.ContainsFunc(p.AgentTools, func(tool string) bool { return !slices.Contains(groupWorkTools, tool) }) {
		return false, nil
	}
	group, err := casework.OpenWorkGroup(db.DB.WithContext(ctx), channel.TenantID, channel.ID, p.ZaloGroupID, false)
	return err == nil && group != nil && group.ID == p.GroupWorkID, err
}

// groupWorkMCPScope is dongNghiepMCPScope for a turn signed for the work of an
// internal group, with the group and the staff member checked again.
func groupWorkMCPScope(ctx context.Context, tenantID, agentType string, p *engine.GroupPermissionContext) (dongNghiepCaller, bool) {
	if p == nil || p.GroupWorkID == "" || !p.GroupChat || p.DryRun || p.Simulate ||
		agentType != agents.TierPublic || p.AgentType != agents.TierPublic || p.TenantID != tenantID ||
		p.ChannelID == "" || p.ZaloGroupID == "" || p.ZaloUserID == "" || p.AgentKey == "" || p.InternalWorkTurnID == "" {
		return dongNghiepCaller{}, false
	}
	if _, ok, err := liveZaloGroupGrant(ctx, p, false); err != nil || !ok {
		return dongNghiepCaller{}, false
	}
	var channel models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND is_active = ?", p.ChannelID, tenantID, true).
		Take(&channel).Error; err != nil || !dongNghiepChannelEnabled(channel) {
		return dongNghiepCaller{}, false
	}
	scope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	if err != nil || !enabled || scope.agent.Key != p.AgentKey {
		return dongNghiepCaller{}, false
	}
	userID, err := groupWorkUser(db.DB.WithContext(ctx), channel, p.ZaloUserID, false)
	if err != nil || userID == "" {
		return dongNghiepCaller{}, false
	}
	return dongNghiepCaller{scope: scope, userID: userID, sender: p.ZaloUserID, turnID: p.InternalWorkTurnID, retry: p.Retry,
		group: &casework.WorkGroup{ID: p.GroupWorkID, ChannelID: channel.ID, ZaloGroupID: p.ZaloGroupID}, groupRefs: p.GroupWorkRefs}, true
}

func visibleGroupWorkMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if _, ok := groupWorkMCPScope(ctx, tenantID, agentType, turn.permissions); !ok {
		return nil
	}
	return turn.filter(groupWorkMCPTools())
}

func handleGroupWorkMCPTool(ctx context.Context, tenantID, agentType string,
	p *engine.GroupPermissionContext, name string, raw map[string]json.RawMessage) gin.H {
	caller, ok := groupWorkMCPScope(ctx, tenantID, agentType, p)
	if !ok || !slices.Contains(groupWorkTools, name) || !p.ToolAllowed(name) {
		return erpMCPResult([]byte(`{"error":"forbidden_token"}`), true)
	}
	if name == agents.ToolInternalWorkFind {
		for _, key := range []string{"mine", "source"} {
			delete(raw, key) // not offered here: the group's work is one list
		}
	}
	return dongNghiepMCPResult(runDongNghiepMCPTool(ctx, caller, name, raw))
}

// groupWorkUser is the CQA user of a staff sender in a group: as in their own
// chat with the bot, or the person who owns the personal Zalo account they
// write from.
func groupWorkUser(tx *gorm.DB, channel models.Channel, sender string, lock bool) (string, error) {
	userID, err := dongNghiepStaffUser(tx, channel, sender, lock)
	if err != nil || userID != "" || channel.ChannelType != "personal_zalo_import" {
		return userID, err
	}
	staff, err := engine.ZaloStaffIDTx(tx, channel, sender)
	if owner, ok := strings.CutPrefix(staff, engine.ZaloOwnerStaffPrefix); ok && err == nil {
		return owner, nil
	}
	return "", err
}

// confirmGroupWorkStaff is confirmDongNghiepStaff for a turn in a group: inside
// the write, the bot still serves the group, the group still takes updates and
// the sender is still the same person.
func confirmGroupWorkStaff(tx *gorm.DB, caller dongNghiepCaller, now time.Time) error {
	was := caller.scope.channel
	var channel models.Channel
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("id = ? AND tenant_id = ? AND channel_type = ? AND external_id = ? AND is_active = ?",
			was.ID, was.TenantID, was.ChannelType, was.ExternalID, true).Take(&channel).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !dongNghiepChannelEnabled(channel) {
		return casework.ErrManagedForbidden
	}
	if err != nil {
		return err
	}
	if err := confirmDongNghiepChannel(tx, channel, caller.req(now), caller.scope); err != nil {
		return err
	}
	group, err := casework.OpenWorkGroup(tx, channel.TenantID, channel.ID, caller.group.ZaloGroupID, true)
	if err != nil {
		return err
	}
	if group == nil || group.ID != caller.group.ID {
		return casework.ErrWorkGroupClosed
	}
	userID, err := groupWorkUser(tx, channel, caller.sender, true)
	if err != nil {
		return err
	}
	if userID != caller.userID {
		return casework.ErrManagedForbidden
	}
	return nil
}

// refusesInGroup is why the caller cannot make this change to item in a group:
// it is someone else's work, or the change belongs in private or on the app.
// It is nil in the caller's own chat, where the write itself decides.
func (c dongNghiepCaller) refusesInGroup(item casework.ManagedWorkView, status string) error {
	if c.group == nil {
		return nil
	}
	if !slices.Contains(c.groupRefs, item.DisplayRef()) {
		return dongNghiepToolError{code: "not_in_message", details: gin.H{"message": fmt.Sprintf(
			"Chưa ghi gì: tin nhắn này không trích dẫn tin về việc %s và không gọi bot kèm mã đó. Mời họ gọi bot kèm mã %s nếu muốn cập nhật việc này.",
			item.DisplayRef(), item.DisplayRef())}}
	}
	if !item.CanProgress {
		who := "chưa có người phụ trách"
		if item.AssigneeName != "" {
			who = "do " + item.AssigneeName + " phụ trách"
		}
		allowed := "người phụ trách, người giao, quản lý trực tiếp hoặc quản trị viên"
		if item.Recorded() {
			allowed = "người phụ trách hoặc quản trị viên (đây là việc bot tự ghi từ chat)"
		}
		return dongNghiepToolError{code: "not_in_charge", details: gin.H{"assignee": item.AssigneeName, "message": fmt.Sprintf(
			"Chưa ghi gì: việc %s %s. Chỉ %s cập nhật được, người nhắn không báo hộ được. Nói rõ ai phụ trách.",
			item.DisplayRef(), who, allowed)}}
	}
	closed := item.Status == "resolved" || item.Status == "cancelled"
	reopens := closed && status != "" && status != item.Status
	if status == "open" || status == "cancelled" || reopens || closed && !item.CanManage && !item.Recorded() {
		where := "mời họ nhắn riêng cho bot, hoặc làm trên app hay trang Việc nội bộ."
		if !item.CanManage && !item.Recorded() {
			where = "người nhắn cũng không tự làm được ở nơi khác, nhờ người giao, quản lý trực tiếp hoặc quản trị viên."
		}
		return dongNghiepToolError{code: "not_in_group", details: gin.H{"message": fmt.Sprintf(
			"Chưa ghi gì: việc %s đang ở trạng thái %s. Hủy việc hoặc mở lại việc đã đóng thì không làm trong nhóm: %s",
			item.DisplayRef(), dongNghiepStatusLabels[item.Status], where)}}
	}
	return nil
}

// groupWorkBrief is dongNghiepWorkBrief for the eyes of a whole group: nothing
// of the instructions, the notes or how the messages went.
type groupWorkBrief struct {
	Ref       string `json:"ref"`
	Title     string `json:"title"`
	Assignee  string `json:"assignee"`
	Recorded  bool   `json:"recorded_from_chat,omitempty"`
	Status    string `json:"status"`
	Due       string `json:"due,omitempty"`
	DueByAI   bool   `json:"due_suggested_by_ai,omitempty"`
	ETA       string `json:"eta,omitempty"`
	Overdue   bool   `json:"overdue,omitempty"`
	CanUpdate bool   `json:"can_update"`
}

func groupWorkBriefs(tenantID string, items []casework.ManagedWorkView, now time.Time) gin.H {
	briefs := make([]groupWorkBrief, 0, len(items))
	done := 0
	for _, item := range items {
		if item.Status == "resolved" {
			done++
		}
		brief := groupWorkBrief{Ref: item.DisplayRef(), Title: item.Title, Assignee: item.AssigneeName, Recorded: item.Recorded(),
			Status: dongNghiepStatusLabels[item.Status], Due: dongNghiepToolTime(item.DueAt, tenantID), DueByAI: dueSuggestedByAI(item), CanUpdate: item.CanProgress}
		if item.Status == "open" || item.Status == "in_progress" {
			brief.ETA, brief.Overdue = dongNghiepToolTime(item.ETA, tenantID), item.DueAt != nil && item.DueAt.Before(now)
		}
		briefs = append(briefs, brief)
	}
	return gin.H{"count": len(briefs), "done": done, "now": dongNghiepToolTime(&now, tenantID), "items": briefs}
}
