package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/dropship"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/notifications"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/tenantpath"
)

// Staff shipment tools: assign_shipment gives an imported parcel its
// customer (the web page's rules, package dropship); draft_shipment fills
// the web booking form for staff to check and book. assign_shipment writes:
// it needs the order update grant, acts only for customers in that grant's
// scope, and never runs in a preview turn. draft_shipment books nothing: it
// needs the orders grant that reads them.

func shipmentStaffMCPTools(tenantID string) []erpMCPTool {
	text := map[string]any{"type": "string"}
	described := func(description string) map[string]any {
		return map[string]any{"type": "string", "description": description}
	}
	integer := func(description string) map[string]any {
		return map[string]any{"type": "integer", "description": description}
	}
	return []erpMCPTool{
		{
			Name:        agents.ToolAssignShipment,
			Description: engine.TaskPromptInstructions(tenantID, engine.PromptShipmentAssignTool),
			resource:    resourceOrderUpdate,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"code":          described("Mã vận đơn của hãng, mã Goship hoặc mã đơn mà vận đơn mang."),
					"customer_code": described("Mã khách hàng nhận vận đơn. Bỏ trống khi chỉ bổ sung nhóm hay đơn cho vận đơn đã gán."),
					"group":         described("Tên nhóm nhận thông báo, khi nhân viên nói rõ."),
					"order_code":    described("Mã đơn hàng Cloudify mà kiện mang, khi nhân viên nói rõ."),
				},
				"required":             []string{"code"},
				"additionalProperties": false,
			},
		},
		{
			Name:        agents.ToolDraftShipment,
			Description: engine.TaskPromptInstructions(tenantID, engine.PromptShipmentDraftTool),
			resource:    "orders",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"customer_code":   described("Mã khách hàng của vận đơn."),
					"group":           described("Tên nhóm nhận thông báo, khi nhân viên nói rõ."),
					"order_reference": described("Mã đơn hàng in trên vận đơn."),
					"provider":        described("Nguồn đặt (goship, ghn...) khi nhân viên nói rõ; bỏ trống để form tự chọn."),
					"recipient": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name": text, "phone": text, "address": described("Số nhà, đường."),
							"province": described("Tỉnh/thành phố."), "district": described("Quận/huyện, nếu có."),
							"ward": described("Phường/xã."), "street": text,
						},
						"additionalProperties": false,
					},
					"parcel": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"description": described("Tên hàng."), "weight_grams": integer("Cân nặng (gram)."),
							"length_cm": integer("Dài (cm)."), "width_cm": integer("Rộng (cm)."), "height_cm": integer("Cao (cm)."),
							"declared_value": integer("Giá trị khai báo (đồng)."),
						},
						"additionalProperties": false,
					},
				},
				"additionalProperties": false,
			},
		},
	}
}

func isShipmentStaffTool(name string) bool {
	return name == agents.ToolAssignShipment || name == agents.ToolDraftShipment
}

// shipmentStaffToolHidden: a preview turn (a dry run, an Internbot draft)
// never gets the tool that saves an assignment and queues notices.
func shipmentStaffToolHidden(p *engine.GroupPermissionContext, name string) bool {
	return name == agents.ToolAssignShipment && p != nil && (p.DryRun || personalZaloOrderPreview(p))
}

// writeScopeCustomers tells the customers a write grant's scope covers, as
// the order drafts check them (loadDraftOrderByCode).
func writeScopeCustomers(p *engine.GroupPermissionContext, scope string) func(string) bool {
	var own, assigned []string
	switch scope {
	case "assigned":
		groupIDs := make([]string, 0, len(p.Groups))
		for _, group := range p.Groups {
			groupIDs = append(groupIDs, group.GroupID)
		}
		assigned, _ = resolveGroupCustomerCodes(p.TenantID, groupIDs)
	case "own":
		own = ownCustomerCodesLeading(p, p.TenantID)
	}
	return func(customer string) bool {
		return isOrderAuthorized(leadingCustomerCode(customer), scope, own, assigned)
	}
}

// shipmentStaffFaults words the dropship refusals for the model.
var shipmentStaffFaults = map[string]string{
	"not_found":                         "Không thấy vận đơn tạo ngoài CQA nào mang mã này (vận đơn đặt trong CQA đã có khách).",
	"dropship_code_ambiguous":           "Mã này khớp nhiều vận đơn; hãy hỏi nhân viên mã vận đơn cụ thể trong danh sach_khop.",
	"dropship_customer_forbidden":       "Nhân viên này không được thao tác cho khách hàng đó.",
	"crm_group_binding_required":        "Không có nhóm nào đúng tên đó phục vụ khách này; hỏi lại tên nhóm hoặc bỏ trống group.",
	"dropship_identity_choice_required": "Khách có nhiều nhóm nhận tin; hỏi nhân viên chọn nhóm (group).",
	"shipment_state_conflict":           "Vận đơn đã tính phí, đã có chứng từ hoặc vừa đổi; không sửa qua trợ lý được. Nhờ người phụ trách sửa trên trang Vận chuyển.",
	"refresh_conflict":                  "Vận đơn đang gửi thông báo; thử lại sau ít phút.",
	"dropship_order_unknown":            "Không tìm thấy mã đơn hàng này.",
	"dropship_order_lookup_failed":      "Chưa đọc được đơn hàng lúc này; thử lại sau.",
	"dropship_order_cancelled":          "Đơn hàng này đã hủy.",
	"dropship_order_customer_unknown":   "Đơn hàng chưa có mã khách; cần customer_code.",
	"dropship_order_customer_mismatch":  "Đơn hàng thuộc khách khác với customer_code.",
	"dropship_order_reference_invalid":  "Mã đơn in trên vận đơn chỉ nhận chữ không dấu, số và - _ . /; hỏi nhân viên mã đúng như sẽ in (ví dụ DH000016).",
	"invalid_input":                     "Tham số không hợp lệ.",
}

func handleShipmentStaffTool(ctx context.Context, tenantID string, permissions *engine.GroupPermissionContext, name string, rawArgs map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	if permissions == nil || permissions.TenantID != tenantID || permissions.AgentType != agents.TierPrivate {
		return result(gin.H{"error": "forbidden_token"}, true)
	}
	if !shipmentToolVisible(tenantID) {
		return result(gin.H{"error": "shipping_unavailable", "message": "Trang Vận chuyển chưa bật cho doanh nghiệp này."}, true)
	}
	if shipmentStaffToolHidden(permissions, name) {
		return result(gin.H{"error": "dry_run", "message": "Đang chạy thử: công cụ ghi dữ liệu không được gọi."}, true)
	}
	resource := "orders"
	if name == agents.ToolAssignShipment {
		resource = resourceOrderUpdate
	}
	allowed, writeScope := orderactions.WriteScope(permissions, resource)
	if !allowed {
		return result(gin.H{"error": "forbidden_scope", "message": "Tài khoản này không được thao tác đơn hàng qua trợ lý."}, true)
	}
	decode := func(target any) bool {
		data, _ := json.Marshal(rawArgs)
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		return decoder.Decode(target) == nil
	}
	mayActFor := func(customer string) bool {
		_, _, err := deliveryCustomerScope(permissions, customer)
		return err == nil
	}
	if name == agents.ToolAssignShipment {
		mayActFor = writeScopeCustomers(permissions, writeScope)
	}
	fault := func(err error, extra gin.H) gin.H {
		body := gin.H{"status": "error", "error": "shipping_data_unavailable", "message": "Chưa thực hiện được lúc này. Vui lòng thử lại sau."}
		var failure *dropship.Fault
		if errors.As(err, &failure) {
			body["error"] = failure.Code
			if message, ok := shipmentStaffFaults[failure.Code]; ok {
				body["message"] = message
			}
		}
		for key, value := range extra {
			body[key] = value
		}
		return result(body, true)
	}

	switch name {
	case agents.ToolAssignShipment:
		var args struct {
			Code         string `json:"code"`
			CustomerCode string `json:"customer_code"`
			Group        string `json:"group"`
			OrderCode    string `json:"order_code"`
		}
		if !decode(&args) {
			return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
		}
		cfg, err := config.Load()
		if err != nil {
			return result(gin.H{"error": "unavailable"}, true)
		}
		done, err := dropship.New(db.DB, cfg.EncryptionKey).AssignForAgent(ctx, tenantID, dropship.AgentStaff{UserID: permissions.StaffUserID, WhitelistID: permissions.StaffID}, dropship.AgentAssignment{
			Code: args.Code, CustomerCode: leadingCustomerCode(args.CustomerCode), Group: args.Group, OrderCode: args.OrderCode,
			MayActFor: mayActFor, IncludeSandbox: permissions.DryRun,
		})
		status, count := http.StatusOK, 1
		if err != nil {
			status, count = http.StatusConflict, 0
		}
		writeAuditLog(tenantID, permissions, agents.ToolAssignShipment, "write", nil, args.Code, status, count, "")
		if err != nil {
			var extra gin.H
			if len(done.Matches) > 0 {
				matches := make([]gin.H, 0, len(done.Matches))
				for _, view := range done.Matches {
					matches = append(matches, gin.H{"ma_van_don": view.DisplayCode, "hang_van_chuyen": view.CarrierName,
						"ma_khach_hang": view.CustomerCode, "giai_doan": dropship.PhaseLabel(view.Phase)})
				}
				extra = gin.H{"danh_sach_khop": matches}
			}
			return fault(err, extra)
		}
		view := done.View
		body := gin.H{"status": "success", "action": done.Action, "ma_van_don": view.DisplayCode, "hang_van_chuyen": view.CarrierName,
			"ma_khach_hang": view.CustomerCode, "giai_doan": dropship.PhaseLabel(view.Phase)}
		if view.GroupName != "" {
			body["nhom_nhan_tin"] = view.GroupName
		} else {
			body["chua_co_nhom_nhan_tin"] = true
		}
		if view.OrderCode != "" {
			body["ma_don"] = view.OrderCode
		}
		return result(body, false)

	case agents.ToolDraftShipment:
		var draft dropship.BookingDraft
		if !decode(&draft) {
			return result(gin.H{"error": "invalid_arguments", "message": "Tham số không hợp lệ."}, true)
		}
		draft.CustomerCode = leadingCustomerCode(draft.CustomerCode)
		missing, err := draft.Normalize()
		if err != nil {
			return fault(err, nil)
		}
		if len(missing) > 0 {
			return result(gin.H{"status": "need_more", "missing": missing,
				"message": "Còn thiếu thông tin bắt buộc; hỏi nhân viên rồi gọi lại."}, true)
		}
		if !mayActFor(draft.CustomerCode) {
			return fault(&dropship.Fault{Status: http.StatusForbidden, Code: "dropship_customer_forbidden"}, nil)
		}
		base := strings.TrimSpace(notifications.ConfiguredAppBaseURL(tenantID))
		if base == "" {
			return result(gin.H{"error": "app_url_missing", "message": "Chưa cấu hình địa chỉ web của ứng dụng (Cài đặt > app_url), nên chưa tạo được link."}, true)
		}
		writeAuditLog(tenantID, permissions, agents.ToolDraftShipment, "draft", nil, draft.OrderReference, http.StatusOK, 1, "")
		return result(gin.H{"status": "success", "link": dropship.DraftLink(base, tenantpath.For(tenantID), draft),
			"message": "Đã soạn sẵn. Gửi link cho nhân viên: mở link, kiểm tra thông tin, chọn giá cước rồi bấm Tạo vận đơn. Vận đơn chưa được tạo."}, false)
	}
	return result(gin.H{"error": "tool_not_found"}, true)
}
