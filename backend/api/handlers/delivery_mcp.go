package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// lookup_delivery reads Cloudify delivery lists (bảng kê giao hàng): an
// order whose export slip is on a list has been put on a delivery run, so
// it is on its way to the customer. The customer follows the same scope
// rules as lookup_order (the "orders" resource).

const (
	deliveryLookupDefaultDays = 3
	deliveryLookupMaxDays     = 14
	deliveryLookupMaxLines    = 40
	deliveryLookupTimeout     = 25 * time.Second
)

func deliveryMCPTool(tenantID string) erpMCPTool {
	return erpMCPTool{
		Name:        agents.ToolLookupDelivery,
		Description: engine.TaskPromptInstructions(tenantID, engine.PromptDeliveryTool),
		resource:    "orders",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"search":        map[string]any{"type": "string", "description": "Mã đơn hàng, số phiếu xuất hoặc số bảng kê cần tra. Bỏ trống để xem mọi đơn trong khoảng ngày."},
				"customer_code": map[string]any{"type": "string", "description": "Mã khách hàng khi nhân viên tra hộ, hoặc khi khách có nhiều mã muốn chọn một. Khách tự hỏi thì bỏ trống."},
				"days":          map[string]any{"type": "integer", "description": "Số ngày gần nhất cần xem (1-14, mặc định 3)."},
			},
			"additionalProperties": false,
		},
	}
}

type deliveryLookupArgs struct {
	Search       string `json:"search"`
	CustomerCode string `json:"customer_code"`
	Days         int    `json:"days"`
}

// deliveryFetch reads the lists; a test replaces it.
var deliveryFetch = func(ctx context.Context, tenantID string, since, now time.Time) ([]map[string]any, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	erpURL, erpDB, erpLogin, erpPassword, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil {
		return nil, err
	}
	if erpURL == "" || erpLogin == "" || erpPassword == "" {
		return nil, errors.New("cloudify credentials missing")
	}
	settings, _ := cloudifyorders.LoadSettings(db.DB, tenantID)
	client := &pkg.CloudifyClient{BaseURL: erpURL, DB: erpDB, Login: erpLogin, Password: erpPassword}
	return cloudifyorders.FetchDeliveryLists(ctx, client, pkg.DeliveryListFilter{Since: since}, now, settings.Delivery.Endpoint)
}

// handleDeliveryTool verifies the turn's token and reads the delivery lists
// of the customers the turn may see.
func handleDeliveryTool(ctx context.Context, tenantID, agentType, permissionToken string, rawArgs map[string]json.RawMessage) gin.H {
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
	if !isERPActive(tenantID, agentType) {
		return result(gin.H{"error": "erp_inactive", "message": "Tích hợp ERP đang tắt."}, true)
	}
	var args deliveryLookupArgs
	data, _ := json.Marshal(rawArgs)
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&args) != nil {
		return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
	}
	args.Search = strings.TrimSpace(args.Search)
	if len([]rune(args.Search)) > 64 {
		return result(gin.H{"error": "invalid_arguments", "message": "search quá dài."}, true)
	}
	days := args.Days
	if days <= 0 {
		days = deliveryLookupDefaultDays
	}
	days = min(days, deliveryLookupMaxDays)

	visible, scope, err := deliveryCustomerScope(permissions, args.CustomerCode)
	if err != nil {
		engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolLookupDelivery, rawArgs, true)
		writeAuditLog(tenantID, permissions, agents.ToolLookupDelivery, scope, nil, args.CustomerCode, http.StatusForbidden, 0, "")
		return result(gin.H{"status": "error", "message": err.Error()}, true)
	}

	ctx, cancel := context.WithTimeout(ctx, deliveryLookupTimeout)
	defer cancel()
	now := time.Now()
	rows, err := deliveryFetch(ctx, tenantID, now.AddDate(0, 0, -days), now)
	if err != nil {
		noteERPToolFailure(ctx, err)
		log.Printf("[lookup_delivery] tenant=%s read failed: %v", tenantID, err)
		writeAuditLog(tenantID, permissions, agents.ToolLookupDelivery, scope, nil, args.Search, http.StatusBadGateway, 0, "")
		return result(gin.H{"error": "erp_data_unavailable", "message": "Chưa thể lấy bảng kê giao hàng từ ERP. Vui lòng thử lại sau."}, true)
	}
	lines := filterDeliveryLines(cloudifyorders.ParseDeliveryLists(rows), visible, args.Search)
	body := deliveryLookupResult(lines, days, permissions.AgentType == "private", args.Search)
	engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolLookupDelivery, rawArgs, false)
	writeAuditLog(tenantID, permissions, agents.ToolLookupDelivery, scope, nil, args.Search, http.StatusOK, len(lines), "")
	return result(body, false)
}

// deliveryCustomerScope returns whose lines the turn may read: nil with
// scope "all" for staff who may see every customer and named none.
func deliveryCustomerScope(permissions *engine.GroupPermissionContext, requested string) ([]string, string, error) {
	requested = leadingCustomerCode(strings.TrimSpace(requested))
	allowed, scope, _ := permissions.IsResourceAllowed("orders")
	// Personal Zalo staff grants have no assigned-group mapping (as in
	// ERPQuery): a narrowed private scope reads nothing.
	if permissions.PersonalZalo && permissions.AgentType == "private" && scope != "all" {
		allowed = false
	}
	if !allowed {
		return nil, scope, errors.New("Tài khoản này không được xem đơn hàng và giao hàng qua chatbot.")
	}
	own := ownCustomerCodesLeading(permissions, permissions.TenantID)
	if permissions.AgentType != "private" {
		if len(own) == 0 {
			return nil, scope, errors.New("Chưa xác định được mã khách hàng của người đang chat.")
		}
		if requested == "" {
			return own, scope, nil
		}
		for _, code := range own {
			if strings.EqualFold(code, requested) {
				return []string{code}, scope, nil
			}
		}
		return nil, scope, errors.New("Mã khách hàng này không thuộc tài khoản đang chat.")
	}
	var assigned []string
	if scope == "assigned" {
		var groupIDs []string
		for _, g := range permissions.Groups {
			groupIDs = append(groupIDs, g.GroupID)
		}
		assigned, _ = resolveGroupCustomerCodes(permissions.TenantID, groupIDs)
	}
	if requested != "" {
		if !isOrderAuthorized(requested, scope, own, assigned) {
			return nil, scope, errors.New("Bạn không có quyền xem đơn của khách hàng này.")
		}
		return []string{requested}, scope, nil
	}
	switch scope {
	case "all":
		return nil, scope, nil
	case "assigned":
		codes := make([]string, 0, len(assigned))
		for _, code := range assigned {
			if code = leadingCustomerCode(code); code != "" {
				codes = append(codes, code)
			}
		}
		if len(codes) == 0 {
			return nil, scope, errors.New("Bạn chưa được giao khách hàng nào.")
		}
		return codes, scope, nil
	default:
		if len(own) == 0 {
			return nil, scope, errors.New("Hãy cho biết mã khách hàng cần tra.")
		}
		return own, scope, nil
	}
}

// filterDeliveryLines keeps the lines of the visible customers (nil: every
// customer) that match search, newest list first.
func filterDeliveryLines(lines []cloudifyorders.DeliveryLine, visible []string, search string) []cloudifyorders.DeliveryLine {
	needle := strings.ToUpper(strings.Join(strings.Fields(search), ""))
	out := make([]cloudifyorders.DeliveryLine, 0, len(lines))
	for _, line := range lines {
		if visible != nil && (line.Customer == "" || !codesContain(visible, line.Customer)) {
			continue
		}
		if needle != "" && !slices.ContainsFunc([]string{line.OrderCode, line.SlipCode, line.ListCode}, func(value string) bool {
			return value != "" && strings.Contains(strings.ToUpper(strings.Join(strings.Fields(value), "")), needle)
		}) {
			continue
		}
		out = append(out, line)
	}
	slices.SortStableFunc(out, func(a, b cloudifyorders.DeliveryLine) int {
		at, _ := cloudifyorders.ListTime(a.ListDate)
		bt, _ := cloudifyorders.ListTime(b.ListDate)
		if c := bt.Compare(at); c != 0 {
			return c
		}
		switch {
		case a.ID > b.ID:
			return -1
		case a.ID < b.ID:
			return 1
		}
		return 0
	})
	return out
}

// deliveryLookupResult is what the model reads. Staff also see the list's
// and line's notes; customers see their own lines only, without notes.
func deliveryLookupResult(lines []cloudifyorders.DeliveryLine, days int, staff bool, search string) gin.H {
	shown := lines
	if len(shown) > deliveryLookupMaxLines {
		shown = shown[:deliveryLookupMaxLines]
	}
	rows := make([]gin.H, 0, len(shown))
	lists := map[string]bool{}
	for _, line := range lines {
		lists[line.ListCode] = true
	}
	for _, line := range shown {
		row := gin.H{
			"so_bang_ke":        line.ListCode,
			"ngay_len_bang_ke":  cloudifyorders.FormatListTime(line.ListDate),
			"ma_don":            line.OrderCode,
			"phieu_xuat":        line.SlipCode,
			"ma_khach_hang":     line.Customer,
			"ten_khach_hang":    line.Name,
			"dia_chi_giao_hang": line.Address,
			"nha_van_chuyen":    line.Carrier,
			"nguoi_giao":        line.Shipper,
			"so_tien_phai_thu":  line.Amount,
			"trang_thai":        cloudifyorders.DeliveryStatusName(line.Status),
		}
		if line.Collected > 0 {
			row["so_tien_thu_thuc_te"] = line.Collected
		}
		if staff {
			if line.Note != "" {
				row["ghi_chu"] = line.Note
			}
			if line.ListNote != "" {
				row["dien_giai_bang_ke"] = line.ListNote
			}
		}
		for key, value := range row {
			if value == "" {
				delete(row, key)
			}
		}
		rows = append(rows, row)
	}
	body := gin.H{
		"status":     "success",
		"resource":   "delivery_lists",
		"days":       days,
		"count":      len(lines),
		"list_count": len(lists),
		"deliveries": rows,
		"on_the_way": len(lines) > 0,
	}
	if search != "" {
		body["search"] = search
	}
	if len(lines) > len(shown) {
		body["truncated"] = true
	}
	return body
}
