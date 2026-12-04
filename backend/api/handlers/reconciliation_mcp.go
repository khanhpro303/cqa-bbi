package handlers

import (
	"context"
	"encoding/json"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/reconciliation"
)

func reconciliationMCPTools() []erpMCPTool {
	schema := func() map[string]any {
		return map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"period"},
			"properties": map[string]any{
				"period":        gin.H{"type": "string", "description": "Kỳ đối soát, định dạng YYYY-MM."},
				"customer_code": gin.H{"type": "string", "description": "Mã khách do khách nêu, nếu họ đã chọn mã."},
			},
		}
	}
	return []erpMCPTool{
		{Name: reconciliation.SummaryToolName, InputSchema: schema(),
			Description: "Đọc các chỉ tiêu tổng quan được phép dùng để trả lời câu hỏi về một kỳ đối soát. Dùng khi khách hỏi số tiền, số liệu hoặc nội dung đối soát."},
		{Name: reconciliation.ToolName, InputSchema: schema(),
			Description: "Gửi PDF đối soát vào cuộc trò chuyện đang yêu cầu. Dùng khi khách muốn nhận file. Công cụ tự kiểm tra khách, nhóm và nơi nhận."},
	}
}

func handleReconciliationMCPTool(ctx context.Context, permission *engine.GroupPermissionContext, tool string, args map[string]json.RawMessage) gin.H {
	if !reconciliation.AvailableForTurn(ctx, permission, tool) {
		return erpMCPResult([]byte(`{"state":"forbidden"}`), true)
	}
	input, err := reconciliation.ParseToolInput(args)
	if err != nil {
		return erpMCPResult([]byte(`{"state":"invalid_arguments"}`), true)
	}
	if tool == reconciliation.SummaryToolName {
		result := reconciliation.LookupSummary(ctx, permission, input)
		data, _ := json.Marshal(result)
		return erpMCPResult(data, result.State == "forbidden")
	}
	cfg, err := config.Load()
	if err != nil {
		return erpMCPResult([]byte(`{"state":"unavailable"}`), true)
	}
	result := reconciliation.Execute(ctx, cfg, permission, input)
	data, _ := json.Marshal(result)
	return erpMCPResult(data, result.State == "forbidden")
}
