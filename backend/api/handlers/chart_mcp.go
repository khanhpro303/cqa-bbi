package handlers

import (
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/appchat"
)

// draw_chart puts a chart in an answer of the in-app chat. The agent decides
// when a chart helps and gives the numbers it has read; the server checks them
// and the page draws. It reads no data and needs no permission of its own.
// Only a turn of that chat has it: no Zalo message can show such a chart.

func chartMCPTool() erpMCPTool {
	text := func(description string) gin.H { return gin.H{"type": "string", "description": description} }
	number := func(description string) gin.H { return gin.H{"type": "number", "description": description} }
	return erpMCPTool{
		Name: agents.ToolDrawChart,
		Description: "Vẽ một biểu đồ, ứng dụng hiện ngay dưới câu trả lời. " +
			"Dùng khi người dùng muốn xem biểu đồ, đồ thị, hoặc khi so sánh, xu hướng, tỷ trọng của nhiều số nhìn bằng hình dễ hiểu hơn. " +
			"Đây là cách duy nhất để vẽ: không viết mã Mermaid, không vẽ bằng ký tự. " +
			"Chỉ dùng số có trong kết quả công cụ hoặc trong cuộc trò chuyện, không ước lượng, không bịa. Thiếu số thì tra trước. " +
			"Sau khi vẽ, trả lời ngắn điều đáng chú ý, không chép lại cả bảng số: người dùng xem được bảng số trên biểu đồ.\n" +
			"Chọn type: column so sánh theo mục hoặc theo kỳ; bar so sánh khi có nhiều mục hoặc tên dài; line xu hướng theo thời gian; area xu hướng của tổng; " +
			"combo cột và đường có cùng đơn vị; pie, doughnut tỷ trọng, hợp nhất khi không quá 8 phần; polar_area so sánh ít mục; radar so sánh nhiều tiêu chí cùng thang điểm; " +
			"scatter tương quan hai số; bubble thêm số thứ ba là size; funnel các bước giảm dần; waterfall các khoản cộng trừ, app tự thêm cột tổng; " +
			"heatmap mật độ theo hàng (series) và cột (labels), ví dụ thứ và giờ. " +
			"Người dùng nêu loại nào thì dùng loại đó. Hai số khác đơn vị thì vẽ hai biểu đồ.",
		InputSchema: gin.H{
			"type": "object",
			"properties": gin.H{
				"type":    gin.H{"type": "string", "enum": appchat.ChartTypes},
				"title":   text("Tên biểu đồ, ngắn, nói rõ đang đo gì."),
				"note":    text("Khoảng thời gian và nguồn của số liệu, ví dụ: 01/12 - 26/12/2026, trang CRM."),
				"unit":    text("Đơn vị của các số, ví dụ: đ, cái, %, lượt."),
				"x_title": text("Tên trục ngang, cần cho scatter và bubble."),
				"y_title": text("Tên trục dọc, cần cho scatter và bubble."),
				"stack":   gin.H{"type": "string", "enum": []string{"none", "stacked", "percent"}, "description": "Chồng các series của column, bar, area: stacked là cộng dồn, percent là tỷ lệ 100%."},
				"labels": gin.H{"type": "array", "items": gin.H{"type": "string"}, "maxItems": appchat.ChartMaxLabels,
					"description": "Tên các mục hoặc mốc thời gian, theo thứ tự hiện. Không dùng cho scatter và bubble."},
				"series": gin.H{"type": "array", "description": "Tối đa 8 series. pie, doughnut, polar_area, funnel, waterfall có đúng 1; scatter, bubble tối đa 4; heatmap tối đa 31, mỗi series là một hàng.",
					"items": gin.H{"type": "object", "additionalProperties": false, "properties": gin.H{
						"name": text("Tên series, bắt buộc khi có từ hai series."),
						"as":   gin.H{"type": "string", "enum": []string{"column", "line"}, "description": "Chỉ cho combo."},
						"values": gin.H{"type": "array", "items": gin.H{"type": "number"},
							"description": "Một số cho mỗi label, đúng thứ tự. Số thô, không định dạng, không làm tròn; null khi không có số liệu."},
						"points": gin.H{"type": "array", "description": "Chỉ cho scatter và bubble, tối đa 200 điểm.",
							"items": gin.H{"type": "object", "additionalProperties": false, "required": []string{"x", "y"}, "properties": gin.H{
								"x": number("Số trên trục ngang."), "y": number("Số trên trục dọc."), "size": number("Chỉ cho bubble."), "label": text("Tên điểm."),
							}}},
					}}},
			},
			"required": []string{"type", "title", "series"}, "additionalProperties": false,
		},
	}
}

func chartTurn(turn mcpTurn) bool {
	return !turn.invalid && appChatGrant(turn.permissions) && turn.permissions.ToolAllowed(agents.ToolDrawChart)
}

// visibleChartMCPTools lists the tool in a turn of the in-app chat, and in no
// other.
func visibleChartMCPTools(turn mcpTurn) []erpMCPTool {
	if !chartTurn(turn) {
		return nil
	}
	return []erpMCPTool{chartMCPTool()}
}

// handleChartTool checks a chart. Whoever asked for it (appChatTools.draw)
// shows it.
func handleChartTool(turn mcpTurn, args map[string]json.RawMessage) gin.H {
	answer := func(body gin.H, failed bool) gin.H {
		encoded, _ := json.Marshal(body)
		return erpMCPResult(encoded, failed)
	}
	if !chartTurn(turn) {
		return answer(gin.H{"error": "tool_not_allowed", "message": "Công cụ này chỉ dùng trong chat của ứng dụng."}, true)
	}
	raw, err := json.Marshal(args)
	if err == nil {
		_, err = appchat.ParseChart(raw)
	}
	if err != nil {
		return answer(gin.H{"error": "invalid_chart", "message": "Chưa vẽ được: " + strings.TrimSpace(err.Error()) + ". Sửa rồi gọi lại."}, true)
	}
	return answer(gin.H{"status": "shown", "message": "Biểu đồ đã hiện cho người dùng, ngay dưới câu trả lời. Không vẽ lại và không viết lại số liệu của nó."}, false)
}
