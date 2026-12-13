package sepay

import (
	"maps"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
)

const toolPrefix = "sepay_"

// Only these SePay MCP reads are available to models. In particular, a tool
// added by SePay cannot become callable in CQA without a code change.
var toolSpecs = readToolSpecs()

func readToolSpecs() []ai.ToolSpec {
	date := map[string]any{"type": "string", "description": "Ngày theo giờ Việt Nam, YYYY-MM-DD"}
	text := map[string]any{"type": "string"}
	integer := map[string]any{"type": "integer"}
	period := choice("day", "week", "month")
	dateRange := map[string]any{"from_date": date, "to_date": date}
	accountFilters := map[string]any{"bank_account_xid": text, "va_xid": text}
	paging := map[string]any{
		"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
		"cursor": map[string]any{"type": "string", "description": "Cursor trang tiếp theo từ SePay"},
		"sort":   choice("asc", "desc"),
	}
	transactions := properties(dateRange, accountFilters, map[string]any{
		"payment_code":     map[string]any{"type": "string", "description": "Mã thanh toán chính xác, ví dụ DH00012"},
		"content_search":   map[string]any{"type": "string", "minLength": 3, "description": "Tìm theo nội dung chuyển khoản"},
		"reference_number": text,
		"direction":        choice("in", "out"),
		"payment_status":   choice("paid", "unpaid", "no_code"),
		"currency":         choice("VND", "USD"),
		"source":           choice("sms", "ibanking", "bank_api_notify"),
		"bank_brand":       text,
		"amount_min":       integer,
		"amount_max":       integer,
	})
	webhooks := properties(dateRange, map[string]any{"webhook_xid": text})
	return []ai.ToolSpec{
		spec("list_transactions", "Tìm giao dịch SePay đã ghi nhận. Tra tiền vào của đơn bằng payment_code hoặc tra theo ngày, số tiền và tài khoản. Trả danh sách phân trang.", properties(transactions, paging)),
		spec("get_transaction", "Đọc chi tiết giao dịch SePay theo ID lấy từ danh sách giao dịch.", map[string]any{"id": text}, "id"),
		spec("get_transaction_summary", "Đếm và cộng tiền giao dịch khớp bộ lọc tại SePay. Dùng để trả lời về một nhóm giao dịch cụ thể.", transactions),
		spec("get_cashflow_report", "Tra dòng tiền hay doanh thu SePay theo kỳ. basis=with_code tính giao dịch có mã thanh toán, all_in là dòng tiền, via_va là tiền vào qua VA.", properties(dateRange, accountFilters, map[string]any{
			"period": period, "basis": choice("all_in", "with_code", "via_va"),
			"group_by": choice("none", "va", "shift", "hour", "weekday"), "shifts": text,
			"gateway": choice("include", "exclude", "only"),
		}), "period"),
		spec("list_bank_accounts", "Liệt kê các tài khoản ngân hàng đã liên kết với SePay. Chỉ có thông tin kết nối và định danh tài khoản.", paging),
		spec("get_bank_account", "Kiểm tra thông tin và trạng thái kết nối của một tài khoản ngân hàng SePay.", map[string]any{"xid": text}, "xid"),
		spec("list_virtual_accounts", "Liệt kê các tài khoản ảo SePay, có thể lọc theo ID tài khoản ngân hàng liên kết.", properties(paging, map[string]any{"bank_account_xid": text})),
		spec("list_webhook_logs", "Tra lịch sử và tình trạng gửi webhook SePay, gồm mã HTTP và thời điểm gửi.", properties(webhooks, paging, map[string]any{
			"status": choice("success", "failed", "skipped", "listen"),
		})),
		spec("get_webhook_report", "Tra thống kê số lượt gửi và lỗi webhook theo kỳ hoặc theo từng webhook.", properties(webhooks, map[string]any{
			"period": period, "group_by": choice("none", "webhook"),
		})),
		spec("list_webhooks", "Liệt kê webhook đã cấu hình ở SePay để đối chiếu tên và trạng thái.", properties(paging, map[string]any{
			"active": choice("true", "false"), "bank_account_xid": text, "event_type": choice("All", "In_only", "Out_only"),
		})),
		spec("get_webhook", "Đọc thông tin cấu hình webhook SePay theo ID từ danh sách webhook.", map[string]any{"xid": text}, "xid"),
	}
}

func properties(groups ...map[string]any) map[string]any {
	result := make(map[string]any)
	for _, group := range groups {
		maps.Copy(result, group)
	}
	return result
}

func choice(values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}

func spec(name, description string, fields map[string]any, required ...string) ai.ToolSpec {
	schema := map[string]any{"type": "object", "properties": fields, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return ai.ToolSpec{Name: toolPrefix + name, Description: description, Parameters: schema}
}

func Tools() []ai.ToolSpec { return append([]ai.ToolSpec(nil), toolSpecs...) }

func IsTool(name string) bool {
	_, ok := mcpToolName(name)
	return ok
}

func mcpToolName(name string) (string, bool) {
	for _, tool := range toolSpecs {
		if tool.Name == name {
			return strings.TrimPrefix(name, toolPrefix), true
		}
	}
	return "", false
}
