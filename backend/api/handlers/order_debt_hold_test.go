package handlers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/customerdebt"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

func TestApprovalDraftRequiresVerifiedCurrentDebt(t *testing.T) {
	tool, _ := findOrderTool(agents.ToolDraftOrderApprove)
	permissions := draftPermissions(agents.TierPrivate, engine.ResourcePermission{Resource: resourceOrderUpdate, IsEnabled: true, ScopeType: "all"})
	const code, customerMA = "DHWS009416-1", "S001 - Shop A"
	for _, tc := range []struct {
		name     string
		decision customerdebt.Hold
		err      error
		refusal  string
	}{
		{"overdue", customerdebt.Hold{Mode: customerdebt.HoldModeOn, Blocked: true, Reason: customerdebt.HoldReasonOverdueDebt}, nil, orderactions.ApprovalDebtHoldMessage},
		{"unverified", customerdebt.Hold{Mode: customerdebt.HoldModeOn, Blocked: true}, errors.New("ledger offline"), orderactions.ApprovalDebtUnavailableMessage},
		{"paid", customerdebt.Hold{Mode: customerdebt.HoldModeOn, Reason: customerdebt.HoldReasonUnderThreshold}, nil, ""},
		{"staff only", customerdebt.Hold{Mode: customerdebt.HoldModeStaffOnly, Reason: customerdebt.HoldReasonOverdueDebt}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := orderDraftDeps{
				findOrder: func(context.Context, string) (map[string]any, error) {
					return map[string]any{"id": 123, "MA_HOA_DON": code, "MA_KHACH_HANG": customerMA, "TRANG_THAI_DUYET": "1"}, nil
				},
				checkApprovalHold: func(_ context.Context, action *models.OrderAction) (customerdebt.Hold, error) {
					if action.CustomerERPMA != customerMA {
						t.Fatalf("lookup used %q instead of exact %q", action.CustomerERPMA, customerMA)
					}
					return tc.decision, tc.err
				},
			}
			action, err := buildOrderDraft(t.Context(), permissions, tool, orderDraftArgs{OrderCode: code}, deps)
			if tc.refusal != "" {
				if err == nil || err.Error() != tc.refusal || action != nil {
					t.Fatalf("draft=%+v, err=%v, want %q", action, err, tc.refusal)
				}
				return
			}
			if err != nil || action == nil || !orderactions.UsesShortConfirmation(action.Summary) {
				t.Fatalf("expected actionable draft, got %+v, %v", action, err)
			}
			if tc.name == "staff only" && !strings.Contains(action.Summary, "công nợ quá hạn") {
				t.Fatalf("staff preview missing warning: %q", action.Summary)
			}
		})
	}
}

func TestDebtHoldOrderNoteStaysInERPWhenNoteReplaced(t *testing.T) {
	lines := []orderLine{{Note: "[CQA:fixture] Ghi chú cũ " + debtHoldOrderNote}}
	if got := applyOrderNote(lines, "Ghi chú mới", orderNoteReplace); got != "Ghi chú mới" ||
		!strings.HasSuffix(lines[0].Note, debtHoldOrderNote) {
		t.Fatalf("rendered=%q ERP note=%q", got, lines[0].Note)
	}
	rawLine := map[string]any{"GHI_CHU": lines[0].Note}
	result := normalizeOrderRecord(map[string]any{"DON_DAT_HANG_CHI_TIET": []any{rawLine}})
	readLine := result["don_dat_hang_chi_tiet"].([]any)[0].(map[string]any)
	if result["ghi_chu"] != "Ghi chú mới" || strings.Contains(readLine["GHI_CHU"].(string), debtHoldOrderNote) ||
		!strings.Contains(rawLine["GHI_CHU"].(string), debtHoldOrderNote) {
		t.Fatalf("customer read = %v, original = %v", result, rawLine)
	}
}

func TestCustomerDebtHoldChangesConfirmationAndCloudifyNoteOnlyWhenOn(t *testing.T) {
	for _, tc := range []struct {
		mode        string
		tier        string
		wantMarker  bool
		wantWarning bool
	}{
		{customerdebt.HoldModeOn, agents.TierPublic, true, true},
		{customerdebt.HoldModeStaffOnly, agents.TierPublic, false, false},
		{customerdebt.HoldModeOn, agents.TierPrivate, false, true},
	} {
		t.Run(tc.mode+"/"+tc.tier, func(t *testing.T) {
			const firstLine = "[CQA:fixture] Ghi chú khách"
			body := map[string]any{"DON_DAT_HANG_CHI_TIET": []orderLine{{Note: firstLine}, {Note: "Dòng hai"}}}
			footer := orderactions.ConfirmationFooter(orderactions.CartDraftTTL)
			action := &models.OrderAction{Kind: orderactions.KindCreate, AgentType: tc.tier, CustomerCode: "S001", Summary: "Bản xác nhận" + footer}
			result := orderDebtHoldResult{hold: customerdebt.Hold{
				Mode: tc.mode, Reason: customerdebt.HoldReasonOverdueDebt, Blocked: true, OverdueAmount: 125000000,
			}}
			if err := applyOrderDebtHold(action, body, result); err != nil {
				t.Fatal(err)
			}
			permissions := draftPermissions(tc.tier)
			appendOrderDebtHoldConfirmation(t.Context(), permissions, action, footer)
			lines := body["DON_DAT_HANG_CHI_TIET"].([]orderLine)
			if strings.Contains(lines[0].Note, debtHoldOrderNote) != tc.wantMarker ||
				!strings.HasPrefix(lines[0].Note, firstLine) || lines[1].Note != "Dòng hai" || len(body) != 1 {
				t.Fatalf("Cloudify payload = %#v", body)
			}
			if strings.Contains(action.Summary, "công nợ quá hạn") != tc.wantWarning ||
				!orderactions.UsesShortConfirmation(action.Summary) || strings.Contains(action.Summary, "1.250.000") {
				t.Fatalf("confirmation = %q", action.Summary)
			}
			if action.DebtHold == nil {
				t.Fatal("debt check result was not saved on the draft")
			}
		})
	}
}
