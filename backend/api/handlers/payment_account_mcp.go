package handlers

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

// lookup_payment_account gives the bot the company's bank account(s) for
// transfers: the VietQR accounts set up for Cloudify order receipts
// (Cài đặt › Cloudify), so a customer asking "xin lại stk" gets the same
// account the receipt shows. The amount comes from lookup_order, which already
// hides prices where a CRM group's owners asked for it. The tool follows the
// "orders" grant of lookup_order and lookup_delivery.

func paymentAccountMCPTool(tenantID string) erpMCPTool {
	return erpMCPTool{
		Name:        agents.ToolLookupPaymentAccount,
		Description: engine.TaskPromptInstructions(tenantID, engine.PromptPaymentAccountTool),
		resource:    "orders",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
	}
}

// loadPaymentProfiles reads the tenant's payment accounts; a test replaces it.
var loadPaymentProfiles = func(tenantID string) (cloudifyorders.PaymentProfileConfig, error) {
	settings, err := cloudifyorders.LoadSettings(db.DB, tenantID)
	return settings.PaymentProfileConfig, err
}

func handlePaymentAccountTool(ctx context.Context, tenantID, agentType, permissionToken string, rawArgs map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if permissionToken == "" {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	cfg, err := config.Load()
	if err != nil {
		return result(gin.H{"error": "unavailable"}, true)
	}
	permissions, err := engine.VerifyPermissionToken(permissionToken, cfg.EncryptionKey)
	if err != nil || permissions.TenantID != tenantID || permissions.AgentType != agentType {
		return result(gin.H{"error": "forbidden_token", "message": "Token phân quyền không hợp lệ hoặc đã hết hạn."}, true)
	}
	if len(rawArgs) > 0 {
		return result(gin.H{"error": "invalid_arguments", "message": "Công cụ này không nhận tham số."}, true)
	}
	// Same audience as the customer's orders: an identified customer (or
	// the CRM group's mã KH), or staff allowed to read orders.
	_, scope, err := deliveryCustomerScope(permissions, "")
	if err != nil {
		engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolLookupPaymentAccount, rawArgs, true)
		writeAuditLog(tenantID, permissions, agents.ToolLookupPaymentAccount, scope, nil, "", http.StatusForbidden, 0, "")
		return result(gin.H{"status": "error", "message": err.Error()}, true)
	}
	profiles, err := loadPaymentProfiles(tenantID)
	if err != nil {
		writeAuditLog(tenantID, permissions, agents.ToolLookupPaymentAccount, scope, nil, "", http.StatusBadGateway, 0, "")
		return result(gin.H{"error": "unavailable", "message": "Chưa đọc được tài khoản chuyển khoản. Vui lòng thử lại sau."}, true)
	}
	body := paymentAccountResult(profiles)
	engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolLookupPaymentAccount, rawArgs, false)
	writeAuditLog(tenantID, permissions, agents.ToolLookupPaymentAccount, scope, nil, "", http.StatusOK, len(profiles.Profiles), "")
	return result(body, false)
}

// paymentAccountResult is what the model reads: each account with its bank
// name, number, holder, when to use it, and which one order receipts use.
func paymentAccountResult(config cloudifyorders.PaymentProfileConfig) gin.H {
	accounts := make([]gin.H, 0, len(config.Profiles))
	for _, profile := range config.Profiles {
		if profile.AccountNo == "" {
			continue
		}
		bank := cloudifyorders.BankShortName(profile.BankBIN)
		if bank == "" {
			bank = "Ngân hàng mã BIN " + profile.BankBIN
		}
		accounts = append(accounts, gin.H{
			"ten":               profile.Name,
			"mo_ta":             profile.Description,
			"ngan_hang":         bank,
			"so_tai_khoan":      profile.AccountNo,
			"chu_tai_khoan":     profile.AccountName,
			"dung_cho_don_hang": profile.ID == config.ReceiptProfileID,
			// The account dropship fee QRs carry (the receipt account when
			// no dropship profile is chosen).
			"dung_cho_phi_giao_hang_chi_ho": profile.ID == config.DropshipProfileID ||
				config.DropshipProfileID == "" && profile.ID == config.ReceiptProfileID,
		})
	}
	body := gin.H{"status": "success", "resource": "payment_accounts", "count": len(accounts), "accounts": accounts}
	if len(accounts) == 0 {
		body["message"] = "Chưa cài tài khoản chuyển khoản nào."
	}
	return body
}
