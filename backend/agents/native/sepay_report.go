package native

import (
	"context"
	"encoding/json"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/sepay"
)

const (
	sePayCashflowReport = "sepay_get_cashflow_report"
	sePayRenderReport   = "sepay_render_report_png"
)

var sePayReportTool = ai.ToolSpec{
	Name: sePayRenderReport,
	Description: "Tạo ảnh PNG gồm bảng và biểu đồ từ lần tra báo cáo dòng tiền SePay gần nhất trong lượt này. " +
		"Chỉ dùng khi nhân viên yêu cầu báo cáo tổng hợp. Ảnh được đính kèm cho chính nhân viên trong cuộc trò chuyện này.",
	Parameters: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
}

type sePayReportDraft struct {
	source    ToolResult
	arguments json.RawMessage
	png       []byte
}

// AuthorizeSePayReport is also called by live channel delivery before sending.
func (r *Runtime) AuthorizeSePayReport(ctx context.Context, in agents.RunInput) bool {
	current, err := agents.GetAgent(ctx, in.Agent.TenantID, in.Agent.ID)
	if err != nil || !current.IsActive || current.Key != in.Agent.Key || !current.SePayLookupEnabled() {
		return false
	}
	return r.sepayAuthorized(ctx, in) && r.sepayConnected(ctx, in.Agent.TenantID)
}

func (r *Runtime) renderSePayReport(ctx context.Context, in agents.RunInput, draft *sePayReportDraft, args json.RawMessage) ToolResult {
	if !r.sepayAuthorized(ctx, in) || !r.sepayConnected(ctx, in.Agent.TenantID) {
		return refusal("tool_not_allowed", "Phiên này không còn quyền tạo báo cáo SePay.")
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(args, &object) != nil || object == nil || len(object) != 0 {
		return refusal("invalid_arguments", "Công cụ tạo ảnh dùng báo cáo đọc được trong lượt này và chỉ nhận {}.")
	}
	if len(draft.png) != 0 {
		return ToolResult{Text: "Ảnh báo cáo SePay đã được chuẩn bị để đính kèm trong câu trả lời này."}
	}
	if draft.source.IsError || draft.source.Text == "" {
		return refusal("sepay_report_missing", "Cần tra báo cáo dòng tiền SePay thành công trong lượt này trước khi tạo ảnh.")
	}
	data, err := sepay.ParseCashflowReport(draft.source.Text, draft.arguments)
	if err != nil {
		return refusal("sepay_report_invalid", "Chưa xác minh được dữ liệu để vẽ báo cáo dòng tiền. Kiểm tra kỳ và phạm vi tra cứu.")
	}
	rows := make([]opsreport.SePayReportRow, len(data.Rows))
	for i, row := range data.Rows {
		rows[i] = opsreport.SePayReportRow{Label: row.Label, Primary: row.Primary, Secondary: row.Secondary}
	}
	png, err := opsreport.SePayChart(opsreport.SePayReport{
		Title: data.Title, Scope: data.Scope, Unit: data.Unit, PrimaryLabel: data.PrimaryLabel, SecondaryLabel: data.SecondaryLabel,
		Total: data.Total, SecondaryTotal: data.SecondaryTotal, Rows: rows, Omitted: data.Omitted,
	})
	if err != nil {
		return refusal("sepay_report_unavailable", "Chưa tạo được ảnh báo cáo SePay cho kỳ này.")
	}
	draft.png = png
	return ToolResult{Text: "Đã tạo một ảnh PNG có bảng và biểu đồ từ báo cáo SePay. Ảnh sẽ được đính kèm trong câu trả lời này."}
}
