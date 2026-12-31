package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/dropship"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

// assign_shipment from the in-app chat: the same assignment as the Zalo tool
// (handleShipmentStaffTool), previewed on the card and refused when the parcel
// changed since.
type appChatShipment struct {
	Code         string `json:"code"`
	CustomerCode string `json:"customer_code,omitempty"`
	Group        string `json:"group,omitempty"`
	OrderCode    string `json:"order_code,omitempty"`
	// Version is the parcel's when the card was made, Shown the parcel and
	// whom the card gives it to.
	Version *uint64             `json:"version,omitempty"`
	Shown   *appChatParcelOwner `json:"shown,omitempty"`
}

type appChatParcelOwner struct {
	ShipmentID   string `json:"shipment_id"` // the code can come to name another one
	CustomerCode string `json:"customer_code"`
	GroupID      string `json:"group_id"`
	OrderCode    string `json:"order_code"`
}

func appChatOwnerOf(view dropship.ShipmentView) appChatParcelOwner {
	return appChatParcelOwner{ShipmentID: view.ID, CustomerCode: view.CustomerCode, GroupID: view.CRMGroupID, OrderCode: view.OrderCode}
}

// assignment is in for the member's turn; false when they may not write.
func (in appChatShipment) assignment(scope *engine.GroupPermissionContext) (dropship.AgentAssignment, bool) {
	allowed, writeScope := orderactions.WriteScope(scope, resourceOrderUpdate)
	return dropship.AgentAssignment{Code: in.Code, CustomerCode: leadingCustomerCode(in.CustomerCode), Group: in.Group, OrderCode: in.OrderCode,
		MayActFor: writeScopeCustomers(scope, writeScope)}, allowed && shipmentToolVisible(scope.TenantID)
}

// appChatShipmentFault is a refusal in words; false for any other error.
func appChatShipmentFault(err error) (appChatRefusal, bool) {
	var fault *dropship.Fault
	if !errors.As(err, &fault) {
		return appChatRefusal{}, false
	}
	message, ok := shipmentStaffFaults[fault.Code]
	if !ok {
		message = "Hệ thống từ chối thao tác này. Vận đơn chưa thay đổi."
	}
	return appChatRefusal{fault.Code, message}, true
}

var errAppChatNoShipment = appChatRefusal{"forbidden_scope", "Tài khoản này không được gắn vận đơn qua trợ lý."}

func prepareAppChatShipment(ctx context.Context, person workspacePerson, scope *engine.GroupPermissionContext, args map[string]json.RawMessage) (appChatDraft, gin.H, error) {
	var in appChatShipment
	if !decodeToolArgs(args, &in) {
		return appChatDraft{}, nil, appChatRefusal{"invalid_arguments", "Tham số không hợp lệ."}
	}
	assignment, ok := in.assignment(scope)
	if !ok {
		return appChatDraft{}, nil, errAppChatNoShipment
	}
	cfg, err := config.Load()
	if err != nil {
		return appChatDraft{}, nil, err
	}
	assignment.Preview = true
	seen, err := dropship.New(db.DB, cfg.EncryptionKey).AssignForAgent(ctx, person.tenantID, dropship.AgentStaff{UserID: person.userID}, assignment)
	if err != nil {
		refusal, ok := appChatShipmentFault(err)
		if !ok {
			return appChatDraft{}, nil, err
		}
		answer := gin.H{"error": refusal.code, "message": refusal.message}
		if len(seen.Matches) > 0 {
			codes := make([]string, 0, len(seen.Matches))
			for _, view := range seen.Matches {
				codes = append(codes, strings.TrimSpace(view.DisplayCode+" "+view.CarrierName+" "+view.CustomerCode))
			}
			answer["danh_sach_khop"] = codes
		}
		return appChatDraft{}, answer, nil
	}
	was, next := seen.Was, seen.View
	if was.AssignedAt != nil && was.CustomerCode == next.CustomerCode && was.CRMGroupID == next.CRMGroupID && was.OrderCode == next.OrderCode {
		return appChatDraft{}, gin.H{"error": "nothing_to_update", "message": "Vận đơn này đã gắn đúng như vậy rồi."}, nil
	}
	shown := appChatOwnerOf(next)
	in.Version, in.Shown = &was.Version, &shown
	customer := func(code string) string {
		return customerText(code, cachedCustomerName(person.tenantID, leadingCustomerCode(code)))
	}
	card := appChatCard{Subject: next.DisplayCode}
	card.add("shipment", strings.Trim(next.DisplayCode+" · "+next.CarrierName, " ·"))
	if was.AssignedAt != nil {
		card.add("current_customer", customer(was.CustomerCode))
		card.add("current_group", was.GroupName)
		card.add("current_order", was.OrderCode)
	}
	card.add("customer", customer(next.CustomerCode))
	card.add("order", next.OrderCode)
	if next.GroupName == "" {
		card.add("group", "none")
	} else if card.add("group", next.GroupName); next.CRMGroupID != was.CRMGroupID && !next.Sandbox {
		card.add("notifies", next.GroupName) // the tracking notice goes to it
	}
	// On its way already: the customer hears of the pickup now (queuePickup),
	// unless only a missing group is filled in.
	if !next.Sandbox && (next.Phase == dropship.PhaseInTransit || next.Phase == dropship.PhaseDelivering) &&
		(was.AssignedAt == nil || was.CustomerCode != next.CustomerCode || was.OrderCode != next.OrderCode || was.CRMGroupID != "") {
		card.add("pickup_notice", "if_on")
	}
	stored, err := json.Marshal(in)
	return appChatDraft{Arguments: stored, Card: card}, nil, err
}

func runAppChatShipment(ctx context.Context, cfg *config.Config, person workspacePerson, action models.AppChatAction) appChatOutcome {
	var in appChatShipment
	if json.Unmarshal(action.Arguments, &in) != nil || in.Version == nil || in.Shown == nil {
		return appChatRefused(errAppChatStored.Error())
	}
	scope, err := appChatScope(ctx, person.tenantID, person.userID, action.MessageID, []string{action.Tool})
	if err != nil {
		log.Printf("[app-chat] action %s: %v", action.ID, err)
		return appChatAgain()
	}
	assignment, ok := in.assignment(&scope)
	if !ok {
		return appChatRefused(errAppChatNoShipment.message)
	}
	assignment.ExpectVersion = in.Version
	service := dropship.New(db.DB, cfg.EncryptionKey)
	// The group and the customer a parcel gets are chosen from the CRM and the
	// order, which can change while the card waits.
	assignment.Preview = true
	done, err := service.AssignForAgent(ctx, person.tenantID, dropship.AgentStaff{UserID: person.userID}, assignment)
	if err == nil {
		if appChatOwnerOf(done.View) != *in.Shown {
			return appChatRefused("Vận đơn, khách hoặc nhóm trên thẻ đã thay đổi sau khi soạn thẻ. Nhờ trợ lý soạn lại để xem nội dung mới.")
		}
		assignment.Preview = false
		done, err = service.AssignForAgent(ctx, person.tenantID, dropship.AgentStaff{UserID: person.userID}, assignment)
	}
	status, count := http.StatusOK, 1
	if err != nil {
		status, count = http.StatusConflict, 0
	}
	writeAuditLog(person.tenantID, &scope, agents.ToolAssignShipment, "write", nil, in.Code, status, count, "")
	if err != nil {
		refusal, ok := appChatShipmentFault(err)
		if !ok || refusal.code == "refresh_conflict" || refusal.code == "dropship_order_lookup_failed" {
			// Asking again is safe: a parcel that did change is refused.
			log.Printf("[app-chat] action %s: %v", action.ID, err)
			return appChatAgain()
		}
		return appChatRefused(refusal.message)
	}
	return appChatDone("Đã gắn vận đơn " + done.View.DisplayCode + " cho khách " + done.View.CustomerCode + ".")
}
