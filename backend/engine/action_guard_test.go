package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

func TestActionDecisionHeldText(t *testing.T) {
	for want, d := range map[string]ActionDecision{
		"AI giữ lại theo điều đã được dạy.":                     {Hold: true},
		"AI giữ lại: Không nhắn trước 9h.":                      {Hold: true, Reason: "Không nhắn trước 9h."},
		"AI giữ lại: Không nhắn trước 9h. Gợi ý: Gửi sau 10:00": {Hold: true, Reason: " Không nhắn trước 9h ", Advice: "Gửi sau 10:00"},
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
		for _, label := range []string{ActionCheck{Kind: kind}.StaffLabel(), ActionCheck{Kind: kind}.AILabel()} {
			if label == kind || strings.Contains(label, "_") {
				t.Errorf("%s has no label", kind)
			}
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

// Customers the AI holds wait until their message went out, also when the run
// that was to send it stops halfway.
func TestStillHeld(t *testing.T) {
	debt := &models.Campaign{Debt: &models.CampaignDebtConfig{}}
	seg := models.CampaignSegment{HeldCount: 2, HeldCodes: models.JSONStringSlice{"S084", "S090"}}
	for name, c := range map[string]struct {
		campaign  *models.Campaign
		run       models.CampaignRun
		held      []string
		delivered []string
		cutShort  bool
		textSent  bool
		want      string
		count     int
	}{
		"everyone had their turn":            {debt, models.CampaignRun{}, nil, []string{"S084"}, false, false, "", 0},
		"held again":                         {debt, models.CampaignRun{HeldCount: 1}, []string{"S084"}, []string{"S090"}, false, false, "S084", 1},
		"held again and cut short":           {debt, models.CampaignRun{HeldCount: 1}, []string{"S084"}, nil, true, false, "S084 S090", 2},
		"one sent, one failed":               {debt, models.CampaignRun{}, nil, []string{"S084 - Chợ Bảo Hộ"}, true, false, "S090", 1},
		"group message failed":               {&models.Campaign{}, models.CampaignRun{ErrorMessage: "gateway"}, nil, nil, true, false, "S084 S090", 2},
		"group message sent without picture": {&models.Campaign{}, models.CampaignRun{ErrorMessage: "image"}, nil, nil, true, true, "", 0},
	} {
		b := &campaignBroadcast{campaign: c.campaign, delivered: c.delivered, textSent: c.textSent}
		if count, codes := b.stillHeld(seg, c.run, c.held, c.cutShort); count != c.count || strings.Join(codes, " ") != c.want {
			t.Errorf("%s: %d %v, want %d %q", name, count, codes, c.count, c.want)
		}
	}
}

// One warning fits in one Zalo message, and counts what it has no room for.
func TestHeldWarningFitsOneMessage(t *testing.T) {
	held := func(n int) []HeldAction {
		var out []HeldAction
		for i := range n {
			out = append(out, HeldAction{Check: ActionCheck{Kind: ActionCampaignDebt, CustomerCodes: []string{fmt.Sprintf("S%03d", i)}},
				Decision: ActionDecision{Reason: strings.Repeat("Khách không nhận nhắc nợ buổi sáng. ", 10)}})
		}
		return out
	}
	if text := heldWarning("", time.UTC, held(2)); !strings.Contains(text, "S000") || !strings.Contains(text, "S001") || strings.Contains(text, "tin khác") {
		t.Errorf("two held: %q", text)
	}
	text := heldWarning("", time.UTC, held(30))
	told := strings.Count(text, "Khách: S")
	if utf8.RuneCountInString(text) > personalzaloalerts.MaxNoticeRunes || told < 2 || !strings.Contains(text, fmt.Sprintf("Và %d tin khác", 30-told)) {
		t.Errorf("thirty held: %d characters, %d told: %q", utf8.RuneCountInString(text), told, text[len(text)-200:])
	}
}

// A one-time segment's held customers wait for somebody; a recurring one asks
// about its own again.
func TestSegmentAwaiting(t *testing.T) {
	for kind, want := range map[string]int{"once": 2, "recurring": 0} {
		if got := (models.CampaignSegment{ScheduleKind: kind, HeldCount: 2}).Awaiting(); got != want {
			t.Errorf("%s: %d await, want %d", kind, got, want)
		}
	}
}
