package engine

import "strings"

const (
	debtLookupTool         = "lookup_debt"
	customerDebtLookupTool = "lookup_customer_debt"
	debtPolicyHead         = "QUY TẮC TRA CỨU CÔNG NỢ (ƯU TIÊN)"
)

// AddDebtLookupInstruction adds the tenant-editable debt presentation rules
// and the fixed security/selection contract for this signed turn. Callers are
// responsible for checking that the channel has an ERP endpoint and token.
func AddDebtLookupInstruction(input, prompt string, permissions *GroupPermissionContext, internbot bool) (string, string) {
	return addDebtLookup(input, prompt, permissions, internbot, toolTextsFor(permissions))
}

func addDebtLookup(input, prompt string, permissions *GroupPermissionContext, internbot bool, texts ToolTexts) (string, string) {
	if !debtLookupInstructionAllowed(permissions) {
		return input, prompt
	}

	guide := debtLookupInstruction(permissions, internbot, texts)
	if strings.TrimSpace(prompt) == "" {
		if strings.HasSuffix(input, "\n\n"+guide) {
			return input, prompt
		}
		return input + "\n\n" + guide, prompt
	}
	if strings.HasSuffix(prompt, "\n\n"+guide) {
		return input, prompt
	}
	return input, prompt + "\n\n" + guide
}

func debtLookupInstructionAllowed(permissions *GroupPermissionContext) bool {
	if permissions == nil || permissions.DryRun ||
		(!permissions.ToolAllowed(debtLookupTool) && !permissions.ToolAllowed(customerDebtLookupTool)) {
		return false
	}
	allowed, _, _ := permissions.IsResourceAllowed("debt")
	if !allowed {
		return false
	}
	switch permissions.AgentType {
	case "private":
		return true
	case "public":
		if strings.TrimSpace(permissions.CustomerCode) != "" {
			return true
		}
		for _, code := range permissions.CustomerCodes {
			if strings.TrimSpace(code) != "" {
				return true
			}
		}
	}
	return false
}

func debtLookupInstruction(permissions *GroupPermissionContext, internbot bool, texts ToolTexts) string {
	mode := debtLivePublicPolicy
	if permissions.AgentType == "private" {
		mode = debtLivePrivatePolicy
	} else if internbot {
		mode = debtInternbotPolicy
	}
	rules := "CHÍNH SÁCH CỐ ĐỊNH CỦA HỆ THỐNG\n" + texts.Text(PromptToolDebtRules, nil) + "\n" + mode
	if permissions.NoChat() {
		// A task run has lookup_customer_debt only (agents.ToolServesTasks) and
		// no chat to ask in, so the rules about lookup_debt do not apply.
		rules = NoChatWording(permissions, "VIỆC ĐƯỢC GIAO TRÊN APP\n"+texts.Text(PromptToolDebtTaskRules, nil))
	}
	common := strings.TrimSpace(TaskPromptInstructions(permissions.TenantID, PromptDebtLookup))
	return debtPolicyHead + "\n" + common + "\n\n" + rules
}

// How lookup_debt is called in each mode: the customers and the period the
// signed session allows. What the bot says about debt is worded on the AI
// Engine page (PromptDebtLookup, PromptToolDebtRules, PromptToolDebtTaskRules).
const debtLivePublicPolicy = `CHẾ ĐỘ KHÁCH HÀNG ĐÃ XÁC THỰC (ZALO OA / ZALO CÁ NHÂN)
- Khi dùng lookup_debt: gửi search="công nợ <kỳ>" với kỳ được hỗ trợ, hoặc search="công nợ" để backend hỏi kỳ. Không gửi tên/mã khách làm bộ chọn, không hỏi mã khách và không mở rộng khỏi các mã khách đã ký trong phiên.`

const debtLivePrivatePolicy = `CHẾ ĐỘ NHÂN VIÊN (ZALO OA / ZALO CÁ NHÂN)
- Khi dùng lookup_debt cho yêu cầu mới đã có khách và kỳ: chuyển nguyên văn mã khách hoặc tên khách cùng kỳ được hỗ trợ vào lookup_debt.
- Khi dùng lookup_debt cho yêu cầu mới có khách nhưng thiếu kỳ: chuyển nguyên văn mã khách hoặc tên khách vào lookup_debt để backend hỏi kỳ.
- Yêu cầu mới chưa nhận diện được khách: gọi lookup_debt với search="công nợ" để backend hỏi khách; nếu nhân viên đã nêu kỳ thì giữ kỳ đó trong ngữ cảnh cho lượt sau.
- Không gửi một kỳ đứng riêng cho yêu cầu mới vì có thể làm rộng phạm vi. Chỉ gửi kỳ đứng riêng khi đó là câu trả lời đang hoạt động cho câu hỏi chọn kỳ công nợ của backend; ngoài trường hợp này, một yêu cầu mới phải có cả khách và kỳ được hỗ trợ.`

const debtInternbotPolicy = `CHẾ ĐỘ INTERNBOT (BẢN NHÁP CHO NHÂN VIÊN)
- Khi dùng lookup_debt, dùng search="công nợ <kỳ>". Không gửi tên/mã khách làm bộ chọn; phạm vi khách luôn lấy từ danh tính và quyền đã ký của phiên. Chỉ khi đang tiếp tục câu hỏi chọn khách, chọn mã hoặc chọn kỳ của backend thì chuyển nguyên văn câu trả lời.
- Nếu chưa rõ công nợ hay số tiền còn lại của đơn hàng, hỏi một câu làm rõ theo chính sách cố định và không gọi ERP.`
