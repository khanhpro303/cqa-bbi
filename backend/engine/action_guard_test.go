package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestActionDecisionHeldText(t *testing.T) {
	for want, d := range map[string]ActionDecision{
		"AI giữ lại theo điều đã được dạy.":                                           {Hold: true},
		"AI giữ lại theo điều đã được dạy: Không nhắn trước 9h.":                      {Hold: true, Reason: "Không nhắn trước 9h."},
		"AI giữ lại theo điều đã được dạy: Không nhắn trước 9h. Gợi ý: Gửi sau 10:00": {Hold: true, Reason: " Không nhắn trước 9h ", Advice: "Gửi sau 10:00"},
	} {
		if got := d.HeldText(); got != want {
			t.Errorf("held text = %q, want %q", got, want)
		}
	}
}

// Every kind of automatic message has a name staff understand.
func TestActionGuardLabels(t *testing.T) {
	for _, kind := range []string{ActionCampaignDebt, ActionCampaignOffer, ActionCampaignBroadcast, ActionFollowUp, ActionSalesOpening,
		ActionReconciliation, ActionDropshipFee, ActionOrderDebt} {
		if label := actionGuardLabel(ActionCheck{Kind: kind}); label == kind || strings.Contains(label, "_") {
			t.Errorf("%s has no label", kind)
		}
	}
}

// Several segments of one campaign warn staff once.
func TestWarnHeldTogether(t *testing.T) {
	campaign := &models.Campaign{ID: "campaign-together"}
	hold := func(n int) *campaignBroadcast {
		b := &campaignBroadcast{campaign: campaign, channel: &models.Channel{}, tenantID: "t"}
		for i := range n {
			b.held = append(b.held, HeldAction{Check: ActionCheck{CustomerCodes: []string{fmt.Sprintf("S%03d", i)}}})
		}
		return b
	}
	first, second, none := hold(1), hold(2), hold(0)
	for _, b := range []*campaignBroadcast{first, second, none} {
		b.warnHeldTogether()
		if len(b.held) != 0 {
			t.Fatal("a segment keeps what it handed over")
		}
	}
	heldWarnings.Lock()
	w := heldWarnings.waiting[campaign.ID]
	delete(heldWarnings.waiting, campaign.ID)
	heldWarnings.Unlock()
	if w == nil || len(w.held) != 3 {
		t.Fatalf("waiting = %+v, want one warning with 3 held sends", w)
	}
	flushHeldWarning(campaign.ID) // already told: nothing to do
}

// A person's go-ahead covers what was held, and nobody else in the segment.
func TestResendingSkipsOtherCustomers(t *testing.T) {
	RegisterActionGuard(func(context.Context, ActionCheck) ActionDecision {
		t.Error("the guard was asked about something a person decided")
		return ActionDecision{Hold: true}
	})
	t.Cleanup(func() { RegisterActionGuard(nil) })
	b := &campaignBroadcast{resending: true, heldCodes: []string{"S084"}, campaign: &models.Campaign{}, channel: &models.Channel{}}
	if err := b.guard(t.Context(), ActionCampaignDebt, models.CRMGroup{}, []string{"S085"}, ""); err != errSendHeld || len(b.held) != 0 {
		t.Errorf("another customer: %v, held %v", err, b.held)
	}
}
