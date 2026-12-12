package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

func dongNghiepMCPTools() []erpMCPTool {
	return []erpMCPTool{
		newERPMCPTool(agents.ToolInternalWorkFind,
			"Tra việc nội bộ (giao việc, nhắc việc) mà người nhắn được xem: việc mình giao, việc được giao cho mình và việc của cấp dưới trực tiếp. "+
				"query là mã việc (T + 12 số), mã chương trình (KM...) hoặc từ khóa trong nội dung việc; để trống để xem các việc gần nhất. "+
				"assignee là tên người phụ trách, một phần tên cũng được (ví dụ Mia). "+
				"scope: open (chỉ việc chưa xong, mặc định), all (cả việc đã xong/hủy). "+
				"mine: assigned_by_me (việc người nhắn giao), assigned_to_me (việc người nhắn phải làm), để trống là tất cả. "+
				"Kết quả có trạng thái, hạn, dự kiến xong, quá hạn và lỗi gửi tin theo giờ Việt Nam. "+
				"Tool chỉ đọc. Để tạo việc, người quản lý nhắn bắt đầu bằng “Giao việc …”; để báo tiến độ, nhân viên nhắn mã việc kèm “đã xong” hoặc “dự kiến 15:00”.",
			"internal_work", nil, "query", "assignee", "scope", "mine", "limit"),
		newERPMCPTool(agents.ToolInternalWorkPlan,
			"Kiểm tra danh sách user_id người nhận trước khi giao việc. Không tạo thẻ.",
			"internal_work", []string{"assignee_user_ids"}, "assignee_user_ids"),
		newERPMCPTool(agents.ToolInternalWorkCommit,
			"Tạo một thẻ cho từng user_id sau khi người giao đã xác nhận rõ bản tóm tắt. idempotency_key phải ổn định theo đúng bản xác nhận.",
			"internal_work", []string{"idempotency_key", "title", "assignee_user_ids"},
			"idempotency_key", "title", "detail", "assignee_user_ids", "due_at", "remind_at", "reminder_every_minutes"),
		newERPMCPTool(agents.ToolInternalWorkProgress,
			"Cập nhật trạng thái hoặc ETA của một việc được phép. version là phiên bản vừa tra để chống ghi đè đồng thời.",
			"internal_work", []string{"case_id", "version"}, "case_id", "version", "status", "eta", "note"),
		newERPMCPTool(agents.ToolInternalWorkReminder,
			"Cập nhật lịch nhắc của một việc được phép. reminder_at rỗng sẽ tạm dừng lịch.",
			"internal_work", []string{"case_id", "version"}, "case_id", "version", "reminder_at", "every_minutes", "now"),
	}
}

func isDongNghiepMCPTool(name string) bool {
	for _, tool := range dongNghiepMCPTools() {
		if tool.Name == name {
			return true
		}
	}
	return false
}

// dongNghiepMCPScope derives staff identity from the signed turn and checks it
// again against current channel/whitelist state. Discovery without a signed
// token and test-console turns receive no task tools.
func dongNghiepMCPScope(ctx context.Context, tenantID, agentType string, permission *engine.GroupPermissionContext) (string, bool) {
	if permission == nil || permission.DryRun || permission.Simulate ||
		agentType != agents.TierPrivate || permission.AgentType != agents.TierPrivate ||
		permission.TenantID != tenantID || permission.GroupChat || permission.ZaloGroupID != "" ||
		permission.PersonalZalo == permission.VerifiedZaloOAInbox ||
		permission.ChannelID == "" || permission.ZaloUserID == "" || permission.AgentKey == "" {
		return "", false
	}
	channelType := "personal_zalo_import"
	if permission.VerifiedZaloOAInbox {
		channelType = "zalo_oa"
	}
	var channel models.Channel
	err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ?",
		permission.ChannelID, tenantID, channelType, true).Take(&channel).Error
	if err != nil || !dongNghiepChannelEnabled(channel) {
		return "", false
	}
	scope, enabled, err := dongNghiepScopeForChannel(ctx, channel)
	if err != nil || !enabled || scope.agent.Key != permission.AgentKey {
		return "", false
	}
	userID, err := dongNghiepStaffUser(db.DB.WithContext(ctx), channel, permission.ZaloUserID, false)
	return userID, err == nil && userID != ""
}

func visibleDongNghiepMCPTools(ctx context.Context, tenantID, agentType string, turn mcpTurn) []erpMCPTool {
	if _, ok := dongNghiepMCPScope(ctx, tenantID, agentType, turn.permissions); !ok {
		return nil
	}
	tools := []erpMCPTool{}
	for _, tool := range turn.filter(dongNghiepMCPTools()) {
		if !dongNghiepRequiresUserTurn(tool.Name) {
			tools = append(tools, tool)
		}
	}
	return tools
}

// Mutations use the gateway's explicit human turn. A model call only has a
// signed identity, which alone does not authorize an action on its behalf.
func dongNghiepRequiresUserTurn(name string) bool {
	return name == agents.ToolInternalWorkCommit || name == agents.ToolInternalWorkProgress || name == agents.ToolInternalWorkReminder
}

func handleDongNghiepMCPTool(ctx context.Context, tenantID, agentType string,
	permission *engine.GroupPermissionContext, name string, raw map[string]json.RawMessage) gin.H {
	userID, ok := dongNghiepMCPScope(ctx, tenantID, agentType, permission)
	if !ok || !permission.ToolAllowed(name) || (permission.DryRun && agents.ToolWrites(name)) {
		return erpMCPResult([]byte(`{"error":"forbidden_token"}`), true)
	}
	if dongNghiepRequiresUserTurn(name) {
		return erpMCPResult([]byte(`{"error":"confirmed_user_turn_required"}`), true)
	}
	result, err := runDongNghiepMCPTool(ctx, tenantID, userID, name, raw)
	if err != nil {
		code := "internal_work_unavailable"
		if errors.Is(err, gorm.ErrRecordNotFound) {
			code = "not_found"
		} else if errors.Is(err, casework.ErrManagedForbidden) {
			code = "permission_denied"
		} else if errors.Is(err, casework.ErrManagedConflict) {
			code = "version_conflict"
		} else if errors.Is(err, casework.ErrManagedInvalid) {
			code = "invalid_request"
		}
		body, _ := json.Marshal(gin.H{"error": code})
		return erpMCPResult(body, true)
	}
	body, _ := json.Marshal(result)
	return erpMCPResult(body, false)
}

func runDongNghiepMCPTool(ctx context.Context, tenantID, userID, name string, raw map[string]json.RawMessage) (any, error) {
	switch name {
	case agents.ToolInternalWorkFind:
		query, err := mcpString(raw, "query", false)
		if err != nil {
			return nil, err
		}
		scope, err := mcpString(raw, "scope", false)
		if err != nil || (scope != "" && scope != "open" && scope != "all") {
			return nil, casework.ErrManagedInvalid
		}
		mine, err := mcpString(raw, "mine", false)
		if err != nil || (mine != "" && mine != "assigned_by_me" && mine != "assigned_to_me") {
			return nil, casework.ErrManagedInvalid
		}
		limit := 0
		if data := raw["limit"]; len(data) > 0 && json.Unmarshal(data, &limit) != nil {
			return nil, casework.ErrManagedInvalid
		}
		assignee, err := mcpString(raw, "assignee", false)
		if err != nil {
			return nil, err
		}
		filter := casework.ManagedWorkQuery{Text: query, AssigneeName: assignee, ActiveOnly: scope != "all", Limit: limit}
		switch mine {
		case "assigned_by_me":
			filter.CreatedBy = userID
		case "assigned_to_me":
			filter.AssigneeID = userID
		}
		items, err := casework.SearchManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenantID, UserID: userID}, filter)
		if err != nil {
			return nil, err
		}
		return dongNghiepWorkBriefs(ctx, tenantID, items, time.Now())
	case agents.ToolInternalWorkPlan:
		ids, err := mcpStrings(raw, "assignee_user_ids")
		if err != nil || len(ids) == 0 || len(ids) > 20 {
			return nil, casework.ErrManagedInvalid
		}
		for _, assignee := range ids {
			if err := casework.CanAssignManagedWork(ctx, tenantID, userID, assignee); err != nil {
				return nil, err
			}
		}
		return gin.H{"valid": true, "assignee_user_ids": ids}, nil
	}
	return nil, casework.ErrManagedInvalid
}

// dongNghiepWorkBrief is the model's view of one card: local times and
// plain labels, without evidence or internal identifiers it cannot use.
type dongNghiepWorkBrief struct {
	Ref         string `json:"ref"`
	Title       string `json:"title"`
	Detail      string `json:"detail,omitempty"`
	Assignee    string `json:"assignee"`
	AssignedBy  string `json:"assigned_by,omitempty"`
	Status      string `json:"status"`
	Due         string `json:"due,omitempty"`
	ETA         string `json:"eta,omitempty"`
	Overdue     bool   `json:"overdue,omitempty"`
	NextRemind  string `json:"next_reminder,omitempty"`
	Delivery    string `json:"delivery_problem,omitempty"`
	BatchID     string `json:"batch_id,omitempty"`
	LastUpdated string `json:"last_updated"`
}

func dongNghiepWorkBriefs(ctx context.Context, tenantID string, items []casework.ManagedWorkView, now time.Time) (any, error) {
	problems, err := casework.LatestManagedDeliveryProblems(ctx, tenantID, managedWorkIDs(items))
	if err != nil {
		return nil, err
	}
	format := func(at *time.Time) string {
		if at == nil {
			return ""
		}
		return dongNghiepLocal(*at, tenantID).Format("15:04 02/01/2006")
	}
	briefs := make([]dongNghiepWorkBrief, 0, len(items))
	done := 0
	for _, item := range items {
		active := item.Status == "open" || item.Status == "in_progress"
		if item.Status == "resolved" {
			done++
		}
		brief := dongNghiepWorkBrief{
			Ref: item.DisplayRef(), Title: item.Title, Detail: dongNghiepShort(item.Detail, 300), Assignee: item.AssigneeName,
			AssignedBy: item.ReporterName, Status: dongNghiepStatusLabels[item.Status], Due: format(item.DueAt),
			Overdue: active && item.DueAt != nil && item.DueAt.Before(now), BatchID: item.BatchID,
			LastUpdated: format(&item.UpdatedAt),
		}
		if item.Detail == item.Title {
			brief.Detail = ""
		}
		if active {
			brief.ETA, brief.NextRemind, brief.Delivery = format(item.ETA), format(item.NextReminderAt), problems[item.ID]
		}
		briefs = append(briefs, brief)
	}
	return gin.H{"count": len(briefs), "done": done, "now": dongNghiepLocal(now, tenantID).Format("15:04 02/01/2006"), "items": briefs}, nil
}

func mcpString(raw map[string]json.RawMessage, key string, required bool) (string, error) {
	value := ""
	if data := raw[key]; len(data) > 0 && json.Unmarshal(data, &value) != nil {
		return "", casework.ErrManagedInvalid
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		return "", casework.ErrManagedInvalid
	}
	return value, nil
}

func mcpStrings(raw map[string]json.RawMessage, key string) ([]string, error) {
	var values []string
	if json.Unmarshal(raw[key], &values) != nil {
		return nil, casework.ErrManagedInvalid
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, casework.ErrManagedInvalid
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out, nil
}
