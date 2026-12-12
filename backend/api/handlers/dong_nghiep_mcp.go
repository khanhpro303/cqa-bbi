package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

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
			"Tra việc nội bộ người nhắn được xem. query là mã việc hoặc từ khóa.",
			"internal_work", nil, "query"),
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
		permission.TenantID != tenantID || !permission.PersonalZalo || permission.GroupChat || permission.ZaloGroupID != "" ||
		permission.ChannelID == "" || permission.ZaloUserID == "" || permission.AgentKey == "" {
		return "", false
	}
	var channel models.Channel
	err := db.DB.WithContext(ctx).Where(
		"id = ? AND tenant_id = ? AND channel_type = ? AND is_active = ? AND personal_zalo_auto_reply_enabled = ?",
		permission.ChannelID, tenantID, "personal_zalo_import", true, true,
	).Take(&channel).Error
	if err != nil {
		return "", false
	}
	plan, err := agents.PlanTurn(ctx, tenantID, channel.ID, agents.TierPrivate)
	if err != nil || plan.Mode != agents.ModeAgent {
		return "", false
	}
	var eligible []string
	for _, agent := range plan.Selection.Candidates {
		if agent.Audience == agents.AudienceStaff && agent.HasTool(agents.ToolInternalWorkCommit) {
			eligible = append(eligible, agent.Key)
		}
	}
	if len(eligible) != 1 || eligible[0] != permission.AgentKey {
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
		return casework.FindManagedWork(ctx, casework.ManagedWorkScope{TenantID: tenantID, UserID: userID}, query)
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
