package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const orderStatusFilterNotDispatched = "not_dispatched"

func respondWithUndispatchedOrders(c *gin.Context, client *pkg.CloudifyClient, tenantID string, perm *engine.GroupPermissionContext, scope string, ownCodes, allowedCodes []string, filter orderLookupFilter) {
	var codes []string
	switch {
	case perm.AgentType == "private" && filter.CustomerCode == "":
		c.JSON(http.StatusBadRequest, gin.H{"error": "order_customer_required",
			"message": "Vui lòng cung cấp mã khách hàng để tra đơn chưa đi."})
		return
	case perm.AgentType == "private" && scope == "all":
		codes = []string{leadingCustomerCode(filter.CustomerCode)}
	case perm.AgentType == "private" && scope == "assigned":
		codes = slices.Clone(allowedCodes)
	default:
		codes = slices.Clone(ownCodes)
	}
	codes = slices.DeleteFunc(codes, func(code string) bool {
		code = leadingCustomerCode(code)
		return code == "" || !isOrderAuthorized(code, scope, ownCodes, allowedCodes) ||
			(filter.CustomerCode != "" && !codesContain([]string{code}, filter.CustomerCode))
	})
	if len(codes) == 0 || perm.GroupGuest {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden_scope", "message": ordersCustomerOutOfScopeText})
		writeAuditLog(tenantID, perm, "orders", scope, nil, orderStatusFilterNotDispatched, http.StatusForbidden, 0, c.ClientIP())
		return
	}
	for i := range codes {
		codes[i] = leadingCustomerCode(codes[i])
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	orders, err := searchUndispatchedOrders(ctx, client, codes, filter.Dates)
	if err != nil {
		log.Printf("[orders_query] tenant %s could not read undispatched orders: %v", tenantID, err)
		writeAuditLog(tenantID, perm, "orders", scope, nil, orderStatusFilterNotDispatched, http.StatusBadGateway, 0, c.ClientIP())
		c.JSON(http.StatusBadGateway, gin.H{"error": "erp_unavailable",
			"message": "Chưa kiểm tra được đầy đủ các đơn chưa đi trong ERP."})
		return
	}

	const maxListed = 20
	result := gin.H{
		"status": "success", "resource": "orders", "source": "cloudify_live", "scope": scope,
		"status_filter": orderStatusFilterNotDispatched, "count": len(orders),
		"orders": trimOrdersForLLM(orders, maxListed), "orders_truncated": len(orders) > maxListed,
	}
	if !filter.Dates.From.IsZero() {
		result["date_basis"] = "order_created"
		result["from"] = formatDate(filter.Dates.From)
		result["to"] = formatDate(filter.Dates.To)
	}
	writeAuditLog(tenantID, perm, "orders", scope, nil, orderStatusFilterNotDispatched, http.StatusOK, len(orders), c.ClientIP())
	c.JSON(http.StatusOK, result)
}

func searchUndispatchedOrders(ctx context.Context, client *pkg.CloudifyClient, codes []string, dates orderLookupRange) ([]map[string]any, error) {
	const pageSize = 200
	waiting := []string{"0", "1", "4"}  // Chưa thực hiện, Đang thực hiện, Chờ giao.
	excluded := []string{"2", "3", "5"} // Hoàn thành, Hủy bỏ, Đang giao.
	orders := []map[string]any{}
	var lastID int64
	for {
		domain := []any{
			[]any{"KHACH_HANG_ID.MA", "in", codes},
			"|", []any{"TRANG_THAI", "in", waiting}, []any{"TRANG_THAI_DUYET", "=", orderactions.ApprovalStatusPending},
		}
		if lastID > 0 {
			domain = append(domain, []any{"id", "<", lastID})
		}
		raw, err := client.CallKW(ctx, "account.ex.don.dat.hang", "search_read", []any{domain}, map[string]any{
			"fields": []string{"SO_DON_HANG", "KHACH_HANG_ID", "TRANG_THAI", "TRANG_THAI_DUYET", "THOI_GIAN_TAO", "NGAY_GIAO_HANG"},
			"limit":  pageSize, "order": "id desc",
		})
		if err != nil {
			return nil, err
		}
		var rows []map[string]any
		if err := json.Unmarshal(raw, &rows); err != nil || rows == nil || len(rows) > pageSize {
			return nil, fmt.Errorf("invalid Cloudify undispatched order page")
		}
		for _, row := range rows {
			id, ok := orderRowID(row)
			if !ok || id <= 0 || (lastID > 0 && id >= lastID) {
				return nil, fmt.Errorf("invalid Cloudify undispatched order pagination")
			}
			lastID = id
			status := normalizeOrderLookupStatus(cloudifyText(row, "TRANG_THAI"))
			approval := cloudifyText(row, "TRANG_THAI_DUYET")
			pendingApproval := approval == orderactions.ApprovalStatusPending || strings.EqualFold(approval, "Chưa duyệt")
			if slices.Contains(excluded, status) || (!slices.Contains(waiting, status) && !pendingApproval) {
				continue
			}
			customerCode := orderCustomerCode(map[string]any{"MA_KHACH_HANG": row["KHACH_HANG_ID"]})
			if !codesContain(codes, customerCode) {
				continue
			}
			code := cloudifyText(row, "SO_DON_HANG")
			if code == "" {
				return nil, fmt.Errorf("Cloudify returned an undispatched order without an order code")
			}
			record := map[string]any{
				"order_id": code, "customer_code": customerCode,
				"status": status, "status_name": orderStatusDisplayName(status),
				"date": cloudifyText(row, "THOI_GIAN_TAO"),
			}
			if !dates.From.IsZero() {
				if _, ok := parseOrderDate(record); !ok {
					return nil, fmt.Errorf("Cloudify returned an undispatched order without a usable creation date")
				}
				if !dates.includesOrder(record) {
					continue
				}
			}
			switch {
			case pendingApproval:
				record["approval_status_name"] = "Chưa duyệt"
			case approval == orderactions.ApprovalStatusApproved || strings.EqualFold(approval, "Đã duyệt"):
				record["approval_status_name"] = "Đã duyệt"
			}
			if appointment, err := time.Parse(time.DateOnly, cloudifyText(row, "NGAY_GIAO_HANG")); err == nil {
				record["scheduled_delivery_date"] = formatDate(appointment)
			}
			orders = append(orders, record)
		}
		if len(rows) < pageSize {
			return orders, nil
		}
	}
}
