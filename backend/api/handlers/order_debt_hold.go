package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

const debtHoldOrderNote = orderactions.DebtHoldOrderNote

func stripDebtHoldOrderNote(note string) string {
	return strings.TrimSpace(strings.ReplaceAll(note, debtHoldOrderNote, ""))
}

type orderDebtHoldCheck func(context.Context, *models.OrderAction) (customerdebt.Hold, error)

type orderDebtHoldResult struct {
	hold customerdebt.Hold
	err  error
}

func liveOrderDebtHoldCheck(ctx context.Context, action *models.OrderAction) (customerdebt.Hold, error) {
	cfg, err := config.Load()
	if err != nil {
		return customerdebt.Hold{Reason: customerdebt.HoldReasonERPError}, err
	}
	return customerdebt.CheckHold(ctx, db.DB, action.TenantID, cfg.EncryptionKey, action.CustomerERPMA)
}

func liveApprovalDebtHoldCheck(ctx context.Context, action *models.OrderAction) (customerdebt.Hold, error) {
	cfg, err := config.Load()
	if err != nil {
		return customerdebt.Hold{Reason: customerdebt.HoldReasonERPError}, err
	}
	return customerdebt.CheckApprovalHold(ctx, db.DB, action.TenantID, cfg.EncryptionKey, action.CustomerERPMA)
}

func startOrderDebtHoldCheck(ctx context.Context, action *models.OrderAction, check orderDebtHoldCheck) <-chan orderDebtHoldResult {
	if check == nil {
		check = liveOrderDebtHoldCheck
	}
	result := make(chan orderDebtHoldResult, 1)
	probe := *action
	go func() {
		hold, err := check(ctx, &probe)
		result <- orderDebtHoldResult{hold: hold, err: err}
	}()
	return result
}

func storeOrderDebtHold(action *models.OrderAction, hold customerdebt.Hold) error {
	encoded, err := json.Marshal(hold)
	if err != nil {
		return err
	}
	value := string(encoded)
	action.DebtHold = &value
	return nil
}

func applyOrderDebtHold(action *models.OrderAction, body map[string]any, result orderDebtHoldResult) error {
	if err := storeOrderDebtHold(action, result.hold); err != nil {
		return err
	}
	if result.err != nil {
		// Creating an order is deliberately fail-open. The stored reason lets
		// staff diagnostics explain why the debt check could not be applied.
		return nil
	}
	if action.AgentType == agents.TierPublic && result.hold.Mode == customerdebt.HoldModeOn && result.hold.Blocked {
		markDebtHeldOrder(body)
	}
	return nil
}

func orderIsDebtHeld(action *models.OrderAction) bool {
	hold, ok := orderDebtHold(action)
	if !ok || action.AgentType != agents.TierPublic {
		return false
	}
	return hold.Mode == customerdebt.HoldModeOn && hold.Blocked
}

func orderDebtHold(action *models.OrderAction) (customerdebt.Hold, bool) {
	if action == nil || action.DebtHold == nil {
		return customerdebt.Hold{}, false
	}
	var hold customerdebt.Hold
	if json.Unmarshal([]byte(*action.DebtHold), &hold) != nil {
		return customerdebt.Hold{}, false
	}
	return hold, true
}

func addOrderDebtHoldResult(result gin.H, action *models.OrderAction) {
	held := orderIsDebtHeld(action)
	result["debt_hold"] = held
	if held {
		result["note"] = "Bản xác nhận đã ghi rõ đơn sẽ chờ duyệt do có công nợ quá hạn. Không hứa thời điểm soạn hoặc giao hàng."
	}
}

func appendOrderDebtHoldConfirmation(ctx context.Context, p *engine.GroupPermissionContext, action *models.OrderAction, ttlSuffix string) {
	hold, ok := orderDebtHold(action)
	if !ok || hold.Reason != customerdebt.HoldReasonOverdueDebt || hold.Mode == customerdebt.HoldModeOff ||
		(p.AgentType == agents.TierPublic && (hold.Mode != customerdebt.HoldModeOn || !hold.Blocked)) {
		return
	}
	action.DebtAmountVisible = orderDebtAmountVisible(p, action) && !orderPricesHidden(ctx, p)
	prompt := engine.PromptOrderDebtHoldConfirm
	if p.AgentType == agents.TierPrivate {
		prompt = engine.PromptOrderDebtHoldStaff
	}
	warning := strings.TrimSpace(orderactions.RenderDebtHold(action, prompt, action.DebtAmountVisible))
	if warning == "" {
		return
	}
	summary := strings.TrimSuffix(action.Summary, ttlSuffix)
	action.Summary = strings.TrimRight(summary, "\n") + "\n" + warning + "\n" + ttlSuffix
}

func orderDebtAmountVisible(p *engine.GroupPermissionContext, action *models.OrderAction) bool {
	if p == nil || action == nil || !customerDebtToolAllowed(p, agents.ToolLookupCustomerDebt) {
		return false
	}
	if p.AgentType == agents.TierPublic {
		return codesContain(ownCustomerCodesLeading(p, p.TenantID), action.CustomerCode)
	}
	// Private own/assigned debt scopes may differ from the order-write scope.
	// Keep the amount hidden unless this signed chat has portfolio-wide debt access.
	allowed, scope, _ := p.IsResourceAllowed("debt")
	return allowed && scope == "all"
}

func markDebtHeldOrder(body map[string]any) {
	lines, ok := body["DON_DAT_HANG_CHI_TIET"].([]orderLine)
	if !ok || len(lines) == 0 || strings.Contains(lines[0].Note, debtHoldOrderNote) {
		return
	}
	lines[0].Note = strings.TrimSpace(lines[0].Note + " " + debtHoldOrderNote)
	body["DON_DAT_HANG_CHI_TIET"] = lines
}

func orderCustomerERPMA(p *engine.GroupPermissionContext, customerCode string) string {
	var match string
	for _, candidate := range resolveOwnCustomerCodes(p, p.TenantID) {
		if strings.EqualFold(leadingCustomerCode(candidate), leadingCustomerCode(customerCode)) {
			if match != "" && !strings.EqualFold(match, candidate) {
				return ""
			}
			match = strings.TrimSpace(candidate)
		}
	}
	if strings.Contains(match, " - ") || db.DB == nil {
		return match
	}
	prefix := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(customerCode)
	var rows []models.CachedCustomer
	if err := db.DB.Where("tenant_id = ? AND (ma = ? OR ma LIKE ? ESCAPE '!')", p.TenantID, customerCode, prefix+" - %").Limit(2).Find(&rows).Error; err != nil {
		return match
	}
	bareSigned := match
	match = ""
	for _, row := range rows {
		if !strings.EqualFold(leadingCustomerCode(row.MA), leadingCustomerCode(customerCode)) {
			continue
		}
		if match != "" && !strings.EqualFold(match, row.MA) {
			return ""
		}
		match = strings.TrimSpace(row.MA)
	}
	if match != "" {
		return match
	}
	return bareSigned
}

func orderRowCustomerERPMA(ctx context.Context, tenantID string, row map[string]any) string {
	rawCustomer := row["MA_KHACH_HANG"]
	if label, ok := rawCustomer.(string); ok {
		return strings.TrimSpace(label)
	}
	if db.DB != nil {
		if raw, ok := rawCustomer.([]any); ok && len(raw) > 0 {
			if erpID, ok := orderRowID(map[string]any{"id": raw[0]}); ok && erpID > 0 {
				var rows []models.CachedCustomer
				db.DB.WithContext(ctx).Where("tenant_id = ? AND erp_id = ?", tenantID, erpID).Limit(2).Find(&rows)
				if len(rows) == 1 && strings.TrimSpace(rows[0].MA) != "" {
					return strings.TrimSpace(rows[0].MA)
				}
			}
		}
	}
	return ""
}
