package sepay

import (
	"maps"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/engine"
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
		spec("list_transactions", properties(transactions, paging)),
		spec("get_transaction", map[string]any{"id": text}, "id"),
		spec("get_transaction_summary", transactions),
		spec("get_cashflow_report", properties(dateRange, accountFilters, map[string]any{
			"period": period, "basis": choice("all_in", "with_code", "via_va"),
			"group_by": choice("none", "va", "shift", "hour", "weekday"), "shifts": text,
			"gateway": choice("include", "exclude", "only"),
		}), "period"),
		spec("list_bank_accounts", paging),
		spec("get_bank_account", map[string]any{"xid": text}, "xid"),
		spec("list_virtual_accounts", properties(paging, map[string]any{"bank_account_xid": text})),
		spec("list_webhook_logs", properties(webhooks, paging, map[string]any{
			"status": choice("success", "failed", "skipped", "listen"),
		})),
		spec("get_webhook_report", properties(webhooks, map[string]any{
			"period": period, "group_by": choice("none", "webhook"),
		})),
		spec("list_webhooks", properties(paging, map[string]any{
			"active": choice("true", "false"), "bank_account_xid": text, "event_type": choice("All", "In_only", "Out_only"),
		})),
		spec("get_webhook", map[string]any{"xid": text}, "xid"),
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

func spec(name string, fields map[string]any, required ...string) ai.ToolSpec {
	schema := map[string]any{"type": "object", "properties": fields, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return ai.ToolSpec{Name: toolPrefix + name, Description: engine.DefaultToolText(engine.ToolTextKey(toolPrefix+name), nil), Parameters: schema}
}

// Tools are the reads as a company with texts words them.
func Tools(texts engine.ToolTexts) []ai.ToolSpec {
	tools := append([]ai.ToolSpec(nil), toolSpecs...)
	for i := range tools {
		tools[i].Description = texts.Text(engine.ToolTextKey(tools[i].Name), nil)
	}
	return tools
}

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
