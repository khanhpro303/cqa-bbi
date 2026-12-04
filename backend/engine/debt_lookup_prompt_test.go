package engine

import (
	"strings"
	"testing"
)

func debtPermission(agentType string) *GroupPermissionContext {
	permission := &GroupPermissionContext{
		TenantID:   "tenant",
		AgentType:  agentType,
		AgentKey:   "debt-agent",
		AgentTools: []string{debtLookupTool},
	}
	if agentType == "public" {
		permission.CustomerCode = "S001"
		permission.Groups = []GroupPermission{{Resources: []ResourcePermission{{Resource: "debt", IsEnabled: true, ScopeType: "own"}}}}
	}
	return permission
}

func TestAddDebtLookupInstructionEligibility(t *testing.T) {
	public := debtPermission("public")
	private := debtPermission("private")
	withoutDebtTool := *public
	withoutDebtTool.AgentTools = []string{"lookup_order"}
	withoutScope := *public
	withoutScope.Groups = nil
	withoutCode := *public
	withoutCode.CustomerCode = ""
	guest := *public
	guest.GroupGuest = true
	dryRun := *public
	dryRun.DryRun = true
	unknown := *public
	unknown.AgentType = "partner"

	for _, tc := range []struct {
		name       string
		permission *GroupPermissionContext
		want       bool
	}{
		{"nil", nil, false},
		{"guest", &guest, false},
		{"dry run", &dryRun, false},
		{"agent lacks tool", &withoutDebtTool, false},
		{"public lacks debt scope", &withoutScope, false},
		{"public lacks signed customer code", &withoutCode, false},
		{"unknown tier", &unknown, false},
		{"signed public", public, true},
		{"private may ask for customer", private, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, prompt := AddDebtLookupInstruction("question", "base", tc.permission, false)
			got := strings.Contains(prompt, debtPolicyHead)
			if got != tc.want || input != "question" {
				t.Fatalf("input=%q promptHasRule=%t, want %t; prompt=%q", input, got, tc.want, prompt)
			}
		})
	}

	publicCodes := withoutCode
	publicCodes.CustomerCodes = []string{" ", "S002"}
	if _, prompt := AddDebtLookupInstruction("question", "base", &publicCodes, false); !strings.Contains(prompt, debtPolicyHead) {
		t.Fatal("a signed secondary customer code should allow the debt instruction")
	}

	legacy := *public
	legacy.AgentKey = ""
	legacy.AgentTools = nil
	if _, prompt := AddDebtLookupInstruction("question", "base", &legacy, false); !strings.Contains(prompt, debtPolicyHead) {
		t.Fatal("the agents-off bot should receive the debt instruction when signed scope and identity allow it")
	}
}

func TestDebtLookupPublicPolicyPreservesBackendPeriodSelector(t *testing.T) {
	input, prompt := AddDebtLookupInstruction("question", "base", debtPermission("public"), false)
	if input != "question" {
		t.Fatalf("input changed: %q", input)
	}
	for _, want := range []string{
		debtPolicyHead,
		`search="công nợ"`,
		"tháng này, tháng trước, quý này",
		"thang nay, thang truoc, quy nay",
		"is_debt_prompt=true",
		"[RICH_MESSAGE_SENT]",
		"không tự hỏi thay backend và không mặc định tháng này",
		"công nợ hay số tiền còn lại của đơn hàng",
		"không gọi ERP",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("public policy lacks %q:\n%s", want, prompt)
		}
	}
}

func TestDebtLookupPrivatePolicyKeepsCustomerThenPeriodFlow(t *testing.T) {
	_, prompt := AddDebtLookupInstruction("question", "base", debtPermission("private"), false)
	for _, want := range []string{
		"chuyển nguyên văn mã khách hoặc tên khách",
		`search="công nợ"`,
		"Không gửi một kỳ đứng riêng cho yêu cầu mới",
		"Chỉ gửi kỳ đứng riêng khi đó là câu trả lời đang hoạt động",
		"một yêu cầu mới phải có cả khách và kỳ được hỗ trợ",
		"mã khách chính xác",
		"`tất cả`",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("private policy lacks %q:\n%s", want, prompt)
		}
	}
}

func TestDebtLookupInternbotPolicyDefaultsOnlyANewClearRequest(t *testing.T) {
	_, prompt := AddDebtLookupInstruction("question", "base", debtPermission("public"), true)
	for _, want := range []string{
		"CHẾ ĐỘ INTERNBOT",
		`search="công nợ tháng này"`,
		"không phải câu trả lời cho một câu hỏi chọn khách/chọn kỳ đang hoạt động",
		"chuyển nguyên văn câu trả lời và không áp dụng mặc định tháng này",
		"không gọi ERP",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("Internbot policy lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "CHẾ ĐỘ NHÂN VIÊN (ZALO OA / ZALO CÁ NHÂN)") {
		t.Fatal("Internbot should receive its own fixed mode policy")
	}
}

func TestDebtLookupReportingUsesCanonicalFieldsWithoutInventingDates(t *testing.T) {
	_, prompt := AddDebtLookupInstruction("question", "base", debtPermission("public"), false)
	for _, want := range []string{
		"NO_SO_DU_DAU_KY", "NO_SO_DU_CUOI_KY", "NO_SO_DU_CUOI_KY_NGUYEN_TE",
		"tu_ngay", "den_ngay", "nhiều mã khách hoặc tài khoản công nợ",
		"nếu Cloudify không trả ngày thì chỉ nói tên kỳ đã chọn", "không tự tạo số dư",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("reporting rule lacks %q:\n%s", want, prompt)
		}
	}
}

func TestDebtLookupEmptySystemPromptKeepsLangflowBase(t *testing.T) {
	input, prompt := AddDebtLookupInstruction("question", "", debtPermission("public"), false)
	if prompt != "" {
		t.Fatalf("empty system prompt was overridden: %q", prompt)
	}
	if !strings.HasPrefix(input, "question\n\n"+debtPolicyHead) {
		t.Fatalf("rule was not added to input fallback:\n%s", input)
	}

	input2, prompt2 := AddDebtLookupInstruction(input, prompt, debtPermission("public"), false)
	if input2 != input || prompt2 != prompt {
		t.Fatal("adding the same debt instruction twice should be idempotent")
	}
}

func TestDebtLookupFixedPolicyFollowsEditableBlock(t *testing.T) {
	_, prompt := AddDebtLookupInstruction("question", "old base says default any period", debtPermission("public"), false)
	common := TaskPromptText("tenant", PromptDebtLookup)
	commonAt := strings.Index(prompt, common)
	fixedAt := strings.Index(prompt, "CHÍNH SÁCH CỐ ĐỊNH CỦA HỆ THỐNG")
	if commonAt < 0 || fixedAt < 0 || fixedAt <= commonAt {
		t.Fatalf("fixed policy must follow and override the editable block:\n%s", prompt)
	}
}
