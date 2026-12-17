package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/dropship"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// lookup_shipment reads the carrier shipments the dropship inbox holds:
// the webhooks (Goship for every carrier, or a direct carrier) keep them
// current, so the model reads the latest journey without a carrier call.
// The customer follows the scope rules of lookup_order ("orders").

const (
	shipmentLookupDefaultDays = 14
	shipmentLookupMaxDays     = 90
	shipmentLookupMaxItems    = 20
	shipmentLookupEvents      = 6
)

// shipmentToolVisible lists the tool only where the shipping page is on; a
// test replaces it.
var shipmentToolVisible = dropship.TenantEnabled

func shipmentMCPTool(tenantID string) erpMCPTool {
	return erpMCPTool{
		Name:        agents.ToolLookupShipment,
		Description: engine.TaskPromptInstructions(tenantID, engine.PromptShipmentTool),
		resource:    "orders",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"search":        map[string]any{"type": "string", "description": "Mã vận đơn của hãng, mã Goship hoặc mã đơn hàng. Bỏ trống để xem các vận đơn gần đây."},
				"customer_code": map[string]any{"type": "string", "description": "Mã khách hàng khi nhân viên tra hộ. Khách tự hỏi thì bỏ trống."},
				"status": map[string]any{"type": "string", "enum": dropship.AgentStatuses,
					"description": "Lọc theo giai đoạn: active (chưa xong), problem (cần xử lý), delivered, returned, cancelled; mặc định all."},
				"days": map[string]any{"type": "integer", "description": "Số ngày gần nhất có cập nhật (1-90, mặc định 14). Bỏ qua khi có search."},
			},
			"additionalProperties": false,
		},
	}
}

type shipmentLookupArgs struct {
	Search       string `json:"search"`
	CustomerCode string `json:"customer_code"`
	Status       string `json:"status"`
	Days         int    `json:"days"`
}

// handleShipmentTool verifies the turn's token and answers from the inbox.
func handleShipmentTool(ctx context.Context, tenantID, agentType, permissionToken string, rawArgs map[string]json.RawMessage) gin.H {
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
	if !shipmentToolVisible(tenantID) {
		return result(gin.H{"error": "shipping_unavailable", "message": "Trang Vận chuyển chưa bật cho doanh nghiệp này."}, true)
	}
	var args shipmentLookupArgs
	data, _ := json.Marshal(rawArgs)
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&args) != nil {
		return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
	}
	args.Search = strings.TrimSpace(args.Search)
	args.Status = strings.TrimSpace(strings.ToLower(args.Status))
	if len([]rune(args.Search)) > 100 || args.Status != "" && !slices.Contains(dropship.AgentStatuses, args.Status) {
		return result(gin.H{"error": "invalid_arguments", "message": "search quá dài hoặc status không hợp lệ."}, true)
	}
	days := args.Days
	if days <= 0 {
		days = shipmentLookupDefaultDays
	}
	days = min(days, shipmentLookupMaxDays)

	visible, scope, err := deliveryCustomerScope(permissions, args.CustomerCode)
	if err != nil {
		engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolLookupShipment, rawArgs, true)
		writeAuditLog(tenantID, permissions, agents.ToolLookupShipment, scope, nil, args.CustomerCode, http.StatusForbidden, 0, "")
		return result(gin.H{"status": "error", "message": err.Error()}, true)
	}
	found, err := dropship.FindForAgent(ctx, db.DB, tenantID, dropship.AgentQuery{
		Customers: visible, Search: args.Search, Since: time.Now().AddDate(0, 0, -days), Status: args.Status,
		IncludeSandbox: permissions.DryRun, Limit: shipmentLookupMaxItems, EventsPerItem: shipmentLookupEvents,
	})
	if err != nil {
		writeAuditLog(tenantID, permissions, agents.ToolLookupShipment, scope, nil, args.Search, http.StatusBadGateway, 0, "")
		return result(gin.H{"error": "shipping_data_unavailable", "message": "Chưa đọc được dữ liệu vận đơn. Vui lòng thử lại sau."}, true)
	}
	staff := permissions.AgentType == agents.TierPrivate
	engine.RecordZaloERPReadOutcome(ctx, permissions, agents.ToolLookupShipment, rawArgs, false)
	writeAuditLog(tenantID, permissions, agents.ToolLookupShipment, scope, nil, args.Search, http.StatusOK, found.Total, "")
	return result(shipmentLookupResult(found, days, staff, args), false)
}

// shipmentLookupResult is what the model reads. Customers see their own
// shipments without money or internal codes; staff see every detail.
func shipmentLookupResult(found dropship.AgentResult, days int, staff bool, args shipmentLookupArgs) gin.H {
	rows := make([]gin.H, 0, len(found.Shipments))
	for _, item := range found.Shipments {
		view := item.View
		row := gin.H{
			"ma_van_don":      view.DisplayCode,
			"hang_van_chuyen": view.CarrierName,
			"giai_doan":       dropship.PhaseLabel(view.Phase),
			"trang_thai":      view.StatusText,
			"link_tra_cuu":    view.TrackingURL,
		}
		if dropship.PhaseProblem(view.Phase) {
			row["can_xu_ly"] = true
		}
		if view.StatusAt != nil {
			row["cap_nhat_luc"] = pkg.ToVN(*view.StatusAt).Format("15:04 02/01/2006")
		}
		reference := view.OrderReference
		if view.Origin == "carrier" {
			reference = view.CarrierReference
		}
		if reference != "" && !strings.HasPrefix(reference, "EXT-") {
			row["ma_don"] = reference
		}
		details := view.DetailValues
		if staff {
			row["nguon"] = view.SourceName
			if view.CarrierCode != view.DisplayCode {
				row["ma_nguon"] = view.CarrierCode
			}
			if view.CustomerCode != "" {
				row["ma_khach_hang"] = view.CustomerCode
			} else {
				row["chua_gan_khach"] = true
			}
			if view.Sandbox {
				row["thu_nghiem"] = true
			}
		} else {
			details = dropship.CustomerDetails(details)
		}
		info, money := shipmentDetailLines(details, staff)
		if staff && view.CarrierFee != nil {
			money["phi_van_chuyen"] = *view.CarrierFee
		}
		if len(info) > 0 {
			row["thong_tin"] = info
		}
		// Money sits under "so_tien" so the order-price redaction (a group
		// whose CRM group has an owner) drops it whole.
		if staff && len(money) > 0 {
			row["so_tien"] = money
		}
		if len(item.Events) > 0 {
			journey := make([]gin.H, 0, len(item.Events))
			for _, event := range item.Events {
				step := gin.H{"luc": pkg.ToVN(event.At).Format("15:04 02/01/2006"), "trang_thai": event.Label}
				if event.Description != "" && event.Description != event.Label {
					step["mo_ta"] = event.Description
				}
				journey = append(journey, step)
			}
			row["hanh_trinh"] = journey
		}
		for key, value := range row {
			if value == "" {
				delete(row, key)
			}
		}
		rows = append(rows, row)
	}
	body := gin.H{
		"status":    "success",
		"resource":  "shipments",
		"count":     found.Total,
		"shipments": rows,
	}
	if args.Search != "" {
		body["search"] = args.Search
	} else {
		body["days"] = days
	}
	if args.Status != "" && args.Status != "all" {
		body["status_filter"] = args.Status
	}
	if found.Total > len(rows) || found.Capped {
		body["truncated"] = true
	}
	if staff && len(found.ByPhase) > 0 {
		phases := gin.H{}
		for phase, count := range found.ByPhase {
			phases[dropship.PhaseLabel(phase)] = count
		}
		body["theo_giai_doan"] = phases
	}
	return body
}

// shipmentDetailLines labels the shipment's details for the model with the
// catalog's names and sets the money ones apart; a key outside the catalog
// keeps its own name (staff only: customers never see it).
func shipmentDetailLines(details map[string]any, staff bool) (info, money gin.H) {
	info, money = gin.H{}, gin.H{}
	keys := make([]string, 0, len(details))
	for key := range details {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := details[key]
		switch key {
		case "tracking_code", "source_code":
			continue // already in ma_van_don / ma_nguon
		}
		format := dropship.DetailFormat(key)
		if !staff && format == "" {
			continue
		}
		switch format {
		case "flag":
			if value != true {
				continue
			}
			value = "có"
		case "payer":
			switch fmt.Sprint(value) {
			case "1":
				value = "người gửi trả"
			case "0":
				value = "người nhận trả"
			}
		case "grams":
			value = fmt.Sprintf("%v g", value)
		}
		if text := strings.TrimSpace(fmt.Sprint(value)); text == "" || text == "<nil>" {
			continue
		}
		if dropship.DetailGroup(key) == "money" {
			money[dropship.DetailLabel(key)] = value
			continue
		}
		info[dropship.DetailLabel(key)] = value
	}
	return info, money
}
