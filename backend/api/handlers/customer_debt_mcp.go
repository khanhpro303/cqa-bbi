package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

func customerDebtLookupTool() erpMCPTool {
	return newERPMCPTool(agents.ToolLookupCustomerDebt,
		"Tra công nợ cuối kỳ hiện tại (closing_balance), khoản sắp đến hạn gần nhất (next_due_amount, next_due_date), số đã đến hạn hôm nay, quá hạn và chưa rõ hạn của đúng một tài khoản. Truyền mã khách Cloudify chính xác từ ngữ cảnh hoặc find_customer. Chỉ báo số theo mốc ngày trong kết quả.",
		"debt", []string{"customer_code"}, "customer_code")
}

func customerDebtPublicLookupTool() erpMCPTool {
	return newERPMCPTool(agents.ToolLookupCustomerDebt,
		"Tra công nợ hiện tại của các mã khách đã xác thực trong phiên: công nợ cuối kỳ (closing_balance), khoản sắp đến hạn gần nhất (next_due_amount, next_due_date), đến hạn hôm nay và quá hạn. Gọi không tham số. Chỉ báo số theo mốc ngày trong kết quả. Nếu không có dữ liệu trong phạm vi báo cáo, không khẳng định khách hết nợ.",
		"debt", nil)
}

func customerDebtReminderTool() erpMCPTool {
	return newERPMCPTool(agents.ToolDraftDebtReminder,
		"Soạn bản nháp nhắc công nợ của đúng một khách bằng mẫu đã cấu hình trong Tác vụ AI và số liệu mới nhất Cloudify. Truyền mã khách chính xác. Trả lời nhân viên bằng bản nháp và hướng dẫn xem trước, gửi kèm Excel tại tác vụ Báo cáo công nợ. Không nói đã gửi.",
		"debt", []string{"customer_code"}, "customer_code")
}

func isCustomerDebtTool(name string) bool {
	return name == agents.ToolLookupCustomerDebt || name == agents.ToolDraftDebtReminder
}

func customerDebtToolAllowed(p *engine.GroupPermissionContext, name string) bool {
	if p == nil || p.GroupGuest || p.DryRun || !p.ToolAllowed(name) {
		return false
	}
	allowed, scope, _ := p.IsResourceAllowed("debt")
	if !allowed {
		return false
	}
	switch p.AgentType {
	case agents.TierPublic:
		return name == agents.ToolLookupCustomerDebt && len(signedCustomerDebtCodes(p)) > 0
	case agents.TierPrivate:
		if scope != "all" && scope != "own" && scope != "assigned" {
			return false
		}
		// The legacy private bot defaults to all when no permissions exist.
		// Access to this new report needs an explicit grant for debt.
		for _, group := range p.Groups {
			for _, resource := range group.Resources {
				if group.GroupID == "private_bot" && resource.Resource == "debt" && resource.IsEnabled {
					return true
				}
			}
		}
	}
	return false
}

func isCustomerDebtCode(code string) bool {
	return code != "" && len([]rune(code)) <= 100 && strings.IndexFunc(code, func(r rune) bool {
		return r == ',' || unicode.IsControl(r)
	}) == -1
}

func signedCustomerDebtCodes(p *engine.GroupPermissionContext) []string {
	codes := p.CustomerCodes
	if len(codes) == 0 {
		codes = []string{p.CustomerCode}
	}
	clean := []string{}
	for _, raw := range codes {
		code := strings.TrimSpace(raw)
		if isCustomerDebtCode(code) {
			clean = append(clean, code)
		}
	}
	return clean
}

func selectCustomerDebtCode(requested string, candidates []string) string {
	for _, candidate := range candidates {
		if strings.EqualFold(requested, strings.TrimSpace(candidate)) {
			return strings.TrimSpace(candidate)
		}
	}
	var match string
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if !strings.EqualFold(requested, leadingCustomerCode(candidate)) {
			continue
		}
		if match != "" && !strings.EqualFold(match, candidate) {
			return ""
		}
		match = candidate
	}
	return match
}

func staffCustomerDebtCode(ctx context.Context, p *engine.GroupPermissionContext, requested string) (string, error) {
	_, scope, _ := p.IsResourceAllowed("debt")
	switch scope {
	case "own":
		return selectCustomerDebtCode(requested, signedCustomerDebtCodes(p)), nil
	case "assigned":
		var groups []string
		for _, group := range p.Groups {
			if group.GroupID != "private_bot" {
				groups = append(groups, group.GroupID)
			}
		}
		if len(groups) == 0 {
			return "", nil
		}
		codes, err := resolveGroupCustomerCodes(p.TenantID, groups)
		return selectCustomerDebtCode(requested, codes), err
	case "all":
		// Cloudify expects the full MA, often "S001 - Name". A short code
		// matches only that account, never an account with a longer code.
		prefix := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(requested)
		var codes []string
		err := db.DB.WithContext(ctx).Model(&models.CachedCustomer{}).
			Where("tenant_id = ? AND (ma = ? OR ma LIKE ? ESCAPE '!')", p.TenantID, requested, prefix+" - %").
			Distinct().Limit(10).Pluck("ma", &codes).Error
		if err != nil {
			return "", err
		}
		if len(codes) > 0 {
			return selectCustomerDebtCode(requested, codes), nil
		}
		// A correctly supplied full code can be looked up even before the
		// tenant's next cache sync. The report still filters exact matches.
		return requested, nil
	}
	return "", nil
}

func customerDebtERPActive(ctx context.Context, tenantID, tier string) bool {
	if db.DB == nil {
		return false
	}
	settings, err := loadPersonalZaloChatbotSettings(ctx, tenantID, erpActivationKeys...)
	return err == nil && erpActiveForRole(settings, tier)
}

func handleCustomerDebtTool(ctx context.Context, tenantID string, p *engine.GroupPermissionContext, name string, args map[string]json.RawMessage) gin.H {
	result := func(fields gin.H, failed bool) gin.H {
		body, _ := json.Marshal(fields)
		return erpMCPResult(body, failed)
	}
	fail := func(code, message string) gin.H {
		return result(gin.H{"error": code, "message": message}, true)
	}
	if p == nil || p.TenantID != tenantID || !customerDebtToolAllowed(p, name) {
		engine.RecordZaloERPReadOutcome(ctx, p, name, args, true)
		return fail("forbidden_scope", "Phiên này chưa có quyền tra công nợ đến hạn.")
	}
	if !customerDebtERPActive(ctx, tenantID, p.AgentType) {
		engine.RecordZaloERPReadOutcome(ctx, p, name, args, true)
		return fail("erp_inactive", "Tích hợp ERP của kênh đang tắt hoặc chưa sẵn sàng.")
	}

	codes := signedCustomerDebtCodes(p)
	if p.AgentType == agents.TierPrivate {
		var code string
		if len(args) != 1 || json.Unmarshal(args["customer_code"], &code) != nil || !isCustomerDebtCode(strings.TrimSpace(code)) {
			return fail("invalid_customer_code", "Cần mã Cloudify của đúng một khách hàng.")
		}
		resolved, err := staffCustomerDebtCode(ctx, p, strings.TrimSpace(code))
		if err != nil {
			return fail("debt_unavailable", "Chưa thể tra mã khách. Vui lòng thử lại sau.")
		}
		if !isCustomerDebtCode(resolved) {
			return fail("no_visible_customer", "Chưa tìm thấy một mã khách duy nhất trong phạm vi được phép.")
		}
		codes = []string{resolved}
	} else if len(args) > 0 {
		return fail("invalid_argument", "Tra mã đã xác thực trong phiên bằng lệnh không tham số.")
	}

	if p.AgentType == agents.TierPublic {
		for _, group := range p.Groups {
			exceeded, err := checkAndIncrementRateLimit(tenantID, group.GroupID, group.GroupName)
			if err != nil {
				return fail("debt_unavailable", "Chưa thể kiểm tra giới hạn tra cứu ERP. Vui lòng thử lại sau.")
			}
			if exceeded {
				return fail("rate_limit_exceeded", "Đã vượt giới hạn lượt tra cứu ERP của nhóm trong ngày.")
			}
		}
	}

	cfg, err := loadCustomerDebtConfig(ctx, tenantID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fail("debt_report_not_configured", "Doanh nghiệp chưa cấu hình tác vụ Báo cáo công nợ.")
	}
	server, serverErr := config.Load()
	if err != nil || serverErr != nil {
		return fail("debt_unavailable", "Chưa thể đọc cấu hình báo cáo công nợ.")
	}
	report, err := customerdebt.Fetch(ctx, db.DB, tenantID, server.EncryptionKey, cfg, codes, time.Now())
	if err != nil {
		noteERPToolFailure(ctx, err)
		return fail("debt_unavailable", "Cloudify chưa trả được dữ liệu công nợ chi tiết. Vui lòng thử lại sau.")
	}
	engine.RecordZaloERPReadOutcome(ctx, p, name, args, false)
	if len(report.Customers) == 0 {
		return result(gin.H{"status": "no_records", "as_of": report.AsOf, "start_date": report.StartDate,
			"message": "Chưa có chứng từ trong phạm vi báo cáo cho mã đã tra."}, false)
	}
	if name == agents.ToolDraftDebtReminder {
		customer := report.Customers[0]
		if customer.Totals.DueAmount <= 0 && customer.Totals.DueSoonAmount <= 0 {
			return result(gin.H{"status": "no_amount_to_remind", "as_of": report.AsOf,
				"message": "Chưa có khoản đến hạn hoặc sắp đến hạn."}, false)
		}
		message, err := customerdebt.Reminder(report, customer, cfg.TemplateFor(customer))
		if err != nil {
			return fail("invalid_reminder", "Chưa tạo được lời nhắc từ mẫu đã lưu.")
		}
		return result(gin.H{"status": "draft", "as_of": report.AsOf, "customer_code": customer.Code,
			"message": message, "next_step": "Xem trước và xác nhận gửi Excel trong Tác vụ AI › Báo cáo công nợ."}, false)
	}

	for i := range report.Customers {
		report.Customers[i].Documents = nil
	}
	return result(gin.H{"status": "ok", "report": report}, false)
}
