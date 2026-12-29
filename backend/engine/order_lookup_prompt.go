package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/pkg"
)

const orderLookupHeading = "QUY TẮC TRA ĐƠN HÀNG VÀ TRẠNG THÁI GIAO HÀNG"

// AddOrderLookupInstruction appends the rules for the signed role and tool
// grant. The caller checks ERP activation and credentials for the turn.
func AddOrderLookupInstruction(input, prompt string, permissions *GroupPermissionContext, draft bool) (string, string) {
	return addOrderLookup(input, prompt, permissions, draft, toolTextsFor(permissions))
}

func addOrderLookup(input, prompt string, permissions *GroupPermissionContext, draft bool, texts ToolTexts) (string, string) {
	if permissions == nil || permissions.DryRun || !permissions.ToolAllowed("lookup_order") {
		return input, prompt
	}
	if allowed, _, _ := permissions.IsResourceAllowed("orders"); !allowed {
		return input, prompt
	}

	fixedRules := []string{fixedRulesHeading, texts.Text(PromptToolOrderRules, nil), orderChatQuestions, texts.Text(PromptToolOrderResultRules, nil)}
	roleRules := ""
	switch permissions.AgentType {
	case "private":
		roleRules = "NHÂN VIÊN TRA ĐƠN\n" + texts.Text(PromptToolOrderStaffRules, nil)
		if permissions.NoChat() {
			fixedRules = slices.Delete(fixedRules, 2, 3)
			roleRules = NoChatWording(permissions, "VIỆC ĐƯỢC GIAO TRÊN APP\n"+texts.Text(PromptToolOrderTaskRules, nil))
		}
	case "public":
		if strings.TrimSpace(permissions.CustomerCode) == "" && !slices.ContainsFunc(permissions.CustomerCodes, func(code string) bool {
			return strings.TrimSpace(code) != ""
		}) {
			return input, prompt
		}
		roleRules = "KHÁCH HÀNG ĐÃ XÁC THỰC"
		if draft {
			roleRules = "INTERNBOT SOẠN BẢN NHÁP\n" + texts.Text(PromptToolOrderDraftRules, nil)
		}
		roleRules += "\n" + texts.Text(PromptToolOrderCustomerRules, nil)
		if len(permissions.CustomerCodes) > 1 {
			roleRules += "\nTài khoản ERP đã xác thực trong phiên:\n" + UntrustedText(strings.Join(permissions.CustomerCodes, "\n"))
		}
	default:
		return input, prompt
	}

	today := pkg.ToVN(time.Now()).Format(time.DateOnly)
	guide := "\n\n" + orderLookupHeading + "\nNgày hiện tại theo giờ Việt Nam: " + today + "\n" + ComposeTaskPrompt(
		TaskPromptInstructions(permissions.TenantID, PromptPublicOrderLookup), strings.Join(fixedRules, "\n")+"\n\n"+roleRules, nil)
	if strings.TrimSpace(prompt) == "" {
		if !strings.HasSuffix(input, guide) {
			input += guide
		}
	} else if !strings.HasSuffix(prompt, guide) {
		prompt += guide
	}
	return input, prompt
}

// orderChatQuestions is how a chat answers a question of the ERP. A task run
// goes without it: it has no chat the ERP could ask in.
const orderChatQuestions = `- Khi công cụ trả is_orders_prompt=true, trả đúng [RICH_MESSAGE_SENT] để CQA xử lý câu hỏi của ERP theo kênh. Nhận câu trả lời ngắn về mã khách, lựa chọn “tất cả” hoặc khoảng ngày như phần tiếp theo của đơn hàng khi ERP vừa hỏi tương ứng. Chuyển nguyên lựa chọn đó vào lookup_order. Chuyển theo yêu cầu mới nếu người nhắn đổi chủ đề rõ ràng.`

// OrderLookupTaskCalls are the calls of lookup_order that need no question
// back: a task run has no chat to ask in.
const OrderLookupTaskCalls = `Gọi lookup_order theo một trong các cách: search là mã đơn; customer_code là mã khách kèm from_date và to_date; search="tất cả" kèm from_date và to_date để xem đơn của mọi khách (không phải chỉ các mã vừa được liệt kê); status_filter="not_dispatched" kèm customer_code. Cần nhiều mã khách thì gọi từng mã.`
