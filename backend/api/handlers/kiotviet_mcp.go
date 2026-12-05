package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/kiotviet"
)

func kiotVietReconcileMCPTool() erpMCPTool {
	return newERPMCPTool(
		agents.ToolReconcileKiotVietInvoices,
		"Đối soát hóa đơn KiotViet trong chi nhánh đã gán cho khách hàng được xác thực và có nhãn Cần quản lý. "+
			"Dùng invoice_code khi khách đưa mã hóa đơn, hoặc from_date/to_date theo YYYY-MM-DD cho tối đa 31 ngày. "+
			"Nếu không có tham số, tra 7 ngày gần nhất. Luôn tra lại cho lượt hiện tại và chỉ báo số liệu trả về. Thiếu số liệu thì nói rõ. Khi truncated=true, báo kết quả chưa đầy đủ và đề nghị thu hẹp khoảng ngày.",
		"kiotviet_invoices", nil, "invoice_code", "from_date", "to_date",
	)
}

func isKiotVietReconcileTool(tool erpMCPTool) bool {
	return tool.Name == agents.ToolReconcileKiotVietInvoices
}

func kiotVietMCPConfigured(tenantID string) bool {
	if db.DB == nil || tenantID == "" {
		return false
	}
	var count int64
	return db.DB.Model(&models.KiotVietConnection{}).Where("tenant_id = ?", tenantID).Count(&count).Error == nil && count == 1
}

func kiotVietMCPVisible(ctx context.Context, tenantID, agentType string, permissions *engine.GroupPermissionContext) bool {
	if agentType != agents.TierPublic {
		return false
	}
	// An unsigned schema-discovery request may see that the tool exists. A
	// signed turn sees it only while its exact live customer binding is valid.
	if permissions == nil {
		return kiotVietMCPConfigured(tenantID)
	}
	_, err := resolveKiotVietMCPScope(ctx, tenantID, permissions)
	return err == nil
}

type kiotVietMCPScope struct {
	customer   models.ZaloCustomer
	connection models.KiotVietConnection
}

func resolveKiotVietMCPScope(ctx context.Context, tenantID string, permissions *engine.GroupPermissionContext) (kiotVietMCPScope, error) {
	var scope kiotVietMCPScope
	if db.DB == nil || permissions == nil || tenantID == "" ||
		permissions.TenantID != tenantID || permissions.AgentType != agents.TierPublic ||
		permissions.VerifiedZaloCustomerID == "" || permissions.ChannelID == "" ||
		permissions.ZaloUserID == "" || permissions.ZaloGroupID != "" || permissions.GroupGuest || permissions.DryRun || permissions.Simulate {
		return scope, errKiotVietForbidden
	}
	database := db.DB.WithContext(ctx)
	if err := database.Where("id = ? AND tenant_id = ? AND status = ? AND kiotviet_branch_id > 0",
		permissions.VerifiedZaloCustomerID, tenantID, "approved").Take(&scope.customer).Error; err != nil {
		return scope, errKiotVietForbidden
	}
	if !scope.customer.NeedsManagement {
		managed, err := db.ManagedViaGroupCustomerIDs(database, tenantID, []string{scope.customer.ID})
		if err != nil || !managed[scope.customer.ID] {
			return scope, errKiotVietForbidden
		}
	}
	if err := database.Where("tenant_id = ?", tenantID).Take(&scope.connection).Error; err != nil {
		return scope, errKiotVietUnavailable
	}
	if scope.connection.RetailerID <= 0 || scope.customer.KiotVietBranchRetailerID != scope.connection.RetailerID {
		return scope, errKiotVietForbidden
	}
	var owners int64
	if err := database.Model(&models.ZaloCustomer{}).
		Where("tenant_id = ? AND kiotviet_branch_retailer_id = ? AND kiotviet_branch_id = ?",
			tenantID, scope.connection.RetailerID, scope.customer.KiotVietBranchID).Count(&owners).Error; err != nil || owners != 1 {
		return scope, errKiotVietForbidden
	}

	var channel models.Channel
	if err := database.Where("id = ? AND tenant_id = ? AND is_active = ?", permissions.ChannelID, tenantID, true).
		Take(&channel).Error; err != nil {
		return scope, errKiotVietForbidden
	}
	if permissions.PersonalZalo {
		if channel.ChannelType != "personal_zalo_import" || !channel.PersonalZaloAutoReplyEnabled {
			return scope, errKiotVietForbidden
		}
		var count int64
		err := database.Model(&models.PersonalZaloIdentityLink{}).
			Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND kind = ? AND target_id = ? AND sender_id = ? AND verified_at IS NOT NULL",
				tenantID, channel.ID, channel.ExternalID, personalZaloCustomerIdentity,
				scope.customer.ID, permissions.ZaloUserID).Count(&count).Error
		if err != nil || count != 1 {
			return scope, errKiotVietForbidden
		}
	} else if channel.ChannelType != "zalo_oa" || !channel.AutoReplyEnabled ||
		scope.customer.ZaloUserID != permissions.ZaloUserID {
		return scope, errKiotVietForbidden
	}
	return scope, nil
}

var (
	errKiotVietForbidden   = errors.New("kiotviet scope forbidden")
	errKiotVietUnavailable = errors.New("kiotviet integration unavailable")
	callKiotVietReconcile  = func(ctx context.Context, credentials kiotviet.Credentials, branchID int64, input kiotviet.ReconcileInput) (kiotviet.Summary, error) {
		return kiotVietClient.Reconcile(ctx, credentials, branchID, input)
	}
)

func handleKiotVietReconcileTool(
	ctx context.Context,
	tenantID, agentType string,
	permissions *engine.GroupPermissionContext,
	args map[string]json.RawMessage,
) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if agentType != agents.TierPublic {
		return result(gin.H{"error": "forbidden_scope", "message": "Tính năng này chỉ dành cho khách hàng đã được xác thực."}, true)
	}
	input, err := parseKiotVietReconcileArgs(args)
	if err != nil {
		return result(gin.H{"error": "invalid_request", "message": "Mã hóa đơn hoặc khoảng ngày đối soát không hợp lệ."}, true)
	}
	scope, err := resolveKiotVietMCPScope(ctx, tenantID, permissions)
	if err != nil {
		return kiotVietMCPError(result, err)
	}
	cfg, err := config.Load()
	if err != nil {
		return kiotVietMCPError(result, errKiotVietUnavailable)
	}
	credentials, err := kiotVietCredentials(scope.connection, cfg.EncryptionKey)
	if err != nil {
		return kiotVietMCPError(result, errKiotVietUnavailable)
	}
	summary, err := callKiotVietReconcile(ctx, credentials, scope.customer.KiotVietBranchID, input)
	if err != nil {
		return kiotVietMCPError(result, err)
	}
	// Re-read every authorization input after the remote request. Revocation,
	// relinking or a connection switch that races the call must suppress data.
	current, err := resolveKiotVietMCPScope(ctx, tenantID, permissions)
	if err != nil || current.customer.KiotVietBranchID != scope.customer.KiotVietBranchID ||
		current.customer.KiotVietBranchRetailerID != scope.customer.KiotVietBranchRetailerID ||
		current.connection.RetailerID != scope.connection.RetailerID ||
		current.connection.Revision != scope.connection.Revision {
		return kiotVietMCPError(result, errKiotVietForbidden)
	}
	return result(gin.H{
		"from_date": summary.FromDate, "to_date": summary.ToDate,
		"invoices": summary.Invoices, "truncated": summary.Truncated,
	}, false)
}

func parseKiotVietReconcileArgs(args map[string]json.RawMessage) (kiotviet.ReconcileInput, error) {
	if len(args) > 3 {
		return kiotviet.ReconcileInput{}, kiotviet.ErrInvalidInput
	}
	values := map[string]*string{
		"invoice_code": new(string),
		"from_date":    new(string),
		"to_date":      new(string),
	}
	for key, raw := range args {
		value, ok := values[key]
		if !ok || len(raw) > 256 || string(raw) == "null" || json.Unmarshal(raw, value) != nil || len(*value) > 100 {
			return kiotviet.ReconcileInput{}, kiotviet.ErrInvalidInput
		}
		*value = strings.TrimSpace(*value)
	}
	return kiotviet.ReconcileInput{
		InvoiceCode: *values["invoice_code"],
		FromDate:    *values["from_date"],
		ToDate:      *values["to_date"],
	}, nil
}

func kiotVietMCPError(result func(any, bool) gin.H, err error) gin.H {
	switch {
	case errors.Is(err, errKiotVietForbidden):
		return result(gin.H{"error": "forbidden_scope", "message": "Khách hàng này chưa được phép đối soát KiotViet."}, true)
	case errors.Is(err, kiotviet.ErrInvalidInput):
		return result(gin.H{"error": "invalid_request", "message": "Mã hóa đơn hoặc khoảng ngày đối soát không hợp lệ."}, true)
	case errors.Is(err, kiotviet.ErrNotFound), errors.Is(err, kiotviet.ErrScope):
		return result(gin.H{"error": "invoice_not_found", "message": "Không tìm thấy hóa đơn KiotViet trong phạm vi của khách hàng này."}, false)
	case errors.Is(err, kiotviet.ErrCredentials):
		return result(gin.H{"error": "kiotviet_invalid_credentials", "message": "Kết nối KiotViet cần được xác thực lại."}, true)
	default:
		return result(gin.H{"error": "kiotviet_unavailable", "message": "Chưa thể đối soát KiotViet lúc này. Vui lòng thử lại sau."}, true)
	}
}
